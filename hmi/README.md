# HMI

Go + HTMX web UI for the test stand. Talks to two Picos (6 stations each)
over USB serial using the line protocol in [`docs/protocol.md`](../docs/protocol.md).
Without Picos it runs two **virtual Picos** (`vpico.go`) that speak the same
protocol, so simulation exercises the whole path.

## Run

```bash
cd hmi
go run . -sim                              # simulation: http://localhost:8090
go run . -pico-a /dev/serial/by-id/usb-Motor_Test_Stand_Station_Controller_<ID>-if00
go run . -pico-a <path A> -pico-b <path B> # both Picos (stations 1–6, 7–12)
```

Flags: `-addr` (default `:8090`), `-pico-a`, `-pico-b`, `-sim` (virtual
Picos; required to run without real ones), `-data` (default `data/stand.json`: config, profiles,
the open tests' counts and faults; `history.db` next to it holds every test), `-docs` (default `data/docs`: the Docs tab's
Markdown/PDF files; try `-docs ../deploy/operator-docs`), `-usb` (mount
prefixes searched for USB sticks, default `/media/,/run/media/`).

**View only from other PCs:** only the Pi itself (loopback) can change
anything. Other PCs see every page and can download the CSVs, but every
POST from them gets a 403 (`viewonly.go`).

Stop with Ctrl-C or SIGTERM: the state is saved on the way out. While
running it saves every 10 s and right after every change or trip.

## Pages

- **Stations**: 12 tiles. Tap the box in a tile's corner to select it;
  *Start selected* starts them 1 s apart (stations with a test only). Tap
  elsewhere on a tile for the station page. *Pause all* pauses everything.
- **Station**: settings; the test panel (New test with TR number, unit ID,
  engineer, technician, project, notes; or the open test's details and
  *End test…* with a reason: Completed / Unit failed / Aborted);
  Start/Pause/Resume/Clear fault; this test's fault history.
- **Motor profiles**: trip thresholds per motor model.
- **Results**: search tests by any field, status or date; a test's page
  shows its details, timeline, faults and charts of the running and inrush
  current per cycle. CSV (tests, faults, cycles) as a download or onto a
  USB stick at the stand.
- **Docs**: work instructions and per-fault troubleshooting pages from the
  docs folder. A tripped station's fault box links to the matching
  `fault-<code>` doc. Loaded from a USB stick (folder `motor-stand-docs`).
  Authoring guide: `deploy/operator-docs/_HOW-TO-WRITE-DOCS.md`.

## Test

```bash
go test ./...        # ~6 s: includes end-to-end tests against virtual Picos
```

## Kiosk on the Pi

Set up by `deploy/install.sh`: see `deploy/README.md`.

## Files

| File | What |
|---|---|
| `model.go` | Data model: profile, config, counters, state machine, fault record |
| `faults.go` | `checkFault`: the trip rules as one pure function |
| `stand.go` | `Stand` interface the handlers use; sentinel errors |
| `core.go` | `Stand` implementation: config, persistence, history; mirrors the Picos |
| `link.go` | One connection to one Pico: reconnects, ping, send queue |
| `protocol.go` | Line protocol codec (both directions) |
| `vpico.go` | Virtual Pico: controller + simulated motors, same protocol |
| `store.go` | Live state in JSON (config, open tests' counts), atomic write |
| `export.go` | CSV writers, USB stick detection |
| `history.go` | Test records in SQLite: tests, timeline, faults, per-cycle data; search |
| `results.go` | Results tab: search, test page, CSV/USB export |
| `chart.go` | Server-side SVG charts for the test page |
| `docs.go` | Docs tab: list, Markdown rendering, files from the docs folder |
| `docs_usb.go` | Loading the docs folder from a USB stick |
| `viewonly.go` | Remote PCs: read and download only |
| `validate.go` | Config/profile validation |
| `handlers.go` | HTTP handlers, template helpers |
