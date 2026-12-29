//! The station controller: what the Pico decides. A port of the HMI's
//! virtual Pico (hmi/vpico.go, controller half) and hmi/faults.go, in
//! integer milliseconds and milliamps.
//!
//! Deterministic: `handle` (a command line in) and `step` (time passed +
//! the latest currents in) never read a clock or touch hardware. main.rs
//! calls them and copies `outputs()` to the GPIO pins.
//!
//! SAFETY RULES this file is responsible for (review these):
//!  1. An output is on only in state On (`outputs`).
//!  2. Every station boots Disabled (output off) and stays off until the Pi
//!     has sent CFG + LIM + SEED *and* a START.
//!  3. A trip goes to Faulted, which only CLEAR leaves, and CLEAR goes to
//!     Stopped, never straight back to On.
//!  4. No line from the Pi for COMMS_TIMEOUT_MS → every running station
//!     trips (FaultCommsLost).
//!  5. A failed current reading counts as a fault condition (Sensor), so a
//!     dead ADC can't hide an overcurrent.

use core::fmt::{self, Write};

use crate::protocol::{Cmd, Command, PROTO_VERSION, STATIONS, parse_command};

pub const COMMS_TIMEOUT_MS: i64 = 5_000;
/// A sensor failure must last at least this long before it trips, even if
/// the profile's trip delay is shorter: one I2C glitch shouldn't stop a test.
pub const MIN_SENSOR_TRIP_MS: i64 = 200;
/// Longest ON or OFF phase accepted (one day, same as the HMI's limit).
const MAX_PHASE_S: i64 = 24 * 60 * 60;

/// Station states. The numbers are the wire values (docs/protocol.md).
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
#[repr(u8)]
pub enum State {
    Disabled = 0,
    Stopped = 1,
    On = 2,
    Off = 3,
    Faulted = 4,
    Complete = 5,
}

impl State {
    pub fn running(self) -> bool {
        matches!(self, State::On | State::Off)
    }
}

/// Fault codes. The numbers are the wire values (hmi/model.go FaultCode).
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
#[repr(u8)]
pub enum Fault {
    None = 0,
    InrushHigh = 1,
    RunningHigh = 2,
    NoCurrent = 3,
    StartSwitchStuck = 4,
    CurrentWhileOff = 5,
    CommsLost = 6,
    Sensor = 7,
    /// Raised by the Pi (a running station's Pico rebooted); only ever
    /// arrives here inside SEED, to keep the station latched.
    PicoReset = 8,
}

impl Fault {
    fn from_wire(v: i64) -> Option<Fault> {
        Some(match v {
            0 => Fault::None,
            1 => Fault::InrushHigh,
            2 => Fault::RunningHigh,
            3 => Fault::NoCurrent,
            4 => Fault::StartSwitchStuck,
            5 => Fault::CurrentWhileOff,
            6 => Fault::CommsLost,
            7 => Fault::Sensor,
            8 => Fault::PicoReset,
            _ => return None,
        })
    }
}

/// Trip thresholds (LIM). Times in ms, currents in mA.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Limits {
    pub inrush_window_ms: i64,
    pub max_inrush_ma: i64,
    pub min_running_ma: i64,
    pub max_running_ma: i64,
    pub start_switch_window_ms: i64,
    pub max_start_running_ma: i64,
    pub max_off_ma: i64,
    pub trip_delay_ms: i64,
}

