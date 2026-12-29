package main

// core is the Pi side of the stand: it implements Stand on top of one or two
// Pico links (real or virtual). Division of labour (docs/protocol.md):
//
//   - The Picos own timing, trips, outputs and the live counts.
//   - core owns config, profiles, persistence, the fault history and the
//     test records. It keeps a mirror of each station's last status report
//     and turns changes in those reports into fault records, test timeline
//     events and per-cycle data (history.go).
//
// Tests: a station runs a test only after one is set up (NewTest), which
// gives it a test ID and starts its counts from zero. Pause/Resume are the
// Pico's STOP/START and keep the test open. A test ends when someone ends
// it (EndTest, with a reason) or when it reaches its target (Completed).
// A fault leaves it open: a person decides whether the unit failed.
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
	"strings"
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
	test     *TestInfo // the open test, nil if none
	lastTest *TestInfo // the most recent ended test (shown until a new one)
	acc      cycleAcc  // currents seen during the current ON period
	cfg      StationConfig
	cnt      Counters
	last     *Fault  // last fault (kept after a clear, shown as history)
	faults   []Fault // full history since the last counter reset
	latched  bool    // a fault is active and not yet cleared

	live        statusReport // last S line
	seen        time.Time    // when it arrived
	seedPending bool         // SEED sent, waiting for OK/ERR SEED
	lastSeed    time.Time
}

type core struct {
	// testMu serializes NewTest/EndTest/UpdateTest, which each touch both
	// the database and the station record. Always taken before mu.
	testMu   sync.Mutex
	hist     *history
	mu       sync.Mutex
	st       []*stationRec // index = ID-1
	profiles []MotorProfile
	links    [2]*picoLink // [0] = A (1–6), [1] = B (7–12); nil = none
	sim      bool
	dirty    bool

	store   *store
	saveNow chan struct{}
}

// newCore loads the live state from st and the tests from hist. A nil
// hist gets an in-memory database (tests only: nothing is kept).
func newCore(st *store, hist *history, sim bool) (*core, error) {
	if hist == nil {
		h, err := openHistory(":memory:")
		if err != nil {
			return nil, err
		}
		hist = h
	}
	c := &core{store: st, hist: hist, sim: sim, saveNow: make(chan struct{}, 1)}
	saved := defaultSaved()
	fromBeforeTests := false
	if st != nil {
		loaded, err := st.load()
		if err != nil {
			return nil, err
		}
		if loaded != nil {
			saved = *loaded
			fromBeforeTests = loaded.Version < 2
		}
	}
	c.profiles = saved.Profiles
	for i := range NumStations {
		ss := savedFor(saved, i+1)
		rec := &stationRec{
			cfg: ss.Config, cnt: ss.Counters, last: ss.LastFault,
			faults: ss.Faults, latched: ss.Faulted,
		}
		if ss.ActiveTest != 0 {
			if t, err := hist.test(ss.ActiveTest); err != nil || !t.Active() {
				log.Printf("station %d: active test %d not found in the history database (%v): no test", i+1, ss.ActiveTest, err)
			} else {
				rec.test = &t
			}
		}
		if rec.test == nil {
			if t, ok := hist.lastTestOn(i + 1); ok && !t.Active() {
				rec.lastTest = &t
			}
		}
		c.st = append(c.st, rec)
	}
	if fromBeforeTests {
		c.importOldCounts()
	}
	return c, nil
}

