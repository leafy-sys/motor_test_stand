package main

// Export of test results as CSV, two ways:
//   - download in the browser (from a laptop on the network), or
//   - save straight to a USB stick plugged into the Pi (from the
//     touchscreen, where a browser download would just land in ~/Downloads).
//
// Two files: a summary (one row per station) and the fault history (one
// row per trip). CSV because Excel/Minitab open it directly.

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ---- CSV ----

func writeSummaryCSV(w io.Writer, stations []StationView, faultCount func(id int) int, now time.Time) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"station", "label", "in_use", "profile", "state", "cycles", "target_cycles",
		"on_hours", "on_time_s", "off_time_s", "faults_total", "last_fault", "last_fault_at",
		"last_fault_cycle", "exported_at"})
	for _, v := range stations {
		lf, lfAt, lfCycle := "", "", ""
		if v.Fault != nil {
			lf, lfAt, lfCycle = v.Fault.Code.String(), v.Fault.At.Local().Format(time.DateTime), strconv.FormatInt(v.Fault.Cycle, 10)
		}
		cw.Write([]string{
			strconv.Itoa(v.Config.ID), v.Config.Label, strconv.FormatBool(v.Config.Enabled),
			v.Config.Profile, v.State.String(),
			strconv.FormatInt(v.Counters.Cycles, 10), strconv.FormatInt(v.Config.TargetCycles, 10),
			strconv.FormatFloat(v.Counters.OnSeconds/3600, 'f', 3, 64),
			strconv.Itoa(v.Config.OnTimeS), strconv.Itoa(v.Config.OffTimeS),
			strconv.Itoa(faultCount(v.Config.ID)), lf, lfAt, lfCycle,
			now.Local().Format(time.DateTime),
		})
	}
	cw.Flush()
	return cw.Error()
}

func writeFaultsCSV(w io.Writer, stations []StationView, faultLog func(id int) []Fault) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"station", "label", "time", "cycle", "fault_code", "fault",
		"state_at_trip", "seconds_into_phase", "main_a", "start_a"})
	for _, v := range stations {
		for _, f := range faultLog(v.Config.ID) {
			cw.Write([]string{
				strconv.Itoa(v.Config.ID), v.Config.Label, f.At.Local().Format(time.DateTime),
				strconv.FormatInt(f.Cycle, 10), strconv.Itoa(int(f.Code)), f.Code.String(),
				f.State.String(), strconv.FormatFloat(f.PhaseS, 'f', 2, 64),
				strconv.FormatFloat(f.MainA, 'f', 2, 64), strconv.FormatFloat(f.StartA, 'f', 2, 64),
			})
		}
	}
	cw.Flush()
	return cw.Error()
}

func (s *server) writeSummary(w io.Writer) error {
	return writeSummaryCSV(w, s.stand.Stations(),
		func(id int) int { return len(s.stand.FaultLog(id)) }, time.Now())
}

func (s *server) writeFaults(w io.Writer) error {
	return writeFaultsCSV(w, s.stand.Stations(), s.stand.FaultLog)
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

// saveToDrive writes both CSV files into a new timestamped folder on the
// stick and syncs them, so the stick can be pulled right after.
func (s *server) saveToDrive(drive string, now time.Time) (string, error) {
	dir := filepath.Join(drive, "motor-stand-results-"+now.Format("2006-01-02_1504"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for name, write := range map[string]func(io.Writer) error{
		"summary.csv": s.writeSummary,
		"faults.csv":  s.writeFaults,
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

// ---- Handlers ----

type exportPage struct {
	basePage
	Drives  []usbDrive
	Saved   string
	Error   string
	Faults  int
	Station int // stations in use
}

func (s *server) exportData() exportPage {
	p := exportPage{basePage: s.base("Export results", "export"), Drives: s.usb.drives()}
	for _, v := range s.stand.Stations() {
		p.Faults += len(s.stand.FaultLog(v.Config.ID))
		if v.Config.Enabled {
			p.Station++
		}
	}
	return p
}

func (s *server) handleExport(w http.ResponseWriter, r *http.Request) {
	p := s.exportData()
	p.Saved = r.URL.Query().Get("saved")
	s.render(w, "export.html", "layout", p)
}

// handleDrives is polled on the export page, so a stick shows up when
// it's plugged in without reloading.
func (s *server) handleDrives(w http.ResponseWriter, r *http.Request) {
	s.render(w, "export.html", "drives", s.usb.drives())
}

func (s *server) handleDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	var write func(io.Writer) error
	switch name {
	case "summary.csv":
		write = s.writeSummary
	case "faults.csv":
		write = s.writeFaults
	default:
		http.NotFound(w, r)
		return
	}
	stamp := time.Now().Format("2006-01-02_1504")
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	// "attachment" makes the browser save it instead of showing it.
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="motor-stand-%s-%s"`, stamp, name))
	if err := write(w); err != nil {
		log.Printf("export %s: %v", name, err)
	}
}

func (s *server) handleSaveUSB(w http.ResponseWriter, r *http.Request) {
	drive := r.FormValue("drive")
	if !s.usb.isDrive(drive) {
		p := s.exportData()
		p.Error = "That USB drive isn't mounted any more. Plug it in again and retry."
		w.WriteHeader(http.StatusUnprocessableEntity)
		s.render(w, "export.html", "layout", p)
		return
	}
	dir, err := s.saveToDrive(drive, time.Now())
	if err != nil {
		p := s.exportData()
		p.Error = "Saving to the USB stick failed: " + err.Error()
		w.WriteHeader(http.StatusInternalServerError)
		s.render(w, "export.html", "layout", p)
		return
	}
	log.Printf("export: saved to %s", dir)
	http.Redirect(w, r, "/export?saved="+url.QueryEscape(dir), http.StatusSeeOther)
}
