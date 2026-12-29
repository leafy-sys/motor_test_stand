package main

// HTTP handlers. Two kinds of response:
//
//   - full pages (overview, station, profiles), rendered through layout.html;
//   - fragments for HTMX: the polled board/status panels, and the answers
//     to button presses, which replace a panel in place.
//
// Errors from a button press go to the #flash box above the content instead
// of into the panel, because the panel is re-polled every second and would
// wipe the message before anyone could read it. That's done with HTMX
// response headers (HX-Retarget / HX-Reswap).

import (
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type server struct {
	pages map[string]*template.Template // page file name -> its template set
	stand Stand
	usb   usbFinder // where to look for USB sticks (export)
	docs  docLibrary
	hist  *history // test records, for the Results pages and suggestions
}

// basePage is what layout.html needs. Page structs embed it; Go promotes
// the embedded fields, so templates can write {{.Title}} directly.
type basePage struct {
	Title string
	Nav   string // which nav link is highlighted
	Sim   bool   // show the SIMULATION badge
	// ViewOnly: the browser is on another PC (see viewonly.go). Layout puts
	// a "view-only" class on <body>; CSS hides the controls and app.js
	// disables the form fields. The server refuses the POSTs regardless.
	ViewOnly bool
}

// parsePages builds one template set per page: layout + partials + page.
// Separate sets because every page defines its own "content" block, and
// within one set the last definition would win.
func parsePages(fsys fs.FS) (map[string]*template.Template, error) {
	pages := map[string]*template.Template{}
	for _, page := range []string{"overview.html", "station.html", "profiles.html", "results.html", "test.html", "docs.html", "doc.html"} {
		t, err := template.New(page).Funcs(templateFuncs).ParseFS(fsys,
			"templates/layout.html", "templates/partials.html", "templates/"+page)
		if err != nil {
			return nil, err
		}
		pages[page] = t
	}
	return pages, nil
}

var templateFuncs = template.FuncMap{
	"amps": func(a float64) string { return fmt.Sprintf("%.1f", a) },
	"hours": func(s float64) string {
		h := s / 3600
		if h < 10 {
			return fmt.Sprintf("%.2f h", h)
		}
		return fmt.Sprintf("%.1f h", h)
	},
	"secs":      fmtSecs,
	"thousands": thousands,
	"pct": func(a, b float64) int {
		if b <= 0 {
			return 0
		}
		return int(min(max(a/b*100, 0), 100))
	},
	"left": func(v StationView) string { return fmtSecs(max(v.PhaseLenS()-v.PhaseS, 0)) },
	"when": func(t time.Time) string { return t.Local().Format("Jan 2 15:04:05") },
	"day":  func(t time.Time) string { return t.Local().Format("2006-01-02") },
	"stamp": func(t time.Time) string {
		if t.IsZero() {
			return "–"
		}
		return t.Local().Format("2006-01-02 15:04")
	},
	// wrap bundles what one profile form needs; templates can only pass
	// one value to {{template}}, so several values go in a struct.
	"wrap": func(p MotorProfile, isNew, errIsMine bool, err string) profileForm {
		f := profileForm{P: p, New: isNew}
		if errIsMine {
			f.Err = err
		}
		return f
	},
}

type profileForm struct {
	P   MotorProfile
	New bool
	Err string
}

// fmtSecs: 42 -> "42 s", 125 -> "2:05", 3725 -> "1:02:05".
func fmtSecs(s float64) string {
	n := int(s + 0.999) // round up: "1 s left" until it's really over
	switch {
	case n < 60:
		return fmt.Sprintf("%d s", n)
	case n < 3600:
		return fmt.Sprintf("%d:%02d", n/60, n%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
}

// thousands: 1234567 -> "1,234,567".
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 && s[0] != '-' {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (s *server) base(r *http.Request, title, nav string) basePage {
	return basePage{Title: title, Nav: nav, Sim: s.stand.Simulated(), ViewOnly: !isLocal(r)}
}

func (s *server) render(w http.ResponseWriter, page, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages[page].ExecuteTemplate(w, name, data); err != nil {
		log.Printf("render %s/%s: %v", page, name, err)
	}
}

// flashError sends an error message to the #flash box (see top of file).
func flashError(w http.ResponseWriter, err error) {
	w.Header().Set("HX-Retarget", "#flash")
	w.Header().Set("HX-Reswap", "innerHTML")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<div class="flash flash-err">%s</div>`, template.HTMLEscapeString(err.Error()))
}

// clearFlash goes along with a successful response: an out-of-band swap
// that empties #flash, so an old error doesn't hang around.
const clearFlash = `<div id="flash" hx-swap-oob="true"></div>`

// ---- Overview ----

type boardData struct {
	Stations                                   []StationView
	Running, Faulted, Stopped, Offline, Active int
}

func (s *server) board() boardData {
	d := boardData{Stations: s.stand.Stations()}
	for _, v := range d.Stations {
		if v.State == StateDisabled {
			continue
		}
		d.Active++
		switch {
		case v.State.Running():
			d.Running++
		case v.State == StateFaulted:
			d.Faulted++
		case v.State == StateOffline:
			d.Offline++
		default:
			d.Stopped++
		}
	}
	return d
}

func (s *server) handleOverview(w http.ResponseWriter, r *http.Request) {
	s.render(w, "overview.html", "layout", struct {
		basePage
		Board boardData
	}{s.base(r, "Motor Test Stand", "overview"), s.board()})
}

// renderBoard sends the tiles plus the summary as an out-of-band swap: the
// summary sits in the (unpolled) toolbar, but its numbers come along with
// every board refresh.
func (s *server) renderBoard(w http.ResponseWriter) {
	b := s.board()
	s.render(w, "overview.html", "board", b)
	s.render(w, "overview.html", "summary-oob", b)
}

// handleBoard is the polled fragment.
func (s *server) handleBoard(w http.ResponseWriter, r *http.Request) {
	s.renderBoard(w)
}

// handleStartSelected starts the stations whose IDs arrive as "ids=1,3,5"
// (the tile selection lives in the browser; see app.js).
func (s *server) handleStartSelected(w http.ResponseWriter, r *http.Request) {
	var ids []int
	for _, f := range strings.Split(r.FormValue("ids"), ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(f)); err == nil {
			ids = append(ids, id)
		}
	}
	n := s.stand.StartStations(ids)
	log.Printf("start selected %v: %d started", ids, n)
	if n < len(ids) {
		// Not an error page: say which didn't start, and still refresh.
		w.Header().Set("HX-Trigger", fmt.Sprintf(`{"flash": "Started %d of %d selected. Faulted, offline, running or finished stations, and stations without a test, are skipped."}`, n, len(ids)))
	}
	s.renderBoard(w)
}

func (s *server) handleStopAll(w http.ResponseWriter, r *http.Request) {
	s.stand.StopAll()
	log.Printf("stop all")
	time.Sleep(300 * time.Millisecond) // let the Picos report the stop
	s.renderBoard(w)
}

// ---- Station ----

type statusData struct {
	V         StationView
	Sim       bool
	SimFaults any
	FaultDoc  string // troubleshooting doc for the current fault, if any
}

type stationPage struct {
	basePage
	Status    statusData
	Cfg       StationConfig // form values (the submitted ones after an error)
	Profiles  []MotorProfile
	History   []Fault // newest first, at most 20
	FormError string
	Saved     bool

	TestForm  TestFields // setup fields (the open test's, or what was typed)
	TestError string
	TestMsg   string
	Suggest   suggestions
}

type suggestions struct{ Engineer, Technician, Project []string }

func (s *server) suggestions() suggestions {
	if s.hist == nil {
		return suggestions{}
	}
	return suggestions{s.hist.suggestions("engineer"), s.hist.suggestions("technician"), s.hist.suggestions("project")}
}

// stationPageFor fills everything the station page shows. The caller
// overrides form values and messages after a failed POST.
func (s *server) stationPageFor(r *http.Request, id int) stationPage {
	st, _ := s.status(id)
	p := stationPage{
		basePage: s.base(r, fmt.Sprintf("Station %d", id), "station"),
		Status:   st,
		Cfg:      st.V.Config,
		Profiles: s.stand.Profiles(),
		History:  s.recentFaults(id, 20),
		Suggest:  s.suggestions(),
	}
	if st.V.Test != nil {
		p.TestForm = st.V.Test.TestFields
	}
	return p
}

func parseTestFields(r *http.Request) TestFields {
	return TestFields{
		Engineer: r.FormValue("engineer"), Technician: r.FormValue("technician"),
		TRNumber: r.FormValue("tr"), UnitID: r.FormValue("unit"),
		Project: r.FormValue("project"), Notes: r.FormValue("notes"),
	}
}

// handleTest takes the three test forms: new, edit details, end.
func (s *server) handleTest(w http.ResponseWriter, r *http.Request) {
	id, err := stationID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f := parseTestFields(r)
	var msg string
	switch r.PathValue("op") {
	case "new":
		var t TestInfo
		if t, err = s.stand.NewTest(id, f); err == nil {
			msg = "Test " + t.Code + " created. Tap Start when the unit is ready."
		}
	case "edit":
		if err = s.stand.UpdateTest(id, f); err == nil {
			msg = "Details saved."
		}
	case "end":
		reason := EndReason(r.FormValue("reason"))
		if err = s.stand.EndTest(id, reason, r.FormValue("note")); err == nil {
			msg = "Test ended (" + reason.String() + ")."
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err == nil {
		http.Redirect(w, r, fmt.Sprintf("/station/%d?msg=%s", id, url.QueryEscape(msg)), http.StatusSeeOther)
		return
	}
	log.Printf("station %d: test %s refused: %v", id, r.PathValue("op"), err)
	p := s.stationPageFor(r, id)
	p.TestError = err.Error()
	if r.PathValue("op") != "end" {
		p.TestForm = f // keep what the operator typed
	}
	w.WriteHeader(http.StatusUnprocessableEntity)
	s.render(w, "station.html", "layout", p)
}

// recentFaults returns up to n faults, newest first.
func (s *server) recentFaults(id, n int) []Fault {
	all := s.stand.FaultLog(id)
	var out []Fault
	for i := len(all) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, all[i])
	}
	return out
}

func stationID(r *http.Request) (int, error) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 || id > NumStations {
		return 0, ErrNoStation
	}
	return id, nil
}

func (s *server) status(id int) (statusData, error) {
	v, err := s.stand.Station(id)
	d := statusData{V: v, Sim: s.stand.Simulated(), SimFaults: simFaults}
	if v.State.Faulted() && v.Fault != nil {
		d.FaultDoc = s.docs.forFault(v.Fault.Code)
	}
	return d, err
}

func (s *server) handleStation(w http.ResponseWriter, r *http.Request) {
	id, err := stationID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := s.stationPageFor(r, id)
	p.Saved = r.URL.Query().Has("saved")
	if m := r.URL.Query().Get("msg"); len(m) < 200 {
		p.TestMsg = m
	}
	s.render(w, "station.html", "layout", p)
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	id, err := stationID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	st, _ := s.status(id)
	s.render(w, "station.html", "status", st)
}

// handleAction runs one button press: start (also resume), stop (shown as
// Pause: the test stays open), clear, inject.
func (s *server) handleAction(w http.ResponseWriter, r *http.Request) {
	id, err := stationID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	action := r.PathValue("action")
	switch action {
	case "start":
		err = s.stand.Start(id)
	case "stop":
		err = s.stand.Stop(id)
	case "clear":
		err = s.stand.ClearFault(id)
	case "inject":
		kind, _ := strconv.Atoi(r.FormValue("kind"))
		err = s.stand.Inject(id, SimFault(kind))
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		flashError(w, err)
		return
	}
	log.Printf("station %d: %s", id, action)
	st, _ := s.status(id)
	s.render(w, "station.html", "status", st)
	fmt.Fprint(w, clearFlash)
}

// handleConfig takes the settings form. A plain form POST (not HTMX):
// on success redirect back (Post/Redirect/Get, so a reload doesn't
// resubmit); on error show the page again with the operator's values.
func (s *server) handleConfig(w http.ResponseWriter, r *http.Request) {
	id, err := stationID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cfg, perr := parseConfig(r, id)
	if perr == nil {
		perr = s.stand.UpdateConfig(cfg)
	}
	if perr == nil {
		log.Printf("station %d: config %+v", id, cfg)
		http.Redirect(w, r, fmt.Sprintf("/station/%d?saved", id), http.StatusSeeOther)
		return
	}
	p := s.stationPageFor(r, id)
	p.Cfg, p.FormError = cfg, perr.Error()
	w.WriteHeader(http.StatusUnprocessableEntity)
	s.render(w, "station.html", "layout", p)
}

func parseConfig(r *http.Request, id int) (StationConfig, error) {
	cfg := StationConfig{
		ID:      id,
		Enabled: r.FormValue("enabled") == "on",
		Profile: r.FormValue("profile"),
	}
	var bad []string
	intField := func(name, label string) int64 {
		n, err := strconv.ParseInt(strings.TrimSpace(r.FormValue(name)), 10, 64)
		if err != nil {
			bad = append(bad, label+" must be a whole number")
		}
		return n
	}
	cfg.OnTimeS = int(intField("on", "on time"))
	cfg.OffTimeS = int(intField("off", "off time"))
	cfg.TargetCycles = intField("target", "target cycles")
	return cfg, joinProblems(bad)
}

// ---- Profiles ----

type profilesPage struct {
	basePage
	Profiles []MotorProfile
	New      MotorProfile // values for the "new profile" form
	Error    string
	ErrorFor string // which profile's form the error belongs to ("" = new)
	Saved    string
}

func (s *server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	nw := defaultProfile()
	nw.Name = ""
	s.render(w, "profiles.html", "layout", profilesPage{
		basePage: s.base(r, "Motor profiles", "profiles"),
		Profiles: s.stand.Profiles(),
		New:      nw,
		Saved:    r.URL.Query().Get("saved"),
	})
}

func (s *server) handleSaveProfile(w http.ResponseWriter, r *http.Request) {
	isNew := r.FormValue("new") == "1"
	p, err := parseProfile(r)
	if err == nil {
		err = s.stand.SaveProfile(p, isNew)
	}
	if err == nil {
		log.Printf("profile saved: %+v", p)
		http.Redirect(w, r, "/profiles?saved="+url.QueryEscape(p.Name), http.StatusSeeOther)
		return
	}

	data := profilesPage{
		basePage: s.base(r, "Motor profiles", "profiles"),
		Profiles: s.stand.Profiles(),
		Error:    err.Error(),
	}
	if isNew {
		data.New = p
	} else {
		data.ErrorFor = p.Name
		// Show the operator's (rejected) values in that profile's form.
		for i := range data.Profiles {
			if data.Profiles[i].Name == p.Name {
				data.Profiles[i] = p
			}
		}
		data.New = defaultProfile()
		data.New.Name = ""
	}
	w.WriteHeader(http.StatusUnprocessableEntity)
	s.render(w, "profiles.html", "layout", data)
}

func parseProfile(r *http.Request) (MotorProfile, error) {
	var bad []string
	f := func(name string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue(name)), 64)
		if err != nil {
			bad = append(bad, name+" must be a number")
		}
		return v
	}
	p := MotorProfile{
		Name:               strings.TrimSpace(r.FormValue("name")),
		InrushWindowS:      f("inrush_window_s"),
		MaxInrushA:         f("max_inrush_a"),
		MinRunningA:        f("min_running_a"),
		MaxRunningA:        f("max_running_a"),
		StartSwitchWindowS: f("start_switch_window_s"),
		MaxStartRunningA:   f("max_start_running_a"),
		MaxOffA:            f("max_off_a"),
		TripDelayS:         f("trip_delay_s"),
	}
	return p, joinProblems(bad)
}

// ---- Pico links (top bar) ----

// handleLinks is polled by the top bar: one badge per Pico.
func (s *server) handleLinks(w http.ResponseWriter, r *http.Request) {
	s.render(w, "overview.html", "links", s.stand.Links())
}
