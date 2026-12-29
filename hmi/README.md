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
counters, fault history), `-usb` (mount prefixes searched for USB sticks,
default `/media/,/run/media/`).

Stop with Ctrl-C or SIGTERM: the state is saved on the way out. While
running it saves every 10 s and right after every change or trip.

## Pages

- **Overview**: 12 tiles. Tap the box in a tile's corner to select it;
  *Start selected* starts them 1 s apart. Tap elsewhere on a tile for
  the station page. *Stop all* stops everything.
- **Station**: start/stop/clear fault/reset counters, settings, fault history.
- **Motor profiles**: trip thresholds per motor model.
- **Export**: summary + fault history as CSV, to a USB stick on the Pi or
  as a browser download.

## Test

```bash
go test ./...        # ~6 s: includes end-to-end tests against virtual Picos
```

## Kiosk on the Pi (not yet tried)

```bash
go build -o hmi . && ./hmi -pico-a ... &
chromium --kiosk --noerrdialogs --disable-infobars http://localhost:8090
```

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
| `store.go` | JSON persistence, atomic write |
| `export.go` | CSV export, USB stick detection |
| `validate.go` | Config/profile validation |
| `handlers.go` | HTTP handlers, template helpers |