// importOldCounts runs once, when a stand.json from before test records is
// loaded: a station with cycles on it gets a test, so its counts and
// faults end up in the history and keep counting, instead of being lost.
func (c *core) importOldCounts() {
	now := time.Now()
	for i, r := range c.st {
		if r.test != nil || r.cnt.Cycles == 0 {
			continue
		}
		unit := r.cfg.Label
		if unit == "" {
			unit = fmt.Sprintf("Station %d", i+1)
		}
		f := TestFields{Engineer: "(not recorded)", Technician: "(not recorded)", TRNumber: "(not recorded)",
			UnitID: unit, Notes: "Created automatically when test records were added to the HMI. The counts and faults are from before then; the setup fields were not recorded."}
		t, err := c.hist.createTest(i+1, f, r.cfg, c.profileLocked(r.cfg.Profile), now)
		if err != nil {
			log.Printf("station %d: import old counts: %v", i+1, err)
			continue
		}
		c.hist.markStarted(t.ID, now)
		c.hist.updateProgress(t.ID, r.cnt)
		for _, f := range r.faults {
			c.hist.addFault(t.ID, f)
		}
		t, _ = c.hist.test(t.ID)
		r.test = &t
		c.dirty = true
		log.Printf("station %d: old counts (%d cycles) imported as test %s", i+1, r.cnt.Cycles, t.Code)
	}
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
	out := savedState{Version: 2, Profiles: append([]MotorProfile(nil), c.profiles...)}
	type progress struct {
		id  int64
		cnt Counters
	}
	var prog []progress
	for _, r := range c.st {
		ss := savedStation{
			Config: r.cfg, Counters: r.cnt, LastFault: copyFault(r.last),
			Faults: append([]Fault(nil), r.faults...), Faulted: r.latched,
		}
		if r.test != nil {
			ss.ActiveTest = r.test.ID
			prog = append(prog, progress{r.test.ID, r.cnt})
		}
		out.Stations = append(out.Stations, ss)
	}
	c.dirty = false
	c.mu.Unlock()
	if err := c.store.save(out); err != nil { // file I/O outside the lock
		log.Printf("save: %v", err)
	}
	for _, p := range prog {
		if err := c.hist.updateProgress(p.id, p.cnt); err != nil {
			log.Printf("save test progress: %v", err)
		}
	}
}

// dbOp is a history write collected under c.mu and run after unlocking.
type dbOp func() error

