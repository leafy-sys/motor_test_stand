//! Station controller firmware: one Pico runs 6 stations.
//!
//! What it does, every 50 ms:
//!   1. reads 12 CT channels (3 × ADS1115, 4 inputs each) over I2C,
//!   2. runs the station logic (`logic` crate: cycle timing, trip rules),
//!   3. sets the 6 SSR outputs from the logic's verdict,
//!   4. feeds the hardware watchdog.
//!
//! Meanwhile it takes commands from the Pi and sends a status line per
//! station every 200 ms over USB serial (protocol: docs/protocol.md).
//!
//! All decisions live in `logic/` (tested on the PC with `cargo test` in
//! firmware/logic). This file is only hardware plumbing.
//!
//! Hardware assumptions: docs/hardware.md. The ones to check before power-up
//! are collected right below as constants.
//!
//! Flash and watch the logs: `cargo run --release` (probe attached).

#![no_std]
#![no_main]

use core::cell::RefCell;
use core::fmt::Write as _;

use cortex_m_rt::{ExceptionFrame, exception};
use defmt::{error, info, warn};
use defmt_rtt as _;
use embassy_executor::Spawner;
use embassy_futures::join::join4;
use embassy_futures::select::{Either, select};
use embassy_rp::bind_interrupts;
use embassy_rp::flash::{self, Flash};
use embassy_rp::gpio::{Drive, Level, Output};
use embassy_rp::i2c::{self, Async, I2c};
use embassy_rp::peripherals::{I2C0, USB};
use embassy_rp::usb::{self, Driver};
use embassy_rp::watchdog::{ResetReason, Watchdog};
use embassy_sync::blocking_mutex::raw::NoopRawMutex;
use embassy_sync::channel::Channel;
use embassy_time::{Duration, Instant, Ticker, Timer, with_timeout};
use embassy_usb::class::cdc_acm::{CdcAcmClass, Sender, State};
use embassy_usb::driver::EndpointError;
use embassy_usb::{Builder, Config as UsbConfig};
use heapless::String;

use logic::adc::{self, Scale};
use logic::line::{LineBuf, LineReader};
use logic::protocol::STATIONS;
use logic::station::{Controller, Reading};

// ============================================================================
// Board configuration: CHECK THESE against the wiring (docs/hardware.md)
// ============================================================================

/// SSR driver inputs, station 1..6. Active HIGH: the driver stage must be
/// OFF when the pin is low or floating (the RP2040 pads reset to input with
/// a pull-down, so an active-high driver is off during boot and reset).
/// NEVER wire an active-low driver here: it would switch on at every reset.
const OUTPUT_GPIOS: [u8; STATIONS] = [10, 11, 12, 13, 14, 15];

/// ADS1115 I2C addresses, chip 1..3 (ADDR pin: GND = 0x48, VDD = 0x49,
/// SDA = 0x4A, SCL = 0x4B). All three share I2C0 on GP4 (SDA) / GP5 (SCL).
const ADS_ADDR: [u8; 3] = [0x48, 0x49, 0x4A];

/// Which ADS input each station's CTs land on: (chip 0..2, AIN 0..3).
/// Box 1 as built, checked terminal by terminal on 2026-12-28 (bench supply
/// on each CT input, see which tile trips). Wire box 2 the same way.
const CHANNELS: [(Ch, Ch); STATIONS] = [
    //   main CT            start CT
    (Ch(0, 0), Ch(0, 1)), // station 1: ADS1 A0 / A1
    (Ch(0, 2), Ch(0, 3)), // station 2: ADS1 A2 / A3
    (Ch(1, 0), Ch(1, 1)), // station 3: ADS2 A0 / A1
    (Ch(2, 0), Ch(2, 1)), // station 4: ADS3 A0 / A1
    (Ch(2, 2), Ch(2, 3)), // station 5: ADS3 A2 / A3
    (Ch(1, 3), Ch(1, 2)), // station 6: ADS2 A3 / A2
];

/// Divider and CT range: same for every channel. CT_RANGE_A must match the
/// jumper on every AcuAMP (10, 20 or 50 A).
const CT_RANGE_A: i64 = 20;
const SCALE: Scale = Scale { r1_ohm: 680_000 + 680_000, r2_ohm: 330_000, range_a: CT_RANGE_A };

// ============================================================================

/// Control loop period.
const TICK: Duration = Duration::from_millis(50);
/// Status lines to the Pi this often.
const REPORT_EVERY: Duration = Duration::from_millis(200);
/// Hardware watchdog: no feed for this long → the chip resets (outputs off).
/// Fed only by the control loop, so a hang anywhere in it resets the Pico.
const WATCHDOG_TIMEOUT: Duration = Duration::from_millis(500);
/// One I2C transaction may take this long before it counts as failed.
const I2C_TIMEOUT: Duration = Duration::from_millis(10);

