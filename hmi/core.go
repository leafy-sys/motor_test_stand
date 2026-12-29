package main

// core is the Pi side of the stand: it implements Stand on top of one or two
// Pico links (real or virtual). Division of labour (docs/protocol.md):
//
//   - The Picos own timing, trips, outputs and the live counts.
//   - core owns config, profiles, persistence, the fault history and export.
//     It keeps a mirror of each station's last status report and turns
//     state changes in those reports into fault records.
//
// Concurrency: one mutex guards the station records. Link callbacks
// (onConnect/onLine) run on link goroutines; handlers call Stand methods.
// Commands are sent after unlocking: send() never blocks, but keeping I/O
// out of critical sections is a good habit.

import (
	"context"
	"fmt"
	"io"
	"log"
	"sync"
	"time"
)

const (
	maxFaultHistory = 500             // per station, oldest dropped first
	freshFor        = 2 * time.Second // no status for this long → Offline
	reseedEvery     = 2 * time.Second // don't flood an unconfigured station
	startStagger    = time.Second     // StartStations: gap between switch-ons
)

type stationRec struct {
	cfg     StationConfig
	cnt     Counters
	last    *Fault  // last fault (kept after a clear, shown as history)
	faults  []Fault // full history since the last counter reset
	latched bool    // a fault is active and not yet cleared

	live        statusReport // last S line
	seen        time.Time    // when it arrived
	seedPending bool         // SEED sent, waiting for OK/ERR SEED
	lastSeed    time.Time
}

type core struct {
	mu       sync.Mutex
	st       []*stationRec // index = ID-1
	profiles []MotorProfile
	links    [2]*picoLink // [0] = A (1–6), [1] = B (7–12); nil = none
	sim      bool
	dirty    bool

	store   *store
	saveNow chan struct{}
}

func newCore(st *store, sim bool) (*core, error) {
	c := &core{store: st, sim: sim, saveNow: make(chan struct{}, 1)}
	saved := defaultSaved()
	if st != nil {
		loaded, err := st.load()
		if err != nil {
			return nil, err
		}
		if loaded != nil {
			saved = *loaded
		}
	}
	c.profiles = saved.Profiles
	for i := range NumStations {
		ss := savedFor(saved, i+1)
		c.st = append(c.st, &stationRec{
			cfg: ss.Config, cnt: ss.Counters, last: ss.LastFault,
			faults: ss.Faults, latched: ss.Faulted,
		})
	}
	return c, nil
}

// addLink attaches Pico A (idx 0) or B (idx 1). Call before run.
func (c *core) addLink(idx int, where string, dial func(context.Context) (io.ReadWriteCloser, error)) *picoLink {
	l := &picoLink{
		name: string(rune('A' + idx)), offset: idx * stationsPerPico, where: where, dial: dial,
		onConnect: c.onConnect, onLine: c.onLine,
	}
	c.links[idx] = l
	return l
}

// run saves periodically and on request, and once more when ctx ends.
func (c *core) run(ctx context.Context) {
	for _, l := range c.links {
		if l != nil {
			go l.run(ctx)
		}
	}
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			c.save(false)
		case <-c.saveNow:
			c.save(true)
		case <-ctx.Done():
			c.save(true)
			return
		}
	}
}

func (c *core) requestSave() {
	select {
	case c.saveNow <- struct{}{}:
	default:
	}
}

func (c *core) save(force bool) {
	if c.store == nil {
		return
	}
	c.mu.Lock()
	if !c.dirty && !force {
		c.mu.Unlock()
		return
	}
	out := savedState{Version: 1, Profiles: append([]MotorProfile(nil), c.profiles...)}
	for _, r := range c.st {
		out.Stations = append(out.Stations, savedStation{
			Config: r.cfg, Counters: r.cnt, LastFault: copyFault(r.last),
			Faults: append([]Fault(nil), r.faults...), Faulted: r.latched,
		})
	}
	c.dirty = false
	c.mu.Unlock()
	if err := c.store.save(out); err != nil { // file I/O outside the lock
		log.Printf("save: %v", err)
	}
}

func copyFault(f *Fault) *Fault {
	if f == nil {
		return nil
	}
	cp := *f
	return &cp
}

// ---- Link callbacks ----

