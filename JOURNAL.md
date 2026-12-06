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
