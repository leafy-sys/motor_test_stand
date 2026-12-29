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

The Pi has two desktop users: `robert` (admin, has a password and sudo)
and `lab` (operators). `lab` must exist and must **not** be in the `sudo`
group, because it will log in without a password (install.sh refuses to
continue otherwise):

```bash
sudo adduser lab                         # only if it doesn't exist yet
groups lab                               # no "sudo" in the list
```

Copy `deploy/` and `motor-hmi` to the Pi, then, as `robert`:

```bash
sudo ./install.sh ./motor-hmi
ls -l /dev/serial/by-id/                 # both Picos plugged in
sudo nano /etc/default/motor-hmi         # PICO_A = box with stations 1–6
sudo systemctl restart motor-hmi
journalctl -u motor-hmi -f               # expect "pico A: HELLO 1 0.9.1 6 power"
```

What install.sh sets up (safe to run again):

| Piece | What it does |
|---|---|
| `motor-hmi.service` | Runs the HMI as `lab` from boot, whether or not anyone is logged in; restarts it if it crashes |
| `/var/lib/motor-hmi/` | `stand.json` (live state, the open tests' counts), `history.db` (every test, its timeline, faults and per-cycle data) and `docs/` (starter docs on first install). Back up the first two. |
| LightDM `nopasswdlogin` | At the login screen, `lab` logs in with one tap; `robert` still needs a password |
| `~lab/.config/labwc/autostart` | `lab`'s session runs the normal desktop autostart (USB automount, display setup), then `motor-hmi-kiosk` |
| `motor-hmi-kiosk` | Waits until the HMI answers, opens Chromium full screen, reopens it if it closes |
| `~lab/.config/libfm/libfm.conf` | No "removable medium inserted" pop-up over the kiosk |
| Menu entry "Motor Test Stand" | For `robert`: opens the HMI in a window |

**Upgrading from before test records:** on the first start, every station
that already had cycles gets a test (fields "(not recorded)", unit ID =
its old label), so no counts are lost. Fill in their details on each
station's page, or end them (*Aborted*) and set up real tests.

**Network:** the HMI listens on `:8090`. The touchscreen has full control;
any other PC at `http://<pi address>:8090` gets the same pages **view
only** (a VIEW ONLY badge, no buttons, POSTs refused) and can download the
CSV export. There is no login, so anyone on the network can look. To hide
the stand from the network, change `-addr` to `127.0.0.1:8090` in the unit.

**Getting out of the kiosk** (the operators have no way out, on purpose):
plug in a keyboard and press Ctrl+Alt+F2 for a text login as `robert`,
or SSH in, then `sudo loginctl terminate-user lab` returns the
touchscreen to the login screen.

Disable screen blanking in `raspi-config` → Display Options.

Things to check by hand the first time (they depend on the Pi OS image):
the login screen lists both users and logs `lab` in **without asking for
a password**; a USB stick plugged in during the `lab` session appears on
the Results page with no pop-up; the kiosk shows the touchscreen in the
right orientation.

## 4. Docs tab

Starter docs (work instructions and one page per fault) are in
`deploy/operator-docs/`, and install.sh copies them to the Pi once. After
that, docs are updated at the stand: Docs → *Update docs from a USB
stick*, with the docs in a folder named `motor-stand-docs` on the stick.
The stick's folder replaces the current docs. How to write them:
`operator-docs/_HOW-TO-WRITE-DOCS.md`.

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
9. From another PC, open `http://<pi address>:8090`: VIEW ONLY badge, no
   Start/Stop/Save buttons, CSV downloads work. The touchscreen still has
   full control.
10. Cold start with no keyboard: pull the Pi's power plug, plug it back in,
    touch nothing until the login screen. Tap `lab`: the HMI opens full
    screen, both Picos green, every station Stopped with its count intact.
11. Test records: set up a test on station 1 (on-screen keyboard), Start,
    let it run a few cycles, Pause, Resume, *End test…* → Completed. In
    Results the test shows with its timeline (started, paused, resumed,
    ended) and the running-current chart. A Pi reboot in the middle leaves
    the test open with its count.
12. As `lab`: plug in a USB stick, Results → *Save results here*, no pop-up
    over the kiosk. Docs → load docs from a stick with a
    `motor-stand-docs` folder.

## Testing the HMI against the real firmware logic, without hardware

`firmware/logic/examples/hostpico.rs` runs the firmware's controller on
the PC behind a pseudo-terminal: see `firmware/logic/run-hostpicos.sh`.
