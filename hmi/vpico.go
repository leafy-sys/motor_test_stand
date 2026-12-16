package main

// The virtual Pico: a Go copy of what the firmware does, speaking the same
// line protocol. In simulation the Pi talks to two of these through an
// in-memory pipe instead of USB, so the whole path (protocol, seeding,
// reconnects, comms timeout) runs exactly as it will with real hardware.
//
// It has two parts, like the real system:
//   - controller (the firmware's job): cycle timing, trips, counting;
//   - plant (the motors and CTs): fake currents with inrush, the start
//     winding dropping out, sensor lag and noise, and injected faults.
//
// Deterministic core: handle(line) and step(dtMs) don't read the clock, so
// tests drive them directly. serve() wraps them with real time and I/O.

import (
	"bufio"
	"context"
	"io"
	"math"
	"math/rand/v2"
	"sync"
	"time"
)

// SimFault is a failure that can be injected into a virtual motor.
type SimFault int

const (
	SimNone        SimFault = iota
	SimLockedRotor          // current stays at inrush level
	SimOverload             // running current ~60% high
	SimOpenWinding          // no current at all (thermal protector open)
	SimStuckStart           // centrifugal switch never opens
	SimSSRShorted           // motor runs even when the output is off
)

// simFaults lists the injectable faults for the template (value + label).
var simFaults = []struct {
	Kind  SimFault
	Label string
}{
	{SimLockedRotor, "Locked rotor"},
	{SimOverload, "Overload"},
	{SimOpenWinding, "Open winding"},
	{SimStuckStart, "Stuck start switch"},
	{SimSSRShorted, "SSR shorted"},
}

const (
	vpTickMs       = 50   // control loop period, same as the firmware
	vpReportMs     = 200  // S lines for all stations this often
	commsTimeoutMs = 5000 // no line from the Pi this long → stop + fault
	ctLagS         = 0.1  // AcuAMP response ≈ 100 ms (first-order lag)
	inrushPeakA    = 22   // what the averaging CT shows at switch-on
	inrushTauS     = 0.3  // inrush decays to running current this fast
	startWindA     = 9    // start-winding current until the switch opens
	startOpensS    = 0.4  // centrifugal switch opens this long after ON
)

// vstation is one station inside the virtual Pico.
type vstation struct {
	// From the Pi
	enabled    bool
	onMs       int64
	offMs      int64
	target     int64
	lim        MotorProfile
	haveCfg    bool
	haveLim    bool
	configured bool // set by SEED

	// Controller state
	state    State
	phaseMs  int64 // may be negative: a staggered start waiting to begin
	cycles   int64
	onTimeMs int64
	condCode FaultCode
	condMs   int64
	fault    FaultCode
	fRec     statusReport // F* fields of the trip

	// Plant
	mainA, startA float64
	runningA      float64
	inject        SimFault
}

type vpico struct {
	mu        sync.Mutex
	st        [stationsPerPico]*vstation
	sinceRxMs int64 // real ms since the last line from the Pi
	speed     float64
	reset     string
	sinceRep  int64
}

// newVPico makes a virtual Pico. speed > 1 runs the motors' time faster
// (for tests); the comms timeout always uses real time.
func newVPico(seed int, speed float64) *vpico {
	v := &vpico{speed: speed, reset: "power"}
	for i := range v.st {
		v.st[i] = &vstation{state: StateDisabled, runningA: 5.0 + 0.07*float64(seed+i)}
	}
	return v
}