const FIRMWARE: &str = env!("CARGO_PKG_VERSION");

/// USB IDs. 0x1209/0x0001 is a pid.codes *test* ID: fine on our own stand.
const USB_VID: u16 = 0x1209;
const USB_PID: u16 = 0x0001;
const FLASH_SIZE: usize = 2 * 1024 * 1024;

#[derive(Clone, Copy)]
struct Ch(usize, usize); // (chip index, AIN)

// The Output::new list in main() names the pins by hand; fail the build if
// it and OUTPUT_GPIOS ever disagree.
const _: () = {
    let expect = [10, 11, 12, 13, 14, 15];
    let mut i = 0;
    while i < STATIONS {
        assert!(OUTPUT_GPIOS[i] == expect[i], "OUTPUT_GPIOS changed: update Output::new in main()");
        i += 1;
    }
};

/// Bit mask of the output pins, for the panic / fault handlers.
const OUTPUT_MASK: u32 = {
    let mut m = 0;
    let mut i = 0;
    while i < STATIONS {
        m |= 1 << OUTPUT_GPIOS[i];
        i += 1;
    }
    m
};

/// One reply/report line. 128 bytes: the longest S line is ~110.
type Line = LineBuf<128>;
type Bus = I2c<'static, I2C0, Async>;
type Serial<'d> = Sender<'d, Driver<'d, USB>>;

bind_interrupts!(struct Irqs {
    USBCTRL_IRQ => usb::InterruptHandler<USB>;
    I2C0_IRQ => i2c::InterruptHandler<I2C0>;
});

