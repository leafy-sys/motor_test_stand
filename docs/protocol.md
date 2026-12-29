# Pi ↔ Pico line protocol (v1)

Plain text over USB serial (CDC ACM), one message per line, `\n`-terminated,
fields separated by single spaces, all numbers are decimal integers. Times
are milliseconds unless the name says `_s`; currents are milliamps.

Implementations, kept in step by hand:
- Pi side: `hmi/protocol.go` (codec), `hmi/core.go` (what the Pi does).
- Pico: `firmware/logic/src/protocol.rs` (parser), `firmware/logic/src/station.rs`
  (handler, S lines). `hmi/vpico.go` is a Go copy of the Pico for simulation.

Each Pico runs 6 stations, numbered **1–6 locally**. The Pi maps Pico A to
stations 1–6 and Pico B to 7–12 by which serial port it opened.

## Who owns what

- **Pico** owns everything time-critical: the ON/OFF cycle, trip checks,
  the outputs. It keeps running the current test if the Pi goes away, until
  the comms timeout.
- **Pi** owns everything persistent: station config, motor profiles, cycle
  counts, fault history (`data/stand.json`), and the test records
  (`data/history.db`: tests, timeline, faults, per-cycle currents computed
  from the S lines). The Pico knows nothing about tests: a new test is just
  a `SEED` with zero counts, Pause/Resume are `STOP`/`START`. The Pico
  forgets everything on reset and is given it back (`SEED`).
- While a station is *configured*, the Pico's counts are the truth and the Pi
  copies them from S lines.

## Pi → Pico commands

| Command | Arguments | Meaning |
|---|---|---|
| `HELLO` | | Pico answers with a `HELLO` report |
| `PING` | | Keep-alive, no answer. Pi sends one every 1 s |
| `CFG` | `st enabled on_s off_s target` | Station config. `enabled` 0/1; `target` cycles, 0 = no limit. If enabled, `on_s`/`off_s` must be 1–86400 |
| `LIM` | `st inrush_window_ms max_inrush_ma min_running_ma max_running_ma start_switch_window_ms max_start_running_ma max_off_ma trip_delay_ms` | Trip thresholds (none negative) |
| `SEED` | `st cycles on_s fault` | Counters + latched fault code from the Pi. Marks the station *configured*. Refused while running |
| `START` | `st delay_ms` | Start cycling. `delay_ms > 0`: start in OFF, `delay_ms` before the OFF phase ends (staggered starts) |
| `STOP` | `st` | Stop (output off). `STOP 0` stops all six |
| `CLEAR` | `st` | Faulted → Stopped. Never goes straight to ON |
| `SIM` | `st kind` | Fault injection, virtual Pico only. Real firmware: `ERR SIM st unsupported` |

Every command except `PING` and `HELLO` is answered:

- `OK <CMD> <st>`
- `ERR <CMD> <st> <reason>`, reason one of `range`, `disabled`, `faulted`,
  `target`, `running`, `unsupported`
- `ERR <CMD> range` (bad station number), `ERR <word> syntax` /
  `ERR <word> unknown command` (unparseable line)

Answers come in order, so the Pi can match them to what it sent.

## Pico → Pi reports

`HELLO <proto> <firmware> <stations> <reset>`: e.g. `HELLO 1 0.9.1 6 watchdog`.
`reset` is `power` or `watchdog` (the hardware watchdog fired).

`S` line: one per station, all six every 200 ms.

```
S st configured state phase_ms main_ma start_ma cycles on_s fault [f_cycle f_state f_phase_ms f_main_ma f_start_ma]
```

- `configured`: 0 until a `SEED` arrived since the Pico booted. The Pi
  answers a 0 by sending `CFG`, `LIM`, `SEED`.
- `state`: 0 Disabled, 1 Stopped, 2 On, 3 Off, 4 Faulted, 5 Complete.
- `fault`: 0 none, 1 inrush high, 2 running high, 3 no current while ON,
  4 start switch stuck, 5 current while OFF, 6 comms lost, 7 sensor (ADC),
  8 controller reset (raised by the Pi when a running station's Pico comes
  back unconfigured; reaches the Pico only through `SEED`).
- The five `f_*` fields are present only when `fault ≠ 0`: the snapshot at
  the moment of the trip.

## State machine (per station)

```
Disabled ──CFG enabled + LIM + SEED──▶ Stopped ──START──▶ On ⇄ Off
                                          ▲                │
                                     CLEAR│          trip  │  target reached
                                          │                ▼        ▼
                                       Faulted ◀─────────────   Complete
```

- Output energised **only in On**.
- `CFG enabled=0` from any state → Disabled (output off).
- On → Off at the end of the ON time counts one cycle.

## Trip rules (checked every 50 ms, in this order)

Output not ON (Stopped, Off, Complete):
- main or start current > `max_off_ma` → **current while OFF** (SSR shorted)

Output ON, phase < `inrush_window_ms`:
- main > `max_inrush_ma` → **inrush high** (trips at once, no delay)

Output ON, phase ≥ `inrush_window_ms`:
- main > `max_running_ma` → **running high**
- main < `min_running_ma` → **no current**

Output ON, phase ≥ `start_switch_window_ms`:
- start > `max_start_running_ma` → **start switch stuck**

A condition must hold for `trip_delay_ms` before it trips (except inrush).
A failed ADC read is condition **sensor**, with a delay of at least 200 ms.
No line from the Pi for 5 s → every running station trips **comms lost**.