// onConnect: the Pi is the source of truth for config, so push CFG + LIM
// for all six stations on every (re)connect.
func (c *core) onConnect(l *picoLink) {
	var cmds []command
	c.mu.Lock()
	for i := range stationsPerPico {
		r := c.st[l.offset+i]
		r.seedPending = false // any SEED in flight died with the old connection
		cmds = append(cmds, cmdCFG(i+1, r.cfg), cmdLIM(i+1, c.profileLocked(r.cfg.Profile)))
	}
	c.mu.Unlock()
	sendAll(l, cmds)
}

func sendAll(l *picoLink, cmds []command) {
	for _, cmd := range cmds {
		if err := l.send(cmd); err != nil {
			log.Printf("%v", err)
			return
		}
	}
}

func (c *core) onLine(l *picoLink, line string) {
	rep, err := parseReport(line)
	if err != nil {
		log.Printf("pico %s: bad line %q: %v", l.name, line, err)
		return
	}
	switch r := rep.(type) {
	case helloReport:
		log.Printf("pico %s: %s", l.name, line)
		if r.Proto != protoVersion || r.Stations != stationsPerPico {
			log.Printf("pico %s: WARNING protocol %d / %d stations, expected %d / %d",
				l.name, r.Proto, r.Stations, protoVersion, stationsPerPico)
		}
	case ackReport:
		if r.Cmd == "SEED" && r.St >= 1 && r.St <= stationsPerPico {
			c.mu.Lock()
			c.st[l.offset+r.St-1].seedPending = false
			c.mu.Unlock()
		}
		if !r.OK {
			log.Printf("pico %s: %s", l.name, line)
		}
	case statusReport:
		c.onStatus(l, r)
	}
}

func (c *core) onStatus(l *picoLink, r statusReport) {
	now := time.Now()
	id := l.offset + r.St
	var cmds []command

	c.mu.Lock()
	rec := c.st[id-1]
	prev := rec.live
	rec.live, rec.seen = r, now

	// A station that was running comes back unconfigured: its Pico reset
	// mid-test. The output is off (a reset does that), but the test stopped
	// without anyone pressing Stop, so latch a fault the operator will see.
	// SEED below then hands the fault to the Pico, so Start is refused until
	// it is cleared.
	if !r.Configured && prev.Configured && prev.State.Running() && !rec.latched {
		f := Fault{Code: FaultPicoReset, At: now, Cycle: rec.cnt.Cycles, State: prev.State,
			PhaseS: float64(prev.PhaseMs) / 1000, MainA: float64(prev.MainMa) / 1000,
			StartA: float64(prev.StartMa) / 1000}
		rec.last, rec.latched = &f, true
		rec.faults = append(rec.faults, f)
		if len(rec.faults) > maxFaultHistory {
			rec.faults = rec.faults[len(rec.faults)-maxFaultHistory:]
		}
		c.dirty = true
		log.Printf("station %d: Pico %s reset while running", id, l.name)
		c.requestSave()
		rec.lastSeed = time.Time{} // seed now, not after reseedEvery
	}

	switch {
	case rec.seedPending:
		// Reports already in flight still carry the old counters; wait for
		// "OK SEED", which arrives in order after the SEED took effect.
	case !r.Configured:
		// The Pico booted (or reset): give it its counters and any latched
		// fault back. CFG/LIM first, in case it missed them.
		if now.Sub(rec.lastSeed) > reseedEvery {
			rec.lastSeed, rec.seedPending = now, true
			code := FaultNone
			if rec.latched && rec.last != nil {
				code = rec.last.Code
			}
			cmds = []command{cmdCFG(r.St, rec.cfg), cmdLIM(r.St, c.profileLocked(rec.cfg.Profile)),
				cmdSEED(r.St, rec.cnt, code)}
			log.Printf("station %d: seeding Pico %s (cycles %d, fault %d)", id, l.name, rec.cnt.Cycles, code)
		}
	default:
		// Configured: the Pico's counts are the truth.
		if r.Cycles != rec.cnt.Cycles || float64(r.OnS) != rec.cnt.OnSeconds {
			rec.cnt = Counters{Cycles: r.Cycles, OnSeconds: float64(r.OnS)}
			c.dirty = true
		}
		switch {
		case r.State == StateFaulted && !rec.latched:
			f := Fault{Code: r.Fault, At: now, Cycle: r.FCycle, State: r.FState,
				PhaseS: float64(r.FPhaseMs) / 1000, MainA: float64(r.FMainMa) / 1000,
				StartA: float64(r.FStartMa) / 1000}
			rec.last, rec.latched = &f, true
			rec.faults = append(rec.faults, f)
			if len(rec.faults) > maxFaultHistory {
				rec.faults = rec.faults[len(rec.faults)-maxFaultHistory:]
			}
			c.dirty = true
			log.Printf("station %d tripped: %v (main %.2f A, start %.2f A)", id, f.Code, f.MainA, f.StartA)
			c.requestSave()
		case r.State != StateFaulted && rec.latched:
			rec.latched = false // cleared (by us, or Pico reset without seed)
			c.dirty = true
			c.requestSave()
		}
	}
	c.mu.Unlock()
	sendAll(l, cmds)
}

