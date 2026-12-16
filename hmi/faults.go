package main

// Fault checks as one pure function: inputs in, verdict out, no clock, no
// globals. That makes it easy to unit-test, and it's the spec for the Rust
// version on the Pico (which will own trips in the real system).

// checkFault returns the condition that is violated right now, or FaultNone.
//
// It reports conditions, not trips: the caller decides how long a condition
// must last before tripping (profile.TripDelayS), except for inrush, which
// trips at once (a locked rotor shouldn't be given extra time).
//
//	state   ON / OFF / Stopped / Complete (anything not ON counts as "off")
//	phaseS  seconds since the current phase began
//	mainA   main-winding (line) current
//	startA  start-winding current
func checkFault(p MotorProfile, state State, phaseS, mainA, startA float64) FaultCode {
	if state != StateOn {
		// Output is off: any current means the SSR conducts when it shouldn't.
		if mainA > p.MaxOffA || startA > p.MaxOffA {
			return FaultCurrentWhileOff
		}
		return FaultNone
	}

	if phaseS < p.InrushWindowS {
		if mainA > p.MaxInrushA {
			return FaultInrushHigh
		}
		// Not checking the minimum yet: current may still be rising.
	} else {
		if mainA > p.MaxRunningA {
			return FaultRunningHigh
		}
		if mainA < p.MinRunningA {
			return FaultNoCurrent
		}
	}

	if phaseS >= p.StartSwitchWindowS && startA > p.MaxStartRunningA {
		return FaultStartSwitchStuck
	}
	return FaultNone
}

// tripsImmediately says whether a condition skips the trip delay.
func tripsImmediately(f FaultCode) bool {
	return f == FaultInrushHigh
}
