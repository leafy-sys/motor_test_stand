package main

// Test records: the history database on its own, and the whole flow
// (set up → start → cycles → pause → end) against virtual Picos.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func memHistory(t *testing.T) *history {
	t.Helper()
	h, err := openHistory(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func TestTestCodesNumberPerYear(t *testing.T) {
	h := memHistory(t)
	cfg, p := defaultConfig(1, "Dryer"), defaultProfile()
	var codes []string
	for _, at := range []time.Time{
		time.Date(2026, 3, 1, 9, 0, 0, 0, time.Local),
		time.Date(2026, 12, 31, 23, 0, 0, 0, time.Local),
		time.Date(2027, 1, 1, 8, 0, 0, 0, time.Local),
	} {
		ti, err := h.createTest(1, testFields, cfg, p, at)
		if err != nil {
			t.Fatal(err)
		}
		codes = append(codes, ti.Code)
	}
	if got := strings.Join(codes, " "); got != "MTS-2026-0001 MTS-2026-0002 MTS-2027-0001" {
		t.Errorf("codes = %s", got)
	}
}

func TestSearchFilters(t *testing.T) {
	h := memHistory(t)
	cfg, p := defaultConfig(1, "Dryer"), defaultProfile()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 10, 0, 0, 0, time.Local) }
	mk := func(station int, tr, unit, eng string, at time.Time) TestInfo {
		f := testFields
		f.TRNumber, f.UnitID, f.Engineer = tr, unit, eng
		ti, err := h.createTest(station, f, cfg, p, at)
		if err != nil {
			t.Fatal(err)
		}
		return ti
	}
	a := mk(1, "TR-1234-A", "U1", "Jane Smith", day(1))
	mk(2, "TR-1234-B", "U2", "Bob Jones", day(5))
	c := mk(3, "TR-9999", "U_3", "Jane Smith", day(10))
	h.endTest(a.ID, day(2), EndFailed, Counters{Cycles: 10}, "")

	count := func(f TestFilter) int {
		t.Helper()
		got, total, err := h.search(f)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != total {
			t.Fatalf("len %d != total %d", len(got), total)
		}
		return total
	}
	for name, c := range map[string]struct {
		f    TestFilter
		want int
	}{
		"all":                 {TestFilter{}, 3},
		"TR part":             {TestFilter{TRNumber: "1234"}, 2},
		"case-insensitive":    {TestFilter{Engineer: "jane"}, 2},
		"station":             {TestFilter{Station: 2}, 1},
		"active":              {TestFilter{Status: "active"}, 2},
		"failed":              {TestFilter{Status: "failed"}, 1},
		"from":                {TestFilter{From: day(5)}, 2},
		"to (exclusive)":      {TestFilter{To: day(5)}, 1},
		"combined":            {TestFilter{Engineer: "Jane", Status: "active"}, 1},
		"underscore is plain": {TestFilter{UnitID: "_"}, 1}, // not a LIKE wildcard
		"percent is plain":    {TestFilter{UnitID: "%"}, 0},
	} {
		if got := count(c.f); got != c.want {
			t.Errorf("%s: %d tests, want %d", name, got, c.want)
		}
	}
	got, _, _ := h.search(TestFilter{Limit: 1})
	if len(got) != 1 || got[0].ID != c.ID {
		t.Errorf("newest first with limit: %+v", got)
	}
	if s := h.suggestions("engineer"); strings.Join(s, ",") != "Jane Smith,Bob Jones" {
		t.Errorf("suggestions = %q (want newest use first, no duplicates)", s)
	}
	if h.suggestions("tr_number; DROP TABLE tests") != nil {
		t.Error("suggestions must only accept known columns")
	}
}

func TestEndAndEditRecorded(t *testing.T) {
	h := memHistory(t)
	ti, _ := h.createTest(4, testFields, defaultConfig(4, "Dryer"), defaultProfile(), time.Now())
	f := testFields
	f.UnitID = "U-corrected"
	if err := h.updateFields(ti.ID, f, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := h.endTest(ti.ID, time.Now(), EndAborted, Counters{Cycles: 7, OnSeconds: 70}, "wrong motor"); err != nil {
		t.Fatal(err)
	}
	if err := h.endTest(ti.ID, time.Now(), EndCompleted, Counters{}, ""); err == nil {
		t.Error("ending twice should fail")
	}
	got, _ := h.test(ti.ID)
	if got.Active() || got.EndReason != EndAborted || got.Cycles != 7 || got.UnitID != "U-corrected" {
		t.Errorf("test = %+v", got)
	}
	evs, _ := h.events(ti.ID)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, " ") != "created changed ended" || !strings.Contains(evs[1].Detail, `"U-1" → "U-corrected"`) ||
		!strings.Contains(evs[2].Detail, "wrong motor") {
		t.Errorf("events = %+v", evs)
	}
}

