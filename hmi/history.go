package main

// Test records: one SQLite database with every test the stand has run.
//
// Two stores, on purpose:
//   - stand.json (store.go) keeps the LIVE state the stand needs to come
//     back after a restart: config, profiles, the running test's counts and
//     a latched fault. Small, rewritten atomically, already proven.
//   - history.db (this file) keeps the HISTORY people search: tests, their
//     timeline, faults and per-cycle currents. It only grows.
// stand.json points at the active test by its row id. If the two ever
// disagree (e.g. history.db deleted), the station simply has no test.
//
// Tables:
//
//	tests   one row per test: setup fields, profile snapshot, start/end, totals
//	events  the test's timeline (created, started, paused, resumed, fault, ...)
//	faults  every trip, with the currents at that moment
//	cycles  one row per completed ON period: currents seen during it
//
// Times are stored as Unix milliseconds (INTEGER): sortable, easy to compare
// in a WHERE, and no time-zone parsing.
//
// Driver: modernc.org/sqlite, a pure-Go SQLite, so the Pi binary is still
// cross-compiled without a C toolchain. WAL mode: readers (the Results page)
// don't block the writer, and a power cut loses at most the last commit.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

type history struct {
	db *sql.DB
}

// EndReason is why a test ended. Stored as text so the database reads well.
type EndReason string

const (
	EndCompleted EndReason = "completed"
	EndFailed    EndReason = "failed"
	EndAborted   EndReason = "aborted"
)

func (e EndReason) Valid() bool {
	return e == EndCompleted || e == EndFailed || e == EndAborted
}

func (e EndReason) String() string {
	switch e {
	case EndCompleted:
		return "Completed"
	case EndFailed:
		return "Unit failed"
	case EndAborted:
		return "Aborted"
	}
	return ""
}

// TestFields are what the operator types in when setting up a test.
type TestFields struct {
	Engineer   string
	Technician string
	TRNumber   string
	UnitID     string
	Project    string
	Notes      string
}

// Validate: TR number and unit ID identify the test; engineer and technician
// say who is responsible. Project and notes are optional.
func (f TestFields) Validate() error {
	var bad []string
	for _, x := range []struct{ v, name string }{
		{f.Engineer, "engineer"}, {f.Technician, "technician"},
		{f.TRNumber, "TR number"}, {f.UnitID, "unit ID"},
	} {
		if strings.TrimSpace(x.v) == "" {
			bad = append(bad, x.name+" is required")
		}
	}
	for _, x := range []struct {
		v    string
		name string
		max  int
	}{
		{f.Engineer, "engineer", 60}, {f.Technician, "technician", 60}, {f.TRNumber, "TR number", 40},
		{f.UnitID, "unit ID", 60}, {f.Project, "project", 80}, {f.Notes, "notes", 2000},
	} {
		if len([]rune(x.v)) > x.max {
			bad = append(bad, fmt.Sprintf("%s is too long (max %d characters)", x.name, x.max))
		}
	}
	return joinProblems(bad)
}

// TestInfo is one row of the tests table.
type TestInfo struct {
	ID      int64  // row id (stand.json refers to it)
	Code    string // MTS-2026-0042: what people write down
	Station int
	TestFields

	Profile      MotorProfile // copy at creation; later edits go in the timeline
	OnTimeS      int
	OffTimeS     int
	TargetCycles int64

	CreatedAt time.Time
	StartedAt time.Time // zero until the first Start
	EndedAt   time.Time // zero while the test is open
	EndReason EndReason

	Cycles    int64
	OnSeconds float64
	Faults    int
	LastFault FaultCode
}

func (t TestInfo) Active() bool  { return t.EndedAt.IsZero() }
func (t TestInfo) Started() bool { return !t.StartedAt.IsZero() }

// Status for lists: "Active" or the end reason.
func (t TestInfo) Status() string {
	if t.Active() {
		return "Active"
	}
	return t.EndReason.String()
}

func (t TestInfo) StatusClass() string {
	if t.Active() {
		return "ts-active"
	}
	return "ts-" + string(t.EndReason)
}

// CycleRecord is what the Pi saw during one completed ON period, from the
// Pico's status reports (every 200 ms, so ~5 samples per second). The CTs
// are averaging sensors with ~100 ms response, so InrushPeakA is the peak
// the sensor showed, not the true instantaneous inrush.
type CycleRecord struct {
	Cycle       int64
	At          time.Time // end of the ON period
	OnS         float64   // length of the ON period seen
	MainAvgA    float64   // main current after the inrush window: mean
	MainMinA    float64   //   ... lowest
	MainMaxA    float64   //   ... highest
	InrushPeakA float64   // highest main current inside the inrush window
	StartMaxA   float64   // highest start-winding current after the start-switch window
	Samples     int       // reports the averages come from
}

