# Project Context: Dryer Motor Endurance Test Stand

## How to work with me
I'm trying to learn and rely on AI less. Guide me toward solutions (hints,
questions, reviewing my work) rather than handing over finished code or
answers. I'll ask explicitly if I want the full answer.

## Session journal
- **At the start of every session:** read `JOURNAL.md`, at least the most
  recent entries, to pick up where the last session left off. Read older
  entries when the history of a decision matters.
- **At the end of every session:** add a detailed entry to the end of
  `JOURNAL.md` (newest last) covering what was done, decisions made and why,
  open questions, and the next steps. Also update the "Current status" block
  below and tick off finished items in the task checklist.
- **Also at the end of every session:** write a session note for my Obsidian
  vault at `/home/robert/Documents/Vaults/Engineering/`, and propose concept
  and guide notes for the terms and ideas the session covered. JOURNAL.md is
  the project history; the vault notes are for me to come back to and study.
  Read the vault's own `CLAUDE.md` first and follow its conventions.

  **Session note**
  - Location: each session gets its own folder, and the session note is
    that folder's folder note (same name as the folder):
    `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session NN - <Main Topic>/Motor Test Stand Session NN - <Main Topic>.md`.
    NN continues the numbering already in `Motor Test Stand/`.
  - Tags: `notes`, `Motor_Test_Stand`, plus subject tags for what was
    covered (e.g. `Go`, `Rust`, `Electronics`).
  - Content: explain concepts and the *why*, not only what was done. For
    each topic: the concept, the problem or error that came up, how it was
    solved, the commands/config involved, and pitfalls. Include the
    decisions made and their reasons, then a "Review Questions" section
    (answers hidden in a collapsed callout).
  - End with a "Concepts & Guides" section listing every concept or guide
    note this session created, filled in, or linked to.
  - Link to `[[Motor Test Stand Rework]]`, the previous session note, and
    other related notes that exist in the vault.

  **Concept and guide notes: propose first, create after sign-off**
  1. Pick the terms and ideas worth their own note: things useful to
     understand outside this project and worth studying or quizzing on
     (e.g. SWD, RTT, RP2040). Use judgment; formatting such as bold text
     is not the test.
  2. Check the vault for an existing note on each one (search by name and
     abbreviation, including `99 - WORKBENCH/0-Wiki Staging Area`).
  3. Show me a table: proposed note name | type (concept / tool / guide) |
     action (create / fill in / link only) | destination.
     - **Create:** no note exists. Goes in this session's folder.
     - **Fill in:** a note exists but is still an unfilled template (only
       placeholder text, nothing I wrote). Write it in place; don't move it.
     - **Link only:** a note exists with real content. Don't edit it. If it
       is missing something useful, say so and I decide.
  4. Wait for my sign-off. I may strike, rename, or add rows.
  5. After sign-off, write the notes in full (useful on their own when I
     click through), then turn the first mention of each term in the
     session note into a wikilink.

  **Writing the notes**
  - Concept and tool notes: Linux Concept Template layout, adapted to the
    topic (see the vault CLAUDE.md). Guides: Linux Essentials Guide
    Template (how-tos) or Troubleshooting Runbook Template (debugging).
  - Check facts and specs against datasheets or official docs; cite them
    in Source. If something can't be confirmed, say so in the note
    instead of guessing.
  - Source links back to the session note where the term came up.

  **Limits**
  - Don't edit, move, or rename any other existing vault note without
    asking. The only exception is filling in an unfilled template note
    after sign-off.
  - Don't commit or push in the vault.

## Current status
_Replace this block each session; don't append to it._
- 2026-12-15 (short session, no code): perfboard layout done for the CT
  front end. On-hand divider 680k+680k / 330k (ratio 0.195), 0.1 µF,
  **no clamp diodes** (15 V → 2.93 V; unpowered ADS → ~5 µA). One channel
  = 4 rows (R1 flat on row 0, R2 + C upright, CT− on row 2 to a centre GND
  bus); 6 channels per side, rows 0–3 left empty for MCP6004s later.
  Diagrams: vault Session 05 folder.
- **All 24 CTs are needed → back to 2 Picos, 6 stations each**, split by
  station. Each Pico = 12 channels = 3 ADS1115 = one identical board/case.
- CT terminals: **5.08 mm pitch**, 12 per side, 24 per box (48 total), plus
  outputs/power still to count.
