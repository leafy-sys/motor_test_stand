# Station controller hardware (one box = one Pico = 6 stations)

Both boxes are identical; the firmware is the same binary. Which box is
stations 1–6 vs. 7–12 is decided on the Pi (`-pico-a` / `-pico-b`).

The values marked **(confirm)** are what the firmware assumes. They are
constants at the top of `firmware/src/main.rs`; change them there if the
wiring differs.

## Pico pins

| Pico | Use |
|---|---|
| GP4 (pin 6) | I2C0 SDA → all three ADS1115 |
| GP5 (pin 7) | I2C0 SCL → all three ADS1115 |
| 3V3 OUT (pin 36), GND | ADS1115 VDD / GND, CT front-end GND |
| GP10 (pin 14) | Station 1 SSR driver input **(confirm)** |
| GP11 (pin 15) | Station 2 **(confirm)** |
| GP12 (pin 16) | Station 3 **(confirm)** |
| GP13 (pin 17) | Station 4 **(confirm)** |
| GP14 (pin 19) | Station 5 **(confirm)** |
| GP15 (pin 20) | Station 6 **(confirm)** |
| GP25 | On-board LED: steady = Pi connected, slow blink = no Pi, fast blink = a station faulted |
| USB-C | To the Pi (power + data) |
| SWD | Debug probe (flashing, defmt logs) |

**Outputs are active HIGH.** The driver stage must be OFF when the pin is
low or floating: at power-up and after every reset the RP2040's pins are
inputs with ~50 kΩ pull-downs until the firmware drives them low. An
inverting (active-low) driver would turn every motor on during reset.
Bench check before install: with the Pico unplugged, and while holding
BOOTSEL, no SSR input LED may light.

Drive strength is set to 12 mA. The 5 V opto boards (270 Ω, LTV-354T) draw
about (3.3 − 1.2) / 270 ≈ 8 mA per input at 3.3 V, so 6 outputs on ≈ 47 mA.
That is at the edge of the RP2040's total IOVDD budget (≈ 50 mA). Bench-test
all six on at once (measure the pin voltage). If it sags, add a transistor
per channel.

## ADS1115 chips **(confirm addresses)**

| Chip | ADDR pin | Address | AIN0 | AIN1 | AIN2 | AIN3 |
|---|---|---|---|---|---|---|
| ADS1 | GND | 0x48 | S1 main | S1 start | S2 main | S2 start |
| ADS2 | VDD | 0x49 | S3 main | S3 start | S6 start | S6 main |
| ADS3 | SDA | 0x4A | S4 main | S4 start | S5 main | S5 start |

(Box 1 as built, verified input by input on 2026-12-28. Wire box 2 the
same way, or change `CHANNELS` in `firmware/src/main.rs` to match.) At boot the firmware logs over RTT which chips answer. A missing chip
makes its stations trip with *sensor fault* as soon as they're configured.

Readings: single-shot, 475 SPS, PGA ±4.096 V; the three chips convert in
parallel, so a full 12-channel scan takes ≈ 14 ms, once every 50 ms.

## CT front end (per channel)

CT+ → 680 k + 680 k → midpoint → ADS input; midpoint → 330 k → GND;
0.1 µF midpoint → GND. Ratio 0.195: 10 V → 1.95 V, 15 V (overload) → 2.93 V.

**CT range jumper: 20 A** on every AcuAMP **(confirm)**. Firmware constant
`CT_RANGE_A`. At 20 A: 1 ADC count ≈ 1.3 mA, overload reads up to 30 A.
Measured inrush on an averaging CT will be lower than the true peak; set
`max_inrush` from the baseline runs, not from the motor nameplate.

## Safety chain

1. Firmware: output on only in state ON; every trip → output off same tick.
2. Comms watchdog: no line from the Pi for 5 s → running stations trip.
3. Hardware watchdog (500 ms), fed only by the 50 ms control loop: a hang
   (stuck I2C, firmware bug) resets the chip → pins go to pull-down → off.
4. Panic / HardFault handlers drive all output pins low first.
5. After any reset a station stays off until the Pi re-sends its config and
   an operator presses Start. Faults latched on the Pi come back latched.
6. Loss of USB power = Pico off = outputs off.
