package main

// The data model (M2). Three kinds of data, kept apart on purpose:
//
//   - Config: what the operator sets (on/off times, which profile). Persisted.
//   - Counters: what the test has accumulated (cycles, on-time). Persisted;
//     this is the point of an endurance test, so it must survive restarts.
//   - Runtime state: what is happening right now (state, phase, currents).
//     NOT persisted. After a restart every station comes up Stopped, which is
//     the safe default (nobody expects a motor to start by itself).
//
// Durations are stored as plain seconds (float64 / int) rather than
// time.Duration, because they show up in HTML forms and in the JSON file,
// where "2.5" reads better than 2500000000 nanoseconds.

import "time"

// NumStations is the stand's maximum. Which ones are in use is per-station
// config (Enabled), so going from 8 to 12 motors needs no code change.
const NumStations = 12

// MotorProfile holds the trip thresholds for one motor model. Stations refer
// to a profile by name, so changing a threshold updates every station that
// uses it. The name is the key and can't be changed after creation.
//
// The defaults are placeholders until baseline runs give real numbers
// (mean ± kσ per motor model).
type MotorProfile struct {
	Name string `json:"name"`

	// Inrush: the first InrushWindowS seconds after switching ON. The main
	// current may be high here, up to MaxInrushA.
	InrushWindowS float64 `json:"inrush_window_s"`
	MaxInrushA    float64 `json:"max_inrush_a"`

	// Running: after the inrush window, main current must stay between
	// MinRunningA (below = no current: open winding, thermal protector,
	// SSR failed open) and MaxRunningA (above = overload, locked rotor).
	MinRunningA float64 `json:"min_running_a"`
	MaxRunningA float64 `json:"max_running_a"`

	// Start winding: the centrifugal switch must open within
	// StartSwitchWindowS. After that, start-winding current above
	// MaxStartRunningA means the switch is stuck closed.
	StartSwitchWindowS float64 `json:"start_switch_window_s"`
	MaxStartRunningA   float64 `json:"max_start_running_a"`

	// Off: any current above MaxOffA while the station is not ON means the
	// SSR has failed shorted (the motor runs and we can't stop it).
	MaxOffA float64 `json:"max_off_a"`

	// TripDelayS: a running/off condition must last this long before it
	// trips, so one noisy sample doesn't stop a test. Inrush trips at once.
	TripDelayS float64 `json:"trip_delay_s"`
}

// defaultProfile is a starting point for the 1/3 HP, 5.4 A dryer motors.
// Placeholder numbers: replace with values from baseline runs.
func defaultProfile() MotorProfile {
	return MotorProfile{
		Name:               "Dryer 1/3 HP (default)",
		InrushWindowS:      2.0,
		MaxInrushA:         30,
		MinRunningA:        2.0,
		MaxRunningA:        7.5,
		StartSwitchWindowS: 1.5,
		MaxStartRunningA:   1.0,
		MaxOffA:            0.5,
		TripDelayS:         0.3,
	}
}

// StationConfig is what the operator sets for one station.
type StationConfig struct {
	ID           int    `json:"id"`      // 1..NumStations
	Enabled      bool   `json:"enabled"` // a motor is installed and in the test
	Label        string `json:"label"`   // free text, e.g. motor serial number
	Profile      string `json:"profile"` // MotorProfile.Name
	OnTimeS      int    `json:"on_time_s"`
	OffTimeS     int    `json:"off_time_s"`
	TargetCycles int64  `json:"target_cycles"` // 0 = run until stopped
}

// Counters is what a station has accumulated. Reset only on purpose
// (new motor installed), never by a restart.
type Counters struct {
	Cycles    int64   `json:"cycles"`     // completed ON periods
	OnSeconds float64 `json:"on_seconds"` // total time the motor was ON
}

// State is the station state machine. The Go "enum" pattern: a named int
// type, constants via iota, and a String method.
//
//	Stopped --Start--> On --on time up--> Off --off time up--> On ...
//	   ^                |                  |
//	   |               trip               trip
//	   |                v                  v
//	   +--ClearFault-- Faulted <-----------+
//
// Stop goes from On/Off back to Stopped. Reaching TargetCycles goes to
// Complete. Disabled stations sit in Disabled and ignore commands.
type State int

const (
	StateDisabled State = iota
	StateStopped
	StateOn
	StateOff
	StateFaulted
	StateComplete
	// StateOffline exists only on the Pi: the Pico for this station isn't
	// talking. Never sent over the wire. Values 0–5 match docs/protocol.md.
	StateOffline
)

func (s State) String() string {
	switch s {
	case StateDisabled:
		return "Not in use"
	case StateStopped:
		return "Stopped"
	case StateOn:
		return "ON"
	case StateOff:
		return "OFF"
	case StateFaulted:
		return "FAULT"
	case StateComplete:
		return "Complete"
	case StateOffline:
		return "Offline"
	}
	return "?"
}

// Running is true while the station is cycling (ON or the OFF pause).
func (s State) Running() bool { return s == StateOn || s == StateOff }

// Small helpers so templates can ask {{if .State.Faulted}} instead of
// comparing against magic numbers.
func (s State) Disabled() bool { return s == StateDisabled }
func (s State) Stopped() bool  { return s == StateStopped }
func (s State) Faulted() bool  { return s == StateFaulted }
func (s State) Offline() bool  { return s == StateOffline }

