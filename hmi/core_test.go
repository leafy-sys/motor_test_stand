package main

// End-to-end: a real core talking to virtual Picos over in-memory pipes,
// through the same link and protocol code the real Picos use. These run in
// real time (a few seconds), so the virtual motors run 20× fast.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// eventually polls cond until it's true or the timeout passes.
func eventually(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

type rig struct {
	c      *core
	hist   *history
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

// startRig runs a core (sim mode) against the given virtual Picos. With a
// store, the history database sits next to it, so a second rig on the same
// store sees the same tests (a Pi restart).
func startRig(t *testing.T, st *store, a, b *vpico) *rig {
	t.Helper()
	var hist *history
	if st != nil {
		var err error
		if hist, err = openHistory(filepath.Join(filepath.Dir(st.path), "history.db")); err != nil {
			t.Fatal(err)
		}
	}
	c, err := newCore(st, hist, true)
	if err != nil {
		t.Fatal(err)
	}
	c.addLink(0, "virtual", virtualDialer(a))
	c.addLink(1, "virtual", virtualDialer(b))
	ctx, cancel := context.WithCancel(context.Background())
	r := &rig{c: c, hist: c.hist, cancel: cancel, done: make(chan struct{})}
	go func() { c.run(ctx); close(r.done) }()
	t.Cleanup(r.stop)
	return r
}

func (r *rig) stop() {
	r.once.Do(func() {
		r.cancel()
		<-r.done
		r.hist.Close()
	})
}

var testFields = TestFields{Engineer: "E. Ngineer", Technician: "T. Ech", TRNumber: "TR-1234", UnitID: "U-1", Project: "Dryer 2027"}

// newTest sets up a test on each station (they must be online).
func (r *rig) newTest(t *testing.T, ids ...int) {
	t.Helper()
	for _, id := range ids {
		f := testFields
		f.UnitID = fmt.Sprintf("U-%d", id)
		if _, err := r.c.NewTest(id, f); err != nil {
			t.Fatalf("NewTest(%d): %v", id, err)
		}
	}
}

func (r *rig) state(id int) State {
	v, _ := r.c.Station(id)
	return v.State
}

func fast(seed int) *vpico { return newVPico(seed, 20) }

// onlineAll waits until every enabled station has been seeded.
func (r *rig) onlineAll(t *testing.T) {
	t.Helper()
	eventually(t, "stations online", 5*time.Second, func() bool {
		for _, v := range r.c.Stations() {
			if v.State == StateOffline {
				return false
			}
		}
		return true
	})
}

func TestCoreStartStopAndStagger(t *testing.T) {
	r := startRig(t, nil, fast(0), fast(6))
	r.onlineAll(t)

	if err := r.c.Start(1); !errors.Is(err, ErrNoTest) {
		t.Errorf("start without a test: %v, want ErrNoTest", err)
	}
	if n := r.c.StartStations([]int{3}); n != 0 {
		t.Errorf("StartStations started %d stations without a test", n)
	}
	r.newTest(t, 1, 2, 7)
	if err := r.c.Start(1); err != nil {
		t.Fatal(err)
	}
	if !r.state(1).Running() {
		t.Errorf("after Start: %v", r.state(1))
	}
	// Station 7 is on Pico B: the stagger works across both Picos.
	if n := r.c.StartStations([]int{2, 7, 9}); n != 2 {
		t.Errorf("StartStations started %d, want 2 (9 is not in use)", n)
	}
	eventually(t, "2 and 7 running", 2*time.Second, func() bool {
		return r.state(2).Running() && r.state(7).Running()
	})
	r.c.StopAll()
	eventually(t, "all stopped", 2*time.Second, func() bool {
		return !r.state(1).Running() && !r.state(2).Running() && !r.state(7).Running()
	})
	if err := r.c.Start(9); !errors.Is(err, ErrDisabled) {
		t.Errorf("start disabled station: %v", err)
	}
}

func TestCoreFaultRecordedAndLatchedAcrossRestarts(t *testing.T) {
	st := &store{path: t.TempDir() + "/stand.json"}
	r := startRig(t, st, fast(0), fast(6))
	r.onlineAll(t)

	r.newTest(t, 3)
	r.c.Inject(3, SimOpenWinding)
	r.c.Start(3)
	eventually(t, "station 3 trips", 3*time.Second, func() bool { return r.state(3) == StateFaulted })
	log := r.c.FaultLog(3)
	if len(log) != 1 || log[0].Code != FaultNoCurrent {
		t.Fatalf("fault log = %+v", log)
	}
	r.stop() // saves on the way out

	// Restart both the Pi and the Picos (new virtual Picos = power cycle).
	r2 := startRig(t, st, fast(0), fast(6))
	r2.onlineAll(t)
	if s := r2.state(3); s != StateFaulted {
		t.Errorf("after restart station 3 is %v, want Faulted (latched)", s)
	}
	if n := len(r2.c.FaultLog(3)); n != 1 {
		t.Errorf("fault log has %d entries after restart, want 1 (no duplicate)", n)
	}
	if err := r2.c.ClearFault(3); err != nil || r2.state(3) != StateStopped {
		t.Errorf("clear: %v, state %v", err, r2.state(3))
	}
}

func TestCoreCountsSurvivePiRestartAndPicoRestart(t *testing.T) {
	st := &store{path: t.TempDir() + "/stand.json"}
	picoA := fast(0)
	r := startRig(t, st, picoA, fast(6))
	r.onlineAll(t)
	cfg := defaultConfig(1, defaultProfile().Name)
	cfg.OnTimeS, cfg.OffTimeS = 5, 5
	r.c.UpdateConfig(cfg)
	r.newTest(t, 1)
	r.c.Start(1)
	eventually(t, "a few cycles", 5*time.Second, func() bool {
		v, _ := r.c.Station(1)
		return v.Counters.Cycles >= 3
	})
	r.stop()

	// Pi restarts, Pico A keeps running: the Pi must adopt the Pico's
	// (higher) count, not push its saved one back.
	picoA.mu.Lock()
	picoCycles := picoA.st[0].cycles
	picoA.mu.Unlock()
	r2 := startRig(t, st, picoA, fast(6))
	eventually(t, "count adopted from Pico", 3*time.Second, func() bool {
		v, _ := r2.c.Station(1)
		return v.Counters.Cycles >= picoCycles
	})
	r2.c.Stop(1)
	eventually(t, "stopped", 2*time.Second, func() bool { return !r2.state(1).Running() })
	v, _ := r2.c.Station(1)
	saved := v.Counters.Cycles
	r2.stop()

	// Pico power-cycles (fresh virtual Pico): the Pi seeds its count back.
	r3 := startRig(t, st, fast(0), fast(6))
	eventually(t, "count seeded into new Pico", 5*time.Second, func() bool {
		v, _ := r3.c.Station(1)
		return v.State == StateStopped && v.Counters.Cycles == saved
	})
}

func TestCoreNewTestResetsCountsAndSticks(t *testing.T) {
	picoA := fast(0)
	r := startRig(t, nil, picoA, fast(6))
	r.onlineAll(t)
	picoA.mu.Lock()
	picoA.st[0].cycles = 999 // pretend this station has history
	picoA.mu.Unlock()
	eventually(t, "Pi sees 999", 2*time.Second, func() bool {
		v, _ := r.c.Station(1)
		return v.Counters.Cycles == 999
	})
	r.newTest(t, 1)
	time.Sleep(600 * time.Millisecond) // several status reports later...
	if v, _ := r.c.Station(1); v.Counters.Cycles != 0 {
		t.Errorf("cycles = %d after a new test, want 0 (old reports must not undo it)", v.Counters.Cycles)
	}
	if _, err := r.c.NewTest(1, testFields); !errors.Is(err, ErrTestOpen) {
		t.Errorf("second NewTest: %v, want ErrTestOpen", err)
	}
	bad := testFields
	bad.TRNumber = "  "
	if _, err := r.c.NewTest(2, bad); err == nil {
		t.Error("NewTest without a TR number should fail")
	}
}

// A Pico that reboots mid-test (watchdog, brown-out) must not leave a
// station quietly "Stopped": the Pi latches a fault and seeds it back.
func TestCorePicoResetWhileRunningLatchesFault(t *testing.T) {
	st := &store{path: t.TempDir() + "/stand.json"}
	picoA := fast(0)
	r := startRig(t, st, picoA, fast(6))
	r.onlineAll(t)
	cfg := defaultConfig(1, defaultProfile().Name)
	cfg.OnTimeS, cfg.OffTimeS = 60, 5
	r.c.UpdateConfig(cfg)
	r.newTest(t, 1)
	r.c.Start(1)
	eventually(t, "running", 3*time.Second, func() bool { return r.state(1).Running() })

	// Reboot Pico A in place: same connection, every station forgotten.
	picoA.mu.Lock()
	picoA.st = fast(0).st
	picoA.mu.Unlock()

	eventually(t, "reset fault latched", 5*time.Second, func() bool {
		v, _ := r.c.Station(1)
		return v.State == StateFaulted && v.Fault != nil && v.Fault.Code == FaultPicoReset
	})
	if err := r.c.Start(1); err == nil {
		// Start is refused by the Pico (ERR START faulted); the state must stay Faulted.
		time.Sleep(500 * time.Millisecond)
	}
	if s := r.state(1); s != StateFaulted {
		t.Fatalf("state after Start = %v, want still Faulted", s)
	}
	if s := r.state(2); s == StateFaulted {
		t.Fatalf("station 2 (not running) must not get the reset fault")
	}
}