// handle runs one command line and returns the reply ("" for PING).
func (v *vpico) handle(line string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sinceRxMs = 0 // any line is a sign of life

	c, err := parseCommand(line)
	if err != nil {
		return ackReport{Cmd: nameOr(c.Name), Reason: err.Error()}.String()
	}
	if c.Name == "PING" {
		return ""
	}
	if c.Name == "HELLO" {
		return helloReport{Proto: protoVersion, Firmware: "virtual", Stations: stationsPerPico, Reset: v.reset}.String()
	}

	// Every other command starts with a station number.
	st := int(c.Args[0])
	all := c.Name == "STOP" && st == 0
	if !all && (st < 1 || st > stationsPerPico) {
		return ackReport{Cmd: c.Name, Reason: "range"}.String()
	}
	if reason := v.apply(c, st, all); reason != "" {
		return ackReport{Cmd: c.Name, St: st, Reason: reason}.String()
	}
	return ackReport{OK: true, Cmd: c.Name, St: st}.String()
}

func nameOr(n string) string {
	if n == "" {
		return "?"
	}
	return n
}

// apply executes a parsed command; returns an ERR reason or "".
func (v *vpico) apply(c command, st int, all bool) string {
	if all {
		for _, s := range v.st {
			s.stop()
		}
		return ""
	}
	s := v.st[st-1]
	a := c.Args
	switch c.Name {
	case "CFG":
		s.enabled, s.onMs, s.offMs, s.target = a[1] != 0, a[2]*1000, a[3]*1000, a[4]
		s.haveCfg = true
		s.applyEnabled()
	case "LIM":
		s.lim = limitsFromCmd(c)
		s.haveLim = true
	case "SEED":
		if s.state.Running() {
			return "running"
		}
		s.cycles, s.onTimeMs, s.fault = a[1], a[2]*1000, FaultCode(a[3])
		s.fRec = statusReport{}
		s.configured = true
		s.state = StateStopped
		if s.fault != FaultNone {
			s.state = StateFaulted
		}
		s.applyEnabled()
	case "START":
		return s.start(a[1])
	case "STOP":
		s.stop()
	case "CLEAR":
		if s.state == StateFaulted {
			s.state, s.phaseMs, s.fault = StateStopped, 0, FaultNone
			s.inject = SimNone // in the sim, clearing also "repairs" the motor
		}
	case "SIM":
		if !s.configured || !s.enabled {
			return "disabled"
		}
		s.inject = SimFault(a[1])
	}
	return ""
}

// applyEnabled moves between Disabled and Stopped when "in use" changes.
func (s *vstation) applyEnabled() {
	if !s.configured || !s.haveCfg || !s.haveLim {
		return
	}
	switch {
	case !s.enabled:
		s.state, s.phaseMs = StateDisabled, 0
	case s.state == StateDisabled:
		s.state = StateStopped
		if s.fault != FaultNone {
			s.state = StateFaulted
		}
	}
}

func (s *vstation) start(delayMs int64) string {
	switch s.state {
	case StateDisabled:
		return "disabled"
	case StateFaulted:
		return "faulted"
	case StateOn, StateOff:
		return ""
	}
	if s.target > 0 && s.cycles >= s.target {
		return "target"
	}
	if delayMs > 0 {
		s.state, s.phaseMs = StateOff, s.offMs-delayMs
	} else {
		s.state, s.phaseMs = StateOn, 0
	}
	return ""
}

func (s *vstation) stop() {
	if s.state.Running() {
		s.state, s.phaseMs = StateStopped, 0
	}
}

// step advances the virtual Pico by dtMs of real time.
func (v *vpico) step(dtMs int64) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.sinceRxMs += dtMs
	commsLost := v.sinceRxMs > commsTimeoutMs
	simMs := int64(float64(dtMs) * v.speed)
	for _, s := range v.st {
		if commsLost && s.state.Running() {
			s.trip(FaultCommsLost)
			continue
		}
		s.step(simMs)
	}
}

func (s *vstation) trip(code FaultCode) {
	s.fRec = statusReport{FCycle: s.cycles, FState: s.state, FPhaseMs: max(s.phaseMs, 0),
		FMainMa: toMa(s.mainA), FStartMa: toMa(s.startA)}
	s.fault = code
	s.state, s.phaseMs = StateFaulted, 0
	s.condCode, s.condMs = FaultNone, 0
}