// CSSClass is used by the templates to colour tiles. Keeping it next to
// the enum means a new state can't be forgotten in the template.
func (s State) CSSClass() string {
	switch s {
	case StateOn:
		return "st-on"
	case StateOff:
		return "st-off"
	case StateFaulted:
		return "st-fault"
	case StateComplete:
		return "st-complete"
	case StateDisabled:
		return "st-disabled"
	case StateOffline:
		return "st-offline"
	}
	return "st-stopped"
}

// FaultCode says which check tripped. Matches the fault table in CLAUDE.md.
type FaultCode int

const (
	FaultNone             FaultCode = iota
	FaultInrushHigh                 // main current above MaxInrushA during inrush
	FaultRunningHigh                // main current above MaxRunningA (overload / locked rotor)
	FaultNoCurrent                  // main current below MinRunningA while ON
	FaultStartSwitchStuck           // start-winding current after the switch should have opened
	FaultCurrentWhileOff            // current while not ON (SSR shorted)
	FaultCommsLost                  // the Pico heard nothing from the Pi for 5 s
	FaultSensor                     // ADC read failed while running
	// FaultPicoReset: the Pico rebooted (watchdog, power, cable) while the
	// station was running. Raised by the Pi, which sees a running station
	// come back unconfigured; sent to the Pico only inside SEED.
	FaultPicoReset
)

func (f FaultCode) String() string {
	switch f {
	case FaultNone:
		return "None"
	case FaultInrushHigh:
		return "Inrush too high"
	case FaultRunningHigh:
		return "Running current too high"
	case FaultNoCurrent:
		return "No current while ON"
	case FaultStartSwitchStuck:
		return "Start switch stuck closed"
	case FaultCurrentWhileOff:
		return "Current while OFF (SSR shorted?)"
	case FaultCommsLost:
		return "Comms lost"
	case FaultSensor:
		return "Sensor (ADC) error"
	case FaultPicoReset:
		return "Controller reset while running"
	}
	return "Unknown fault"
}

// Hint is a short "what to check" line for the operator.
func (f FaultCode) Hint() string {
	switch f {
	case FaultInrushHigh:
		return "Check for a locked rotor, side-load too high, or a wrong profile."
	case FaultRunningHigh:
		return "Overload: check side-load, bearings, or a locked rotor."
	case FaultNoCurrent:
		return "Thermal protector open, open winding, SSR failed open, or wiring."
	case FaultStartSwitchStuck:
		return "Centrifugal switch didn't open: motor not reaching speed, or switch welded."
	case FaultCurrentWhileOff:
		return "Current with the output off: SSR likely failed shorted. Isolate the station."
	case FaultCommsLost:
		return "The Pico stopped hearing from the Pi and stopped the station. Check the USB cable and that the HMI is running."
	case FaultSensor:
		return "The Pico couldn't read the current sensors. Check the I2C wiring and the ADS1115 boards."
	case FaultPicoReset:
		return "The station controller restarted mid-test (power, USB cable, or a firmware watchdog reset). Check the USB cable and the Pi's log, then clear and restart."
	}
	return ""
}

// Fault is the record kept when a station trips: enough to diagnose later
// (what, when, at which cycle, how far into the phase, what the currents were).
type Fault struct {
	Code   FaultCode `json:"code"`
	At     time.Time `json:"at"`      // Pi clock when the Pi first saw it (the Pico has no clock)
	Cycle  int64     `json:"cycle"`   // cycle count at the time of the trip
	State  State     `json:"state"`   // ON / OFF / Stopped when it tripped
	PhaseS float64   `json:"phase_s"` // seconds into that phase
	MainA  float64   `json:"main_a"`
	StartA float64   `json:"start_a"`
}

// StationView is a read-only snapshot for the web pages: copies, so a
// template can't race with the goroutine that updates the stand.
type StationView struct {
	Config   StationConfig
	Counters Counters
	State    State
	PhaseS   float64   // seconds into the current ON/OFF phase
	MainA    float64   // main-winding (line) current, A
	StartA   float64   // start-winding current, A
	Fault    *Fault    // last fault; nil if none since the last clear
	Test     *TestInfo // the open test (counts filled in live); nil if none
	LastTest *TestInfo // the last ended test, while no new one is set up
}

// Pill is the state badge's text. Stopped means different things with
// tests: Ready (set up, not started), Paused, or no test at all.
func (v StationView) Pill() string {
	if v.State == StateStopped {
		switch {
		case v.Test == nil:
			return "No test"
		case !v.Test.Started():
			return "Ready"
		default:
			return "Paused"
		}
	}
	if v.State == StateComplete && v.Test == nil && v.LastTest != nil {
		return "Complete"
	}
	return v.State.String()
}

func (v StationView) PillClass() string {
	if v.State == StateStopped && v.Test != nil {
		if v.Test.Started() {
			return "st-paused"
		}
		return "st-ready"
	}
	return v.State.CSSClass()
}

// UnitID for the tiles: the open test's, else the last test's.
func (v StationView) UnitID() string {
	switch {
	case v.Test != nil:
		return v.Test.UnitID
	case v.LastTest != nil:
		return v.LastTest.UnitID
	}
	return ""
}

// PhaseLenS is the length of the current phase, for the progress bar.
func (v StationView) PhaseLenS() float64 {
	switch v.State {
	case StateOn:
		return float64(v.Config.OnTimeS)
	case StateOff:
		return float64(v.Config.OffTimeS)
	}
	return 0
}