func runOps(ops []dbOp) {
	for _, op := range ops {
		if err := op(); err != nil {
			log.Printf("history: %v", err)
		}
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
	var ops []dbOp

	c.mu.Lock()
	rec := c.st[id-1]
	prev := rec.live
	rec.live, rec.seen = r, now

	// A station that was running comes back unconfigured: its Pico reset
	// mid-test. The output is off (a reset does that), but the test stopped
	// without anyone pressing Pause, so latch a fault the operator will see.
	// SEED below then hands the fault to the Pico, so Start is refused until
	// it is cleared.
	if !r.Configured && prev.Configured && prev.State.Running() && !rec.latched {
		f := Fault{Code: FaultPicoReset, At: now, Cycle: rec.cnt.Cycles, State: prev.State,
			PhaseS: float64(prev.PhaseMs) / 1000, MainA: float64(prev.MainMa) / 1000,
			StartA: float64(prev.StartMa) / 1000}
		ops = append(ops, c.recordFaultLocked(rec, f)...)
		log.Printf("station %d: Pico %s reset while running", id, l.name)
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
		if rec.test != nil {
			ops = append(ops, c.followTestLocked(rec, prev, r, now)...)
		}
		if r.Cycles != rec.cnt.Cycles || float64(r.OnS) != rec.cnt.OnSeconds {
			rec.cnt = Counters{Cycles: r.Cycles, OnSeconds: float64(r.OnS)}
			c.dirty = true
		}
		switch {
		case r.State == StateFaulted && !rec.latched:
			f := Fault{Code: r.Fault, At: now, Cycle: r.FCycle, State: r.FState,
				PhaseS: float64(r.FPhaseMs) / 1000, MainA: float64(r.FMainMa) / 1000,
				StartA: float64(r.FStartMa) / 1000}
			ops = append(ops, c.recordFaultLocked(rec, f)...)
			log.Printf("station %d tripped: %v (main %.2f A, start %.2f A)", id, f.Code, f.MainA, f.StartA)
		case r.State != StateFaulted && rec.latched:
			rec.latched = false // cleared (by us, or Pico reset without seed)
			c.dirty = true
			c.requestSave()
			if rec.test != nil {
				tid := rec.test.ID
				ops = append(ops, func() error { return c.hist.addEvent(tid, now, "cleared", "Fault cleared") })
			}
		}
		// Target reached: the Pico stops by itself (Complete); the test
		// ends as Completed. Counts stay on the tiles until the next test.
		if r.State == StateComplete && rec.test != nil {
			t, cnt := *rec.test, rec.cnt
			ops = append(ops, func() error { return c.hist.endTest(t.ID, now, EndCompleted, cnt, "target reached") })
			t.EndedAt, t.EndReason, t.Cycles, t.OnSeconds = now, EndCompleted, cnt.Cycles, cnt.OnSeconds
			rec.test, rec.lastTest = nil, &t
			c.dirty = true
			c.requestSave()
			log.Printf("station %d: test %s completed (%d cycles)", id, t.Code, cnt.Cycles)
		}
	}
	c.mu.Unlock()
	sendAll(l, cmds)
	runOps(ops)
}

// recordFaultLocked latches a fault, keeps it in the station's list and,
// if a test is open, in the test's history.
func (c *core) recordFaultLocked(rec *stationRec, f Fault) []dbOp {
	rec.last, rec.latched = &f, true
	rec.faults = append(rec.faults, f)
	if len(rec.faults) > maxFaultHistory {
		rec.faults = rec.faults[len(rec.faults)-maxFaultHistory:]
	}
	c.dirty = true
	c.requestSave()
	if rec.test == nil {
		return nil
	}
	rec.test.Faults++
	rec.test.LastFault = f.Code
	tid := rec.test.ID
	return []dbOp{func() error { return c.hist.addFault(tid, f) }}
}

// followTestLocked turns one status report into test history: the first
// start, pauses and resumes, and a cycle record when an ON period ends.
// Runs before rec.cnt is updated from r, so rec.cnt is the previous count.
func (c *core) followTestLocked(rec *stationRec, prev, r statusReport, now time.Time) []dbOp {
	var ops []dbOp
	t := rec.test
	tid := t.ID

	// Currents during the ON period. A new ON period (or a phase timer that
	// went backwards) starts a fresh accumulator.
	if r.State == StateOn {
		if prev.State != StateOn || r.PhaseMs < prev.PhaseMs {
			rec.acc = cycleAcc{}
		}
		rec.acc.add(c.profileLocked(rec.cfg.Profile), r.PhaseMs, r.MainMa, r.StartMa)
	}
	// One more completed cycle: store what was seen during it. A jump of
	// more than one (a SEED, a missed report) isn't attributable: skip.
	if r.Cycles == rec.cnt.Cycles+1 && rec.acc.reports > 0 {
		cr := rec.acc.record(r.Cycles, now, float64(rec.cfg.OnTimeS))
		ops = append(ops, func() error { return c.hist.addCycle(tid, cr) })
	}
	if r.Cycles != rec.cnt.Cycles {
		rec.acc = cycleAcc{}
		if r.State == StateOn { // the report that ends one cycle may begin the next
			rec.acc.add(c.profileLocked(rec.cfg.Profile), r.PhaseMs, r.MainMa, r.StartMa)
		}
	}

	// Start / pause / resume. prev must be a real report: right after the
	// Pi starts, prev is empty and a running station isn't "resumed".
	running, wasRunning := r.State.Running(), prev.Configured && prev.State.Running()
	switch {
	case running && !t.Started():
		t.StartedAt = now
		ops = append(ops, func() error {
			if err := c.hist.markStarted(tid, now); err != nil {
				return err
			}
			return c.hist.addEvent(tid, now, "started", "Started")
		})
	case running && prev.Configured && !wasRunning:
		ops = append(ops, func() error { return c.hist.addEvent(tid, now, "resumed", "Resumed") })
	case wasRunning && r.State == StateStopped:
		n := r.Cycles
		ops = append(ops, func() error {
			return c.hist.addEvent(tid, now, "paused", "Paused at cycle "+thousands(n))
		})
	}
	return ops
}

// cycleAcc collects the currents of one ON period from the status reports.
type cycleAcc struct {
	reports          int // all reports during ON
	n                int // reports after the inrush window
	sum, min, max    float64
	inrush, startMax float64
}

func (a *cycleAcc) add(p MotorProfile, phaseMs, mainMa, startMa int64) {
	phase, main, start := float64(phaseMs)/1000, float64(mainMa)/1000, float64(startMa)/1000
	a.reports++
	if phase < p.InrushWindowS {
		a.inrush = max(a.inrush, main)
	} else {
		if a.n == 0 || main < a.min {
			a.min = main
		}
		a.max = max(a.max, main)
		a.sum += main
		a.n++
	}
	if phase >= p.StartSwitchWindowS {
		a.startMax = max(a.startMax, start)
	}
}

func (a cycleAcc) record(cycle int64, at time.Time, onS float64) CycleRecord {
	cr := CycleRecord{Cycle: cycle, At: at, OnS: onS, MainMinA: a.min, MainMaxA: a.max,
		InrushPeakA: a.inrush, StartMaxA: a.startMax, Samples: a.n}
	if a.n > 0 {
		cr.MainAvgA = a.sum / float64(a.n)
	}
	return cr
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
	if r.test != nil {
		t := *r.test
		t.Cycles, t.OnSeconds = r.cnt.Cycles, r.cnt.OnSeconds
		v.Test = &t
	} else if r.lastTest != nil {
		t := *r.lastTest
		v.LastTest = &t
	}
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
	if r.test == nil {
		return ErrNoTest
	}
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

// NewTest sets up a test on a station: it gets a test ID, and the
// station's counts and fault list start from zero. Only when the station is
// stopped, has no open test and its Pico is online: otherwise the Pico
// would later report its old counts and undo the reset.
func (c *core) NewTest(id int, f TestFields) (TestInfo, error) {
	if err := validID(id); err != nil {
		return TestInfo{}, err
	}
	f = f.trimmed()
	if err := f.Validate(); err != nil {
		return TestInfo{}, err
	}
	c.testMu.Lock()
	defer c.testMu.Unlock()

	c.mu.Lock()
	r := c.st[id-1]
	live := r.live.Configured && time.Since(r.seen) < freshFor
	var err error
	switch {
	case !r.cfg.Enabled:
		err = ErrDisabled
	case r.test != nil:
		err = ErrTestOpen
	case !live:
		err = ErrOffline
	case r.live.State.Running():
		err = ErrRunning
	}
	cfg, prof := r.cfg, c.profileLocked(r.cfg.Profile)
	c.mu.Unlock()
	if err != nil {
		return TestInfo{}, err
	}

	t, err := c.hist.createTest(id, f, cfg, prof, time.Now())
	if err != nil {
		return TestInfo{}, fmt.Errorf("saving the test failed: %w", err)
	}
	c.mu.Lock()
	tc := t
	r.test, r.lastTest = &tc, nil
	r.cnt, r.last, r.faults, r.latched = Counters{}, nil, nil, false
	r.acc = cycleAcc{}
	r.seedPending = true
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()
	log.Printf("station %d: new test %s (TR %s, unit %s)", id, t.Code, t.TRNumber, t.UnitID)
	if err := c.send(id, func(st int) command { return cmdSEED(st, Counters{}, FaultNone) }); err != nil {
		return t, err
	}
	return t, nil
}

func (f TestFields) trimmed() TestFields {
	tr := strings.TrimSpace
	return TestFields{Engineer: tr(f.Engineer), Technician: tr(f.Technician), TRNumber: tr(f.TRNumber),
		UnitID: tr(f.UnitID), Project: tr(f.Project), Notes: tr(f.Notes)}
}

// UpdateTest corrects the setup fields of the open test (typos happen).
// The change goes in the test's timeline.
func (c *core) UpdateTest(id int, f TestFields) error {
	if err := validID(id); err != nil {
		return err
	}
	f = f.trimmed()
	if err := f.Validate(); err != nil {
		return err
	}
	c.testMu.Lock()
	defer c.testMu.Unlock()
	c.mu.Lock()
	r := c.st[id-1]
	if r.test == nil {
		c.mu.Unlock()
		return ErrNoTest
	}
	tid := r.test.ID
	c.mu.Unlock()
	if err := c.hist.updateFields(tid, f, time.Now()); err != nil {
		return fmt.Errorf("saving failed: %w", err)
	}
	c.mu.Lock()
	if r.test != nil && r.test.ID == tid {
		r.test.TestFields = f
	}
	c.mu.Unlock()
	return nil
}

// EndTest closes the station's open test with a reason. A running station
// is paused first. The counts stay on the station until the next test.
func (c *core) EndTest(id int, reason EndReason, note string) error {
	if err := validID(id); err != nil {
		return err
	}
	if !reason.Valid() {
		return ErrNoReason
	}
	c.testMu.Lock()
	defer c.testMu.Unlock()

	c.mu.Lock()
	r := c.st[id-1]
	if r.test == nil {
		c.mu.Unlock()
		return ErrNoTest
	}
	running := c.stateLocked(id).Running()
	c.mu.Unlock()
	if running {
		if err := c.send(id, cmdSTOP); err != nil {
			return err
		}
		c.waitFor(id, func(s State) bool { return !s.Running() })
		c.mu.Lock()
		running = c.stateLocked(id).Running()
		c.mu.Unlock()
		if running {
			return fmt.Errorf("the station didn't stop: try again")
		}
	}

	now := time.Now()
	c.mu.Lock()
	t, cnt := *r.test, r.cnt
	c.mu.Unlock()
	if err := c.hist.endTest(t.ID, now, reason, cnt, strings.TrimSpace(note)); err != nil {
		return fmt.Errorf("saving failed: %w", err)
	}
	c.mu.Lock()
	t.EndedAt, t.EndReason, t.Cycles, t.OnSeconds = now, reason, cnt.Cycles, cnt.OnSeconds
	r.test, r.lastTest = nil, &t
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()
	log.Printf("station %d: test %s ended: %s (%d cycles)", id, t.Code, reason, cnt.Cycles)
	return nil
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
	if r.test != nil && !cfg.Enabled {
		c.mu.Unlock()
		return fmt.Errorf("%w before taking the station out of use", ErrTestOpen)
	}
	cfg.Label = r.cfg.Label // no longer edited (unit ID is a test field); kept for old files
	var ops []dbOp
	if r.test != nil {
		// Settings changed mid-test: put it on the test's timeline, since
		// the results mean little without it.
		var ch []string
		if cfg.Profile != r.cfg.Profile {
			ch = append(ch, fmt.Sprintf("profile %q → %q", r.cfg.Profile, cfg.Profile))
		}
		if cfg.OnTimeS != r.cfg.OnTimeS {
			ch = append(ch, fmt.Sprintf("on time %d → %d s", r.cfg.OnTimeS, cfg.OnTimeS))
		}
		if cfg.OffTimeS != r.cfg.OffTimeS {
			ch = append(ch, fmt.Sprintf("off time %d → %d s", r.cfg.OffTimeS, cfg.OffTimeS))
		}
		if cfg.TargetCycles != r.cfg.TargetCycles {
			ch = append(ch, fmt.Sprintf("target %s → %s", targetText(r.cfg.TargetCycles), targetText(cfg.TargetCycles)))
		}
		if len(ch) > 0 {
			tid, now, detail := r.test.ID, time.Now(), "Settings: "+strings.Join(ch, ", ")
			ops = append(ops, func() error { return c.hist.addEvent(tid, now, "changed", detail) })
		}
	}
	r.cfg = cfg
	lim := c.profileLocked(cfg.Profile)
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()
	runOps(ops)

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
	var ops []dbOp
	now := time.Now()
	for i, r := range c.st {
		if r.cfg.Profile == p.Name {
			users = append(users, i+1)
			if r.test != nil && !isNew {
				tid := r.test.ID
				detail := fmt.Sprintf("Profile %q limits changed: inrush ≤ %.1f A in %.1f s, running %.1f–%.1f A, start ≤ %.1f A after %.1f s, off ≤ %.1f A, trip delay %.1f s",
					p.Name, p.MaxInrushA, p.InrushWindowS, p.MinRunningA, p.MaxRunningA, p.MaxStartRunningA, p.StartSwitchWindowS, p.MaxOffA, p.TripDelayS)
				ops = append(ops, func() error { return c.hist.addEvent(tid, now, "changed", detail) })
			}
		}
	}
	c.dirty = true
	c.mu.Unlock()
	c.requestSave()
	runOps(ops)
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