// TestEvent is one line of a test's timeline.
type TestEvent struct {
	At     time.Time
	Kind   string // created, started, paused, resumed, fault, cleared, changed, ended, note
	Detail string
}

const schemaVersion = 1

const schema = `
CREATE TABLE IF NOT EXISTS tests (
	id            INTEGER PRIMARY KEY,
	code          TEXT    NOT NULL UNIQUE,
	station       INTEGER NOT NULL,
	engineer      TEXT    NOT NULL DEFAULT '',
	technician    TEXT    NOT NULL DEFAULT '',
	tr_number     TEXT    NOT NULL DEFAULT '',
	unit_id       TEXT    NOT NULL DEFAULT '',
	project       TEXT    NOT NULL DEFAULT '',
	notes         TEXT    NOT NULL DEFAULT '',
	profile_json  TEXT    NOT NULL,
	on_time_s     INTEGER NOT NULL,
	off_time_s    INTEGER NOT NULL,
	target_cycles INTEGER NOT NULL,
	created_at    INTEGER NOT NULL,
	started_at    INTEGER,
	ended_at      INTEGER,
	end_reason    TEXT    NOT NULL DEFAULT '',
	cycles        INTEGER NOT NULL DEFAULT 0,
	on_seconds    REAL    NOT NULL DEFAULT 0,
	faults        INTEGER NOT NULL DEFAULT 0,
	last_fault    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS tests_created ON tests(created_at);
CREATE TABLE IF NOT EXISTS events (
	id      INTEGER PRIMARY KEY,
	test_id INTEGER NOT NULL REFERENCES tests(id),
	at      INTEGER NOT NULL,
	kind    TEXT    NOT NULL,
	detail  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS events_test ON events(test_id, at);
CREATE TABLE IF NOT EXISTS faults (
	id      INTEGER PRIMARY KEY,
	test_id INTEGER NOT NULL REFERENCES tests(id),
	at      INTEGER NOT NULL,
	cycle   INTEGER NOT NULL,
	code    INTEGER NOT NULL,
	state   INTEGER NOT NULL,
	phase_s REAL    NOT NULL,
	main_a  REAL    NOT NULL,
	start_a REAL    NOT NULL
);
CREATE INDEX IF NOT EXISTS faults_test ON faults(test_id, at);
CREATE TABLE IF NOT EXISTS cycles (
	test_id       INTEGER NOT NULL REFERENCES tests(id),
	cycle         INTEGER NOT NULL,
	at            INTEGER NOT NULL,
	on_s          REAL    NOT NULL,
	main_avg_a    REAL    NOT NULL,
	main_min_a    REAL    NOT NULL,
	main_max_a    REAL    NOT NULL,
	inrush_peak_a REAL    NOT NULL,
	start_max_a   REAL    NOT NULL,
	samples       INTEGER NOT NULL,
	PRIMARY KEY (test_id, cycle)
) WITHOUT ROWID;
`

func openHistory(path string) (*history, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)" +
		"&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite allows one writer anyway, and this way nothing
	// ever waits on a lock held by another of our own connections.
	db.SetMaxOpenConns(1)
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if v > schemaVersion {
		db.Close()
		return nil, fmt.Errorf("%s was written by a newer version of the HMI (schema %d)", path, v)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create tables in %s: %w", path, err)
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		db.Close()
		return nil, err
	}
	return &history{db: db}, nil
}

func (h *history) Close() error { return h.db.Close() }

func ms(t time.Time) int64 { return t.UnixMilli() }

