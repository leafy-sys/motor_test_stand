package main

import "errors"

// Stand is everything the web handlers need from "the test stand". core
// implements it on top of Pico links; in simulation the links go to
// virtual Picos, so the handlers can't tell the difference.
type Stand interface {
	Stations() []StationView
	Station(id int) (StationView, error)
	FaultLog(id int) []Fault // oldest first, since the last counter reset
	Profiles() []MotorProfile
	Links() []LinkInfo
	Simulated() bool

	Start(id int) error
	StartStations(ids []int) int // staggered; returns how many started
	Stop(id int) error
	StopAll()
	ClearFault(id int) error
	ResetCounters(id int) error

	UpdateConfig(cfg StationConfig) error
	SaveProfile(p MotorProfile, isNew bool) error
	Inject(id int, kind SimFault) error // simulation only
}

// Errors the handlers show to the operator. Sentinel errors (package-level
// values) let callers test with errors.Is.
var (
	ErrNoStation     = errors.New("no such station")
	ErrDisabled      = errors.New("station is not in use")
	ErrFaulted       = errors.New("station is faulted: clear the fault first")
	ErrRunning       = errors.New("stop the station first")
	ErrNoProfile     = errors.New("no such motor profile")
	ErrProfileExists = errors.New("a profile with that name already exists")
	ErrTargetReached = errors.New("target cycle count reached: raise the target or reset the counters")
	ErrOffline       = errors.New("the Pico for this station is not connected")

	errAlreadyRunning = errors.New("already running") // internal: Start is then a no-op
)
