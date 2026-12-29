//! The firmware's controller running on the PC, for end-to-end tests of the
//! HMI against the *Rust* logic (not the Go copy in vpico.go).
//!
//! Speaks the protocol on stdin/stdout. Put it behind a pseudo-terminal so
//! the HMI opens it like a real Pico:
//!
//!   cargo build --example hostpico
//!   socat PTY,link=/tmp/pico-a,raw,echo=0 EXEC:target/debug/examples/hostpico
//!   (in hmi/) go run . -pico-a /tmp/pico-a
//!
//! The "motors" are crude: a healthy motor on every output, unless
//! HOSTPICO_FAULT=<station 1–6>:<locked|open|stuck|shorted> breaks one.

use std::io::{BufRead, Write};
use std::sync::mpsc;
use std::time::{Duration, Instant};

use logic::line::LineBuf;
use logic::protocol::STATIONS;
use logic::station::{Controller, Reading, State};

fn main() {
    let (tx, rx) = mpsc::channel::<String>();
    std::thread::spawn(move || {
        for line in std::io::stdin().lock().lines() {
            let Ok(line) = line else { return };
            if tx.send(line).is_err() {
                return;
            }
        }
    });

    let fault = std::env::var("HOSTPICO_FAULT").ok().and_then(|v| {
        let (st, kind) = v.split_once(':')?;
        Some((st.parse::<usize>().ok()?.checked_sub(1)?, kind.to_string()))
    });

    let mut c = Controller::new("host", "power");
    let mut out = std::io::stdout().lock();
    let mut last = Instant::now();
    let mut since_report = 0;
    loop {
        std::thread::sleep(Duration::from_millis(50));
        while let Ok(line) = rx.try_recv() {
            let mut reply = LineBuf::<128>::new();
            let _ = c.handle(&line, &mut reply);
            if !reply.is_empty() {
                let _ = out.write_all(reply.as_bytes());
            }
        }

        let now = Instant::now();
        let dt = now.duration_since(last).as_millis() as i64;
        last = now;

        let on = c.outputs();
        let readings: [Reading; STATIONS] = std::array::from_fn(|i| {
            let s = &c.st[i];
            let broken = fault.as_ref().filter(|(f, _)| *f == i).map(|(_, k)| k.as_str());
            let in_inrush = s.state == State::On && phase_hint(&c, i) < 400;
            let (mut m, mut st) = match (on[i], in_inrush) {
                (true, true) => (20_000, 9_000),
                (true, false) => (5_400 + i as i64 * 70, 0),
                _ => (0, 0),
            };
            match broken {
                Some("locked") if on[i] => (m, st) = (33_000, 9_000),
                Some("open") => (m, st) = (0, 0),
                Some("stuck") if on[i] => st = 9_000,
                Some("shorted") if s.state != State::Disabled => m = m.max(5_400),
                _ => {}
            }
            Reading { main_ma: m, start_ma: st, ok: true }
        });
        c.step(dt, &readings);

        since_report += dt;
        if since_report >= 200 {
            since_report = 0;
            for i in 0..STATIONS {
                let mut l = LineBuf::<128>::new();
                let _ = c.report(i, &mut l);
                let _ = out.write_all(l.as_bytes());
            }
        }
        let _ = out.flush();
    }
}

/// Phase of station i in ms, read back from its S line (the field is
/// private to the logic crate on purpose).
fn phase_hint(c: &Controller, i: usize) -> i64 {
    let mut l = LineBuf::<128>::new();
    let _ = c.report(i, &mut l);
    l.as_str().split(' ').nth(4).and_then(|v| v.parse().ok()).unwrap_or(0)
}
