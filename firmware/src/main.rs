//! F1 + USB link: ADS1115 checks, then AIN0 readings over USB serial.
//!
//! Runs three checks once at boot, then reads AIN0 every second:
//!   1. I2C bus scan: which addresses answer?
//!   2. Read the Config register: does it hold the datasheet's reset value?
//!   3. Genuine check: do the low 4 bits of conversions ever change?
//!
//! Each reading is also sent to the Pi over USB serial (CDC ACM) as one text
//! line, e.g. `seq=12 raw=25040 mv=3130`. defmt logs still go over RTT.
//! The Pico shows up as /dev/serial/by-id/usb-Motor_Test_Stand_Station_
//! Controller_<flash unique ID>-if00, so each board gets its own stable name.
//!
//! Wiring assumed (I2C0, the Pico pinout's default I2C pins):
//!   Pico GP4 (pin 6)  -> ADS1115 SDA
//!   Pico GP5 (pin 7)  -> ADS1115 SCL
//!   Pico 3V3(OUT) (pin 36) -> ADS1115 VDD,  Pico GND -> ADS1115 GND
//!   ADS1115 ADDR -> GND (address 0x48)
//! Using other pins: change PIN_4 / PIN_5 below. If the pins don't belong to
//! I2C0 the build fails with "SdaPin<I2C0> is not implemented".
//!
//! Flash and watch the logs with `cargo run`.

#![no_std]
#![no_main]

use core::fmt::Write as _; // brings write!() into scope for heapless::String
use defmt::{info, warn};
use embassy_executor::Spawner;
use embassy_futures::join::join3;
use embassy_rp::bind_interrupts;
use embassy_rp::flash::{self, Flash};
use embassy_rp::gpio::{Input, Level, Output, Pull};
use embassy_rp::i2c::{self, Blocking, I2c};
use embassy_rp::peripherals::{I2C0, USB};
use embassy_rp::usb::{self, Driver};
use embassy_sync::blocking_mutex::raw::NoopRawMutex;
use embassy_sync::signal::Signal;
use embassy_time::Timer;
use embassy_usb::class::cdc_acm::{CdcAcmClass, Sender, State};
use embassy_usb::driver::EndpointError;
use embassy_usb::{Builder, Config as UsbConfig};
use heapless::String;
use {defmt_rtt as _, panic_probe as _};

// Route the USB controller's interrupt to embassy-rp's USB driver.
bind_interrupts!(struct Irqs {
    USBCTRL_IRQ => usb::InterruptHandler<USB>;
});

/// USB IDs. 0x1209/0x0001 is a pid.codes *test* ID: fine on our own bench
/// and stand, not for a product. Linux doesn't care; by-id uses the strings.
const USB_VID: u16 = 0x1209;
const USB_PID: u16 = 0x0001;

/// Flash size for the Flash driver's type. Only used here to read the flash
/// chip's unique ID, which doesn't depend on the size, so a clone with a
/// bigger chip is fine.
const FLASH_SIZE: usize = 2 * 1024 * 1024;

/// One ADC reading, handed from the ADC loop to the USB writer.
#[derive(Clone, Copy)]
struct Reading {
    seq: u32, // counts successful readings; a gap on the Pi = lines missed
    raw: i16,
}

/// The CDC sending half for this board, spelled out once.
type Serial<'d> = Sender<'d, Driver<'d, USB>>;

/// ADS1115 I2C address with ADDR tied to GND.
const ADS_ADDR: u8 = 0x48;

/// Register pointers (datasheet, "Address Pointer Register").
const REG_CONVERSION: u8 = 0x00;
const REG_CONFIG: u8 = 0x01;

/// Config register value after power-on/reset (datasheet).
const CONFIG_RESET: u16 = 0x8583;

/// Config we write for continuous reading of AIN0 vs GND:
///   bit 15     OS        = 0    (no effect in continuous mode)
///   bits 14:12 MUX       = 100  AIN0 vs GND (single-ended)
///   bits 11:9  PGA       = 001  full scale ±4.096 V (LSB = 125 µV)
///   bit 8      MODE      = 0    continuous conversion
///   bits 7:5   DR        = 100  128 samples/s
///   bits 4:2   COMP_*    = 000  comparator defaults
///   bits 1:0   COMP_QUE  = 11   comparator disabled
/// = 0b0100_0010_1000_0011
const CONFIG_AIN0_CONTINUOUS: u16 = 0x4283;

type Bus = I2c<'static, I2C0, Blocking>;