func nullMs(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func fromMs(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.UnixMilli(v.Int64)
}

// createTest adds a test and returns it with its code. Codes are
// MTS-<year>-<nnnn>, numbered per year in creation order, never reused
// (rows are never deleted).
func (h *history) createTest(station int, f TestFields, cfg StationConfig, p MotorProfile, now time.Time) (TestInfo, error) {
	pj, err := json.Marshal(p)
	if err != nil {
		return TestInfo{}, err
	}
	tx, err := h.db.Begin()
	if err != nil {
		return TestInfo{}, err
	}
	defer tx.Rollback()

	year := now.Local().Year()
	prefix := fmt.Sprintf("MTS-%d-", year)
	var n int64
	// The highest number used this year, not the count: robust even if a
	// row were ever removed by hand.
	if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(code, ?) AS INTEGER)), 0) FROM tests WHERE code LIKE ?`,
		len(prefix)+1, prefix+"%").Scan(&n); err != nil {
		return TestInfo{}, err
	}
	code := fmt.Sprintf("%s%04d", prefix, n+1)
	res, err := tx.Exec(`INSERT INTO tests (code, station, engineer, technician, tr_number, unit_id, project, notes,
		profile_json, on_time_s, off_time_s, target_cycles, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		code, station, f.Engineer, f.Technician, f.TRNumber, f.UnitID, f.Project, f.Notes,
		string(pj), cfg.OnTimeS, cfg.OffTimeS, cfg.TargetCycles, ms(now))
	if err != nil {
		return TestInfo{}, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO events (test_id, at, kind, detail) VALUES (?,?,?,?)`, id, ms(now), "created",
		fmt.Sprintf("Station %d, profile %q, on %d s / off %d s, target %s", station, p.Name, cfg.OnTimeS, cfg.OffTimeS, targetText(cfg.TargetCycles))); err != nil {
		return TestInfo{}, err
	}
	if err := tx.Commit(); err != nil {
		return TestInfo{}, err
	}
	return h.test(id)
}

func targetText(n int64) string {
	if n == 0 {
		return "none"
	}
	return thousands(n) + " cycles"
}

func (h *history) addEvent(testID int64, at time.Time, kind, detail string) error {
	_, err := h.db.Exec(`INSERT INTO events (test_id, at, kind, detail) VALUES (?,?,?,?)`, testID, ms(at), kind, detail)
	return err
}

// markStarted records the first Start of a test (later ones are "resumed").
func (h *history) markStarted(testID int64, at time.Time) error {
	_, err := h.db.Exec(`UPDATE tests SET started_at = ? WHERE id = ? AND started_at IS NULL`, ms(at), testID)
	return err
}

func (h *history) addFault(testID int64, f Fault) error {
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO faults (test_id, at, cycle, code, state, phase_s, main_a, start_a) VALUES (?,?,?,?,?,?,?,?)`,
		testID, ms(f.At), f.Cycle, int(f.Code), int(f.State), f.PhaseS, f.MainA, f.StartA); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tests SET faults = faults + 1, last_fault = ? WHERE id = ?`, int(f.Code), testID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO events (test_id, at, kind, detail) VALUES (?,?,?,?)`, testID, ms(f.At), "fault",
		fmt.Sprintf("%v at cycle %s (main %.1f A, start %.1f A)", f.Code, thousands(f.Cycle), f.MainA, f.StartA)); err != nil {
		return err
	}
	return tx.Commit()
}