#[embassy_executor::main]
async fn main(_spawner: Spawner) {
    let p = embassy_rp::init(Default::default());

    // --- Outputs first, all low, before anything that could fail ----------
    // embassy-rp gives each pin its own type, so the six are listed by hand;
    // keep in step with OUTPUT_GPIOS (checked below).
    let mut outputs = [
        Output::new(p.PIN_10, Level::Low),
        Output::new(p.PIN_11, Level::Low),
        Output::new(p.PIN_12, Level::Low),
        Output::new(p.PIN_13, Level::Low),
        Output::new(p.PIN_14, Level::Low),
        Output::new(p.PIN_15, Level::Low),
    ];
    for o in outputs.iter_mut() {
        // The opto inputs draw ~8 mA each at 3.3 V; 12 mA drive keeps the
        // pin voltage up. (Total IOVDD budget: see docs/hardware.md.)
        o.set_drive_strength(Drive::_12mA);
    }
    let mut led = Output::new(p.PIN_25, Level::Low);

    // --- Watchdog ------------------------------------------------------------
    let mut wd = Watchdog::new(p.WATCHDOG);
    let reset = match wd.reset_reason() {
        Some(ResetReason::TimedOut) => "watchdog",
        _ => "power",
    };
    info!("firmware {} starting, last reset: {}", FIRMWARE, reset);
    wd.pause_on_debug(true); // a halted debugger doesn't reset the chip
    wd.start(WATCHDOG_TIMEOUT);

    // --- I2C + ADS1115 presence check (log only) -----------------------------
    let mut cfg = i2c::Config::default();
    cfg.frequency = 400_000;
    let mut i2c = I2c::new_async(p.I2C0, p.PIN_5, p.PIN_4, Irqs, cfg);
    // Full bus scan: shows what is really there if an expected chip is
    // missing (ADDR pin wired differently, or two chips on one address).
    let mut found = 0;
    for addr in 0x08u8..=0x77 {
        let mut byte = [0u8; 1];
        if let Ok(Ok(())) = with_timeout(I2C_TIMEOUT, i2c.read_async(addr, &mut byte)).await {
            info!("i2c scan: device at {=u8:#04x}", addr);
            found += 1;
        }
    }
    if found == 0 {
        warn!("i2c scan: nothing answers. Check SDA=GP4, SCL=GP5, VDD, GND, pull-ups");
    }
    for (k, &addr) in ADS_ADDR.iter().enumerate() {
        match read_reg(&mut i2c, addr, adc::REG_CONFIG).await {
            Ok(_) => info!("ADS{} at {=u8:#04x}: ok", k + 1, addr),
            Err(()) => warn!("ADS{} at {=u8:#04x}: NOT FOUND (its stations will trip with a sensor fault)", k + 1, addr),
        }
    }

    // --- USB serial ----------------------------------------------------------
    // Serial number = flash unique ID, so each Pico gets its own stable
    // /dev/serial/by-id name.
    let mut flash = Flash::<_, flash::Blocking, FLASH_SIZE>::new_blocking(p.FLASH);
    let mut uid = [0u8; 8];
    let mut serial_no: String<16> = String::new();
    if flash.blocking_unique_id(&mut uid).is_ok() {
        for b in uid {
            let _ = write!(serial_no, "{:02X}", b);
        }
    } else {
        let _ = serial_no.push_str("UNKNOWN");
    }
    info!("usb serial number {}", serial_no.as_str());

    let driver = Driver::new(p.USB, Irqs);
    let mut config = UsbConfig::new(USB_VID, USB_PID);
    config.manufacturer = Some("Motor Test Stand");
    config.product = Some("Station Controller");
    config.serial_number = Some(serial_no.as_str());

    let mut config_descriptor = [0u8; 256];
    let mut bos_descriptor = [0u8; 256];
    let mut control_buf = [0u8; 64];
    let mut cdc_state = State::new();
    let mut builder = Builder::new(
        driver,
        config,
        &mut config_descriptor,
        &mut bos_descriptor,
        &mut [],
        &mut control_buf,
    );
    let class = CdcAcmClass::new(&mut builder, &mut cdc_state, 64);
    let mut usb = builder.build();
    let (mut tx, mut rx, control) = class.split_with_control();

    // --- Shared state ----------------------------------------------------------
    // All four futures below run in this one task (join4), so a RefCell is
    // enough: a borrow is never held across an .await.
    let ctrl = RefCell::new(Controller::new(FIRMWARE, reset));
    // Replies to commands, rx → tx.
    let replies: Channel<NoopRawMutex, Line, 16> = Channel::new();

    // 1. USB stack.
    let usb_fut = usb.run();

    // 2. Control loop: scan, decide, drive outputs, feed the watchdog.
    let control_fut = async {
        let mut ticker = Ticker::every(TICK);
        let mut last = Instant::now();
        let mut n: u32 = 0;
        loop {
            ticker.next().await;
            let readings = scan(&mut i2c).await;
            let now = Instant::now();
            let dt = (now - last).as_millis() as i64;
            last = now;

            let (outs, comms_lost, faulted) = {
                let mut c = ctrl.borrow_mut();
                c.step(dt, &readings);
                (c.outputs(), c.comms_lost(), c.any_faulted())
            };
            for (pin, on) in outputs.iter_mut().zip(outs) {
                pin.set_level(if on { Level::High } else { Level::Low });
            }
            wd.feed(WATCHDOG_TIMEOUT);

            // Heartbeat on RTT every 5 s, for the bench.
            if n.is_multiple_of(100) {
                let ok = readings.iter().filter(|r| r.ok).count();
                let on: u8 = outs.iter().enumerate().map(|(i, &o)| (o as u8) << i).sum();
                info!(
                    "alive: pi={} sensors ok {}/6 outputs={=u8:06b} (station 1 = rightmost) S1 main {} mA start {} mA",
                    if comms_lost { "silent" } else { "talking" },
                    ok,
                    on,
                    readings[0].main_ma,
                    readings[0].start_ma
                );
            }

            // LED: steady = talking to the Pi; slow blink = no Pi;
            // fast blink = a station is faulted.
            n = n.wrapping_add(1);
            let lit = if faulted {
                n % 4 < 2
            } else if comms_lost {
                n % 20 < 10
            } else {
                true
            };
            led.set_level(if lit { Level::High } else { Level::Low });
        }
    };

    // 3. Commands from the Pi.
    let rx_fut = async {
        let mut reader = LineReader::<128>::new();
        let mut buf = [0u8; 64];
        loop {
            rx.wait_connection().await;
            while let Ok(n) = rx.read_packet(&mut buf).await {
                for &b in &buf[..n] {
                    if reader.push(b) {
                        let mut reply = Line::new();
                        let _ = ctrl.borrow_mut().handle(reader.line(), &mut reply);
                        if !reply.is_empty() {
                            replies.send(reply).await;
                        }
                    }
                }
            }
        }
    };

    // 4. Replies and status lines to the Pi, while it has the port open.
    let tx_fut = async {
        loop {
            tx.wait_connection().await;
            while !tx.dtr() {
                control.control_changed().await;
            }
            info!("usb: host opened the port");
            replies.clear(); // anything queued belongs to a previous session
            let _ = talk(&mut tx, &replies, &ctrl).await;
            info!("usb: host closed the port");
        }
    };

    join4(usb_fut, control_fut, rx_fut, tx_fut).await;
}