/// Which rule is broken right now, or Fault::None. Reports the condition,
/// not the trip: the caller applies the trip delay. Same rules, same order
/// as checkFault in hmi/faults.go.
pub fn check_fault(l: &Limits, state: State, phase_ms: i64, main_ma: i64, start_ma: i64) -> Fault {
    if state != State::On {
        // Output off: any current means the SSR conducts when it shouldn't.
        if main_ma > l.max_off_ma || start_ma > l.max_off_ma {
            return Fault::CurrentWhileOff;
        }
        return Fault::None;
    }
    if phase_ms < l.inrush_window_ms {
        if main_ma > l.max_inrush_ma {
            return Fault::InrushHigh;
        }
        // No minimum yet: the current may still be rising.
    } else {
        if main_ma > l.max_running_ma {
            return Fault::RunningHigh;
        }
        if main_ma < l.min_running_ma {
            return Fault::NoCurrent;
        }
    }
    if phase_ms >= l.start_switch_window_ms && start_ma > l.max_start_running_ma {
        return Fault::StartSwitchStuck;
    }
    Fault::None
}

/// Inrush trips at once: a locked rotor gets no extra time.
fn trips_immediately(f: Fault) -> bool {
    f == Fault::InrushHigh
}

/// One scan's currents for one station. `ok` is false if either channel
/// failed to read (I2C error / timeout).
#[derive(Clone, Copy, Debug, Default)]
pub struct Reading {
    pub main_ma: i64,
    pub start_ma: i64,
    pub ok: bool,
}

/// What was happening at the moment of a trip (the F fields of an S line).
#[derive(Clone, Copy, Debug)]
struct TripRecord {
    cycle: i64,
    state: State,
    phase_ms: i64,
    main_ma: i64,
    start_ma: i64,
}

#[derive(Clone, Copy, Debug)]
pub struct Station {
    // From the Pi
    enabled: bool,
    on_ms: i64,
    off_ms: i64,
    target: i64,
    lim: Limits,
    have_cfg: bool,
    have_lim: bool,
    configured: bool, // set by SEED

    // Controller state
    pub state: State,
    phase_ms: i64, // negative: a staggered start still waiting to begin
    pub cycles: i64,
    on_time_ms: i64,
    cond: Fault,
    cond_ms: i64,
    pub fault: Fault,
    rec: TripRecord,

    // Latest currents (for reports)
    main_ma: i64,
    start_ma: i64,
}

impl Station {
    const fn new() -> Self {
        Station {
            enabled: false,
            on_ms: 0,
            off_ms: 0,
            target: 0,
            lim: Limits {
                inrush_window_ms: 0,
                max_inrush_ma: 0,
                min_running_ma: 0,
                max_running_ma: 0,
                start_switch_window_ms: 0,
                max_start_running_ma: 0,
                max_off_ma: 0,
                trip_delay_ms: 0,
            },
            have_cfg: false,
            have_lim: false,
            configured: false,
            state: State::Disabled,
            phase_ms: 0,
            cycles: 0,
            on_time_ms: 0,
            cond: Fault::None,
            cond_ms: 0,
            fault: Fault::None,
            rec: TripRecord { cycle: 0, state: State::Disabled, phase_ms: 0, main_ma: 0, start_ma: 0 },
            main_ma: 0,
            start_ma: 0,
        }
    }

    /// Move between Disabled and Stopped/Faulted when "in use" changes.
    /// Nothing happens until CFG, LIM and SEED have all arrived.
    fn apply_enabled(&mut self) {
        if !self.configured || !self.have_cfg || !self.have_lim {
            return;
        }
        if !self.enabled {
            self.state = State::Disabled;
            self.phase_ms = 0;
        } else if self.state == State::Disabled {
            self.state = if self.fault != Fault::None { State::Faulted } else { State::Stopped };
        }
    }