- Open: same-chip vs. different-chip ADS for a station's two CTs; driver
  stage (6 optos ≈ 45 mA); first channel not yet bench-tested.
- Pico → Go link works (`seq=N raw=N mv=N` over USB CDC, `hmi/pico.go`,
  `/reading`). Firmware in `firmware/` (Rust 1.100, embassy-rp 0.10,
  probe-rs 0.32 on the Pi, 3-wire probe). ADS1115 at 0x48 on I2C0 (GP4/GP5).
- Cabinet: one SSR per station; 3 CTs per station labelled (STAn-CT…), one
  wire through CT14+CT15 (mistake or dual range?); 24 V = NI PS-16.
- Claude runs on the Pi at work and the Arch desktop at home, never on the
  Windows work laptop (only Gemini is approved there).

## Goal
Retrofit an existing test stand to run automated, side-loaded start/stop
endurance testing on up to 12 dryer motors (start with 8). Side-loading is
pneumatic and manually adjusted. NOT automated, out of scope.

## Requirements (from the spec sheet)
- Cycle count (on/off cycles), stored persistently
- On-time hour counter (nice-to-have for the first rework)
- Adjustable on/off times
- Monitor motor current; shut a station off on failure
  - Max inrush (startup) current threshold
  - Max running current threshold
  - Thresholds adjustable per motor type
- Per-station off/failure indication (light or equivalent)

## Hardware (in hand)
- **Motors:** 120 V/60 Hz, 1/3 HP, 5.4 A, thermally protected, split-phase
  with centrifugal start switch
- **Current sensors:** AutomationDirect AcuAMP ACT050-10-F, self-powered,
  average-responding, 0–10 VDC output, jumper ranges 0–10/20/50 A,
  ~100 ms response, **1 MΩ minimum load**, output can reach **15 V on
  overload**. Existing stand has 3 per station (STA1, STA1-CT2, STA1-CT3...);
  plan uses 2 per station (main + start winding). Third likely for old
  heater circuit: confirm.
- **ADC:** ADS1115 boards (Qoroos, 2×4-packs = 8 boards; need 6). Must
  verify they're real ADS1115, not relabeled ADS1015 (check whether the
  low 4 bits are always 0).
- **Divider:** 680k/330k (≈0.327 ratio, 1.01 MΩ total: chosen to satisfy
  the sensor's 1 MΩ min load). 1% metal film resistors on hand.
- **SSRs:** Crydom CMRD4845-10, 4–32 VDC control input, 480 VAC/45 A out
- **Fuses:** 30 A Class J (Bussmann JT60030 holders), protect wiring, not
  the motor
- **Output driver:** 2× 8-ch optocoupler/MOSFET DIN boards (LTV-354T opto,
  FQD20N06 low-side MOSFETs, 270 Ω input resistors, flyback diodes).
  **These are the 5 V-input version, not 3.3 V.** Low-side: SSR+ to VCC
  (24 V), SSR− to oN.
- **MCUs:** 3× RP2040 Pico clones (USB-C) — 2 used, 1 spare. Plus a
  homemade Pico debug probe (SWD).
- **Breakout:** BLONWINER Pico terminal board with per-pin LEDs (buffered
  by 74HC04s)
- **HMI:** Raspberry Pi 5 (8GB) + 10.1" touchscreen in a custom 3D-printed
  enclosure with external USB hub; 128 GB High Endurance microSD
- **Misc on hand:** transistor kit (2N2222, 2N3904, S8050...), ceramic cap
  kit (0.1–10 µF), small 24 V/0.625 A supply for bench testing

## Architecture decisions
- **2 Picos, 6 stations each** (reconfirmed 2026-12-15: all 24 CTs needed;
  split by station, identical 12-channel boards). Rationale: GPIO count (if using per-station
  lights), GPIO current budget for driving opto inputs, fault isolation
  (a crash only stops 6 stations). NOT because one Pico lacks processing
  power: it doesn't.
- Picos plug into the Pi 5's internal USB 2.0 ports (stand max is 12
  stations, so using all 4 ports is fine)
- Two I2C buses per Pico, 3 ADS1115 per Pico, addresses 0x48–0x4B
- **Pico firmware:** Rust, Embassy (embassy-rp, embassy-usb CDC serial),
  probe-rs for flashing, defmt over RTT for debug logs (keeps USB serial
  clean for telemetry)
