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
