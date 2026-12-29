# Project Journal: Dryer Motor Endurance Test Stand

One entry per Claude Code session, newest at the bottom. Each entry covers
what was done, decisions made and why, open questions, and next steps.

---

## 2026-12-04: Project kickoff in Claude Code, HMI-first decision

### Context
First Claude Code session in this repo. The repo held only `README.md` and an
uncommitted `CLAUDE.md` with the project context carried over from an earlier
planning chat: requirements, hardware in hand, architecture decisions, open
problems, and a timeline that put the Pi HMI after the Pico demo.

### Decisions
- **HMI first, Picos after.** The original plan in CLAUDE.md deferred the Pi
  HMI, SQLite and the serial protocol until after the ~Dec 12 Pico demo. That
  is reversed: the Go + HTMX HMI gets built first to a usable baseline,
  running against a simulated stand.
  - *Why:* (1) a working HMI will make testing the Picos easier, since real
    Pico output can be watched in the same screens; (2) the project is being
    done for another department, and the Dec 12 wiring date exists mainly to
    show progress, so a good-looking UI is a strong thing to show them.
  - The Dec 12 date is now a soft progress checkpoint, not a hard demo.
- **Workflow:** no tmux for local work yet. Qtile already handles tiling, and
  separate terminal windows are fine. Learn tmux basics when SSH work on the
  Pi starts (sessions survive dropped connections; splits over one SSH
  connection).
- **Session journal:** this file was created. CLAUDE.md now tells Claude to
  read it at the start of each session and add an entry at the end. A short
  "Current status" block in CLAUDE.md is replaced each session rather than
  appended to. CLAUDE.md stays the current-state document; this file is the
  history.

### HMI roadmap discussed
1. **M1 Skeleton:** `go mod init`; `net/http` + `html/template`; one page.
   Go 1.22+ `ServeMux` method/path patterns (likely no router library needed);
   `embed.FS` to bundle templates, CSS and `htmx.min.js` into one binary.
2. **M2 Data model** (structs only, to be reviewed before building on it).
   Questions to answer: station config vs. state as one struct or two;
   `MotorProfile` with its thresholds as its own type, referenced by stations;
   how to represent the station state machine (Go enum pattern); what a fault
   record needs for later diagnosis.
3. **M3 Simulator** behind an interface, so the real serial link can replace
   it later. It should produce fake inrush/running current, cycling, and
   injected failures (a demo trip). Choose a concurrency approach for shared
   state: `sync.Mutex` vs. a single goroutine that owns the state, with
   channels.
4. **M4 Overview screen:** a 12-tile grid (8 active) showing state, cycle
   count, current and fault color. HTMX polling (`hx-trigger="every 1s"`)
   first, SSE maybe later. Size it for the 10.1" touchscreen (finger-sized
   targets).
5. **M5 Controls + config:** start/stop/clear fault; on/off times; motor
   profile selection. Decide what can be edited while a station is running.

SQLite waits until after M5, but the data model should leave room for it.

### Open questions raised (not yet answered)
- What crosses the Pico ↔ Pi link? Lists for up (telemetry, events, faults)
  and down (config, commands); for each item, streamed or event-driven.
- Who holds the source of truth for the cycle count (Pico flash, SQLite,
  both), and what happens if they disagree after a reboot?
- Serial framing: newline-delimited JSON (easy to debug with `cat`) vs.
  COBS + postcard (compact, fits Rust).
- Message rates: what the display needs vs. what logging needs, given the
  sensor's ~100 ms response.

### Workspace findings
- Dev machine: x86_64 Arch, Go 1.27.4. Cross-compile for the Pi 5 with
  `GOARCH=arm64`.
- `gofmt` ships with the Go toolchain (`/usr/bin/gofmt`), not Mason.
  `goimports` covers gofmt formatting plus import management.
- `gopls` and `goimports` are in Mason's bin directory, so they're on
  Neovim's PATH but not the shell's.
- Mason also has `rust-analyzer` (for the Pico firmware later) and
  `vscode-html-language-server` (check that it attaches to the Go template
  file extension).
- Not yet verified: whether format-on-save actually runs goimports. Test:
  save a file with an unused import, a missing `fmt` import, and messy
  indentation, then see if it fixes itself. Check conform.nvim / none-ls /
  an LSP `BufWritePre` autocmd. Plain `vim.lsp.buf.format()` doesn't organize
  imports; that needs the `source.organizeImports` code action.

### Files changed
- `CLAUDE.md`: added a task checklist (workspace, HMI baseline, post-HMI,
  hardware checks, analog front end, Pico firmware, stand integration), the
  session-journal instructions, and a "Current status" block.
- `JOURNAL.md`: created (this file).
- Note: the older "Timeline → Order" and "Deferred until after the demo"
  lines in CLAUDE.md still describe the pre-change plan. Rewrite or remove
  them so they don't conflict with the checklist.
- `CLAUDE.md` and `JOURNAL.md` committed (8ec2886) and pushed to GitHub.

### Next steps
1. Confirm Neovim format-on-save runs goimports.
2. HMI M1: Go skeleton serving one page.
3. Draft the M2 data-model structs and the Pico ↔ Pi message lists; bring
   them for review.

---

## 2026-12-05: Neovim format-on-save, HMI M1 skeleton complete

### Summary
Fixed format-on-save in Neovim, then built HMI milestone 1 step by step
(Steps A–E): a Go server with its own mux, an embedded `html/template` page,
embedded static files with a self-hosted htmx 2.0.11, and a working `hx-get`
round trip. Also set up an Obsidian study note to be written after each
session.

### Workspace
- **Format-on-save wasn't running at all.** The Neovim config had no
  formatter plugin and no `BufWritePre` autocmd; installing goimports via
  Mason only made it available. Confirmed via `:checkhealth vim.lsp` that
  gopls *was* attached (v0.24.0).
- **Fix:** added `~/.config/nvim/lua/plugins/formatting.lua` (conform.nvim):
  `go = goimports`, `rust = rustfmt`, `format_on_save` with
  `lsp_format = "fallback"`. Lua/stylua left commented until
  `:MasonInstall stylua`. Mason's bin dir reaches Neovim's PATH at startup
  (mason-lspconfig is not lazy-loaded), conform loads on first save, so
  goimports is always found. Verified: unused import removed, `fmt` added,
  `x:=1` → `x := 1`, spaces → tabs.
- goimports refuses to format a file that doesn't parse ("Formatter failed").
- **checkhealth warnings:** `gotmpl` has no filetype mapping in Neovim
  (gopls lists it, nothing produces it); `javascript.jsx` / `typescript.tsx`
  are legacy names in the ts_ls config, harmless.
- **Template extension: `.html`** (not `.gohtml`/`.tmpl`). *Why:* templates
  are mostly HTML; the HTML LSP attaches automatically; a broken template
  fails immediately at startup anyway. Watch: the LSP-format fallback runs
  the HTML formatter on templates, which may mangle `{{ range }}` blocks
  later; if so, disable the LSP fallback for html in conform.
- **Never save vendored/minified files in Neovim:** the `.js` fallback
  (ts_ls) reformatted a downloaded file.
- Old `go run` servers were left **paused with Ctrl+Z** (state `T`), holding
  port 8090 so requests hung. Paused processes ignore SIGTERM until SIGCONT;
  `go run` is a parent + a child binary in `/tmp/go-build…/exe/main` (the
  child holds the port). Cleaned up with `kill -CONT` + `kill`.

### HMI M1: decisions
- **Layout:** module root at `hmi/` (`go.mod`, `main.go`, `templates/`,
  `static/`); `hmi/server/` dropped. Module path
  `github.com/leafy-sys/motor_test_stand/hmi`.
  - *Why:* one module for the whole HMI so future packages
    (`hmi/internal/sim`, etc.) share it; `//go:embed` can't reach `..`, so
    embedded folders must sit at/below the embedding package. Move to
    `cmd/` only if a second program appears.
