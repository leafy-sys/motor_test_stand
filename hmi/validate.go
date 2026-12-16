package main

import (
	"fmt"
	"strings"
)

// Validation lives on the types, so every path that changes config (web
// form today, maybe a JSON API later) goes through the same rules.

const maxPhaseS = 24 * 60 * 60 // one day; anything longer is surely a typo

func (c StationConfig) Validate() error {
	var problems []string
	if c.OnTimeS < 1 || c.OnTimeS > maxPhaseS {
		problems = append(problems, fmt.Sprintf("on time must be 1–%d s", maxPhaseS))
	}
	if c.OffTimeS < 1 || c.OffTimeS > maxPhaseS {
		problems = append(problems, fmt.Sprintf("off time must be 1–%d s", maxPhaseS))
	}
	if c.TargetCycles < 0 {
		problems = append(problems, "target cycles can't be negative (0 = no limit)")
	}
	if len(c.Label) > 40 {
		problems = append(problems, "label is limited to 40 characters")
	}
	return joinProblems(problems)
}

func (p MotorProfile) Validate() error {
	var problems []string
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 40 {
		problems = append(problems, "name must be 1–40 characters")
	}
	for _, v := range []struct {
		name string
		val  float64
	}{
		{"max inrush", p.MaxInrushA}, {"min running", p.MinRunningA},
		{"max running", p.MaxRunningA}, {"max start-winding", p.MaxStartRunningA},
		{"max off", p.MaxOffA}, {"trip delay", p.TripDelayS},
	} {
		if v.val < 0 {
			problems = append(problems, v.name+" can't be negative")
		}
	}
	if p.MinRunningA >= p.MaxRunningA {
		problems = append(problems, "min running current must be below max running current")
	}
	if p.MaxRunningA > p.MaxInrushA {
		problems = append(problems, "max inrush must be at least max running")
	}
	if p.InrushWindowS <= 0 || p.InrushWindowS > 30 {
		problems = append(problems, "inrush window must be 0–30 s")
	}
	if p.StartSwitchWindowS <= 0 || p.StartSwitchWindowS > 30 {
		problems = append(problems, "start switch window must be 0–30 s")
	}
	if p.TripDelayS > 5 {
		problems = append(problems, "trip delay is limited to 5 s")
	}
	return joinProblems(problems)
}

// joinProblems turns a list of messages into one error (nil if none), so the
// operator sees every problem at once instead of fixing them one by one.
func joinProblems(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(problems, "; "))
}
