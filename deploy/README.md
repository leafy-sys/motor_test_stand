# Deploying the stand

## 1. Firmware → both Picos

Needs the RP2040 toolchain (`rustup`; `firmware/rust-toolchain.toml` pulls
the right compiler and target on first build) and `probe-rs`.

```bash
cd firmware/logic && cargo test     # station logic, on the PC
cd .. && cargo run --release        # flash over SWD, show defmt logs
```

At boot the log must show `ADS1 at 0x48: ok`, `ADS2 at 0x49: ok` and
`ADS3 at 0x4a: ok`, plus the USB serial number. Note the last 4 characters of
the serial number on the box's label. Repeat for the second Pico (same binary).

## 2. HMI binary (build on any PC, or on the Pi)

```bash
cd hmi
go test ./...
GOOS=linux GOARCH=arm64 go build -o motor-hmi .
```

## 3. Install on the Pi

Copy `deploy/` and `motor-hmi` to the Pi, then:

```bash
sudo ./install.sh ./motor-hmi
ls -l /dev/serial/by-id/                 # both Picos plugged in
sudo nano /etc/default/motor-hmi         # PICO_A = box with stations 1–6
sudo systemctl restart motor-hmi
journalctl -u motor-hmi -f               # expect "pico A: HELLO 1 0.9.1 6 power"
```

The service starts at boot and restarts itself if it crashes. Data:
`/var/lib/motor-hmi/stand.json` (back it up: it holds the cycle counts).
It listens on 127.0.0.1:8090 only (the touchscreen). To allow other PCs
on the network, change `-addr` to `:8090` in the unit. There is no login,
so only do that on a trusted network.

## 4. Kiosk (touchscreen)

Raspberry Pi OS Bookworm (labwc desktop): add to `~/.config/labwc/autostart`

```
chromium --kiosk --noerrdialogs --disable-infobars --incognito http://localhost:8090 &
```

(Older images: the binary is `chromium-browser`; on Wayfire put it under
`[autostart]` in `~/.config/wayfire.ini`.) Disable screen blanking in
`raspi-config` → Display Options.

## 5. Acceptance test before connecting motors

With mains **off** (SSR input LEDs only), CTs simulated by the bench supply:

1. Both Picos unplugged from USB: no SSR LED lit.
2. Plug in: still none lit. HMI top bar shows Pico A and B green.
3. Enable station 1, on 5 s / off 5 s, Start: SSR 1 LED follows the HMI.
   Repeat for every station, and check the LED belongs to the right SSR.
4. 0 V on station 1's main CT while ON → after the 2 s inrush window:
   FAULT "No current while ON", LED off.
5. Bench supply on station 1's main CT input while stopped (> 0.5 A worth,
   ~0.25 V at 20 A range) → FAULT "Current while OFF".
6. Station running, `sudo systemctl stop motor-hmi`: the station stops
   (a clean shutdown sends STOP). Start it again, then freeze the HMI with
   `sudo systemctl kill -s STOP motor-hmi`: within 5 s FAULT "Comms lost",
   LED off. Unfreeze with `sudo systemctl kill -s CONT motor-hmi`.
7. Reset a Pico (RUN pin to GND, or replug) while a station runs: output
   off, the station comes back Stopped with its cycle count intact.
8. Every station's main and start CT on the right channel: apply 10 V to
   each CT input in turn, the matching tile shows ~20 A in the matching row.

## Testing the HMI against the real firmware logic, without hardware

`firmware/logic/examples/hostpico.rs` runs the firmware's controller on
the PC behind a pseudo-terminal: see `firmware/logic/run-hostpicos.sh`.