    fn start(&mut self, delay_ms: i64) -> Result<(), &'static str> {
        match self.state {
            State::Disabled => return Err("disabled"),
            State::Faulted => return Err("faulted"),
            State::On | State::Off => return Ok(()), // already running
            State::Stopped | State::Complete => {}
        }
        if self.target > 0 && self.cycles >= self.target {
            return Err("target");
        }
        if delay_ms > 0 {
            // Start in the OFF phase, delay_ms before it ends.
            self.state = State::Off;
            self.phase_ms = self.off_ms - delay_ms;
        } else {
            self.state = State::On;
            self.phase_ms = 0;
        }
        Ok(())
    }

    fn stop(&mut self) {
        if self.state.running() {
            self.state = State::Stopped;
            self.phase_ms = 0;
        }
    }

    fn trip(&mut self, code: Fault) {
        self.rec = TripRecord {
            cycle: self.cycles,
            state: self.state,
            phase_ms: self.phase_ms.max(0),
            main_ma: self.main_ma,
            start_ma: self.start_ma,
        };
        self.fault = code;
        self.state = State::Faulted;
        self.phase_ms = 0;
        self.cond = Fault::None;
        self.cond_ms = 0;
    }

    fn step(&mut self, dt_ms: i64, r: &Reading) {
        if self.state.running() {
            self.phase_ms += dt_ms;
        }
        if self.state == State::On {
            self.on_time_ms += dt_ms;
        }
        if r.ok {
            self.main_ma = r.main_ma;
            self.start_ma = r.start_ma;
        }

        // Fault checks (not while Disabled or already Faulted).
        if self.configured && self.state != State::Disabled && self.state != State::Faulted {
            let (code, delay) = if r.ok {
                (
                    check_fault(&self.lim, self.state, self.phase_ms.max(0), self.main_ma, self.start_ma),
                    self.lim.trip_delay_ms,
                )
            } else {
                (Fault::Sensor, self.lim.trip_delay_ms.max(MIN_SENSOR_TRIP_MS))
            };
            if code != Fault::None && code == self.cond {
                self.cond_ms += dt_ms;
            } else {
                self.cond = code;
                self.cond_ms = 0;
            }
            if code != Fault::None && (trips_immediately(code) || self.cond_ms >= delay) {
                self.trip(code);
                return;
            }
        }

        // Cycle timing.
        match self.state {
            State::On if self.phase_ms >= self.on_ms => {
                self.cycles += 1;
                self.phase_ms = 0;
                self.state = if self.target > 0 && self.cycles >= self.target {
                    State::Complete
                } else {
                    State::Off
                };
            }
            State::Off if self.phase_ms >= self.off_ms => {
                self.state = State::On;
                self.phase_ms = 0;
            }
            _ => {}
        }
    }

    /// One S line (with '\n'). See docs/protocol.md.
    fn report(&self, st: usize, out: &mut impl Write) -> fmt::Result {
        write!(
            out,
            "S {} {} {} {} {} {} {} {} {}",
            st,
            self.configured as u8,
            self.state as u8,
            self.phase_ms.max(0),
            self.main_ma,
            self.start_ma,
            self.cycles,
            self.on_time_ms / 1000,
            self.fault as u8
        )?;
        if self.fault != Fault::None {
            let r = &self.rec;
            write!(out, " {} {} {} {} {}", r.cycle, r.state as u8, r.phase_ms, r.main_ma, r.start_ma)?;
        }
        out.write_char('\n')
    }
}

/// All six stations of one Pico.
pub struct Controller {
    pub st: [Station; STATIONS],
    since_rx_ms: i64,
    firmware: &'static str,
    reset: &'static str,
}

impl Controller {
    /// `reset` is "power" or "watchdog" (why the Pico last started).
    pub const fn new(firmware: &'static str, reset: &'static str) -> Self {
        Controller { st: [Station::new(); STATIONS], since_rx_ms: 0, firmware, reset }
    }

