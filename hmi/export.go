package main

// CSV export of test records, two ways (the Results pages, results.go):
//   - download in the browser (from a PC on the network), or
//   - save straight to a USB stick plugged into the Pi (from the
//     touchscreen, where a browser download would just land in ~/Downloads).
//
// CSV because Excel/Minitab open it directly.

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ---- CSV ----
//
// Three files, all with the test ID in every row so they can be joined in
// Excel/Minitab: tests (one row per test), faults (one per trip) and cycles
// (one per completed ON period: the data for plotting a motor over its test).

func f2(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
func f3(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

func csvTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format(time.DateTime)
}

func writeTestsCSV(w io.Writer, tests []TestInfo) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"test_id", "station", "tr_number", "unit_id", "project", "engineer", "technician",
		"status", "created", "started", "ended", "cycles", "target_cycles", "on_hours", "on_time_s", "off_time_s",
		"profile", "faults", "last_fault", "notes"})
	for _, t := range tests {
		last := ""
		if t.LastFault != FaultNone {
			last = t.LastFault.String()
		}
		cw.Write([]string{t.Code, strconv.Itoa(t.Station), t.TRNumber, t.UnitID, t.Project, t.Engineer, t.Technician,
			t.Status(), csvTime(t.CreatedAt), csvTime(t.StartedAt), csvTime(t.EndedAt),
			strconv.FormatInt(t.Cycles, 10), strconv.FormatInt(t.TargetCycles, 10), f3(t.OnSeconds / 3600),
			strconv.Itoa(t.OnTimeS), strconv.Itoa(t.OffTimeS), t.Profile.Name, strconv.Itoa(t.Faults), last, t.Notes})
	}
	cw.Flush()
	return cw.Error()
}

func writeFaultsCSV(w io.Writer, tests []TestInfo, faults func(id int64) ([]Fault, error)) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"test_id", "station", "unit_id", "time", "cycle", "fault_code", "fault",
		"state_at_trip", "seconds_into_phase", "main_a", "start_a"})
	for _, t := range tests {
		fs, err := faults(t.ID)
		if err != nil {
			return err
		}
		for _, f := range fs {
			cw.Write([]string{t.Code, strconv.Itoa(t.Station), t.UnitID, csvTime(f.At),
				strconv.FormatInt(f.Cycle, 10), strconv.Itoa(int(f.Code)), f.Code.String(),
				f.State.String(), f2(f.PhaseS), f2(f.MainA), f2(f.StartA)})
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeCyclesCSV(w io.Writer, tests []TestInfo, each func(id int64, fn func(CycleRecord) error) error) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"test_id", "station", "unit_id", "cycle", "time", "on_s", "main_avg_a", "main_min_a",
		"main_max_a", "inrush_peak_a", "start_max_a", "samples"})
	for _, t := range tests {
		err := each(t.ID, func(c CycleRecord) error {
			return cw.Write([]string{t.Code, strconv.Itoa(t.Station), t.UnitID, strconv.FormatInt(c.Cycle, 10),
				csvTime(c.At), f2(c.OnS), f3(c.MainAvgA), f3(c.MainMinA), f3(c.MainMaxA),
				f3(c.InrushPeakA), f3(c.StartMaxA), strconv.Itoa(c.Samples)})
		})
		if err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeEventsCSV(w io.Writer, t TestInfo, evs []TestEvent) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"test_id", "time", "event", "detail"})
	for _, e := range evs {
		cw.Write([]string{t.Code, csvTime(e.At), e.Kind, e.Detail})
	}
	cw.Flush()
	return cw.Error()
}

// ---- USB sticks ----

// usbFinder lists mounted removable drives. On Raspberry Pi OS the desktop
// auto-mounts a stick under /media/<user>/<label>. We read /proc/mounts
// (the kernel's live list of mounts) and keep mount points under prefixes.
type usbFinder struct {
	mounts   string   // normally /proc/mounts; a test file in tests
	prefixes []string // e.g. /media/, /run/media/
}

type usbDrive struct {
	Path string // mount point
	Name string // last path element, usually the stick's label
	Free string // human-readable free space ("" if unknown)
}

func (u usbFinder) drives() []usbDrive {
	f, err := os.Open(u.mounts)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []usbDrive
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// Format: device mountpoint fstype options 0 0. Spaces inside a
		// field are written as \040 (octal), e.g. a label "MY STICK".
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		mp := unescapeMount(fields[1])
		for _, p := range u.prefixes {
			if strings.HasPrefix(mp, p) && len(mp) > len(p) {
				out = append(out, usbDrive{Path: mp, Name: filepath.Base(mp), Free: freeSpace(mp)})
				break
			}
		}
	}
	return out
}

// unescapeMount turns /proc/mounts octal escapes (\040 = space) back.
func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// freeSpace asks the filesystem (statfs) how much space is left.
func freeSpace(path string) string {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return ""
	}
	b := float64(st.Bavail) * float64(st.Bsize)
	if b >= 1e9 {
		return fmt.Sprintf("%.1f GB free", b/1e9)
	}
	return fmt.Sprintf("%.0f MB free", b/1e6)
}

// isDrive makes sure a POSTed path really is one of the listed drives, so
// the form can't be used to write files anywhere else on the Pi.
func (u usbFinder) isDrive(path string) bool {
	for _, d := range u.drives() {
		if d.Path == path {
			return true
		}
	}
	return false
}

// saveToDrive writes the CSV files for the given tests into a new
// timestamped folder on the stick and syncs them, so the stick can be
// pulled right after.
func (s *server) saveToDrive(drive string, tests []TestInfo, now time.Time) (string, error) {
	dir := filepath.Join(drive, "motor-stand-results-"+now.Format("2006-01-02_1504"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for name, write := range map[string]func(io.Writer) error{
		"tests.csv":  func(w io.Writer) error { return writeTestsCSV(w, tests) },
		"faults.csv": func(w io.Writer) error { return writeFaultsCSV(w, tests, s.hist.faults) },
		"cycles.csv": func(w io.Writer) error { return writeCyclesCSV(w, tests, s.hist.eachCycle) },
	} {
		if err := writeSynced(filepath.Join(dir, name), write); err != nil {
			return "", err
		}
	}
	// Sync the directory too, so the new folder entry itself is on the stick.
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return dir, nil
}

func writeSynced(path string, write func(io.Writer) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := write(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