- **Own `http.NewServeMux`** with Go 1.22+ method patterns (`GET /hello`
  → 405 + `Allow` on POST; GET also matches HEAD). *Why:* no hidden global
  routes (e.g. `net/http/pprof`), testable with `httptest`, method
  enforcement for the M5 control POSTs.
- `ListenAndServe` error wrapped in `log.Fatalf` (it always returns non-nil).
- **`server` struct with method handlers** (`s.handleIndex`). *Why:* in M3
  the simulator becomes one more field; handler signatures don't change.
  Chosen over a closure or package-level global.
- Templates parsed **once at startup** with `template.ParseFS(templatesFS,
  "templates/*.html")`; a broken template stops the program immediately.
- **Two embed variables:** `templatesFS` (`//go:embed templates`) and
  `staticFS` (`//go:embed static`). Served with
  `mux.Handle("GET /static/", http.FileServerFS(staticFS))`. URL path and
  embedded path line up (`static/htmx.min.js`), so no `StripPrefix`/`fs.Sub`.
  Side effect: `/static/` shows a directory listing (harmless on a kiosk).
- **htmx 2.0.11 self-hosted** in `hmi/static/htmx.min.js` (fetched with
  `curl -fsSL https://unpkg.com/htmx.org@2/dist/htmx.min.js`); no CDN, since
  the Pi may be offline. Loaded with a root-relative `src="/static/htmx.min.js"`.
- **`-addr` flag** (default `:8090`) for the listen address.
- **`GET /time`** returns an HTML fragment (`<span>3:04:05 PM</span>`);
  button `hx-get="/time" hx-target="#clock"`. Verified that the htmx default
  target is the element itself, with an `innerHTML` swap.
- Embedding tradeoff accepted: template/static changes need a rebuild
  (`go run .` recompiles). A `-dev` flag using `os.DirFS` is possible later.

### Mistakes worth remembering (learning log)
- The first `index.html` came from the user's personal website: CDN htmx,
  hover styles, `/api/ping`. Check an old project's assumptions (network,
  input device, screen) before reusing its code.
- `//go:embed` is a **comment directive**, not a string; package-level vars
  need `var`, not `:=`; each directive applies only to the next declaration
  (a second var without one is silently empty).
- `embed.FS` vs `fs.FS`: the embed docs say "FS" unqualified because they're
  written inside package `embed`; `fs.FS` is the `io/fs` interface it
  satisfies.
- Saved the unpkg **browse page** as `htmx.min.js`; `file` would have shown
  HTML. curl error 23 was a relative `-o` path from the wrong directory.
- A `<button>` placed inside `<script src=…>` is never rendered.
- `HandleFunc` takes a function; `Handle` takes an `http.Handler` value
  (e.g. `http.FileServerFS(...)`).

### Process
- **Obsidian study notes:** CLAUDE.md now says to write a study note at the
  end of each session in
  `/home/robert/Documents/Vaults/Engineering/99 - WORKBENCH/Motor Test Stand/`,
  following the vault's own CLAUDE.md conventions. First one:
  `Motor Test Stand Session 01 - Go HMI Skeleton and Neovim Setup.md`.

### Open questions
- Review questions from Step C not yet answered: why `*server` receiver;
  what `s.handleIndex` (no parentheses) passes; what `html/template` does
  with `<b>Hi</b>` as the Title.
- Does the HTML formatter mangle template actions once `{{ range }}` /
  `{{ define }}` blocks appear?
- Leftover test routes `/hello` and `/headers`: remove when M4 starts?
- From last session, still open: Pico ↔ Pi message lists; source of truth
  for the cycle count; stale "Timeline → Order" text in CLAUDE.md.

### Files changed
- `hmi/main.go`, `hmi/templates/index.html`, `hmi/static/htmx.min.js` (new;
  `go.mod` and an early `main.go` were committed in 169b9a7).
- `CLAUDE.md`: Obsidian study-note instruction; status and checklist.
- `~/.config/nvim/lua/plugins/formatting.lua` (outside the repo).

### Next steps
1. Answer the Step C review questions (try the `<b>Hi</b>` title).
2. Draft the Pico ↔ Pi message lists (up/down), since M2 depends on them.
3. HMI M2: data-model structs (station config vs. state, MotorProfile +
   thresholds, state enum, fault record), brought for review before use.
4. Learn `{{ define }}` / `{{ template }}` / `ExecuteTemplate` ahead of M4
   (one tile template used both in the full page and as a polled fragment).

---

## 2026-12-09: Switch to firmware; Rust/Embassy setup on the Pi, F0 blinky, F1 ADS1115 working

### Summary
Switched from the HMI to the Pico firmware (the UI is in good shape; work had
stalled on it). Set up a full Rust/Embassy/probe-rs environment on the Pi 5,
flashed a blinky over SWD with defmt logs over RTT (F0), then got one ADS1115
talking over I2C, confirmed it is a genuine 16-bit part, and read a bench
supply through the 680k/330k divider (F1, start of F2). Session was run from
the Pi at work.

### Context and decisions
- **Firmware before HMI M2.** The 12-04 plan was HMI baseline first. Changed
  because the UI is good enough to show and progress had stalled; the Pico
  work will also settle the Pico ↔ Pi message lists that M2 waits on.
- **Machines.** Arch *desktop* (home; earlier entries said "laptop"),
  Raspberry Pi 5 (this session), Windows 11 work laptop (Rust tools set up,
  but **only Gemini is approved on work devices**, so Claude never runs
  there), maybe a Gentoo laptop later. At work: write code on the Pi, push,
  pull on the work laptop if needed. In practice, the Pi can now build *and*
  flash on its own.
- **Rust installed on the Pi too** (not only on the work laptop), so
  rust-analyzer and `cargo build` catch errors before a push/pull round trip.
- **Layout:** `firmware/` next to `hmi/`, one Cargo package (not a workspace
  yet). Cargo and rustup find `.cargo/config.toml` and `rust-toolchain.toml`
  by searching the current folder and its parents, never subfolders, so
  **always run cargo from `firmware/`**.
- **Open design question noted:** for the 2nd Pico, same binary with a
  runtime station offset (from what?) vs. two builds with a compile-time
  setting. Decides single crate vs. workspace later.
- **Protocol spec home:** a plain document (e.g. `docs/protocol.md`), since
  the messages are shared between Rust and Go.

### Development environment setup (detailed)

**1. Repo-level fixes**
- **`.gitignore` (new, repo root).** `cargo new` inside an existing git repo
  creates *no* `.gitignore` (it only writes one when it also runs `git init`),
  and the repo had none at all, so a `git add .` after a build would have
  committed `firmware/target/` (hundreds of MB). Contents: `target/`,
  `/hmi/hmi` and `/hmi/hmi.exe` (`go build` names the binary after the
  folder), `*.swp`, `*~`. Verified with dummy files and
  `git status --ignored`.
- **`.gitattributes` (new, repo root):** `* text=auto eol=lf`, so the Windows
  work laptop checks files out with LF instead of CRLF. All tracked files were
  already LF (`git ls-files --eol`), so nothing was renormalized.

**2. PATH for cargo-installed tools**
- `rustup` on the Pi came from **Debian's package** (`/usr/bin/rustup`; 
  `/usr/bin/cargo` and `/usr/bin/rustc` are symlinks to it, i.e. rustup
  proxies, not Debian's own Rust). Unlike the rustup.rs installer it does not
  add `~/.cargo/bin` to PATH, so anything from `cargo install` (probe-rs)
  would not be found.
- Fix: appended to `~/.bashrc` (same guard pattern as the existing
  `~/.local/bin` line, so it is never added twice):
  `case ":$PATH:" in *":$HOME/.cargo/bin:"*) ;; *) PATH="$HOME/.cargo/bin:$PATH" ;; esac`
  `.bashrc` because `~/.profile` sources it, so terminals and SSH logins
  both get it. Backup of the old file was made in the session scratchpad.