func (s *vstation) step(dtMs int64) {
	if s.state.Running() {
		s.phaseMs += dtMs
	}
	if s.state == StateOn {
		s.onTimeMs += dtMs
	}

	// Plant: what would the CTs read?
	main, start := s.plant()
	dt := float64(dtMs) / 1000
	a := dt / (ctLagS + dt)
	s.mainA = math.Max(s.mainA+(main*(1+0.015*rand.NormFloat64())-s.mainA)*a, 0)
	s.startA = math.Max(s.startA+(start-s.startA)*a, 0)

	// Controller: fault checks (not on Disabled / already Faulted).
	if s.configured && s.state != StateDisabled && s.state != StateFaulted {
		code := checkFault(s.lim, s.state, float64(max(s.phaseMs, 0))/1000, s.mainA, s.startA)
		if code != FaultNone && code == s.condCode {
			s.condMs += dtMs
		} else {
			s.condCode, s.condMs = code, 0
		}
		if code != FaultNone && (tripsImmediately(code) || float64(s.condMs) >= s.lim.TripDelayS*1000) {
			s.trip(code)
			return
		}
	}

	// Controller: cycle timing.
	switch s.state {
	case StateOn:
		if s.phaseMs >= s.onMs {
			s.cycles++
			if s.target > 0 && s.cycles >= s.target {
				s.state, s.phaseMs = StateComplete, 0
			} else {
				s.state, s.phaseMs = StateOff, 0
			}
		}
	case StateOff:
		if s.phaseMs >= s.offMs {
			s.state, s.phaseMs = StateOn, 0
		}
	}
}

// plant returns the true (unfiltered) main and start-winding currents.
func (s *vstation) plant() (main, start float64) {
	if s.state != StateOn {
		if s.inject == SimSSRShorted && s.state != StateDisabled {
			return s.runningA, 0 // motor keeps running with the output off
		}
		return 0, 0
	}
	t := float64(max(s.phaseMs, 0)) / 1000
	main = s.runningA + (inrushPeakA-s.runningA)*math.Exp(-t/inrushTauS)
	if t < startOpensS {
		start = startWindA
	}
	switch s.inject {
	case SimLockedRotor:
		main, start = inrushPeakA*1.5, startWindA
	case SimOverload:
		main *= 1.6
	case SimOpenWinding:
		main, start = 0, 0
	case SimStuckStart:
		start = startWindA
		main += 2
	}
	return main, start
}

// reports returns one S line per station.
func (v *vpico) reports() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]string, 0, stationsPerPico)
	for i, s := range v.st {
		r := s.fRec
		r.St, r.Configured, r.State = i+1, s.configured, s.state
		r.PhaseMs, r.MainMa, r.StartMa = max(s.phaseMs, 0), toMa(s.mainA), toMa(s.startA)
		r.Cycles, r.OnS, r.Fault = s.cycles, s.onTimeMs/1000, s.fault
		out = append(out, r.String())
	}
	return out
}

// serve runs the virtual Pico on one connection until it closes or ctx
// ends: a reader goroutine for commands, and a ticker for the control loop.
// The station state lives in v and survives across connections, like a
// real Pico whose USB cable is pulled and plugged back in.
func (v *vpico) serve(ctx context.Context, conn io.ReadWriteCloser) {
	defer conn.Close()
	var wmu sync.Mutex // one line at a time on the wire
	write := func(line string) error {
		wmu.Lock()
		defer wmu.Unlock()
		_, err := io.WriteString(conn, line+"\n")
		return err
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			if reply := v.handle(sc.Text()); reply != "" {
				if write(reply) != nil {
					return
				}
			}
		}
	}()

	tick := time.NewTicker(vpTickMs * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-tick.C:
			v.step(vpTickMs)
			v.sinceRep += vpTickMs
			if v.sinceRep >= vpReportMs {
				v.sinceRep = 0
				for _, line := range v.reports() {
					if write(line) != nil {
						return
					}
				}
			}
		}
	}
}
