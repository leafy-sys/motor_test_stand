package main

// Persistence for config and counters: one JSON file, written atomically.
//
// This is a stopgap until SQLite. It's enough for "the cycle count survives
// a restart". At most saveInterval (10 s) of on-time/cycles is lost on a
// power cut; config changes are saved immediately.
//
// Atomic write: write to a temp file in the same directory, fsync, then
// rename over the old file. rename() is atomic on Linux, so after a power
// cut the file is either the old version or the new one, never half of each.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type savedState struct {
	Version  int            `json:"version"`
	Profiles []MotorProfile `json:"profiles"`
	Stations []savedStation `json:"stations"`
}

type savedStation struct {
	Config    StationConfig `json:"config"`
	Counters  Counters      `json:"counters"`
	LastFault *Fault        `json:"last_fault,omitempty"`
	Faults    []Fault       `json:"faults,omitempty"` // history since the last counter reset
	// Faulted keeps a trip latched across restarts: a reboot must not
	// count as the operator acknowledging the fault.
	Faulted bool `json:"faulted,omitempty"`
}

type store struct {
	path string
}

// load returns nil, nil when the file doesn't exist yet (first run).
func (s *store) load() (*savedState, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st savedState
	if err := json.Unmarshal(b, &st); err != nil {
		// Don't silently start from defaults: that would zero every cycle
		// count. Make the operator look at the file.
		return nil, fmt.Errorf("%s is corrupt (%v); fix or move it aside", s.path, err)
	}
	if len(st.Profiles) == 0 {
		st.Profiles = []MotorProfile{defaultProfile()}
	}
	return &st, nil
}

func (s *store) save(st savedState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stand-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil { // make sure it's on the SD card
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// defaultSaved is the first-run setup: 12 stations, 1–8 in use.
func defaultSaved() savedState {
	p := defaultProfile()
	st := savedState{Version: 1, Profiles: []MotorProfile{p}}
	for i := range NumStations {
		st.Stations = append(st.Stations, savedStation{Config: defaultConfig(i+1, p.Name)})
	}
	return st
}

func defaultConfig(id int, profile string) StationConfig {
	return StationConfig{
		ID: id, Enabled: id <= 8, Profile: profile,
		OnTimeS: 30, OffTimeS: 30,
	}
}

// savedFor finds station id in the saved state, or makes a default one
// (e.g. the file was written by an older version with fewer stations).
func savedFor(st savedState, id int) savedStation {
	for _, s := range st.Stations {
		if s.Config.ID == id {
			return s
		}
	}
	return savedStation{Config: defaultConfig(id, st.Profiles[0].Name)}
}