**3. Toolchain pin: `firmware/rust-toolchain.toml`**
- `channel = "1.100"` (minor-version pin; bump on purpose, in its own commit),
  `targets = ["thumbv6m-none-eabi"]` (Cortex-M0+, no FPU),
  `components = ["rustfmt", "clippy"]` (rust-analyzer comes from Mason).
- rustup installed the toolchain and target automatically on first use
  (rustup 1.27.1 on the Pi). The work laptop should do the same if its rustup
  auto-installs; otherwise `rustup toolchain install` in `firmware/`.

**4. `firmware/.cargo/config.toml`**
- `[build] target = "thumbv6m-none-eabi"`, so plain `cargo build` works.
- Runner for `cfg(all(target_arch = "arm", target_os = "none"))`:
  `probe-rs run --chip RP2040` → `cargo run` flashes over SWD, resets, and
  prints defmt logs from RTT. Same command on Linux and Windows.
- `[env] DEFMT_LOG = "debug"` (compile-time filter; lower levels are removed
  from the binary).

**5. `firmware/memory.x`**
- `BOOT2` 0x10000000, 0x100 (second-stage bootloader for the QSPI flash,
  supplied by embassy-rp via `link-rp.x`); `FLASH` 0x10000100,
  2048K − 0x100; `RAM` 0x20000000, 264K (all banks as one block).
- 2 MB flash declared on purpose: clones may have more, declaring less is
  safe, more is not. Revisit when the persistent cycle count needs a flash
  region at the end.

**6. `firmware/build.rs`**
- Copies `memory.x` into `OUT_DIR` and adds it to the linker search path;
  reruns only when `memory.x` changes; linker args `--nmagic`, `-Tlink.x`
  (cortex-m-rt vector table/sections), `-Tlink-rp.x` (BOOT2 placement),
  `-Tdefmt.x` (defmt string table).

**7. `firmware/Cargo.toml`** (versions from crates.io on 2026-12-09, matched
to the embassy-rp v0.10.0 release examples)
- `embassy-rp 0.10.0` (`rp2040`, `defmt`, `time-driver`,
  `critical-section-impl`, `unstable-pac`), `embassy-executor 0.10.0`
  (`platform-cortex-m`, `executor-thread`, `defmt`; note: 0.10 renamed
  `arch-cortex-m` → `platform-cortex-m`), `embassy-time 0.5.2` (`defmt`,
  `defmt-timestamp-uptime`), `defmt 1.2.0`, `defmt-rtt 1.3.1`,
  `panic-probe 1.0.0` (`print-defmt`), `cortex-m 0.7.10` (`inline-asm`),
  `cortex-m-rt 0.7.7`.
- `[profile.dev] opt-level = "s"` (unoptimized embassy is big and slow);
  `[profile.release] debug = 2, lto = true, opt-level = "s"` (debug info is
  not flashed; probe-rs/defmt use it).
- `Cargo.lock` is committed (binary crate → reproducible builds across
  machines).
- Harmless warning on every build: `proc-macro-error2 v2.0.1` "will be
  rejected by a future version of Rust" (a dependency, not our code).

**8. Verification**
- Debug and release builds clean. `readelf` on the release ELF: `.boot2` at
  0x10000000 (256 B), `.vector_table` at 0x10000100, entry 0x100001c1,
  ~9 KB of flash.

**9. probe-rs**
- `cargo install probe-rs-tools --locked` → probe-rs 0.32.0 (+ cargo-flash,
  cargo-embed) in `~/.cargo/bin`. Built fine without `libudev-dev`.
- `probe-rs list` found "Debugprobe on Pico (CMSIS-DAP)" (2e8a:000c). USB
  access worked with no udev rules or sudo (user is in `plugdev`; the device
  node had group `plugdev` + an ACL).
- First SWD attempt: "No target responded to the debug port": the three
  SWD wires to the target weren't connected yet.

### Debug probe wiring (debugprobe firmware on a Pico)
- Probe GP2 → target SWCLK, probe GP3 → target SWDIO, GND → GND (the middle
  SWD pad). Power the target from its own USB, *or* probe VSYS (pin 39) →
  target VSYS (on clones, not both unless the VBUS–VSYS diode is confirmed).
- Optional UART: probe GP4 (TX) → target GP1, probe GP5 (RX) → target GP0
  (shows up as /dev/ttyACM0).
- **F0 result:** `cargo run` on the Pi flashes and streams logs; the clone's
  LED is on **GP25** (same as the official Pico).

### F1: ADS1115 over I2C
- Wiring now: Pico **GP4 (pin 6) → SDA, GP5 (pin 7) → SCL** (I2C0),
  3V3(OUT) (pin 36) → VDD, GND → GND, ADDR → GND (0x48). No bench supply is
  needed for this; the board is powered from the Pico.
- Test firmware in `firmware/src/main.rs` (written by Claude at the user's
  request): (0) idle-line check, (1) I2C scan 0x08–0x77 with a 1-byte read,
  (2) Config register read vs. reset value 0x8583, (3) genuine check: write
  0x4283 (AIN0 vs GND, PGA ±4.096 V, continuous, 128 SPS, comparator off),
  OR together the low nibble of 64 samples, (4) loop: AIN0 raw + mV once a
  second (mV = raw / 8, since 1 LSB = 125 µV), LED toggle as heartbeat.
- **Debugging path:**
  1. GP14/GP15 at first (those are valid I2C1 pins, so that was fine), then
     moved to GP4/GP5 to match the code. Still every address NACKed.
  2. Bug in Claude's first version: with zero successful reads the genuine
     check claimed "likely ADS1015". Fixed: it now says "skipped".
  3. Added the idle-line check: read SDA/SCL as inputs with the Pico's
     ~50k **pull-downs** on (a floating pin could read high with no pull).
     Both read high → the board's own pull-ups (and so VDD) reach the pins.
     That ruled out wrong pins and no power, but cannot detect a swap.
  4. **Cause: SDA and SCL were swapped.** After fixing: device at 0x48.
- **Results:** scan finds 0x48; Config read back 0x4283 (the value an
  earlier run wrote: the ADS1115 keeps its config until power is removed;
  `cargo run` resets only the Pico; power-cycle to see 0x8583); low 4 bits
  vary (0b1111) → **genuine ADS1115** (this one board; 7 more to check).
- Two-point check: AIN0 on GND → 0 / −1 counts (normal; single-ended can
  read slightly negative). AIN0 on 3V3 → 26537 counts = 3317.1 mV; meter
  3.316 V (0.03% apart, inside the 0.15% max gain error). Scaling confirmed.
  Note: it read exactly 26537 for 13 s; watch for a stale-register pattern
  if a changing source ever shows identical values.

### F2 start: divider on the bench (no potentiometer at work)
- Built the 680k (top) / 330k (bottom) divider on a breadboard, fed from the
  bench supply. 680k in series limits current into the input protection
  diodes to µA even at 15–20 V, so this is safe for the ADS1115.
- **Mistake 1: meter in series.** The meter was placed in the current path
  (supply + → meter → resistors → supply −) and read 9.13 V at 10 V. The
  meter's input resistance had become one leg of the divider:
  10 × R_m / (R_m + 1.01 MΩ) = 9.13 → **R_meter ≈ 10.6 MΩ** (keep this
  number). Rule: a voltmeter goes *across*, an ammeter goes *in series*.
- **Then 3.5 V** at the node, too high (meter loading can only pull it down);
  advised measuring the real supply voltage and each resistor's value. **Then
  3.18 V**, vs. 3.20 V predicted with the meter loading the node
  (330k ∥ 10.6M ≈ 320k → ratio 0.320). The cause of the 3.5 V reading was
  not recorded.