#[embassy_executor::main]
async fn main(_spawner: Spawner) {
    let p = embassy_rp::init(Default::default());
    let mut led = Output::new(p.PIN_25, Level::Low);

    // 100 kHz is the safe default. Config::default() also enables the RP2040's
    // weak internal pull-ups; harmless alongside the breakout's own pull-ups.
    let mut sda = p.PIN_4;
    let mut scl = p.PIN_5;

    info!("F1: ADS1115 check");

    // --- 0. Idle line check -------------------------------------------------
    // I2C idles high through pull-up resistors on the breakout board. Read
    // both lines with the Pico's weak (~50k) pull-DOWNs on, so a floating pin
    // reads low. Only a real external pull-up (~10k) can hold it high:
    //   high -> the board's pull-ups (and so its VDD) reach this pin
    //   low  -> not connected, board unpowered, or something holds it low
    // reborrow() lends the pin out for this block only; it's ours again after.
    {
        let sda_in = Input::new(sda.reborrow(), Pull::Down);
        let scl_in = Input::new(scl.reborrow(), Pull::Down);
        Timer::after_millis(1).await;
        info!(
            "idle lines (Pico pull-DOWNs on): SDA(GP4)={} SCL(GP5)={}",
            if sda_in.is_high() { "high" } else { "LOW" },
            if scl_in.is_high() { "high" } else { "LOW" }
        );
    }

    let mut i2c = I2c::new_blocking(p.I2C0, scl, sda, i2c::Config::default());

    // --- 1. Bus scan --------------------------------------------------------
    // A 1-byte read at each 7-bit address. A device that ACKs its address
    // returns Ok; an empty address returns Err(Abort(NoAcknowledge)).
    // 0x00-0x07 and 0x78-0x7F are reserved by the I2C spec, so skip them.
    let mut found = 0;
    for addr in 0x08u8..=0x77 {
        let mut byte = [0u8; 1];
        if i2c.blocking_read(addr, &mut byte).is_ok() {
            info!("scan: device at {=u8:#04x}", addr);
            found += 1;
        }
    }
    if found == 0 {
        warn!("scan: no devices. Check VDD/GND, SDA/SCL swapped, pins, pull-ups");
    }

    // --- 2. Config register reset value -------------------------------------
    match read_reg(&mut i2c, REG_CONFIG) {
        Ok(v) if v == CONFIG_RESET => {
            info!("config: {=u16:#06x} = reset value, I2C transactions work", v)
        }
        Ok(v) => warn!(
            "config: {=u16:#06x}, expected {=u16:#06x} (already configured since power-on?)",
            v, CONFIG_RESET
        ),
        Err(e) => warn!("config: read failed: {}", e),
    }

    // --- 3. Genuine ADS1115 or relabeled ADS1015? --------------------------
    // The ADS1015 is 12-bit: it left-aligns its result in the same 16-bit
    // register, so the low 4 bits always read 0. A real ADS1115 uses all 16
    // bits, and noise alone makes the low bits change. Leave AIN0 floating or
    // on a pot (not exactly 0 V) so there is some noise to see.
    if let Err(e) = write_reg(&mut i2c, REG_CONFIG, CONFIG_AIN0_CONTINUOUS) {
        warn!("config write failed: {}", e);
    }
    Timer::after_millis(20).await; // let the first conversion finish

    let mut low_bits_seen: u16 = 0; // OR of every sample's low nibble
    let mut samples = 0;
    for _ in 0..64 {
        if let Ok(raw) = read_reg(&mut i2c, REG_CONVERSION) {
            low_bits_seen |= raw & 0x000F;
            samples += 1;
        }
        Timer::after_millis(10).await; // > 7.8 ms per sample at 128 SPS
    }
    if samples == 0 {
        warn!("genuine check: no samples read, skipped");
    } else if low_bits_seen != 0 {
        info!("genuine check: low 4 bits vary ({=u16:#06b}) -> 16-bit ADS1115", low_bits_seen);
    } else {
        warn!("genuine check: low 4 bits always 0 -> likely a 12-bit ADS1015");
    }

    // --- USB serial setup ---------------------------------------------------
    // Serial number string = the flash chip's 64-bit unique ID in hex. Every
    // board gets a different one without a per-board build, so two Picos get
    // two different /dev/serial/by-id names.
    let mut flash = Flash::<_, flash::Blocking, FLASH_SIZE>::new_blocking(p.FLASH);
    let mut uid = [0u8; 8];
    let mut serial_no: String<16> = String::new();
    match flash.blocking_unique_id(&mut uid) {
        Ok(()) => {
            for b in uid {
                let _ = write!(serial_no, "{:02X}", b); // 8 bytes -> 16 chars, fits
            }
        }
        Err(_) => {
            warn!("flash unique ID read failed; using a fixed serial number");
            let _ = serial_no.push_str("UNKNOWN");
        }
    }
    info!("usb: serial number {}", serial_no.as_str());

    let driver = Driver::new(p.USB, Irqs);
    let mut config = UsbConfig::new(USB_VID, USB_PID);
    config.manufacturer = Some("Motor Test Stand");
    config.product = Some("Station Controller");
    config.serial_number = Some(serial_no.as_str());

    // Buffers the USB stack builds its descriptors in. They're locals in
    // main; that works because main never returns (the join below runs
    // forever), so they outlive the USB device that borrows them.
    let mut config_descriptor = [0u8; 256];
    let mut bos_descriptor = [0u8; 256];
    let mut control_buf = [0u8; 64];
    let mut cdc_state = State::new();

    let mut builder = Builder::new(
        driver,
        config,
        &mut config_descriptor,
        &mut bos_descriptor,
        &mut [], // no Microsoft OS descriptors
        &mut control_buf,
    );
    let class = CdcAcmClass::new(&mut builder, &mut cdc_state, 64);
    let mut usb = builder.build();
    // Split into: tx (send to the Pi), rx (receive from the Pi; unused for
    // now, commands come later) and control (watch DTR change).
    let (mut tx, _rx, control) = class.split_with_control();

    // Latest reading, ADC loop -> USB writer. A Signal holds at most one
    // value and signal() overwrites it, so the ADC loop never waits on USB:
    // if the Pi isn't reading, old readings are dropped, not queued. Noop
    // mutex is enough because all three futures run in this one task.
    let latest: Signal<NoopRawMutex, Reading> = Signal::new();

    // --- Three things run at once, forever ----------------------------------
    // 1. The USB stack: answers the host's enumeration and control requests.
    //    Must keep running, or the Pi sees the device stop responding.
    let usb_fut = usb.run();

    // 2. The ADC loop: same as before, plus it publishes each reading.
    let adc_fut = async {
        let mut seq: u32 = 0;
        loop {
            led.toggle();
            match read_reg(&mut i2c, REG_CONVERSION) {
                Ok(raw) => {
                    let raw = raw as i16; // two's complement result
                    // ±4.096 V over ±32768 counts: 1 count = 0.125 mV = 1/8 mV.
                    let mv = raw as i32 / 8;
                    info!("AIN0: seq {=u32} raw {=i16}  ~{=i32} mV", seq, raw, mv);
                    latest.signal(Reading { seq, raw });
                    seq = seq.wrapping_add(1);
                }
                Err(e) => warn!("AIN0 read failed: {}", e),
            }
            Timer::after_secs(1).await;
        }
    };

    // 3. The USB writer: wait for the Pi to open the port, then send each
    //    new reading as a line until the Pi closes it.
    let serial_fut = async {
        loop {
            // Two different waits. wait_connection(): the Pi has enumerated
            // and configured the device (cable in, driver loaded). That alone
            // doesn't mean anyone is listening. DTR: Linux sets it when a
            // program opens the port and clears it when that program closes it.
            tx.wait_connection().await;
            while !tx.dtr() {
                control.control_changed().await;
            }
            info!("usb: host opened the port");
            match send_readings(&mut tx, &latest).await {
                Ok(()) => info!("usb: host closed the port"),
                Err(_) => info!("usb: disconnected"),
            }
        }
    };

    // join3 polls all three futures in this one task. Each runs until it
    // hits an .await that isn't ready, then the next gets a turn.
    // Caveat: the I2C calls are *blocking*, so the USB stack pauses for the
    // ~0.5 ms each read takes. Harmless at 1 read/s; worth revisiting when
    // reading 6 ADC channels fast.
    join3(usb_fut, adc_fut, serial_fut).await;
}