func TestCycleSeriesBuckets(t *testing.T) {
	h := memHistory(t)
	ti, _ := h.createTest(1, testFields, defaultConfig(1, "Dryer"), defaultProfile(), time.Now())
	for i := int64(1); i <= 1000; i++ {
		a := 5.0
		if i == 777 {
			a = 9 // one spike must survive bucketing
		}
		h.addCycle(ti.ID, CycleRecord{Cycle: i, At: time.Now(), MainAvgA: 5, MainMinA: 4.9, MainMaxA: a, Samples: 10})
	}
	pts, err := h.cycleSeries(ti.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) < 90 || len(pts) > 101 {
		t.Errorf("%d points, want ~100", len(pts))
	}
	peak := 0.0
	for _, p := range pts {
		peak = max(peak, p.MainMaxA)
	}
	if peak != 9 || pts[len(pts)-1].Cycle != 1000 {
		t.Errorf("peak %v, last cycle %d", peak, pts[len(pts)-1].Cycle)
	}
	svg := string(runningChart(pts, defaultProfile()))
	if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "polyline") || !strings.Contains(svg, "max running") {
		t.Errorf("chart: %.200s", svg)
	}
	if runningChart(nil, defaultProfile()) != "" {
		t.Error("no data should give no chart")
	}
}

// ---- Whole flow against virtual Picos ----

func TestTestLifecycle(t *testing.T) {
	st := &store{path: t.TempDir() + "/stand.json"}
	r := startRig(t, st, fast(0), fast(6))
	r.onlineAll(t)
	cfg := defaultConfig(1, defaultProfile().Name)
	cfg.OnTimeS, cfg.OffTimeS = 20, 5 // 1 s ON in real time: ~5 status reports per cycle
	if err := r.c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	r.newTest(t, 1)
	v, _ := r.c.Station(1)
	if v.Test == nil || v.Pill() != "Ready" {
		t.Fatalf("after NewTest: test %+v, pill %q", v.Test, v.Pill())
	}
	code := v.Test.Code
	if err := r.c.Start(1); err != nil {
		t.Fatal(err)
	}
	eventually(t, "3 cycles", 10*time.Second, func() bool {
		v, _ := r.c.Station(1)
		return v.Counters.Cycles >= 3
	})
	r.c.Stop(1)
	eventually(t, "paused", 2*time.Second, func() bool {
		v, _ := r.c.Station(1)
		return v.Pill() == "Paused"
	})

	// Settings change mid-test lands in the timeline.
	cfg.OffTimeS = 10
	r.c.UpdateConfig(cfg)
	// "In use" can't be switched off with a test open.
	off := cfg
	off.Enabled = false
	if err := r.c.UpdateConfig(off); !errors.Is(err, ErrTestOpen) {
		t.Errorf("disable with a test open: %v", err)
	}

	if err := r.c.EndTest(1, EndFailed, "bearing seized"); err != nil {
		t.Fatal(err)
	}
	v, _ = r.c.Station(1)
	if v.Test != nil || v.LastTest == nil || v.LastTest.Code != code || v.Counters.Cycles < 3 {
		t.Fatalf("after EndTest: %+v", v)
	}
	if err := r.c.Start(1); !errors.Is(err, ErrNoTest) {
		t.Errorf("start after the test ended: %v", err)
	}

	ti, err := r.hist.testByCode(code)
	if err != nil {
		t.Fatal(err)
	}
	if ti.Active() || ti.EndReason != EndFailed || ti.Cycles < 3 || !ti.Started() {
		t.Errorf("stored test = %+v", ti)
	}
	evs, _ := r.hist.events(ti.ID)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, " "); got != "created started paused changed ended" {
		t.Errorf("timeline = %s", got)
	}
	var cycles []CycleRecord
	r.hist.eachCycle(ti.ID, func(c CycleRecord) error { cycles = append(cycles, c); return nil })
	if len(cycles) < 2 {
		t.Fatalf("only %d cycle records", len(cycles))
	}
	for _, c := range cycles {
		// Simulated motor: ~5.4 A running, ~0 on the start winding after start-up.
		if c.Samples == 0 || c.MainAvgA < 3 || c.MainAvgA > 8 || c.StartMaxA > 1 {
			t.Errorf("cycle record looks wrong: %+v", c)
		}
	}

	// A new test starts from zero.
	r.newTest(t, 1)
	eventually(t, "counts reset", 2*time.Second, func() bool {
		v, _ := r.c.Station(1)
		return v.Counters.Cycles == 0 && v.Test != nil && v.Test.Code != code
	})

	// The open test survives a Pi restart.
	v, _ = r.c.Station(1)
	open := v.Test.Code
	r.stop()
	r2 := startRig(t, st, fast(0), fast(6))
	if v, _ := r2.c.Station(1); v.Test == nil || v.Test.Code != open {
		t.Errorf("after restart: test %+v, want %s", v.Test, open)
	}
}