- **Sweep into AIN0** (meter on the supply terminals, ~10/2/1/2/5 V; meter
  values not written down): ~3130, ~635, ~353, ~675, ~1580–1610 mV.
  Against the ideal ratio 0.3267 and *assumed round supply settings*:
  −4.2% at 10 V, +8% at 1 V, and the two 2 V runs disagree, so it looks like
  a ~−5% gain error (expected: ~222 kΩ source impedance into the ADS1115's
  switched-cap input) plus an apparent offset, most likely just the supply
  not sitting at round numbers. **Deferred**; not blocking, because
  thresholds come from baseline runs on the same hardware (a steady gain
  error cancels; repeatability matters more, and it is good: a few mV).
- Reading at 5 V drifted 1611 → 1580 mV over ~30 s (supply settling?).

### Open questions / deferred
- **Divider sweep, properly:** record meter V and settled firmware mV per
  step; compute measured ÷ (V_supply × ratio from *measured* resistances).
  Constant ratio → input loading; varying → offset/ground path. Then the
  experiment: PGA ±6.144 V (bits 11:9 = 000, LSB 187.5 µV) and see if the
  error shrinks as the datasheet's input impedances predict. Feeds open
  problem 1 (buffer vs. cap).
- **15 V overload (open problem 2) must be solved before a real CT goes on
  an ADS1115:** 15 V through the divider ≈ 4.9 V at AIN0, above VDD + 0.3 V.
- Genuine check for the other 7 ADS1115 boards.
- Integer math: keep values in counts or µV/mA integers and divide last
  (no FPU on the RP2040); `raw / 8` truncates 0.125 mV.
- Second-Pico binary strategy; pin plan for two I2C buses (GP4/5 on I2C0
  now; GP14/15 were I2C1).
- Still open from earlier: Step C review questions, Pico ↔ Pi message lists,
  cycle-count source of truth, stale "Timeline → Order" in CLAUDE.md.

### Files changed
- New: `.gitignore`, `.gitattributes`, `firmware/` (`Cargo.toml`,
  `Cargo.lock`, `rust-toolchain.toml`, `.cargo/config.toml`, `memory.x`,
  `build.rs`, `src/main.rs`): committed by the user as 3c4b6de "Added
  firmware/." (includes `Cargo.lock`, excludes `target/`).
- `~/.bashrc` (outside the repo): `~/.cargo/bin` on PATH.
- `CLAUDE.md`: status block and checklist.
- Study note: `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session 02 -
  Rust Embassy Setup and ADS1115 Bring-Up.md`.
- Reference note (at the user's request, placed directly in a topic folder):
  `09 - Electronics/01 - Microcontrollers & SBCs/Raspberry Pi Pico
  Programming with Rust and Embassy.md` (general Pico + Rust/Embassy guide
  with a full environment-setup section, troubleshooting table, quiz).

### Next steps
1. 3c4b6de is pushed. On the work laptop: pull, and install probe-rs if
   flashing from it. Commit this journal/CLAUDE.md update.
2. F3: GPIO → amplifier board → SSR input LED, timed on/off. First measure
   the amplifier input current at 3.3 V (open problem 3); the bench supply
   can stand in for the 24 V board supply.
3. Divider sweep with recorded meter values; PGA ±6.144 V experiment.
4. Design the 15 V overload clamp before any real CT is connected.
5. Genuine-check the remaining ADS1115 boards.

## 2026-12-10: First Pico → Go HMI link over USB serial; wiring-diagram tools; enclosure and front-end board plan

### Summary
Got the first end-to-end link working: the Pico reads AIN0, sends one text
line per second over USB serial (CDC ACM), and the Go HMI reads it in a
background goroutine and shows it on card 1 via HTMX polling. Tested on the
Pi with the real Pico. The rest of the session was planning: tools for
wiring diagrams, how to approach the cabinet wiring, and the enclosure and
carrier board for each Pico + 3 ADS1115 unit. Session run from the Pi at
work. The user asked for the Go and Rust code to be written this time
(to study and extend), not only hints.

### Wiring diagrams: tool choice
- Asked about Fritzing, then Lucidchart/Excalidraw. Conclusion: the tool
  matters less than the method. **Paper at the cabinet, Excalidraw for a
  clean copy** (Obsidian plugin; can live in the vault or repo), and a
  **wiring table (Markdown/CSV in the repo)** as the thing you actually wire
  from and match against firmware pin numbers.
- Fritzing: only good for the breadboard view; most parts (CTs, SSRs, DIN
  amp boards) aren't in its library. QElectroTech for panel-style drawings
  and KiCad for real schematics, later if needed.
- **The AC side is already wired** (SSRs and CTs are in the cabinet), so
  the job is only the low-voltage interface: per station, one SSR control
  pair (3+/4−) and 2–3 CT output pairs. Next step there is a **cabinet
  survey**: for each SSR/CT, what is it wired to now (old controller?), wire
  labels, terminal blocks, an existing 24 V supply, what CT2/CT3 measure.
  Open question raised: should the 24 V supply's − be tied to Pico GND?
  (Think about what the opto is for.)

### Pico ↔ Go link (code written by Claude at the user's request)
**Go (`hmi/`):**
- New `hmi/pico.go`: `picoLink` type. `run()` loops forever: open port →
  `bufio.Scanner` reads `\n` lines → store latest → on error, wait 2 s and
  reopen. So a reset, reflash or unplug recovers without restarting the
  server. Fields guarded by a `sync.Mutex`; `latest()` returns copies.
  Chose the **mutex** for now (the M3 "mutex vs. single-owner goroutine"
  question came up early).
- `main.go`: `-port` flag (empty = no Pico, so the work laptop still runs
  the UI), `server.pico` field, `GET /reading` returns a fragment with four
  states: not connected / connected, no data yet / stale (> 3 s) / latest
  line. The line is HTML-escaped because it comes from a device.
- `index.html`: card 1 has `hx-get="/reading" hx-trigger="load, every 1s"`.
- Dependency: **`go.bug.st/serial` v1.8.0.** Chosen over `x/sys/unix`
  termios because that one is Linux-only and wouldn't build on the Windows
  work laptop. The library puts the tty in raw mode (no echo, no line
  buffering).
- Tested first with a fake port pair from `socat` (all four states,
  escaping, reconnect loop), then with the real Pico.

**Firmware (`firmware/src/main.rs`, `Cargo.toml`):**
- Added `embassy-usb` **0.6.0** (not the latest 0.7.0: 0.7 needs
  embassy-usb-driver 0.3, embassy-rp 0.10 provides 0.2), `embassy-sync`
  0.8, `embassy-futures` 0.1.2, `heapless` 0.9.
- `bind_interrupts!` for `USBCTRL_IRQ`. USB IDs: **0x1209/0x0001**, a
  pid.codes *test* PID (fine internally, not for a product).
- **USB serial number = the flash chip's 64-bit unique ID in hex**, read
  with `Flash::blocking_unique_id`. Each board gets its own
  `/dev/serial/by-id/` name from the same binary. This board:
  `usb-Motor_Test_Stand_Station_Controller_50444672B094671C-if00`.
- Structure: `join3(usb.run(), adc_loop, serial_writer)` in `main`, one
  task, no `static`s needed (buffers are locals; `main` never returns).
- ADC loop → writer through an `embassy_sync::Signal` (holds only the
  latest value; `signal()` overwrites). **The ADC loop never waits on USB**;
  when nobody listens, readings are dropped, not queued. This matters later
  when the same loop runs cycles and trips.
- Line format: `seq=N raw=N mv=N\n`. `seq` counts successful reads and
  keeps counting while the port is closed, so the Pi can spot gaps.
  `latest.reset()` on connect so the first line is fresh.
- Lines kept < 64 bytes (one USB full-speed packet; exactly 64 would need a
  zero-length packet).
- Known caveat: I2C reads are blocking, so the USB stack pauses ~0.5 ms per
  read. Fine at 1 Hz; revisit at 6 channels × fast.

**Bug found and fixed (worth remembering):** `CdcAcmClass::wait_connection()`
waits until the host has *configured* the USB device, **not** until a
program opens the port. With nothing reading, the log said "opened /
closed" every second. Fix: `split_with_control()` → wait for **DTR**
(`control.control_changed().await` until `tx.dtr()`), which Linux sets when
a program opens the tty and clears on close.

**Test results (Pi, real Pico, AIN0 floating ≈ 45–52 mV):** `cat` on the
by-id path showed lines; closing and reopening skipped seq 14–16 as
expected, ADC loop kept its 1 s pace throughout. HMI `/reading` showed
`seq=34 … mv=50` → `seq=37`, one per second.

### Hardware notes
- Debug probe connects to the target with 3 wires only (SWCLK, GND,
  SWDIO): no power from the probe; target powered by its own USB-C from the
  Pi. Keep the probe connected: it flashes and carries defmt (RTT).
- `/dev/ttyACM0` on the Pi is the **probe's UART**, not the target. Use
  by-id paths.
- Before the USB firmware, the target didn't enumerate at all (expected:
  no USB stack = the cable only powers it). Suggested BOOTSEL check
  (`2e8a:0003`) to rule out a charge-only cable.