// ---- Helpers ----

func (c *core) profileLocked(name string) MotorProfile {
	for _, p := range c.profiles {
		if p.Name == name {
			return p
		}
	}
	return c.profiles[0]
}

// linkFor returns the link and the Pico-local station number for id.
func (c *core) linkFor(id int) (*picoLink, int) {
	return c.links[(id-1)/stationsPerPico], (id-1)%stationsPerPico + 1
}

// stateLocked is the state shown to the operator. Config wins for
// "not in use"; no fresh report from a configured Pico means Offline.
func (c *core) stateLocked(id int) State {
	r := c.st[id-1]
	l, _ := c.linkFor(id)
	switch {
	case !r.cfg.Enabled:
		return StateDisabled
	case l == nil || !r.live.Configured || time.Since(r.seen) > freshFor:
		return StateOffline
	}
	return r.live.State
}

func (c *core) viewLocked(id int) StationView {
	r := c.st[id-1]
	v := StationView{Config: r.cfg, Counters: r.cnt, State: c.stateLocked(id), Fault: copyFault(r.last)}
	if v.State != StateOffline && v.State != StateDisabled {
		v.PhaseS = float64(r.live.PhaseMs) / 1000
		v.MainA = float64(r.live.MainMa) / 1000
		v.StartA = float64(r.live.StartMa) / 1000
	}
	return v
}

func validID(id int) error {
	if id < 1 || id > NumStations {
		return ErrNoStation
	}
	return nil
}

// send sends one command to the station's Pico.
func (c *core) send(id int, mk func(st int) command) error {
	l, st := c.linkFor(id)
	if l == nil {
		return ErrOffline
	}
	return l.send(mk(st))
}

// waitFor polls until the station's state satisfies ok, up to 600 ms, so a
// button press answers with the new state instead of the old one.
func (c *core) waitFor(id int, ok func(State) bool) {
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		s := c.stateLocked(id)
		c.mu.Unlock()
		if ok(s) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ---- Stand interface ----

func (c *core) Simulated() bool { return c.sim }

func (c *core) Stations() []StationView {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]StationView, NumStations)
	for i := range out {
		out[i] = c.viewLocked(i + 1)
	}
	return out
}

func (c *core) Station(id int) (StationView, error) {
	if err := validID(id); err != nil {
		return StationView{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.viewLocked(id), nil
}

func (c *core) FaultLog(id int) []Fault {
	if validID(id) != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Fault(nil), c.st[id-1].faults...)
}

func (c *core) Profiles() []MotorProfile {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]MotorProfile(nil), c.profiles...)
}

func (c *core) Links() []LinkInfo {
	var out []LinkInfo
	for _, l := range c.links {
		if l != nil {
			out = append(out, l.info())
		}
	}
	return out
}

// startableLocked says whether a Start makes sense, as an error.
func (c *core) startableLocked(id int) error {
	switch c.stateLocked(id) {
	case StateOffline:
		return ErrOffline
	case StateDisabled:
		return ErrDisabled
	case StateFaulted:
		return ErrFaulted
	case StateOn, StateOff:
		return errAlreadyRunning
	}
	r := c.st[id-1]
	if r.cfg.TargetCycles > 0 && r.cnt.Cycles >= r.cfg.TargetCycles {
		return ErrTargetReached
	}
	return nil
}

func (c *core) Start(id int) error {
	if err := validID(id); err != nil {
		return err
	}
	c.mu.Lock()
	err := c.startableLocked(id)
	c.mu.Unlock()
	if err == errAlreadyRunning {
		return nil
	}
	if err != nil {
		return err
	}
	if err := c.send(id, func(st int) command { return cmdSTART(st, 0) }); err != nil {
		return err
	}
	c.waitFor(id, State.Running)
	return nil
}

