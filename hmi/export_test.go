package main

import (
	"bytes"
	"encoding/csv"
	"os"
	"testing"
	"time"
)

func TestUSBDrivesFromMounts(t *testing.T) {
	mounts := t.TempDir() + "/mounts"
	os.WriteFile(mounts, []byte(`/dev/mmcblk0p2 / ext4 rw,noatime 0 0
/dev/sda1 /media/robert/MY\040STICK vfat rw,nosuid 0 0
/dev/sdb1 /run/media/pi/DATA exfat rw 0 0
tmpfs /run/user/1000 tmpfs rw 0 0
/dev/sdc1 /media/ vfat rw 0 0
`), 0o644)
	u := usbFinder{mounts: mounts, prefixes: []string{"/media/", "/run/media/"}}
	d := u.drives()
	if len(d) != 2 || d[0].Path != "/media/robert/MY STICK" || d[0].Name != "MY STICK" || d[1].Name != "DATA" {
		t.Fatalf("drives = %+v", d)
	}
	if !u.isDrive("/media/robert/MY STICK") || u.isDrive("/etc") || u.isDrive("/media/") {
		t.Error("isDrive accepts the wrong paths")
	}
}

func TestCSVExport(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local)
	f := Fault{Code: FaultStartSwitchStuck, At: at, Cycle: 42, State: StateOn, PhaseS: 1.8, MainA: 7.1, StartA: 8.4}
	stations := []StationView{
		{Config: StationConfig{ID: 1, Enabled: true, Label: `motor "A", #7`, Profile: "Dryer", OnTimeS: 30, OffTimeS: 30},
			Counters: Counters{Cycles: 1234, OnSeconds: 7200}, State: StateFaulted, Fault: &f},
		{Config: StationConfig{ID: 2}, State: StateDisabled},
	}
	log := func(id int) []Fault {
		if id == 1 {
			return []Fault{f}
		}
		return nil
	}

	var sum, flt bytes.Buffer
	if err := writeSummaryCSV(&sum, stations, func(id int) int { return len(log(id)) }, at); err != nil {
		t.Fatal(err)
	}
	if err := writeFaultsCSV(&flt, stations, log); err != nil {
		t.Fatal(err)
	}

	// Read back with a CSV reader: the quotes and comma in the label must survive.
	rows, err := csv.NewReader(&sum).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("summary rows %d, %v", len(rows), err)
	}
	if rows[1][1] != `motor "A", #7` || rows[1][5] != "1234" || rows[1][7] != "2.000" || rows[1][11] != "Start switch stuck closed" {
		t.Errorf("summary row = %q", rows[1])
	}
	frows, _ := csv.NewReader(&flt).ReadAll()
	if len(frows) != 2 || frows[1][3] != "42" || frows[1][8] != "7.10" {
		t.Errorf("faults rows = %q", frows)
	}
}

func TestSaveToDriveWritesBothFiles(t *testing.T) {
	r := startRig(t, nil, fast(0), fast(6))
	s := &server{stand: r.c}
	drive := t.TempDir() // stands in for /media/<user>/STICK
	dir, err := s.saveToDrive(drive, time.Date(2026, 12, 16, 14, 5, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if want := drive + "/motor-stand-results-2026-12-16_1405"; dir != want {
		t.Errorf("dir = %s, want %s", dir, want)
	}
	for _, f := range []string{"summary.csv", "faults.csv"} {
		b, err := os.ReadFile(dir + "/" + f)
		if err != nil || len(b) == 0 {
			t.Errorf("%s: %v (%d bytes)", f, err, len(b))
		}
	}
}