### Enclosure and front-end board decisions
- **One unit per Pico:** Pico + 3 ADS1115 + 12 divider channels (later
  clamps/caps) + terminals in **one DIN-rail case**, built twice. Same
  reasoning as the two-Pico split (fault isolation, one spare unit). Keeps
  I2C on one board; only CT wires, USB and GPIO outputs leave the box.
  Amplifier boards stay on their own DIN mounts outside.
- **Rough size:** 90 × 150 mm board; case ~160 mm along the rail × 90–100
  mm × 50–60 mm deep. The **terminals set the size** (24 CT terminals ≈
  122 mm at 5.08 mm). To verify in the cabinet: rail-to-door depth, free
  rail length (×2), gap between wire ducts.
- **Case:** tray + screw-on lid (heat-set inserts), PETG or ASA (not PLA:
  SSRs heat the cabinet), low-voltage section only. Terminals, USB, SWD
  header and LEDs reachable with the lid on: likely the **stepped design**
  (lid covers the middle; terminal rows on open shelves at the edges, wire
  entry facing the walls). Size the case to the board, not the other way.
- **Terminal layout:** CT inputs on the **top** edge, outputs + USB on the
  **bottom** (signal flows one way; analog away from switching outputs;
  matches ducts above/below). Each station's terminals grouped and in
  order, matching the wiring table.
- **Board:** CT wires land on terminal blocks on the carrier board, then
  divider → ADS1115 AIN; ADS modules connect by soldered wires/headers.
  Plan: **prototype on perfboard/stripboard** (user has plenty of
  perfboard), then a **custom KiCad PCB** once the clamp and cap are
  settled. Design the final case around the PCB.
- **Terminal blocks:** final units: 5.08 mm pluggable (Phoenix MSTB/MSTBA
  style or KF2EDG) from Digi-Key/Mouser (maybe on a work account). Watch
  pin size vs. perfboard holes (~1.0 mm); 3.5 mm pitch doesn't fit the
  0.1" grid. Candidate looked at: a 46-pc 2.54 mm mini screw terminal kit
  (26–18 AWG, 150 V/6 A): **OK for the bench prototype, not for the
  stand** (tiny screws, 18 AWG optimistic, fixed).

### Open questions
- How does the Pi know which unit is stations 1–6 vs 7–12? Pi-side config
  mapping by-id serial → group, or a strap/jumper GPIO read at boot that
  the Pico reports (identity stays with the board wiring when swapping in
  the spare).
- CT wire gauge in the cabinet (decides terminal size).
- Where the Picos sit in the cabinet and the longest CT run (keep I2C
  short; the 0–10 V CT signal makes the long run, twisted/shielded).
- Everything from earlier still open: 15 V clamp, divider sweep, message
  lists, cycle-count source of truth, amplifier at 3.3 V.

### Files changed
- New: `hmi/pico.go`, `hmi/go.sum`.
- Modified: `hmi/main.go`, `hmi/go.mod`, `hmi/templates/index.html`,
  `firmware/Cargo.toml`, `firmware/Cargo.lock`, `firmware/src/main.rs`.
- `CLAUDE.md`: status block and checklist.
- Study note: `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session 03 -
  Pico to Go USB Serial Link and Enclosure Planning.md`.
- Not committed yet (the user commits).

### Next steps
1. Commit and push this work.
2. Extend the link yourself: parse the line into a Go struct; flag `seq`
   gaps; then a first command down (`_rx` in firmware, `port.Write` in Go;
   decide which goroutine owns writes).
3. Cabinet survey (SSR/CT terminals, existing wiring, 24 V supply, CT
   wire gauge, space: rail-to-door depth, rail length, duct spacing).
4. F3: GPIO → amplifier → SSR LED; measure amplifier input current at
   3.3 V first.
5. Order terminal blocks; prototype a few front-end channels on
   stripboard/perfboard together with the 15 V clamp design.

## 2026-12-11: Front-end case first draft, cabinet photos, analog front-end circuit, one vs. two Picos

### Summary
Short session at work (no code). Reviewed photos of the first printed
front-end case (PETG) and of the test-stand cabinet. Settled the per-channel
analog front-end circuit (divider ≈ 0.2 → RC filter → op-amp follower →
ADS1115), confirmed the 90 × 70 mm perfboard area is large enough, and
discussed one Pico vs. two. Goal: case built and wired, ready to install by
Monday 2026-12-14.

### Case (first draft, PETG)
- Portrait tray: BLONWINER breakout + Pico at the top, 3 ADS1115 modules in
  a row below it, then a 90 × 70 mm perfboard area (3 small boards for now,
  one solid board later). No standoff holes, DIN clip or lid yet.
- **CT terminals moved to the left and right edges** of the perfboard area
  (was: top edge). Reason: the bay in the cabinet has a wire duct on each
  side and the rail is vertical, so side wire entry faces the ducts.
  Consequence: the terminals need their own board strips (they sit outside
  the 90 mm board) plus wire-entry slots in the tray walls and screwdriver
  access with the lid on.
- To do in the next draft: standoffs (ADS modules have corner holes, the
  board, the breakout), DIN clip, SWD pad access (bottom end of the Pico),
  USB-C access, output terminals for 12 channels, room for a driver stage
  if the bench test calls for it.
- Material: PETG is fine for the prototype (softens ~80 °C). Use ASA (user
  also has ABS, PC-ABS) if the final unit sits directly above the SSR
  heatsinks.

### Cabinet findings (from photos)
- Middle bay: vertical DIN rail between two wire ducts, SSRs (Crydom
  CMRD4845-10 on heatsinks) at the bottom, ground bar and CTs on the right
  panel. Roughly room for two portrait cases on that rail (to measure);
  the left bay has a long rail too.
- CT labels: STA5-CT14, STA5-CT15, STA6-CT17, so 3 CTs per station,
  numbered consecutively. **One red 16 AWG wire appears to pass through both
  CT14 and CT15.** Either a rewiring mistake (the stand was simplified
  after the NI/LabVIEW hardware was removed) or deliberate dual ranging
  (one CT jumpered low, one high). Check the jumper positions.
- CT output terminals on CT14/15 look empty (old wiring removed?).
- SSRs marked "ST1M" in marker; labels are probably unreliable (NI-era).
  **Confirmed by the user: one SSR per station.**
- 24 V supply: **NI PS-16**, 24–28 V adjustable, 10 A (to 60 °C) / 12 A (to
  45 °C). A standard DIN-rail supply; works for the SSR inputs (4–32 V) and
  the amplifier board VCC. Set it near 24 V, keep the PE connected, and do
  not tie its 0 V to the Pico/ADC ground (the optocouplers isolate them).