// StartStations starts the given stations that can start, one second
// apart, so their inrush currents don't coincide. The Pi computes the
// delays, so the stagger works across both Picos. Returns how many started.
func (c *core) StartStations(ids []int) int {
	type job struct{ id, n int }
	var jobs []job
	c.mu.Lock()
	for _, id := range ids {
		if validID(id) == nil && c.startableLocked(id) == nil {
			jobs = append(jobs, job{id, len(jobs)})
		}
	}
	c.mu.Unlock()
	started := 0
	for _, j := range jobs {
		delay := int64(j.n) * startStagger.Milliseconds()
		if c.send(j.id, func(st int) command { return cmdSTART(st, delay) }) == nil {
			started++
		}
	}
	return started
}

func (c *core) Stop(id int) error {
	if err := validID(id); err != nil {
		return err
	}
	if err := c.send(id, cmdSTOP); err != nil {
		return err
	}
	c.waitFor(id, func(s State) bool { return !s.Running() })
	return nil
}

func (c *core) StopAll() {
	for _, l := range c.links {
		if l != nil {
			if err := l.send(cmdSTOP(0)); err != nil {
				log.Printf("stop all: %v", err)
			}
		}
	}
}

func (c *core) ClearFault(id int) error {
	if err := validID(id); err != nil {
		return err
	}
	if err := c.send(id, cmdCLEAR); err != nil {
		return err
	}
	c.waitFor(id, func(s State) bool { return s != StateFaulted })
	return nil
}

// ResetCounters zeroes cycles, on-time and the fault history (a new motor
// was installed). Only when the station is stopped and its Pico is online:
// otherwise the Pico would later report its old counts and undo the reset.
func (c *core) ResetCounters(id int) error {
	if err := validID(id); err != nil {
		return err
	}
	c.mu.Lock()
	r := c.st[id-1]
	live := r.live.Configured && time.Since(r.seen) < freshFor
	switch {
	case !live:
		c.mu.Unlock()
		return ErrOffline
	case r.live.State.Running():
		c.mu.Unlock()
		return ErrRunning
	case r.live.State == StateFaulted:
		c.mu.Unlock()
		return ErrFaulted
	}
	r.cnt, r.last, r.faults, r.latched = Counters{}, nil, nil, false
	r.seedPending = true
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()
	return c.send(id, func(st int) command { return cmdSEED(st, Counters{}, FaultNone) })
}

// UpdateConfig applies new settings. On/off times, label and target can
// change while running. "In use" and the profile need the station stopped.
func (c *core) UpdateConfig(cfg StationConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := validID(cfg.ID); err != nil {
		return err
	}
	c.mu.Lock()
	r := c.st[cfg.ID-1]
	found := false
	for _, p := range c.profiles {
		found = found || p.Name == cfg.Profile
	}
	if !found {
		c.mu.Unlock()
		return ErrNoProfile
	}
	if c.stateLocked(cfg.ID).Running() && (cfg.Enabled != r.cfg.Enabled || cfg.Profile != r.cfg.Profile) {
		c.mu.Unlock()
		return fmt.Errorf("%w to change 'in use' or the motor profile", ErrRunning)
	}
	r.cfg = cfg
	lim := c.profileLocked(cfg.Profile)
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()

	l, st := c.linkFor(cfg.ID)
	if l != nil {
		sendAll(l, []command{cmdCFG(st, cfg), cmdLIM(st, lim)})
	}
	return nil
}

func (c *core) SaveProfile(p MotorProfile, isNew bool) error {
	if err := p.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	idx := -1
	for i := range c.profiles {
		if c.profiles[i].Name == p.Name {
			idx = i
		}
	}
	switch {
	case isNew && idx >= 0:
		c.mu.Unlock()
		return ErrProfileExists
	case !isNew && idx < 0:
		c.mu.Unlock()
		return ErrNoProfile
	case isNew:
		c.profiles = append(c.profiles, p)
	default:
		c.profiles[idx] = p
	}
	// Push the new limits to every station using this profile (takes
	// effect at once, even mid-run: that's how thresholds get tuned).
	var users []int
	for i, r := range c.st {
		if r.cfg.Profile == p.Name {
			users = append(users, i+1)
		}
	}
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()
	for _, id := range users {
		c.send(id, func(st int) command { return cmdLIM(st, p) })
	}
	return nil
}

func (c *core) Inject(id int, kind SimFault) error {
	if !c.sim {
		return fmt.Errorf("fault injection is only available in simulation")
	}
	if err := validID(id); err != nil {
		return err
	}
	return c.send(id, func(st int) command { return cmdSIM(st, kind) })
}