    /// Handle one line from the Pi; writes the reply line (if any) to `out`.
    pub fn handle(&mut self, line: &str, out: &mut impl Write) -> fmt::Result {
        self.since_rx_ms = 0; // any line is a sign of life

        let c = match parse_command(line) {
            Ok(c) => c,
            Err(e) => return writeln!(out, "ERR {} {}", e.name, e.reason),
        };
        match c.cmd {
            Cmd::Ping => return Ok(()),
            Cmd::Hello => {
                return writeln!(out, "HELLO {} {} {} {}", PROTO_VERSION, self.firmware, STATIONS, self.reset);
            }
            _ => {}
        }

        // Every other command starts with a station number (STOP 0 = all).
        let st = c.args[0];
        let name = c.cmd.name();
        if c.cmd == Cmd::Stop && st == 0 {
            self.st.iter_mut().for_each(Station::stop);
            return writeln!(out, "OK STOP 0");
        }
        if st < 1 || st > STATIONS as i64 {
            return writeln!(out, "ERR {} range", name);
        }
        match self.apply(&c, st as usize - 1) {
            Ok(()) => writeln!(out, "OK {} {}", name, st),
            Err(reason) => writeln!(out, "ERR {} {} {}", name, st, reason),
        }
    }

    fn apply(&mut self, c: &Command, i: usize) -> Result<(), &'static str> {
        let s = &mut self.st[i];
        let a = &c.args;
        match c.cmd {
            Cmd::Cfg => {
                let enabled = a[1] != 0;
                let ok = |v: i64| (1..=MAX_PHASE_S).contains(&v);
                // A disabled station may carry any times (the HMI sends its
                // stored config for every station); an enabled one may not
                // cycle faster than once a second.
                if enabled && (!ok(a[2]) || !ok(a[3]) || a[4] < 0) {
                    return Err("range");
                }
                s.enabled = enabled;
                s.on_ms = a[2] * 1000;
                s.off_ms = a[3] * 1000;
                s.target = a[4];
                s.have_cfg = true;
                s.apply_enabled();
            }
            Cmd::Lim => {
                if a[1..9].iter().any(|&v| v < 0) {
                    return Err("range");
                }
                s.lim = Limits {
                    inrush_window_ms: a[1],
                    max_inrush_ma: a[2],
                    min_running_ma: a[3],
                    max_running_ma: a[4],
                    start_switch_window_ms: a[5],
                    max_start_running_ma: a[6],
                    max_off_ma: a[7],
                    trip_delay_ms: a[8],
                };
                s.have_lim = true;
                s.apply_enabled();
            }
            Cmd::Seed => {
                if s.state.running() {
                    return Err("running");
                }
                let fault = Fault::from_wire(a[3]).ok_or("range")?;
                if a[1] < 0 || a[2] < 0 {
                    return Err("range");
                }
                s.cycles = a[1];
                s.on_time_ms = a[2] * 1000;
                s.fault = fault;
                s.rec = Station::new().rec;
                s.configured = true;
                s.state = if fault != Fault::None { State::Faulted } else { State::Stopped };
                s.apply_enabled();
            }
            Cmd::Start => return s.start(a[1].max(0)),
            Cmd::Stop => s.stop(),
            Cmd::Clear => {
                if s.state == State::Faulted {
                    s.state = State::Stopped;
                    s.phase_ms = 0;
                    s.fault = Fault::None;
                }
            }
            Cmd::Sim => return Err("unsupported"), // real hardware: no fault injection
            Cmd::Hello | Cmd::Ping => {}
        }
        Ok(())
    }

    /// Advance by `dt_ms` of real time with this scan's currents.
    pub fn step(&mut self, dt_ms: i64, readings: &[Reading; STATIONS]) {
        self.since_rx_ms = self.since_rx_ms.saturating_add(dt_ms);
        let comms_lost = self.since_rx_ms > COMMS_TIMEOUT_MS;
        for (s, r) in self.st.iter_mut().zip(readings) {
            if comms_lost && s.state.running() {
                if r.ok {
                    s.main_ma = r.main_ma;
                    s.start_ma = r.start_ma;
                }
                s.trip(Fault::CommsLost);
                continue;
            }
            s.step(dt_ms, r);
        }
    }

    /// Which outputs should be energised. The ONLY place that decides it.
    pub fn outputs(&self) -> [bool; STATIONS] {
        core::array::from_fn(|i| self.st[i].state == State::On)
    }

    /// True when the Pi has been silent longer than the comms timeout.
    pub fn comms_lost(&self) -> bool {
        self.since_rx_ms > COMMS_TIMEOUT_MS
    }

    pub fn any_faulted(&self) -> bool {
        self.st.iter().any(|s| s.state == State::Faulted)
    }

    /// Station `i` (0-based) as one S line.
    pub fn report(&self, i: usize, out: &mut impl Write) -> fmt::Result {
        self.st[i].report(i + 1, out)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::line::LineBuf;

    fn send(c: &mut Controller, line: &str) -> String {
        let mut out = LineBuf::<128>::new();
        c.handle(line, &mut out).unwrap();
        out.as_str().trim_end().to_string()
    }

    /// LIM for the default profile (hmi/model.go defaultProfile).
    const LIM: &str = "2000 30000 2000 7500 1500 1000 500 300";

    /// A Pico with station 1 configured: 2 s on, 1 s off.
    fn ready() -> Controller {
        let mut c = Controller::new("test", "power");
        assert_eq!(send(&mut c, "CFG 1 1 2 1 0"), "OK CFG 1");
        assert_eq!(send(&mut c, &format!("LIM 1 {LIM}")), "OK LIM 1");
        assert_eq!(c.st[0].state, State::Disabled, "not until SEED");
        assert_eq!(send(&mut c, "SEED 1 10 0 0"), "OK SEED 1");
        assert_eq!(c.st[0].state, State::Stopped);
        c
    }

    /// Readings for station 1; the others read 0.
    fn rd(main_ma: i64, start_ma: i64) -> [Reading; STATIONS] {
        let mut r = [Reading { ok: true, ..Default::default() }; STATIONS];
        r[0] = Reading { main_ma, start_ma, ok: true };
        r
    }

    /// Run `ms` in 50 ms ticks, pinging so comms stay up.
    fn run(c: &mut Controller, ms: i64, r: [Reading; STATIONS]) {
        for t in (0..ms).step_by(50) {
            if t % 1000 == 0 {
                send(c, "PING");
            }
            c.step(50, &r);
        }
    }

    /// A healthy motor: inrush, start winding drops out, then running.
    fn healthy(c: &mut Controller, ms: i64) {
        for t in (0..ms).step_by(50) {
            if t % 1000 == 0 {
                send(c, "PING");
            }
            let (m, s) = match (c.st[0].state, c.st[0].phase_ms) {
                (State::On, p) if p < 400 => (20_000, 9_000),
                (State::On, _) => (5_400, 0),
                _ => (0, 0),
            };
            c.step(50, &rd(m, s));
        }
    }

    #[test]
    fn hello_and_ping() {
        let mut c = Controller::new("0.2.0", "watchdog");
        assert_eq!(send(&mut c, "HELLO"), "HELLO 1 0.2.0 6 watchdog");
        assert_eq!(send(&mut c, "PING"), "");
        assert_eq!(send(&mut c, "NOPE"), "ERR NOPE unknown command");
        assert_eq!(send(&mut c, "CFG 1"), "ERR CFG syntax");
        assert_eq!(send(&mut c, "CFG 7 1 1 1 0"), "ERR CFG range");
        assert_eq!(send(&mut c, "SIM 1 1"), "ERR SIM 1 unsupported");
    }

    #[test]
    fn boots_with_all_outputs_off_and_refuses_start() {
        let mut c = Controller::new("t", "power");
        assert_eq!(c.outputs(), [false; STATIONS]);
        assert_eq!(send(&mut c, "START 1 0"), "ERR START 1 disabled");
        let mut out = LineBuf::<128>::new();
        c.report(0, &mut out).unwrap();
        assert_eq!(out.as_str(), "S 1 0 0 0 0 0 0 0 0\n");
    }

    #[test]
    fn rejects_bad_config() {
        let mut c = Controller::new("t", "power");
        assert_eq!(send(&mut c, "CFG 1 1 0 5 0"), "ERR CFG 1 range");
        assert_eq!(send(&mut c, "CFG 1 0 0 0 0"), "OK CFG 1", "disabled: anything goes");
        assert_eq!(send(&mut c, "LIM 1 -1 0 0 0 0 0 0 0"), "ERR LIM 1 range");
        assert_eq!(send(&mut c, "SEED 1 0 0 99"), "ERR SEED 1 range");
    }

    #[test]
    fn cycles_and_counts() {
        let mut c = ready();
        assert_eq!(send(&mut c, "START 1 0"), "OK START 1");
        assert_eq!(c.outputs()[0], true);
        healthy(&mut c, 2000);
        assert_eq!(c.st[0].state, State::Off);
        assert_eq!(c.outputs()[0], false);
        assert_eq!(c.st[0].cycles, 11);
        healthy(&mut c, 1000);
        assert_eq!(c.st[0].state, State::On);
        healthy(&mut c, 3000 * 3);
        assert_eq!(c.st[0].cycles, 14);
        assert_eq!(c.st[0].fault, Fault::None);
        assert_eq!(c.st[0].on_time_ms, 4 * 2000);
    }

    #[test]
    fn stops_at_target() {
        let mut c = ready();
        send(&mut c, "CFG 1 1 2 1 12");
        send(&mut c, "START 1 0");
        healthy(&mut c, 6000);
        assert_eq!(c.st[0].state, State::Complete);
        assert_eq!(c.st[0].cycles, 12);
        assert_eq!(send(&mut c, "START 1 0"), "ERR START 1 target");
    }

    #[test]
    fn staggered_start_waits_in_off() {
        let mut c = ready();
        send(&mut c, "START 1 500");
        assert_eq!(c.st[0].state, State::Off);
        healthy(&mut c, 450);
        assert_eq!(c.st[0].state, State::Off);
        healthy(&mut c, 100);
        assert_eq!(c.st[0].state, State::On);
    }

    #[test]
    fn inrush_trips_immediately() {
        let mut c = ready();
        send(&mut c, "START 1 0");
        c.step(50, &rd(31_000, 9_000));
        assert_eq!(c.st[0].state, State::Faulted);
        assert_eq!(c.st[0].fault, Fault::InrushHigh);
        assert_eq!(c.outputs()[0], false);
        let mut out = LineBuf::<128>::new();
        c.report(0, &mut out).unwrap();
        assert_eq!(out.as_str(), "S 1 1 4 0 31000 9000 10 0 1 10 2 50 31000 9000\n");
    }

    #[test]
    fn running_high_needs_the_trip_delay() {
        // Long on time, so the station stays ON past the 2 s inrush window.
        let mut c = ready();
        send(&mut c, "CFG 1 1 60 1 0");
        send(&mut c, "START 1 0");
        healthy(&mut c, 2500);
        // One sample high: no trip.
        c.step(50, &rd(9_000, 0));
        c.step(50, &rd(5_400, 0));
        assert_eq!(c.st[0].state, State::On);
        // High for 300 ms + one tick: trip.
        run(&mut c, 250, rd(9_000, 0));
        assert_eq!(c.st[0].state, State::On);
        run(&mut c, 100, rd(9_000, 0));
        assert_eq!(c.st[0].fault, Fault::RunningHigh);
    }

    #[test]
    fn no_current_and_stuck_start_switch() {
        let mut c = ready();
        send(&mut c, "CFG 1 1 60 1 0");
        send(&mut c, "START 1 0");
        run(&mut c, 3000, rd(0, 0));
        assert_eq!(c.st[0].fault, Fault::NoCurrent);

        let mut c = ready();
        send(&mut c, "CFG 1 1 60 1 0");
        send(&mut c, "START 1 0");
        run(&mut c, 2500, rd(6_000, 9_000));
        assert_eq!(c.st[0].fault, Fault::StartSwitchStuck);
    }

    #[test]
    fn current_while_off_trips_even_when_stopped() {
        let mut c = ready();
        run(&mut c, 500, rd(5_400, 0));
        assert_eq!(c.st[0].fault, Fault::CurrentWhileOff);
        assert_eq!(c.outputs()[0], false);
    }

    #[test]
    fn clear_goes_to_stopped_not_on() {
        let mut c = ready();
        send(&mut c, "START 1 0");
        c.step(50, &rd(31_000, 0));
        assert_eq!(send(&mut c, "START 1 0"), "ERR START 1 faulted");
        assert_eq!(send(&mut c, "CLEAR 1"), "OK CLEAR 1");
        assert_eq!(c.st[0].state, State::Stopped);
        assert_eq!(c.outputs()[0], false);
    }

    #[test]
    fn comms_loss_trips_running_stations_only() {
        let mut c = ready();
        send(&mut c, "CFG 2 1 2 1 0");
        send(&mut c, &format!("LIM 2 {LIM}"));
        send(&mut c, "SEED 2 0 0 0");
        send(&mut c, "CFG 1 1 60 1 0"); // stays ON for the whole test
        send(&mut c, "START 1 0");
        let r = rd(5_400, 0);
        for _ in 0..100 {
            c.step(50, &r); // 5 s, no PING
        }
        assert_eq!(c.st[0].state, State::On, "exactly 5 s is not lost yet");
        c.step(50, &r);
        assert_eq!(c.st[0].fault, Fault::CommsLost);
        assert_eq!(c.st[1].state, State::Stopped);
        assert_eq!(c.outputs(), [false; STATIONS]);
    }

    #[test]
    fn sensor_failure_trips_after_min_delay() {
        let mut c = ready();
        send(&mut c, "CFG 1 1 60 1 0");
        send(&mut c, "START 1 0");
        let mut bad = rd(0, 0);
        bad[0].ok = false;
        c.step(50, &bad);
        c.step(50, &bad);
        c.step(50, &bad);
        assert_eq!(c.st[0].state, State::On);
        run(&mut c, 300, bad);
        assert_eq!(c.st[0].fault, Fault::Sensor);
    }

    #[test]
    fn seed_restores_a_latched_fault_and_refuses_while_running() {
        let mut c = ready();
        send(&mut c, "START 1 0");
        assert_eq!(send(&mut c, "SEED 1 0 0 0"), "ERR SEED 1 running");
        send(&mut c, "STOP 0");
        assert_eq!(send(&mut c, "SEED 1 500 3600 3"), "OK SEED 1");
        assert_eq!(c.st[0].state, State::Faulted);
        assert_eq!(c.st[0].cycles, 500);
    }

    #[test]
    fn seed_accepts_the_pi_only_reset_fault() {
        let mut c = ready();
        assert_eq!(send(&mut c, "SEED 1 7 0 8"), "OK SEED 1");
        assert_eq!(c.st[0].fault, Fault::PicoReset);
        assert_eq!(send(&mut c, "START 1 0"), "ERR START 1 faulted");
    }

    #[test]
    fn disabling_a_running_station_turns_it_off() {
        let mut c = ready();
        send(&mut c, "START 1 0");
        assert_eq!(send(&mut c, "CFG 1 0 2 1 0"), "OK CFG 1");
        assert_eq!(c.st[0].state, State::Disabled);
        assert_eq!(c.outputs()[0], false);
    }

    #[test]
    fn longest_report_fits_in_128_bytes() {
        let mut c = ready();
        let s = &mut c.st[0];
        s.cycles = i64::MAX / 2;
        s.on_time_ms = i64::MAX / 2;
        s.main_ma = 75_000;
        s.start_ma = 75_000;
        s.fault = Fault::Sensor;
        s.rec = TripRecord { cycle: i64::MAX / 2, state: State::On, phase_ms: 86_400_000, main_ma: 75_000, start_ma: 75_000 };
        let mut out = LineBuf::<128>::new();
        c.report(0, &mut out).unwrap();
        assert!(out.len() < 128);
    }
}