### Analog front end (per channel) — decided design
```
CT+ ──R1 820k──┬──── op-amp +in → follower → ADS1115 AINx
               R2 200k  C 0.1 µF X7R
CT− ───────────┴────────┴── GND (star point near the ADS)
```
- **Divider ≈ 0.2 (820k/200k)** instead of 680k/330k (0.327): total
  1.02 MΩ (meets the sensor's 1 MΩ minimum load); 10 V → 1.96 V,
  **15 V overload → 2.94 V, below the 3.3 V supply, so no clamp is
  needed**, and inrush above 10 V stays readable. Read with PGA ±4.096 V
  (≈0.64 mV of sensor output per count). Fault current is limited by R1:
  24 V on a CT terminal → ~30 µA, far below the ADS1115/op-amp input current
  ratings (my reading of the abs-max tables; to confirm in the datasheets).
- **Filter cap 0.1 µF** at the divider midpoint: τ ≈ 161 kΩ × 0.1 µF ≈ 16 ms,
  well under the sensor's 100 ms response. For SSR switching noise and 60 Hz
  pickup on long runs.
- **Op-amp follower, MCP6004** (quad, DIP-14, 3.3 V rail-to-rail, pA input
  bias), one per ADS1115. This likely fixes the "reads ~5% low" error:
  the ADS1115's switched-capacitor input looks like a few MΩ, and behind
  222 kΩ that costs a few percent. A cap alone does not fix the *average*
  loading current; a buffer does. Offset ≤ ~4.5 mV (≈23 mV at the sensor)
  → calibrate. 0.1 µF decoupling per chip.
- Minimal alternative: divider + cap only, calibrate the gain error out in
  software (drifts with temperature and part spread).
- **Correction to earlier notes:** the Session 02 vault note "Input
  Impedance" says a cap on the ADC input could fix the loading error; the
  "ADS1115" note says a clamp is required. Both superseded by the above.
- **Footprint:** 90 × 70 mm ≈ 35 × 27 = ~945 holes. Three DIP-14 with
  clearance ≈ 180 holes; ~63 holes left per channel vs. ~30 needed. Big
  enough with ~2× margin, as long as the CT terminals are on separate
  strips. Layout: op-amps in a row under the ADS modules, 6 channels per
  side lining up with the terminals.
- BOM per unit (12 ch): 12× 820k + 12× 200k 1% metal film, 12× 0.1 µF X7R
  (filter) + 3× 0.1 µF (decoupling), 3× MCP6004-I/P (+ sockets), 24 CT
  terminal positions.

### For the Monday build (parts on hand)
- No 820k/200k or MCP6004 on hand, and ordering over a weekend won't arrive
  in time. Build with what's there, laid out so parts can be swapped later:
  - **Ratio ≈ 0.2 from on-hand values:** R1 = 680k + 680k in series
    (1.36 MΩ), R2 = 330k → ratio 0.195, total 1.69 MΩ (≥ 1 MΩ ✓); 15 V →
    2.93 V. Needs 24× 680k + 12× 330k per unit: count what's on hand.
    Source impedance is higher (266 kΩ), so without a buffer the loading
    error is larger: calibrate.
  - Or keep 680k/330k and put the CTs on the **50 A range** so the motor
    (5.4 A running) never drives the sensor into overload.
  - Leave DIP-14 sockets/footprints for the op-amps, wire-jumpered
    follower positions until the chips arrive.
- Outputs (amplifier at 3.3 V) are still untested, so Monday is realistically
  "CT inputs installed and reading", not SSR control.

### Architecture discussion: one Pico vs. two
- If one CT per station is enough, **one Pico + 3 ADS1115 = 12 channels**
  covers all 12 stations in one case. One line CT detects every fault in
  the fault table by time window (inrush vs. running); a stuck centrifugal
  switch shows up as running overcurrent. What's lost is the *diagnosis*
  (which fault), not the detection. **Confirm with the spec owner.**
- Catch with one Pico: 12 opto inputs at ~7–8 mA ≈ 90 mA, above the RP2040's
  commonly cited ~50 mA total GPIO budget (confirm in the datasheet) → needs
  a driver stage (ULN2803 / 74HCT at 5 V). Even 6 channels sit at the limit,
  so a driver is probably needed either way. Per-station indicator lights
  become HMI-only or an expander.
- **User's conclusion (agreed):** the case doesn't depend on the decision.
  Build one 12-channel unit now; add an identical second unit later if
  needed. Plan output terminals for 12.
- If there are two units: **split by station** (6 stations, both CTs and the
  SSR on the same Pico), not by CT type, so each Pico can trip its own
  stations without the Pi. One firmware image; a channel → (station, role)
  and output map comes from config.
- **No Pico-to-Pico watchdog.** A Pico can't act on the other's stations;
  its own hardware watchdog resets it (SSRs off), loss of power/USB also
  means SSRs off, the Pi watches both (the `seq` counter is the heartbeat),
  and each Pico watches the Pi (comms timeout). Keeps the units
  independent, no wire between cases. Bench check: confirm the output
  stage is off when its input floats/is unpowered.

### Open questions
- Is line current alone acceptable (no start-winding CT)? Ask the spec owner.
- Is the start winding brought out on its own lead at all? (Dryer-motor
  centrifugal switches often have extra contacts for the heater: maybe what
  the third CT was for.)
- CT14/CT15 on one wire: mistake or dual range? Record jumper positions.
- Free rail length; portrait vs. landscape; where unit 2 would go.
- Driver stage location (on the board vs. next to the amplifier boards).
- CT signal wire gauge (terminal size); which terminal blocks are on hand.

### Files changed
- `JOURNAL.md`, `CLAUDE.md` (status, checklist).
- Vault: `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session 04 - Front-End Case and Analog Front-End Design/`.

### Next steps (weekend, toward Monday install)
1. Count on-hand 680k/330k; choose the on-hand ratio (680k+680k / 330k) or
   the 50 A range plan.
2. Lay out one channel on paper, then ×6 per side; leave op-amp sockets.
3. Case rev 2: terminal strips + wall slots, standoffs, DIN clip, SWD/USB
   access, 12 output terminals.
4. Build and bench-test with the bench supply (0, 5, 10, 15 V in) before
   installing; record readings vs. meter.
5. Order: 820k/200k 1%, MCP6004-I/P, final terminal blocks.
6. At the stand: CT jumper positions, trace the CT14/15 wire, measure rail
   length, CT wire gauge.

## 2026-12-15: Perfboard layout for the CT front end, back to two Picos

### Summary
Short session, no code. Planned the perfboard build of the CT input
dividers: confirmed no clamp diodes are needed, laid out one channel at
hole level and then the full 12-channel board for one Pico case, picked
the screw-terminal pitch, and went back to **two Picos** because all 24 CTs
are needed. Diagrams (SVG) are in the Session 05 vault folder.

### Diodes: not needed
- On-hand divider R1 = 680k + 680k, R2 = 330k → ratio ≈ 0.195.
- CT overload 15 V → 2.93 V at the ADS, below 3.3 V.
- ADS unpowered while a CT outputs 10 V: V_th ≈ 1.95 V behind
  R_th ≈ 266 kΩ → ~5 µA through the ADS1115's internal ESD diodes, vs.
  ±10 mA abs max (confirmed: TI SBAS444E §5.1). The divider limits the
  current, so the internal diodes are enough. The datasheet also warns that
  overdriving one input can disturb conversions on the others; the 0.195
  ratio keeps even 15 V inside the rails.

### Op-amp sockets skipped for now
When the MCP6004s arrive, only the midpoint → ADS wire changes (it goes to
the follower's + input, and the follower output goes to the ADS). Rows 0–3
at the top of the board are left empty for them.

### Channel layout (4 rows per channel)
- Row 0: CT+ → 680k (flat, 0.4") → 680k (flat) → solder bridge = midpoint
  → insulated output wire to the ADS.
- Row 2: CT− as bare tinned wire straight to the GND bus.
- R2 330k and C 0.1 µF stand upright between rows 0 and 2.
- Left channels: R1a cols 0–4, R1b 4–8, bridge 8–12, R2 col 9, C col 11.
  Right side mirrored (cols 34→22). GND bus col 17. Channels on rows 4–26.
- 5.08 mm terminals = 2 holes, so CT+/CT− (rows 0/2) line up with one
  continuous terminal strip.

### 12-channel board (one Pico case)
- Left = stations 1–3, right = 4–6, main + start per station.
- Output wires run in lanes between the midpoint and the bus, ordered so
  none cross. The mapping that avoids crossings is: left S1m/S1s/S2m/S2s
  → ADS1 A0–A3, S3m/S3s → ADS2 A0/A1; right S4m/S4s/S5m/S5s → ADS3
  A3/A2/A1/A0, S6m/S6s → ADS2 A3/A2.
- GND bus leaves the bottom as one insulated wire to the ADS/Pico ground.
- Pico 2's board is identical (its S1–S6 = stations 7–12).

### Decision: back to two Picos (6 stations each)
The spec owner side confirmed **all 24 CTs (2 per station) are needed**.
24 channels = 6 ADS1115, more than one I2C bus can address, and twice the
board. Two Picos at 12 channels each = 3 ADS each = the board above, built
twice. Split by station, as decided 2026-12-11. Each Pico drives 6 optos
(~45 mA), still at the GPIO budget, so the driver stage is still open.

### Screw terminals
- **5.08 mm pitch** (2 × 2.54 mm). 2.54 mm also fits the grid but is fiddly;
  5.0, 3.5 and 3.81 mm don't fit. Check listings marked "5 mm" (10 pitches
  should measure 50.8 mm) and pin diameter vs. the ~1.0 mm holes.
- 12 positions per side, 24 per box, 48 total for the CTs. One screw per
  wire (CT− positions not shared). Plus outputs (6 SSRs + common) and
  power per box, still to count.
- Note: the Session 03 vault note "Terminal Block" lists "5.0/5.08" together
  as if both fit perfboard; only 5.08 does.

### Build checklist
Count parts (24× 680k, 12× 330k, 12× 0.1 µF per board); measure every
resistor; build and test one channel first (10 V in → ~1.95 V at the
midpoint); clean flux with IPA (leakage at MΩ levels); CT− to ground on
every channel.

### Open questions
- Should a station's main and start CTs be on different ADS chips so they
  can be sampled together? (one ADC + mux per chip)
- Driver stage for the outputs (6 optos ≈ 45 mA).
- Output/power terminal count per box.
- Bench results of the first channel (not recorded this session).

### Files changed
- `JOURNAL.md`, `CLAUDE.md` (status, architecture, checklist).
- Vault: `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session 05 - Perfboard Layout for the CT Front End/`
  (session note, 3 SVG diagrams, notes: Perfboard, Surface Leakage Current,
  ESD Protection Diodes, Analog Multiplexer (MUX), Soldering a Perfboard
  Circuit).

### Next steps
1. Count parts; solder and bench-test one channel, then the rest.
2. Decide the ADS mapping (pairs on the same or different chips).
3. Order 5.08 mm terminals (48 CT positions + outputs/power + spares),
   820k/200k, MCP6004-I/P.
4. Case rev 2 with the terminal strips on both sides; second box.
5. Bench-test the amplifier boards at 3.3 V and decide the driver stage.

## 2026-12-28 — Session 7: production firmware, deploy kit, box 1 bring-up

Context: about a week of vacation left (back ~2027-01-04), and both boxes
must be ready to install. For this install week Claude writes the
firmware/HMI in full and Robert builds the hardware, reviewing the
safety-critical parts. (This overrides "guide, don't hand over" for this
week only.) "No more simulations": the HMI no longer falls back to a
simulated stand.

Note: there is no JOURNAL entry for Session 6 (2026-12-16, commit a3da692,
HMI baseline + protocol v1 + firmware 0.2.0). The vault note "Motor Test
Stand Session 06 - HMI Baseline with a Simulated Stand" is its record.

### Firmware 0.9.1 (`firmware/`)
- New `firmware/logic/` crate (no_std, no deps), tested on the PC with
  `cargo test` (26 tests; `.cargo/config.toml` sets `target = "host-tuple"`):
  `line.rs` (line reader/buffer), `adc.rs` (ADS1115 config word, raw → mA),
  `protocol.rs` (command parser), `station.rs` (state machine, trip rules,
  controller, S-line reports). Same rules and order as the Go `checkFault`.
- `src/main.rs` rewritten around it: 50 ms control loop (scan 3 ADS in
  parallel ≈ 14 ms, step, set pins, feed watchdog), USB CDC rx/tx tasks,
  5 s heartbeat on defmt, I2C bus scan + per-ADS check at boot.
- Safety chain: outputs on only in ON; comms timeout 5 s; hardware
  watchdog 500 ms fed only by the control loop; panic and HardFault
  handlers clear the output pins through SIO before anything else;
  outputs active HIGH (pads reset with pull-downs); after any reset a
  station stays off until the Pi re-sends config and an operator presses
  Start.
- `examples/hostpico.rs` + `run-hostpicos.sh`: the real controller logic
  behind socat PTYs, driven by the real HMI. Verified: cycling, stop,
  locked-rotor trip, Pico reboot keeps the count, frozen HMI → comms lost.

### HMI changes (`hmi/`)
- `-sim` must be explicit; no Picos and no `-sim` = exit with an error.
- New fault 8 "Controller reset while running": the Pi raises it when a
  running station's Pico comes back unconfigured, latches it, reseeds.
- Tests pass (`go test ./...`), arm64 cross-build works.

### Docs and deployment
- `docs/protocol.md` (v1 spec), `docs/hardware.md` (pins, ADS map, divider,
  safety chain, IOVDD warning).
- `deploy/`: systemd unit (`motor-hmi.service`), env file, `install.sh`,
  README with flashing, install, kiosk and an 8-step acceptance test.

### Box 1 bring-up (desktop, Arch)
- Toolchain on the desktop: rustup; `cargo install probe-rs-tools --version
  '^0.32' --locked`; udev rule `69-probe-rs.rules` (2e8a:000c, `uaccess`);
  serial access on Arch = group `uucp` (not `dialout`).
- Box 1 Pico serial `50444672886FA61C` (label: A61C). The uncased bench
  Pico is `50444672B094671C`.
- I2C: all three ADS answer (0x48/0x49/0x4A). ADDR straps GND/VDD/SDA.
- **Bug found: every channel read ~8 A with nothing connected.** The ADS
  input sat at ~0.8 V: the cap/R2 ground legs were joined to each other but
  not to the black CT− wire, so no channel had a ground return and the
  inputs floated. Found with a jumper (CT+→CT− changed nothing) and the
  meter (bus ↔ Pico GND OK, ground legs ↔ bus open). Fixed by bridging the
  wire end to the legs on every row → 15 mA idle (≈12 counts, ADS offset).
- Scale check on S1 main: 10 V → 19.8 A, 5 V → 9.89 A (≈1 % low,
  linear = gain error from 1 % resistors; no calibration needed).
- **Channel map check** (bench supply on each terminal, watch which tile
  trips "Current while OFF"): S1–S3, S6 correct; S4/S5 were reversed on
  ADS3. Fixed in firmware, not by re-soldering: S4 = ADS3 A0/A1,
  S5 = ADS3 A2/A3. Version bumped to 0.9.1 so the HELLO line shows the
  map. Box 2 must be wired the same way.
- Two separate GND buses (left/right) to two Pico GND pins: fine.

### Decisions
- Pi owns persistence (cycle counts, faults, config); Pico owns timing,
  trips and outputs; Pico counts are the truth while configured.
- Comms loss: trip immediately (fault "Comms lost"), no finish-and-hold.
- Wrong channel map fixed in firmware (`CHANNELS`) rather than hardware.
- No per-channel calibration: thresholds come from baseline runs on the
  same channel, which absorb the ~1 % gain error.

### Open questions
- Driver board input common: must be GND/COM− (active-high). If it is
  COM+, outputs would be active-low and every motor would turn on during a
  Pico reset: stop and rethink.
- All-six-on IOVDD test (6 × ~8 mA) not done.
- CT range jumper 20 A on every AcuAMP still to confirm in the cabinet.
- The first heartbeat says `pi=talking` for 5 s before any Pi: cosmetic.

### Files changed
- Repo: `firmware/` (src/main.rs, Cargo.toml/lock, new `logic/`), `hmi/`
  (main.go, model.go, core.go, core_test.go, README.md), new `docs/`,
  `deploy/`, `JOURNAL.md`, `CLAUDE.md`.
- Vault: `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session 07 - Production Firmware and Box 1 Bring-Up/`
  (session note, `Box Outputs Wiring.svg`, concepts: Floating Input, Ground
  Return Path, Gain Error and Offset Error, Galvanic Isolation,
  Optocoupler, Low-Side Switching, Solid-State Relay (SSR), Fail-Safe
  Design, Pseudo-Terminal (PTY); guides: Host-Side Testing of Embedded
  Logic, Troubleshooting a Floating ADC Channel, Serial and USB Device
  Access on Linux).

### Next steps
1. Box 1 outputs: GP10–15 → IN1–6, O1–6 → SSR−, SSR+ → 24 V+ (diagram in
   the vault Session 07 note). Bench profile with min running = 0;
   all-six-on pin voltage test.
2. Build box 2 the same way (ADS3 wiring as box 1), same binary, repeat
   the beep, scale and channel-map checks.
3. Deploy on the Pi: `install.sh`, `/etc/default/motor-hmi` (PICO_A = box
   with stations 1–6), kiosk; run the acceptance test in `deploy/README.md`.
4. Commit this session's work (nothing committed yet).

## 2026-12-29 — Session 8: view-only remote access, Docs tab, boot-to-kiosk, test records and Results

Install week, so Claude wrote the code (see memory). Committed and pushed by
Robert as `8110875`.

### View only from other PCs
- Problem: opening the HMI from another PC on the network allowed full control.
- `hmi/viewonly.go`: middleware that refuses anything except GET/HEAD
  unless the TCP source address is loopback (`r.RemoteAddr`, never headers
  like X-Forwarded-For, which a client can forge). The browser on the Pi
  connects via localhost, so the touchscreen keeps full control.
- Remote pages get a VIEW ONLY badge, hidden buttons and greyed-out fields;
  a 403 shows a flash. Downloads (CSV) still work remotely, as wanted.
- Checked: POST from the LAN IP → 403.

### Docs tab
- Folder on disk (`-docs`, deploy: `/var/lib/motor-hmi/docs`), `.md` and
  `.pdf`, top level only; `_` and `.` names are hidden. Markdown is
  rendered with goldmark (GFM, raw HTML off), and GitHub-style
  `> [!WARNING]` alerts become coloured boxes.
- Files whose names match `fault-N-…` are listed under "Faults" and linked
  from a tripped station's fault box ("What to check →").
- Paths are confined with `os.OpenRoot`: tests cover traversal, symlinks
  and hidden files.
- Loading from a USB stick (folder `motor-stand-docs`) mirrors the stick:
  files are copied to a temp folder, then swapped in, and the old docs are
  restored if anything fails. Limits: 500 files / 200 MB.
- Starter docs in `deploy/operator-docs/` (how-tos, one doc per fault, an
  authoring guide), with screenshots from the simulator. These are
  convenience copies; the colleague's SWIs stay the official ones.

### Boot to kiosk without terminal commands
- Auto-login stays off (Robert's choice). Two users: `robert` (password)
  and `lab` (passwordless via the LightDM `nopasswdlogin` PAM group). The
  login screen offers both.
- The service runs as `lab` (no separate account); `install.sh` refuses
  if `lab` is in `sudo`.
- Kiosk: the labwc autostart for `lab` sources the system autostart first
  (a user file *replaces* the system one) and then runs `motor-hmi-kiosk`.
  That script waits for the server, then loops Chromium `--kiosk`. libfm
  `autorun=0` stops the USB pop-up.
- **Not tested on the Pi yet.**

### Tap loss on polled panels
- Panels polled every second were sometimes replaced between pointerdown
  and click, so the click was lost (buttons needed two presses). Fix in
  `app.js`: drop poll swaps while a pointer is down and for 400 ms after
  release. POST responses always swap.

### Test records and Results
- Navigation: Stations / Motor profiles / Results / Docs; the title is plain text.
- A test = a record with ID `MTS-YYYY-NNNN`. Fields: TR number, unit ID,
  engineer, technician (required: Claude's choice, one-line change),
  project and notes (optional). Entered by hand on an in-page on-screen
  keyboard (`keyboard.js`, opens for touch only, Next/Done).
- Pause/Resume is separate from **End test** (Completed / Unit failed /
  Aborted + note). Target reached → Completed automatically. A fault
  leaves the test open (a person decides). A Pi restart or Pico reset
  leaves it open.
- Storage: new `history.db` (SQLite through modernc.org/sqlite, pure Go so
  the arm64 cross-compile still works; WAL, `user_version` schema). Tables:
  tests, events (timeline), faults, and cycles (per cycle: average, min and
  max running current, inrush peak, start-winding max). `stand.json` stays
  the live state (Version 2 with `active_test`).
- Per-cycle data is computed on the Pi from the 200 ms S lines. The inrush
  peak is approximate (5 readings/s from an averaging sensor): fine for
  trends, not for absolute values.
- Results tab: search by any field, status or dates; a test page with
  details, timeline, faults and server-rendered SVG charts (running
  current band + mean + start winding; inrush), with the profile limits as
  dashed lines. CSV export (tests/faults/cycles, plus timeline per test) as
  a download or to USB.
- Upgrade: a station that already had cycles gets an imported test,
  "(not recorded)" fields, so no counts are lost.
- DB writes are collected under the state lock and run after it is
  released, so a slow disk never stalls the S-line handling.

### Decisions
- View-only by source address, not by login: no passwords on a
  touchscreen, and the Pi's own browser is the only local client.
- Passwordless `lab`, `robert` keeps a password.
- Test records in SQLite, live state in JSON: history needs queries; the
  live state needs one atomic write.
- Pause vs. End test separated; a fault never ends a test by itself.
- In-page keyboard instead of the OS one (works the same in the kiosk;
  could clash with the Pi OS keyboard → turn that off in raspi-config).

### Checks
- `go vet`, `go test -race ./...` pass (new tests: view-only, docs,
  history, test lifecycle, target reached, fault keeps test open, upgrade
  import). arm64 build OK.
- Browser walk-through at 1024×600 on the simulator, local and remote.
- A 422 on one "New test" during scripted setup could not be reproduced;
  refused test actions are now logged so it shows up if it happens again.

### Open questions
- Required fields: confirm with the colleagues.
- On the Pi: passwordless login, kiosk start, libfm pop-up, keyboard with
  a finger, OS keyboard clash, PDFs in the kiosk, screen orientation.
- Back up `history.db` (and `stand.json`): no automatic backup yet.

### Vault
- `99 - WORKBENCH/Motor Test Stand/Motor Test Stand Session 08 - Test Records, Results and Kiosk Deployment/`:
  session note; concepts SQLite, Write-Ahead Logging (WAL), Database
  Transaction (ACID), Database Schema Migration, Loopback Address, HTTP
  Middleware (Go), Path Traversal, Pointer Events (JavaScript), Pluggable
  Authentication Modules (PAM), Linux File Permissions and Ownership, Linux
  User Groups, udisks2 and Removable Media Mounting; guide Booting a
  Raspberry Pi into a Kiosk. Filled in `Display Managers`, `sudo` and
  `mount` (empty templates in `10 - Linux/`).

### Next steps
1. Box 1 outputs (GP10–15 → opto board → SSR−; input common = GND/COM−;
   all-six-on IOVDD test).
2. Build box 2 (same ADS3 wiring).
3. Deploy on the Pi with `install.sh`; run the acceptance test in
   `deploy/README.md` (now including steps 9–12).
4. Show the UI to the other department.