- **HMI:** leaning Go + HTMX served locally, shown in Chromium kiosk mode;
  SQLite (modernc.org/sqlite, no cgo) with batched writes, WAL mode
- Stable device naming for Picos via /dev/serial/by-id or a udev rule
- Two watchdogs: RP2040 hardware watchdog (firmware hang) and a comms
  timeout (Pi goes silent). Pico reset state = all SSRs off (GPIO pull-downs).

## Open problems (I need to work these out)
1. **ADC input impedance:** divider source impedance (~222 kΩ) vs. ADS1115
   switched-cap input. Options: op-amp buffer or a cap on the ADC input.
   Need to pick a cap value: RC time constant vs. sensor's 100 ms response.
2. **15 V overload:** what does 15 V through the divider do to an ADS1115
   powered at 3.3 V? Need clamping (Schottky?) and a range jumper choice
   given 5.4 A running current and startup inrush.
3. **5 V amplifier boards at 3.3 V:** bench test input current at 3.3 V and
   3.0 V, confirm reliable SSR switching. Fallback: NPN transistor (from kit)
   or ULN2803 per channel, COM to 5 V; need to size base resistor (min hFE,
   overdrive 5–10×). Also check the RP2040 GPIO drive strength and total
   IOVDD current budget.
4. **Fault logic:** build a fault table: commanded on/off × main current ×
   start current × time since start. Include: start-winding current that
   never drops (stuck centrifugal switch), zero current while ON (thermal
   protector / open winding / SSR failed open), current while OFF (SSR
   failed shorted).
5. **Comms-timeout behavior:** stop immediately, or finish the cycle and hold?
6. **Who owns timing/trips:** leaning Pico owns cycle timing + trips (works
   if Pi hangs); Pi pushes config, logs, displays.
7. **Indicator lights:** 16 amplifier outputs - 12 SSRs = 4 left. Decide:
   HMI-only, direct LEDs, GPIO expander, or more outputs.
8. **Thresholds:** set per motor model from baseline runs (mean ± kσ);
   log steady-state current per cycle to catch drift.

## Timeline
Start wiring into the stand ~Dec 12. Goal for then: show progress, not a
finished system.

**Demo target:** one Pico → amplifier → SSR → motor, reading both sensors
for one station via ADS1115, adjustable on/off cycling, overcurrent trip,
cycle count, plus a printed pinout/wiring table.

**Order:**
1. Hardware checks (amplifier at 3.3 V, ADS1115 genuine?, which CTs)
2. One ADS1115 reading one sensor through the divider (defmt output)
3. GPIO → amplifier → SSR, timed on/off cycle on the Pico
4. Thresholds, trip logic, cycle counting
5. Full pinout/wiring table
6. Buffer

Deferred until after the demo: Pi HMI, SQLite, serial protocol, second Pico.

## This weekend (bench at home, no mains)
Testing the Pico → ADS1115 and Pico → amplifier → SSR paths. Simulating the
0–10 V sensor output with a bench supply or potentiometer. Using the SSR's
input LED to confirm switching (no load).

## Task checklist
Updated 2026-12-04. Priority changed: HMI to a usable baseline first (with a
simulated stand), then Pico work. The Dec 12 wiring date is a soft progress
checkpoint for the other department, not a hard demo.

### Workspace
- [x] Go toolchain, gopls, goimports installed
- [x] Confirm format-on-save in Neovim runs goimports (organizes imports)
- [x] Confirm HTML LSP attaches to the Go template file extension
      (chose `.html`)
- [x] Rust/Embassy/probe-rs toolchain on the Pi 5 (pinned toolchain,
      `.gitignore`, `.gitattributes`, `~/.cargo/bin` on PATH)
- [ ] probe-rs on the work laptop (if flashing from there)

### HMI baseline (Go + HTMX, simulated stand)
- [x] M1 Skeleton: go mod init, net/http + html/template, one page; embed.FS
      for templates/static/htmx.min.js
- [ ] M2 Data model (structs only, reviewed before building on it): station
      config vs. state, MotorProfile + thresholds, state machine, fault record
- [ ] Draft the Pico ↔ Pi message lists (up: telemetry/events/faults; down:
      config/commands), since the data model depends on them
- [ ] Decide who holds the source of truth for the cycle count (Pico flash,
      SQLite, or both) and how disagreements are resolved
- [ ] M3 Simulator behind an interface (fake inrush/running current, cycles,
      injected failures); pick mutex vs. single-owner goroutine for state