/// Send one line per new reading while the host has the port open.
/// Returns Ok when the host closes the port, Err if USB disconnects.
async fn send_readings(
    class: &mut Serial<'_>,
    latest: &Signal<NoopRawMutex, Reading>,
) -> Result<(), EndpointError> {
    // Drop any reading left from before the port opened, so the first line
    // the Pi gets is fresh, not one that sat here while nobody listened.
    latest.reset();
    loop {
        let r = latest.wait().await;
        if !class.dtr() {
            return Ok(()); // the host closed the port
        }
        let mut line: String<64> = String::new();
        // write! into a fixed-size String errors only if the text doesn't
        // fit; the longest line here is ~36 bytes. Keep lines under 64 bytes
        // (one USB packet): exactly 64 would need an extra zero-length packet.
        let _ = write!(line, "seq={} raw={} mv={}\n", r.seq, r.raw, r.raw as i32 / 8);
        class.write_packet(line.as_bytes()).await?;
    }
}

/// Read a 16-bit register: write the pointer byte, then read 2 bytes (MSB first).
fn read_reg(i2c: &mut Bus, reg: u8) -> Result<u16, i2c::Error> {
    let mut buf = [0u8; 2];
    i2c.blocking_write_read(ADS_ADDR, &[reg], &mut buf)?;
    Ok(u16::from_be_bytes(buf))
}

/// Write a 16-bit register: pointer byte followed by the value, MSB first.
fn write_reg(i2c: &mut Bus, reg: u8, value: u16) -> Result<(), i2c::Error> {
    let [hi, lo] = value.to_be_bytes();
    i2c.blocking_write(ADS_ADDR, &[reg, hi, lo])
}
