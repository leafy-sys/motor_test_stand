package main

// The Results tab: search the test records, open one test (its details,
// timeline, faults and a chart of its currents over the cycles), and get
// the data out as CSV, by download or onto a USB stick at the stand.
//
// Everything here is GET except saving to a USB stick, so other PCs on the
// network can search and download (viewonly.go).

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const resultsPageLimit = 200

// parseFilter reads the search form (also used for CSV links and the USB
// form, which carry the same fields).
func parseFilter(v url.Values) TestFilter {
	f := TestFilter{
		Code: v.Get("code"), TRNumber: v.Get("tr"), UnitID: v.Get("unit"), Project: v.Get("project"),
		Engineer: v.Get("engineer"), Technician: v.Get("technician"), Status: v.Get("status"),
	}
	f.Station, _ = strconv.Atoi(v.Get("station"))
	if t, err := time.ParseInLocation(time.DateOnly, v.Get("from"), time.Local); err == nil {
		f.From = t
	}
	if t, err := time.ParseInLocation(time.DateOnly, v.Get("to"), time.Local); err == nil {
		f.To = t.AddDate(0, 0, 1) // "to" is inclusive: up to the end of that day
	}
	return f
}

// filterQuery is the filter as a query string, for links that keep it.
func filterQuery(v url.Values) string {
	q := url.Values{}
	for _, k := range []string{"code", "tr", "unit", "project", "engineer", "technician", "station", "status", "from", "to"} {
		if x := strings.TrimSpace(v.Get(k)); x != "" {
			q.Set(k, x)
		}
	}
	return q.Encode()
}

type resultsPage struct {
	basePage
	Form     url.Values // what's in the search form
	Query    string     // same, as a query string for the CSV links
	Filtered bool
	Tests    []TestInfo
	Total    int
	Limit    int
	Drives   []usbDrive
	Saved    string
	Error    string
	Stations []int
}

func (s *server) resultsData(r *http.Request) resultsPage {
	v := r.URL.Query()
	f := parseFilter(v)
	f.Limit = resultsPageLimit
	p := resultsPage{basePage: s.base(r, "Results", "results"), Form: v, Query: filterQuery(v),
		Filtered: !f.Empty(), Limit: resultsPageLimit}
	for i := 1; i <= NumStations; i++ {
		p.Stations = append(p.Stations, i)
	}
	tests, total, err := s.hist.search(f)
	if err != nil {
		p.Error = "Search failed: " + err.Error()
	}
	p.Tests, p.Total = s.withLiveCounts(tests), total
	if !p.ViewOnly {
		p.Drives = s.usb.drives()
	}
	return p
}

// withLiveCounts replaces an open test's counts (saved every 10 s) with the
// station's live ones.
func (s *server) withLiveCounts(tests []TestInfo) []TestInfo {
	for i, t := range tests {
		if !t.Active() {
			continue
		}
		if v, err := s.stand.Station(t.Station); err == nil && v.Test != nil && v.Test.ID == t.ID {
			tests[i].Cycles, tests[i].OnSeconds = v.Counters.Cycles, v.Counters.OnSeconds
		}
	}
	return tests
}

func (s *server) handleResults(w http.ResponseWriter, r *http.Request) {
	p := s.resultsData(r)
	p.Saved = r.URL.Query().Get("saved")
	if e := r.URL.Query().Get("err"); e != "" {
		p.Error = e
	}
	s.render(w, "results.html", "layout", p)
}

// handleResultDrives is polled on the Results page (local only).
func (s *server) handleResultDrives(w http.ResponseWriter, r *http.Request) {
	s.render(w, "results.html", "drives", struct {
		Drives []usbDrive
		Query  string
	}{s.usb.drives(), filterQuery(r.URL.Query())})
}

// allMatching is every test matching the filter (no page limit), for export.
func (s *server) allMatching(v url.Values) ([]TestInfo, error) {
	tests, _, err := s.hist.search(parseFilter(v))
	return s.withLiveCounts(tests), err
}

func csvHeaders(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	// "attachment" makes the browser save it instead of showing it.
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
}

