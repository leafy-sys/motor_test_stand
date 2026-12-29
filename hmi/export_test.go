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
	h, err := openHistory(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	at := time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local)
	f := testFields
	f.UnitID = `motor "A", #7` // quotes and commas must survive CSV
	ti, err := h.createTest(1, f, defaultConfig(1, "Dryer"), defaultProfile(), at)
	if err != nil {
		t.Fatal(err)
	}
	h.addFault(ti.ID, Fault{Code: FaultStartSwitchStuck, At: at, Cycle: 42, State: StateOn, PhaseS: 1.8, MainA: 7.1, StartA: 8.4})
	h.addCycle(ti.ID, CycleRecord{Cycle: 1, At: at, OnS: 30, MainAvgA: 5.123, Samples: 140})
	ti, _ = h.test(ti.ID)

	var tests, flt, cyc bytes.Buffer
	if err := writeTestsCSV(&tests, []TestInfo{ti}); err != nil {
		t.Fatal(err)
	}
	if err := writeFaultsCSV(&flt, []TestInfo{ti}, h.faults); err != nil {
		t.Fatal(err)
	}
	if err := writeCyclesCSV(&cyc, []TestInfo{ti}, h.eachCycle); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&tests).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("tests.csv: %v %q", err, rows)
	}
	if rows[1][0] != "MTS-2026-0001" || rows[1][3] != `motor "A", #7` || rows[1][17] != "1" {
		t.Errorf("tests row = %q", rows[1])
	}
	frows, _ := csv.NewReader(&flt).ReadAll()
	if len(frows) != 2 || frows[1][0] != "MTS-2026-0001" || frows[1][4] != "42" || frows[1][9] != "7.10" {
		t.Errorf("faults rows = %q", frows)
	}
	crows, _ := csv.NewReader(&cyc).ReadAll()
	if len(crows) != 2 || crows[1][3] != "1" || crows[1][6] != "5.123" {
		t.Errorf("cycles rows = %q", crows)
	}
}

func TestSaveToDriveWritesAllFiles(t *testing.T) {
	h, _ := openHistory(":memory:")
	defer h.Close()
	ti, _ := h.createTest(1, testFields, defaultConfig(1, "Dryer"), defaultProfile(), time.Now())
	s := &server{hist: h}
	drive := t.TempDir() // stands in for /media/<user>/STICK
	dir, err := s.saveToDrive(drive, []TestInfo{ti}, time.Date(2026, 12, 16, 14, 5, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if want := drive + "/motor-stand-results-2026-12-16_1405"; dir != want {
		t.Errorf("dir = %s, want %s", dir, want)
	}
	for _, f := range []string{"tests.csv", "faults.csv", "cycles.csv"} {
		b, err := os.ReadFile(dir + "/" + f)
		if err != nil || len(b) == 0 {
			t.Errorf("%s: %v (%d bytes)", f, err, len(b))
		}
	}
}