/// Send replies as they come and all six S lines every REPORT_EVERY.
/// Returns when the host closes the port or USB goes away.
async fn talk(
    tx: &mut Serial<'_>,
    replies: &Channel<NoopRawMutex, Line, 16>,
    ctrl: &RefCell<Controller>,
) -> Result<(), EndpointError> {
    let mut ticker = Ticker::every(REPORT_EVERY);
    loop {
        match select(replies.receive(), ticker.next()).await {
            Either::First(line) => {
                if !tx.dtr() {
                    return Ok(());
                }
                write_all(tx, line.as_bytes()).await?;
            }
            Either::Second(()) => {
                if !tx.dtr() {
                    return Ok(());
                }
                let mut buf = LineBuf::<{ 128 * STATIONS }>::new();
                {
                    let c = ctrl.borrow();
                    for i in 0..STATIONS {
                        let _ = c.report(i, &mut buf);
                    }
                }
                write_all(tx, buf.as_bytes()).await?;
            }
        }
    }
}

/// Write any length as 64-byte USB packets. A transfer that ends on a full
/// packet gets a zero-length packet so the host knows it's complete.
async fn write_all(tx: &mut Serial<'_>, data: &[u8]) -> Result<(), EndpointError> {
    for chunk in data.chunks(64) {
        tx.write_packet(chunk).await?;
    }
    if !data.is_empty() && data.len().is_multiple_of(64) {
        tx.write_packet(&[]).await?;
    }
    Ok(())
}

/// Read all 12 channels. The three chips convert in parallel: start AINx
/// on all of them, wait one conversion, read all three; 4 rounds ≈ 14 ms.
async fn scan(i2c: &mut Bus) -> [Reading; STATIONS] {
    let mut raw: [[Option<i16>; 4]; 3] = [[None; 4]; 3];
    #[allow(clippy::needless_range_loop)] // ain is also the ADS input number
    for ain in 0..4 {
        let mut started = [false; 3];
        let cfg = adc::single_shot_config(ain as u8);
        for (k, &addr) in ADS_ADDR.iter().enumerate() {
            started[k] = write_reg(i2c, addr, adc::REG_CONFIG, cfg).await.is_ok();
        }
        Timer::after_micros(adc::CONVERSION_WAIT_US).await;
        for (k, &addr) in ADS_ADDR.iter().enumerate() {
            if started[k] {
                raw[k][ain] = read_reg(i2c, addr, adc::REG_CONVERSION).await.ok().map(|v| v as i16);
            }
        }
    }
    core::array::from_fn(|s| {
        let (m, st) = CHANNELS[s];
        match (raw[m.0][m.1], raw[st.0][st.1]) {
            (Some(a), Some(b)) => Reading {
                main_ma: adc::raw_to_ma(a, &SCALE),
                start_ma: adc::raw_to_ma(b, &SCALE),
                ok: true,
            },
            _ => Reading::default(), // ok = false
        }
    })
}

async fn read_reg(i2c: &mut Bus, addr: u8, reg: u8) -> Result<u16, ()> {
    let mut buf = [0u8; 2];
    match with_timeout(I2C_TIMEOUT, i2c.write_read_async(addr, [reg], &mut buf)).await {
        Ok(Ok(())) => Ok(u16::from_be_bytes(buf)),
        _ => Err(()),
    }
}

async fn write_reg(i2c: &mut Bus, addr: u8, reg: u8, value: u16) -> Result<(), ()> {
    let [hi, lo] = value.to_be_bytes();
    match with_timeout(I2C_TIMEOUT, i2c.write_async(addr, [reg, hi, lo])).await {
        Ok(Ok(())) => Ok(()),
        _ => Err(()),
    }
}

// ============================================================================
// Crash handling: outputs off first, then wait for the watchdog to reset us.
// ============================================================================

/// Drive every output pin low straight through the SIO register, without
/// needing the Output objects (which a crash handler can't reach).
fn all_outputs_off() {
    embassy_rp::pac::SIO.gpio_out(0).value_clr().write_value(OUTPUT_MASK);
}

#[panic_handler]
fn panic(info: &core::panic::PanicInfo) -> ! {
    all_outputs_off();
    error!("PANIC: {}", defmt::Display2Format(info));
    // Not feeding the watchdog: it resets the chip within WATCHDOG_TIMEOUT.
    loop {
        cortex_m::asm::nop();
    }
}

#[exception]
unsafe fn HardFault(_frame: &ExceptionFrame) -> ! {
    all_outputs_off();
    loop {
        cortex_m::asm::nop();
    }
}
