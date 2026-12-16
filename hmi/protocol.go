package main

// Codec for the Pico ↔ Pi line protocol (docs/protocol.md). Pure functions:
// strings in, structs out and back. Used by the Pi side (link/core) and by
// the virtual Pico (vpico.go), so both ends share one implementation here
// and the Rust firmware has its own copy (firmware/logic/src/protocol.rs).

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	protoVersion    = 1
	stationsPerPico = 6
)

// ---- Commands (Pi → Pico) ----

// command is a name plus integer arguments. Every command in v1 fits that
// shape, which keeps the parsers on both ends tiny.
type command struct {
	Name string
	Args []int64
}

// cmdArity is how many arguments each command takes.
var cmdArity = map[string]int{
	"HELLO": 0, "PING": 0, "CFG": 5, "LIM": 9, "SEED": 4,
	"START": 2, "STOP": 1, "CLEAR": 1, "SIM": 2,
}

func (c command) String() string {
	var b strings.Builder
	b.WriteString(c.Name)
	for _, a := range c.Args {
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(a, 10))
	}
	return b.String()
}

var errSyntax = errors.New("syntax")

// parseCommand is what a Pico does with a line from the Pi.
func parseCommand(line string) (command, error) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return command{}, errSyntax
	}
	n, ok := cmdArity[f[0]]
	if !ok {
		return command{Name: f[0]}, fmt.Errorf("unknown command")
	}
	if len(f)-1 != n {
		return command{Name: f[0]}, errSyntax
	}
	c := command{Name: f[0], Args: make([]int64, n)}
	for i, s := range f[1:] {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return c, errSyntax
		}
		c.Args[i] = v
	}
	return c, nil
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// ms / mA conversions: the wire carries integers, the Pi works in floats.
func toMs(s float64) int64 { return int64(math.Round(s * 1000)) }
func toMa(a float64) int64 { return int64(math.Round(a * 1000)) }

func cmdCFG(st int, c StationConfig) command {
	return command{"CFG", []int64{int64(st), b2i(c.Enabled), int64(c.OnTimeS), int64(c.OffTimeS), c.TargetCycles}}
}

func cmdLIM(st int, p MotorProfile) command {
	return command{"LIM", []int64{int64(st),
		toMs(p.InrushWindowS), toMa(p.MaxInrushA), toMa(p.MinRunningA), toMa(p.MaxRunningA),
		toMs(p.StartSwitchWindowS), toMa(p.MaxStartRunningA), toMa(p.MaxOffA), toMs(p.TripDelayS)}}
}

func cmdSEED(st int, c Counters, f FaultCode) command {
	return command{"SEED", []int64{int64(st), c.Cycles, int64(c.OnSeconds), int64(f)}}
}

func cmdSTART(st int, delayMs int64) command { return command{"START", []int64{int64(st), delayMs}} }
func cmdSTOP(st int) command                 { return command{"STOP", []int64{int64(st)}} }
func cmdCLEAR(st int) command                { return command{"CLEAR", []int64{int64(st)}} }
func cmdSIM(st int, k SimFault) command      { return command{"SIM", []int64{int64(st), int64(k)}} }

// limitsFromCmd turns a LIM command back into a profile (the virtual Pico
// needs floats for checkFault). Args[0] is the station.
func limitsFromCmd(c command) MotorProfile {
	a := c.Args
	return MotorProfile{
		InrushWindowS: float64(a[1]) / 1000, MaxInrushA: float64(a[2]) / 1000,
		MinRunningA: float64(a[3]) / 1000, MaxRunningA: float64(a[4]) / 1000,
		StartSwitchWindowS: float64(a[5]) / 1000, MaxStartRunningA: float64(a[6]) / 1000,
		MaxOffA: float64(a[7]) / 1000, TripDelayS: float64(a[8]) / 1000,
	}
}

// ---- Reports (Pico → Pi) ----

type helloReport struct {
	Proto    int
	Firmware string
	Stations int
	Reset    string // "power" | "watchdog"
}

func (h helloReport) String() string {
	return fmt.Sprintf("HELLO %d %s %d %s", h.Proto, h.Firmware, h.Stations, h.Reset)
}

// statusReport is one S line: a full snapshot of one station.
type statusReport struct {
	St         int // 1..6, local to the Pico
	Configured bool
	State      State
	PhaseMs    int64
	MainMa     int64
	StartMa    int64
	Cycles     int64
	OnS        int64
	Fault      FaultCode
	// Present only when Fault != 0: the moment of the trip.
	FCycle   int64
	FState   State
	FPhaseMs int64
	FMainMa  int64
	FStartMa int64
}

func (r statusReport) String() string {
	s := fmt.Sprintf("S %d %d %d %d %d %d %d %d %d", r.St, b2i(r.Configured), r.State,
		r.PhaseMs, r.MainMa, r.StartMa, r.Cycles, r.OnS, r.Fault)
	if r.Fault != FaultNone {
		s += fmt.Sprintf(" %d %d %d %d %d", r.FCycle, r.FState, r.FPhaseMs, r.FMainMa, r.FStartMa)
	}
	return s
}

// ackReport is "OK <cmd> [<st>]" or "ERR <cmd> [<st>] <reason>". The
// station number lets the Pi match an answer to the command it sent.
type ackReport struct {
	OK     bool
	Cmd    string
	St     int    // 0 = command had no station
	Reason string // only for ERR
}

func (a ackReport) String() string {
	s := "ERR " + a.Cmd
	if a.OK {
		s = "OK " + a.Cmd
	}
	if a.St > 0 {
		s += " " + strconv.Itoa(a.St)
	}
	if !a.OK {
		s += " " + a.Reason
	}
	return s
}

// parseReport is what the Pi does with a line from a Pico. It returns one
// of helloReport, statusReport or ackReport.
func parseReport(line string) (any, error) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil, errSyntax
	}
	switch f[0] {
	case "HELLO":
		if len(f) != 5 {
			return nil, errSyntax
		}
		proto, err1 := strconv.Atoi(f[1])
		n, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil {
			return nil, errSyntax
		}
		return helloReport{Proto: proto, Firmware: f[2], Stations: n, Reset: f[4]}, nil
	case "OK", "ERR":
		if len(f) < 2 {
			return nil, errSyntax
		}
		a := ackReport{OK: f[0] == "OK", Cmd: f[1]}
		rest := f[2:]
		if len(rest) > 0 {
			if st, err := strconv.Atoi(rest[0]); err == nil {
				a.St, rest = st, rest[1:]
			}
		}
		a.Reason = strings.Join(rest, " ")
		if a.OK && len(rest) > 0 {
			return nil, errSyntax
		}
		return a, nil
	case "S":
		if len(f) != 10 && len(f) != 15 {
			return nil, errSyntax
		}
		v := make([]int64, len(f)-1)
		for i, s := range f[1:] {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return nil, errSyntax
			}
			v[i] = n
		}
		r := statusReport{
			St: int(v[0]), Configured: v[1] != 0, State: State(v[2]), PhaseMs: v[3],
			MainMa: v[4], StartMa: v[5], Cycles: v[6], OnS: v[7], Fault: FaultCode(v[8]),
		}
		if r.St < 1 || r.St > stationsPerPico || r.State < StateDisabled || r.State > StateComplete {
			return nil, errors.New("out of range")
		}
		if len(v) == 14 {
			r.FCycle, r.FState, r.FPhaseMs, r.FMainMa, r.FStartMa = v[9], State(v[10]), v[11], v[12], v[13]
		}
		return r, nil
	}
	return nil, fmt.Errorf("unknown report %q", f[0])
}