func (h *history) addCycle(testID int64, c CycleRecord) error {
	// OR REPLACE: a cycle seen twice (Pico re-reporting after a reconnect)
	// keeps the newer numbers instead of failing.
	_, err := h.db.Exec(`INSERT OR REPLACE INTO cycles (test_id, cycle, at, on_s, main_avg_a, main_min_a, main_max_a,
		inrush_peak_a, start_max_a, samples) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		testID, c.Cycle, ms(c.At), c.OnS, c.MainAvgA, c.MainMinA, c.MainMaxA, c.InrushPeakA, c.StartMaxA, c.Samples)
	return err
}

// updateProgress copies the live counts into the test row (every save).
func (h *history) updateProgress(testID int64, c Counters) error {
	_, err := h.db.Exec(`UPDATE tests SET cycles = ?, on_seconds = ? WHERE id = ? AND ended_at IS NULL`,
		c.Cycles, c.OnSeconds, testID)
	return err
}

func (h *history) updateFields(testID int64, f TestFields, at time.Time) error {
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := scanTest(tx.QueryRow(testSelect+` WHERE id = ?`, testID))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tests SET engineer=?, technician=?, tr_number=?, unit_id=?, project=?, notes=? WHERE id=?`,
		f.Engineer, f.Technician, f.TRNumber, f.UnitID, f.Project, f.Notes, testID); err != nil {
		return err
	}
	var changes []string
	for _, x := range []struct{ name, a, b string }{
		{"engineer", old.Engineer, f.Engineer}, {"technician", old.Technician, f.Technician},
		{"TR number", old.TRNumber, f.TRNumber}, {"unit ID", old.UnitID, f.UnitID},
		{"project", old.Project, f.Project}, {"notes", old.Notes, f.Notes},
	} {
		if x.a != x.b {
			if x.name == "notes" {
				changes = append(changes, "notes edited")
			} else {
				changes = append(changes, fmt.Sprintf("%s %q → %q", x.name, x.a, x.b))
			}
		}
	}
	if len(changes) > 0 {
		if _, err := tx.Exec(`INSERT INTO events (test_id, at, kind, detail) VALUES (?,?,?,?)`, testID, ms(at), "changed",
			"Details: "+strings.Join(changes, ", ")); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h *history) endTest(testID int64, at time.Time, reason EndReason, c Counters, why string) error {
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE tests SET ended_at = ?, end_reason = ?, cycles = ?, on_seconds = ? WHERE id = ? AND ended_at IS NULL`,
		ms(at), string(reason), c.Cycles, c.OnSeconds, testID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("test already ended")
	}
	detail := fmt.Sprintf("%s after %s cycles", reason, thousands(c.Cycles))
	if why != "" {
		detail += ": " + why
	}
	if _, err := tx.Exec(`INSERT INTO events (test_id, at, kind, detail) VALUES (?,?,?,?)`, testID, ms(at), "ended", detail); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- Reading ----

const testSelect = `SELECT id, code, station, engineer, technician, tr_number, unit_id, project, notes,
	profile_json, on_time_s, off_time_s, target_cycles, created_at, started_at, ended_at, end_reason,
	cycles, on_seconds, faults, last_fault FROM tests`

type rowScanner interface{ Scan(dest ...any) error }

func scanTest(r rowScanner) (TestInfo, error) {
	var t TestInfo
	var pj, reason string
	var created int64
	var started, ended sql.NullInt64
	var lastFault int
	err := r.Scan(&t.ID, &t.Code, &t.Station, &t.Engineer, &t.Technician, &t.TRNumber, &t.UnitID, &t.Project, &t.Notes,
		&pj, &t.OnTimeS, &t.OffTimeS, &t.TargetCycles, &created, &started, &ended, &reason,
		&t.Cycles, &t.OnSeconds, &t.Faults, &lastFault)
	if err != nil {
		return t, err
	}
	json.Unmarshal([]byte(pj), &t.Profile)
	t.CreatedAt, t.StartedAt, t.EndedAt = time.UnixMilli(created), fromMs(started), fromMs(ended)
	t.EndReason, t.LastFault = EndReason(reason), FaultCode(lastFault)
	return t, nil
}

func (h *history) test(id int64) (TestInfo, error) {
	return scanTest(h.db.QueryRow(testSelect+` WHERE id = ?`, id))
}

func (h *history) testByCode(code string) (TestInfo, error) {
	return scanTest(h.db.QueryRow(testSelect+` WHERE code = ?`, code))
}

// TestFilter is the Results page's search form. Text fields match anywhere
// in the value, ignoring case ("1234" finds "TR-1234-A").
type TestFilter struct {
	Code, TRNumber, UnitID, Project, Engineer, Technician string
	Station                                               int    // 0 = any
	Status                                                string // "", "active", or an EndReason
	From, To                                              time.Time
	Limit                                                 int
}

func (f TestFilter) Empty() bool {
	return f.Code == "" && f.TRNumber == "" && f.UnitID == "" && f.Project == "" && f.Engineer == "" &&
		f.Technician == "" && f.Station == 0 && f.Status == "" && f.From.IsZero() && f.To.IsZero()
}

func (f TestFilter) where() (string, []any) {
	var conds []string
	var args []any
	like := func(col, v string) {
		if v = strings.TrimSpace(v); v != "" {
			conds = append(conds, col+` LIKE ? ESCAPE '\'`)
			r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
			args = append(args, "%"+r.Replace(v)+"%")
		}
	}
	like("code", f.Code)
	like("tr_number", f.TRNumber)
	like("unit_id", f.UnitID)
	like("project", f.Project)
	like("engineer", f.Engineer)
	like("technician", f.Technician)
	if f.Station > 0 {
		conds, args = append(conds, "station = ?"), append(args, f.Station)
	}
	switch {
	case f.Status == "active":
		conds = append(conds, "ended_at IS NULL")
	case EndReason(f.Status).Valid():
		conds, args = append(conds, "end_reason = ?"), append(args, f.Status)
	}
	// A test is "in" a date range if it was created in it.
	if !f.From.IsZero() {
		conds, args = append(conds, "created_at >= ?"), append(args, ms(f.From))
	}
	if !f.To.IsZero() {
		conds, args = append(conds, "created_at < ?"), append(args, ms(f.To))
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// search returns matching tests, newest first, and how many match in all.
func (h *history) search(f TestFilter) ([]TestInfo, int, error) {
	where, args := f.where()
	var total int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM tests`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := testSelect + where + ` ORDER BY created_at DESC, id DESC`
	if f.Limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", f.Limit)
	}
	rows, err := h.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []TestInfo
	for rows.Next() {
		t, err := scanTest(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func (h *history) events(testID int64) ([]TestEvent, error) {
	rows, err := h.db.Query(`SELECT at, kind, detail FROM events WHERE test_id = ? ORDER BY at, id`, testID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TestEvent
	for rows.Next() {
		var e TestEvent
		var at int64
		if err := rows.Scan(&at, &e.Kind, &e.Detail); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (h *history) faults(testID int64) ([]Fault, error) {
	rows, err := h.db.Query(`SELECT at, cycle, code, state, phase_s, main_a, start_a FROM faults WHERE test_id = ? ORDER BY at, id`, testID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Fault
	for rows.Next() {
		var f Fault
		var at int64
		var code, state int
		if err := rows.Scan(&at, &f.Cycle, &code, &state, &f.PhaseS, &f.MainA, &f.StartA); err != nil {
			return nil, err
		}
		f.At, f.Code, f.State = time.UnixMilli(at), FaultCode(code), State(state)
		out = append(out, f)
	}
	return out, rows.Err()
}

// eachCycle calls fn for every cycle of a test, in order (for CSV export,
// which may be hundreds of thousands of rows: streamed, not collected).
func (h *history) eachCycle(testID int64, fn func(CycleRecord) error) error {
	rows, err := h.db.Query(`SELECT cycle, at, on_s, main_avg_a, main_min_a, main_max_a, inrush_peak_a, start_max_a, samples
		FROM cycles WHERE test_id = ? ORDER BY cycle`, testID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c CycleRecord
		var at int64
		if err := rows.Scan(&c.Cycle, &at, &c.OnS, &c.MainAvgA, &c.MainMinA, &c.MainMaxA, &c.InrushPeakA, &c.StartMaxA, &c.Samples); err != nil {
			return err
		}
		c.At = time.UnixMilli(at)
		if err := fn(c); err != nil {
			return err
		}
	}
	return rows.Err()
}

// CyclePoint is one point of the chart: a bucket of consecutive cycles.
type CyclePoint struct {
	Cycle                  int64   // last cycle in the bucket
	MainAvgA               float64 // mean of the cycles' means
	MainMinA, MainMaxA     float64 // lowest / highest seen in the bucket
	InrushPeakA, StartMaxA float64 // highest in the bucket
}

// cycleSeries returns at most ~maxPoints points for a chart: for a long
// test, cycles are grouped into equal buckets (min of mins, max of maxes,
// mean of means), so a drift or a spike still shows.
func (h *history) cycleSeries(testID int64, maxPoints int) ([]CyclePoint, error) {
	var lo, hi sql.NullInt64
	if err := h.db.QueryRow(`SELECT MIN(cycle), MAX(cycle) FROM cycles WHERE test_id = ?`, testID).Scan(&lo, &hi); err != nil {
		return nil, err
	}
	if !lo.Valid {
		return nil, nil
	}
	width := (hi.Int64 - lo.Int64 + int64(maxPoints)) / int64(maxPoints)
	width = max(width, 1)
	rows, err := h.db.Query(`SELECT MAX(cycle), AVG(main_avg_a), MIN(main_min_a), MAX(main_max_a), MAX(inrush_peak_a), MAX(start_max_a)
		FROM cycles WHERE test_id = ? GROUP BY (cycle - ?) / ? ORDER BY 1`, testID, lo.Int64, width)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CyclePoint
	for rows.Next() {
		var p CyclePoint
		if err := rows.Scan(&p.Cycle, &p.MainAvgA, &p.MainMinA, &p.MainMaxA, &p.InrushPeakA, &p.StartMaxA); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// suggestions returns values used before in a column (newest first), for
// the setup form's autocomplete, so "J. Smith" stays "J. Smith".
func (h *history) suggestions(column string) []string {
	switch column {
	case "engineer", "technician", "project":
	default:
		return nil
	}
	rows, err := h.db.Query(`SELECT ` + column + ` FROM tests WHERE ` + column + ` <> ''
		GROUP BY ` + column + ` ORDER BY MAX(created_at) DESC LIMIT 50`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil {
			out = append(out, s)
		}
	}
	return out
}

// lastTestOn returns the most recent test on a station (for "same as last").
func (h *history) lastTestOn(station int) (TestInfo, bool) {
	t, err := scanTest(h.db.QueryRow(testSelect+` WHERE station = ? ORDER BY created_at DESC, id DESC LIMIT 1`, station))
	return t, err == nil
}
