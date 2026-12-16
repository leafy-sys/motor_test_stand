package main

import "testing"

func TestCommandRoundTrip(t *testing.T) {
	p := defaultProfile()
	cmds := []command{
		{Name: "HELLO"}, {Name: "PING"},
		cmdCFG(3, StationConfig{Enabled: true, OnTimeS: 30, OffTimeS: 45, TargetCycles: 10000}),
		cmdLIM(1, p), cmdSEED(6, Counters{Cycles: 1234, OnSeconds: 99.7}, FaultSensor),
		cmdSTART(2, 3000), cmdSTOP(0), cmdCLEAR(4), cmdSIM(1, SimOverload),
	}
	for _, c := range cmds {
		got, err := parseCommand(c.String())
		if err != nil || got.String() != c.String() {
			t.Errorf("%q: got %q, %v", c.String(), got.String(), err)
		}
	}
	if got := cmdLIM(1, p).String(); got != "LIM 1 2000 30000 2000 7500 1500 1000 500 300" {
		t.Errorf("LIM encoding = %q", got)
	}
	if lp := limitsFromCmd(cmdLIM(1, p)); lp.MaxRunningA != 7.5 || lp.TripDelayS != 0.3 {
		t.Errorf("LIM decode = %+v", lp)
	}
}

func TestParseCommandRejects(t *testing.T) {
	for _, line := range []string{"", "FOO 1", "START 1", "START 1 x", "CFG 1 1 30 30"} {
		if _, err := parseCommand(line); err == nil {
			t.Errorf("%q: expected an error", line)
		}
	}
}

func TestStatusReportRoundTrip(t *testing.T) {
	plain := statusReport{St: 2, Configured: true, State: StateOn, PhaseMs: 1500, MainMa: 5400, StartMa: 0, Cycles: 77, OnS: 3600}
	faulted := statusReport{St: 6, Configured: true, State: StateFaulted, Cycles: 9, OnS: 12, Fault: FaultStartSwitchStuck,
		FCycle: 9, FState: StateOn, FPhaseMs: 1800, FMainMa: 7100, FStartMa: 8400}
	for _, r := range []statusReport{plain, faulted} {
		got, err := parseReport(r.String())
		if err != nil || got.(statusReport) != r {
			t.Errorf("%q: got %+v, %v", r.String(), got, err)
		}
	}
	if s := plain.String(); s != "S 2 1 2 1500 5400 0 77 3600 0" {
		t.Errorf("S encoding = %q", s)
	}
	for _, bad := range []string{"S 7 1 2 0 0 0 0 0 0", "S 1 1 9 0 0 0 0 0 0", "S 1 1 2", "X 1"} {
		if _, err := parseReport(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestAckRoundTrip(t *testing.T) {
	for _, a := range []ackReport{
		{OK: true, Cmd: "SEED", St: 3}, {OK: true, Cmd: "HELLO"},
		{Cmd: "START", St: 2, Reason: "faulted"}, {Cmd: "FOO", Reason: "unknown command"},
	} {
		got, err := parseReport(a.String())
		if err != nil || got.(ackReport) != a {
			t.Errorf("%q: got %+v, %v", a.String(), got, err)
		}
	}
}