// handleResultsCSV: /results/tests.csv, faults.csv, cycles.csv for the
// tests matching the filter in the query string.
func (s *server) handleResultsCSV(w http.ResponseWriter, r *http.Request) {
	which := r.PathValue("file")
	tests, err := s.allMatching(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stamp := time.Now().Format("2006-01-02_1504")
	switch which {
	case "tests.csv":
		csvHeaders(w, "motor-stand-tests-"+stamp+".csv")
		err = writeTestsCSV(w, tests)
	case "faults.csv":
		csvHeaders(w, "motor-stand-faults-"+stamp+".csv")
		err = writeFaultsCSV(w, tests, s.hist.faults)
	case "cycles.csv":
		csvHeaders(w, "motor-stand-cycles-"+stamp+".csv")
		err = writeCyclesCSV(w, tests, s.hist.eachCycle)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("export %s: %v", which, err)
	}
}

// handleResultsListOrTest: /results/tests.csv (etc.) or /results/MTS-...
// share one pattern, since both are one path segment.
func (s *server) handleResultsListOrTest(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.PathValue("file"), ".csv") {
		s.handleResultsCSV(w, r)
		return
	}
	r.SetPathValue("code", r.PathValue("file"))
	s.handleTestResult(w, r)
}

func (s *server) handleResultsUSB(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	back := "/results"
	// The filter rides in the form's URL (query), the drive in the body;
	// r.Form has both.
	if q := filterQuery(r.Form); q != "" {
		back += "?" + q + "&"
	} else {
		back += "?"
	}
	drive := r.PostForm.Get("drive")
	if !s.usb.isDrive(drive) {
		http.Redirect(w, r, back+"err="+url.QueryEscape("That USB stick isn't mounted any more. Plug it in again and retry."), http.StatusSeeOther)
		return
	}
	tests, err := s.allMatching(r.Form)
	if err == nil {
		var dir string
		if dir, err = s.saveToDrive(drive, tests, time.Now()); err == nil {
			log.Printf("export: %d tests saved to %s", len(tests), dir)
			http.Redirect(w, r, back+"saved="+url.QueryEscape(dir), http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, back+"err="+url.QueryEscape("Saving to the USB stick failed: "+err.Error()), http.StatusSeeOther)
}

// ---- One test ----

type testPage struct {
	basePage
	T           TestInfo
	Live        *StationView // the station, while this test is open on it
	Events      []TestEvent
	Faults      []Fault
	RunChart    chartSVG
	InrushChart chartSVG
	Cycles      int // cycles with data
}

func (s *server) loadTest(w http.ResponseWriter, r *http.Request) (TestInfo, bool) {
	t, err := s.hist.testByCode(r.PathValue("code"))
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return t, false
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return t, false
	}
	return t, true
}

func (s *server) handleTestResult(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTest(w, r)
	if !ok {
		return
	}
	p := testPage{basePage: s.base(r, t.Code, "results"), T: t}
	if t.Active() {
		if v, err := s.stand.Station(t.Station); err == nil && v.Test != nil && v.Test.ID == t.ID {
			p.Live = &v
			p.T.Cycles, p.T.OnSeconds = v.Counters.Cycles, v.Counters.OnSeconds
		}
	}
	var err error
	if p.Events, err = s.hist.events(t.ID); err != nil {
		log.Printf("events %s: %v", t.Code, err)
	}
	if p.Faults, err = s.hist.faults(t.ID); err != nil {
		log.Printf("faults %s: %v", t.Code, err)
	}
	pts, err := s.hist.cycleSeries(t.ID, 400)
	if err != nil {
		log.Printf("cycles %s: %v", t.Code, err)
	}
	p.Cycles = len(pts)
	p.RunChart, p.InrushChart = runningChart(pts, t.Profile), inrushChart(pts, t.Profile)
	s.render(w, "test.html", "layout", p)
}

// handleTestCSV: /results/{code}/cycles.csv, faults.csv, timeline.csv.
func (s *server) handleTestCSV(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTest(w, r)
	if !ok {
		return
	}
	which := r.PathValue("file")
	var err error
	switch which {
	case "cycles.csv":
		csvHeaders(w, t.Code+"-cycles.csv")
		err = writeCyclesCSV(w, []TestInfo{t}, s.hist.eachCycle)
	case "faults.csv":
		csvHeaders(w, t.Code+"-faults.csv")
		err = writeFaultsCSV(w, []TestInfo{t}, s.hist.faults)
	case "timeline.csv":
		var evs []TestEvent
		if evs, err = s.hist.events(t.ID); err == nil {
			csvHeaders(w, t.Code+"-timeline.csv")
			err = writeEventsCSV(w, t, evs)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("export %s/%s: %v", t.Code, which, err)
	}
}