- [ ] M4 Overview screen: 12-tile grid (8 active), live updates via HTMX
      polling; sized for the 10.1" touchscreen
- [ ] M5 Controls + config: start/stop/clear fault, on/off times, motor
      profile; decide what is editable while a station runs
- [ ] Cross-compile for the Pi 5 (arm64) and run it in Chromium kiosk mode
- [ ] Show the UI to the other department

### After the HMI baseline
- [ ] SQLite (modernc.org/sqlite, WAL, batched writes): cycle counts, faults,
      per-cycle steady-state current
- [x] First Pico → Pi link: one text line/s over USB CDC, shown in the
      HMI (`hmi/pico.go`, `/reading`)
- [ ] Serial protocol: framing choice (newline JSON vs. COBS + postcard),
      message rates for display vs. logging
- [x] Stable Pico device names: /dev/serial/by-id, USB serial number =
      flash unique ID (map serial → station group still to decide)
- [ ] On-time hour counter (nice-to-have)

### Hardware checks (bench, no mains)
- [ ] Amplifier boards at 3.3 V and 3.0 V: input current, reliable SSR
      switching; fallback NPN/ULN2803 + base resistor sizing if not
- [ ] RP2040 GPIO drive strength and total IOVDD current budget
- [ ] ADS1115 genuine? (low 4 bits not always 0): 1 of 8 boards checked,
      genuine; firmware check is in `firmware/src/main.rs`
- [ ] Confirm what the third CT per station measures (one wire passes
      through CT14+CT15: mistake or dual range?). Answered 2026-12-15:
      one line CT is not enough, 2 CTs per station (24 total) are needed
- [ ] Choose CT range jumper (5.4 A running + inrush)

### Analog front end
- [x] ADC input impedance: decided op-amp follower (MCP6004) + 0.1 µF
      filter (τ ≈ 16 ms), 2026-12-11. Still to verify on the bench.
- [ ] Bench-verify the front end: sweep 0/5/10/15 V in with recorded
      meter values, with and without the follower
- [x] 15 V overload protection: solved by divider ≈ 0.2 (15 V → 2.94 V),
      R1 limits fault current; no clamp (2026-12-11)
- [ ] Order 820k/200k 1%, MCP6004-I/P, final terminal blocks (5.08 mm
      pitch, 48 CT positions + outputs/power + spares)
- [x] Perfboard layout: one channel + full 12-channel board (2026-12-15,
      diagrams in vault Session 05)
- [ ] Solder board 1, bench-test one channel first (10 V → ~1.95 V)
- [ ] Decide ADS mapping: a station's main/start CTs on the same or
      different ADS chips

### Pico firmware (Rust, Embassy)
- [x] F0: blinky + defmt over RTT via probe-rs (`cargo run`)
- [ ] One ADS1115 reading one sensor through the divider (defmt output):
      done with a bench supply standing in for the sensor; real CT waits
      for the 15 V overload clamp
- [ ] GPIO → amplifier → SSR, timed on/off cycle
- [ ] Thresholds, trip logic, cycle counting
- [ ] Fault table: commanded on/off × main current × start current × time
      since start (stuck centrifugal switch, zero current while ON, current
      while OFF)
- [ ] Hardware watchdog + comms-timeout watchdog; decide timeout behavior
      (stop immediately vs. finish cycle and hold)
- [ ] Persistent cycle count storage
- [ ] Second Pico (stations 7–12)

### Stand integration
- [ ] Cabinet survey (partly done from photos 2026-12-11: 24 V supply,
      one SSR/station, duct layout; still: rail length, CT wire gauge, CT
      jumpers): SSR/CT terminals, existing wiring, 24 V supply, CT
      wire gauge, space (rail-to-door depth, rail length, duct spacing)
- [ ] Front-end unit: perfboard prototype, terminal blocks
      ordered, then KiCad PCB + printed DIN tray/lid (case draft 1 printed
      2026-12-11; rev 2 needs terminal strips, standoffs, DIN clip, SWD/USB
      access, 12 output terminals)
- [ ] Full pinout/wiring table (printed)
- [ ] Decide indicator lights (HMI-only, LEDs, GPIO expander, more outputs)
- [ ] Wire first station into the stand (~Dec 14 checkpoint)
- [ ] Baseline runs per motor model → thresholds (mean ± kσ)
