package main

import (
	"strings"
	"testing"
)

// Table-driven: one row per line of the fault table.
func TestCheckFault(t *testing.T) {
	p := defaultProfile() // inrush window 2 s, start window 1.5 s, run 2.0–7.5 A
	tests := []struct {
		name        string
		state       State
		phaseS      float64
		main, start float64
		want        FaultCode
	}{
		{"normal inrush", StateOn, 0.2, 20, 9, FaultNone},
		{"inrush too high", StateOn, 0.2, 31, 9, FaultInrushHigh},
		{"low current during inrush is fine", StateOn, 0.05, 0.5, 0, FaultNone},
		{"normal running", StateOn, 5, 5.4, 0, FaultNone},
		{"running overload", StateOn, 5, 8, 0, FaultRunningHigh},
		{"no current while on", StateOn, 5, 0.1, 0, FaultNoCurrent},
		{"start switch stuck", StateOn, 1.8, 6, 9, FaultStartSwitchStuck},
		{"start current before window ok", StateOn, 1.0, 8, 9, FaultNone},
		{"off and quiet", StateOff, 3, 0, 0, FaultNone},
		{"current while off", StateOff, 3, 5.4, 0, FaultCurrentWhileOff},
		{"current while stopped", StateStopped, 0, 5.4, 0, FaultCurrentWhileOff},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkFault(p, tc.state, tc.phaseS, tc.main, tc.start); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// vp is a test harness around a virtual Pico: send commands, run time,
// read a station's status. No goroutines, no clock: fully deterministic.
type vp struct {
	t *testing.T
	v *vpico
}

func newVP(t *testing.T) *vp {
	return &vp{t, newVPico(0, 1)}
}

func (h *vp) cmd(line string) string {
	h.t.Helper()
	return h.v.handle(line)
}

// setup configures station st like the Pi would: CFG, LIM, SEED.
func (h *vp) setup(st, onS, offS, target int) {
	h.t.Helper()
	cfg := StationConfig{Enabled: true, OnTimeS: onS, OffTimeS: offS, TargetCycles: int64(target)}
	for _, c := range []command{cmdCFG(st, cfg), cmdLIM(st, defaultProfile()), cmdSEED(st, Counters{}, FaultNone)} {
		if r := h.v.handle(c.String()); !strings.HasPrefix(r, "OK") {
			h.t.Fatalf("%s -> %s", c, r)
		}
	}
}

// run advances s seconds, pinging like the Pi does so comms stay alive.
func (h *vp) run(s float64) {
	for i := range int(s * 1000 / vpTickMs) {
		if i%20 == 0 {
			h.v.handle("PING")
		}
		h.v.step(vpTickMs)
	}
}

func (h *vp) status(st int) statusReport {
	h.t.Helper()
	r, err := parseReport(h.v.reports()[st-1])
	if err != nil {
		h.t.Fatal(err)
	}
	return r.(statusReport)
}

func TestVPicoUnconfiguredIsDisabled(t *testing.T) {
	h := newVP(t)
	r := h.status(1)
	if r.Configured || r.State != StateDisabled {
		t.Errorf("fresh station: %+v, want unconfigured + Disabled", r)
	}
	if got := h.cmd("START 1 0"); got != "ERR START 1 disabled" {
		t.Errorf("start unconfigured: %q", got)
	}
}

func TestVPicoCyclesAndCounts(t *testing.T) {
	h := newVP(t)
	h.setup(1, 5, 5, 0)
	h.cmd("START 1 0")
	h.run(31) // 3 full cycles of 10 s
	r := h.status(1)
	if r.Cycles != 3 || r.State == StateFaulted {
		t.Errorf("cycles %d state %v fault %v, want 3 healthy", r.Cycles, r.State, r.Fault)
	}
	if r.OnS < 14 || r.OnS > 16 {
		t.Errorf("on-time %d s, want ~15", r.OnS)
	}
}

func TestVPicoTargetCompletes(t *testing.T) {
	h := newVP(t)
	h.setup(1, 3, 3, 2)
	h.cmd("START 1 0")
	h.run(30)
	if r := h.status(1); r.State != StateComplete || r.Cycles != 2 {
		t.Errorf("state %v cycles %d, want Complete after 2", r.State, r.Cycles)
	}
	if got := h.cmd("START 1 0"); got != "ERR START 1 target" {
		t.Errorf("restart after target: %q", got)
	}
}

func TestVPicoInjectedFaultsTrip(t *testing.T) {
	for _, tc := range []struct {
		inject SimFault
		want   FaultCode
	}{
		{SimLockedRotor, FaultInrushHigh},
		{SimOverload, FaultRunningHigh},
		{SimOpenWinding, FaultNoCurrent},
		{SimStuckStart, FaultStartSwitchStuck},
	} {
		t.Run(tc.want.String(), func(t *testing.T) {
			h := newVP(t)
			h.setup(1, 30, 30, 0)
			h.cmd(cmdSIM(1, tc.inject).String())
			h.cmd("START 1 0")
			h.run(5)
			r := h.status(1)
			if r.State != StateFaulted || r.Fault != tc.want || r.FState != StateOn {
				t.Fatalf("got %+v, want Faulted with %v during ON", r, tc.want)
			}
			if got := h.cmd("START 1 0"); got != "ERR START 1 faulted" {
				t.Errorf("start while faulted: %q", got)
			}
			h.cmd("CLEAR 1")
			if r := h.status(1); r.State != StateStopped || r.Fault != FaultNone {
				t.Errorf("after clear: %+v", r)
			}
		})
	}
}

func TestVPicoSSRShortedTripsWhenStopped(t *testing.T) {
	h := newVP(t)
	h.setup(2, 30, 30, 0)
	h.cmd(cmdSIM(2, SimSSRShorted).String())
	h.run(2)
	if r := h.status(2); r.State != StateFaulted || r.Fault != FaultCurrentWhileOff {
		t.Fatalf("got %+v, want CurrentWhileOff", r)
	}
}

func TestVPicoCommsTimeoutStopsRunning(t *testing.T) {
	h := newVP(t)
	h.setup(1, 30, 30, 0)
	h.setup(2, 30, 30, 0)
	h.cmd("START 1 0")
	for range 6000 / vpTickMs { // 6 s without a single line from the Pi
		h.v.step(vpTickMs)
	}
	if r := h.status(1); r.State != StateFaulted || r.Fault != FaultCommsLost {
		t.Errorf("running station: %+v, want CommsLost", r)
	}
	if r := h.status(2); r.State != StateStopped {
		t.Errorf("stopped station: %v, want left Stopped", r.State)
	}
}

func TestVPicoStaggeredStart(t *testing.T) {
	h := newVP(t)
	h.setup(1, 30, 30, 0)
	h.setup(2, 30, 30, 0)
	h.cmd("START 1 0")
	h.cmd("START 2 1000")
	if s1, s2 := h.status(1).State, h.status(2).State; s1 != StateOn || s2 != StateOff {
		t.Fatalf("right after start: %v / %v, want ON / OFF", s1, s2)
	}
	h.run(1.1)
	if s := h.status(2).State; s != StateOn {
		t.Errorf("after 1.1 s station 2 is %v, want ON", s)
	}
}

func TestVPicoSeedRestoresLatchedFault(t *testing.T) {
	h := newVP(t)
	cfg := StationConfig{Enabled: true, OnTimeS: 30, OffTimeS: 30}
	h.cmd(cmdCFG(1, cfg).String())
	h.cmd(cmdLIM(1, defaultProfile()).String())
	h.cmd(cmdSEED(1, Counters{Cycles: 500, OnSeconds: 15000}, FaultNoCurrent).String())
	r := h.status(1)
	if r.State != StateFaulted || r.Fault != FaultNoCurrent || r.Cycles != 500 || r.OnS != 15000 {
		t.Errorf("after seed: %+v", r)
	}
}