func TestTargetReachedCompletesTest(t *testing.T) {
	r := startRig(t, nil, fast(0), fast(6))
	r.onlineAll(t)
	cfg := defaultConfig(2, defaultProfile().Name)
	cfg.OnTimeS, cfg.OffTimeS, cfg.TargetCycles = 5, 5, 2
	r.c.UpdateConfig(cfg)
	r.newTest(t, 2)
	r.c.Start(2)
	eventually(t, "test completed", 5*time.Second, func() bool {
		v, _ := r.c.Station(2)
		return v.Test == nil && v.LastTest != nil
	})
	v, _ := r.c.Station(2)
	ti, _ := r.hist.testByCode(v.LastTest.Code)
	if ti.EndReason != EndCompleted || ti.Cycles != 2 {
		t.Errorf("stored test = %+v", ti)
	}
	if v.Pill() != "Complete" {
		t.Errorf("pill = %q", v.Pill())
	}
}

func TestFaultKeepsTestOpen(t *testing.T) {
	r := startRig(t, nil, fast(0), fast(6))
	r.onlineAll(t)
	r.newTest(t, 3)
	r.c.Inject(3, SimOpenWinding)
	r.c.Start(3)
	eventually(t, "trip", 3*time.Second, func() bool { return r.state(3) == StateFaulted })
	v, _ := r.c.Station(3)
	if v.Test == nil {
		t.Fatal("a fault must not end the test")
	}
	eventually(t, "fault stored", 2*time.Second, func() bool {
		fs, _ := r.hist.faults(v.Test.ID)
		return len(fs) == 1 && fs[0].Code == FaultNoCurrent
	})
	ti, _ := r.hist.test(v.Test.ID)
	if ti.Faults != 1 || ti.LastFault != FaultNoCurrent {
		t.Errorf("test row = %+v", ti)
	}
}

// A stand.json from before test records: counts become a test, not lost.
func TestOldCountsImportedAsTest(t *testing.T) {
	dir := t.TempDir()
	old := savedState{Version: 1, Profiles: []MotorProfile{defaultProfile()}}
	for i := 1; i <= NumStations; i++ {
		ss := savedStation{Config: defaultConfig(i, defaultProfile().Name)}
		if i == 5 {
			ss.Config.Label = "SN 0042"
			ss.Counters = Counters{Cycles: 500, OnSeconds: 15000}
			ss.Faults = []Fault{{Code: FaultRunningHigh, At: time.Now(), Cycle: 400}}
		}
		old.Stations = append(old.Stations, ss)
	}
	b, _ := json.Marshal(old)
	os.WriteFile(filepath.Join(dir, "stand.json"), b, 0o644)

	h, err := openHistory(filepath.Join(dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	c, err := newCore(&store{path: filepath.Join(dir, "stand.json")}, h, true)
	if err != nil {
		t.Fatal(err)
	}
	tests, n, _ := h.search(TestFilter{})
	if n != 1 || tests[0].Station != 5 || tests[0].UnitID != "SN 0042" || tests[0].Cycles != 500 || tests[0].Faults != 1 {
		t.Fatalf("imported: %+v", tests)
	}
	if v, _ := c.Station(5); v.Test == nil || v.Test.Code != tests[0].Code {
		t.Errorf("station 5 test = %+v", v.Test)
	}
}
