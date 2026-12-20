package api

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseSmartSelfTest(t *testing.T) {
	cases := []struct {
		name, js        string
		running, passed bool
		progress        int
		result          string
	}{
		{"ATA w toku", `{"ata_smart_data":{"self_test":{"status":{"value":249,"string":"in progress, 90% remaining","remaining_percent":90}}}}`, true, false, 10, ""},
		{"ATA OK", `{"ata_smart_data":{"self_test":{"status":{"value":0,"string":"completed without error","passed":true}}},"ata_smart_self_test_log":{"standard":{"table":[{"status":{"value":0,"string":"Completed without error","passed":true}}]}}}`, false, true, 0, "Completed without error"},
		{"ATA błąd", `{"ata_smart_data":{"self_test":{"status":{"value":121,"string":"completed: read failure","passed":false}}},"ata_smart_self_test_log":{"standard":{"table":[{"status":{"value":7,"string":"Completed: read failure","passed":false}}]}}}`, false, false, 0, "Completed: read failure"},
		{"NVMe w toku", `{"nvme_self_test_log":{"current_self_test_operation":{"value":2},"current_self_test_completion_percent":35,"table":[]}}`, true, false, 35, ""},
		{"NVMe OK", `{"nvme_self_test_log":{"current_self_test_operation":{"value":0},"table":[{"self_test_result":{"value":0,"string":"Completed without error"}}]}}`, false, true, 0, "Completed without error"},
	}
	for _, c := range cases {
		r := parseSmartSelfTest(c.js)
		if r.Running != c.running || r.Progress != c.progress || (!c.running && (r.Passed != c.passed || r.Result != c.result || !r.Has)) {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

type maintEnv struct {
	calls  []string
	notes  []string
	selfTe map[string]string // dysk → JSON z -l selftest
	scan   map[string]string // pula → linia scan
}

func maintTestEnv(t *testing.T) *maintEnv {
	t.Helper()
	dir := t.TempDir()
	e := &maintEnv{selfTe: map[string]string{}, scan: map[string]string{"tank": "scrub repaired 0B in 01:00:00 with 0 errors on Sun Dec 13 03:36:45 2026"}}
	oldC, oldS, oldF, oldRun, oldNow, oldRes, oldHave, oldNot := maintConfigFile, maintStateFile, maintSystemScrubFile, maintRun, maintNow, maintResolve, maintHave, maintNotify
	t.Cleanup(func() {
		maintConfigFile, maintStateFile, maintSystemScrubFile, maintRun, maintNow, maintResolve, maintHave, maintNotify = oldC, oldS, oldF, oldRun, oldNow, oldRes, oldHave, oldNot
	})
	maintConfigFile, maintStateFile, maintSystemScrubFile = filepath.Join(dir, "m.json"), filepath.Join(dir, "ms.json"), filepath.Join(dir, "cron")
	maintHave = func(string) bool { return true }
	maintResolve = func(dev string, base []string) ([]string, error) {
		return append(append([]string{}, base...), "/dev/"+dev), nil
	}
	maintNotify = func(title, msg, sev string) { e.notes = append(e.notes, sev+": "+title) }
	maintRun = func(name string, args ...string) (string, error) {
		a := strings.Join(args, " ")
		e.calls = append(e.calls, name+" "+a)
		switch {
		case name == "lsblk":
			return `{"blockdevices":[{"name":"sda","type":"disk","model":"WDC WD40EFRX","serial":"WD-1"},{"name":"sdb","type":"disk","model":"Elements","serial":"USB-2","tran":"usb"},{"name":"zram0","type":"disk"}]}`, nil
		case name == "smartctl" && strings.Contains(a, "-t") && strings.HasSuffix(a, "/dev/sdb"):
			return "SMART command failed: Unsupported", errors.New("exit 4")
		case name == "smartctl" && strings.Contains(a, "-t"):
			return "", nil
		case name == "smartctl":
			return e.selfTe[strings.TrimPrefix(args[len(args)-1], "/dev/")], nil
		case name == "zpool" && args[0] == "list":
			return "tank\n", nil
		case name == "zpool" && args[0] == "status":
			return "  pool: tank\n  scan: " + e.scan[args[1]] + "\nconfig:\n", nil
		}
		return "", nil
	}
	return e
}

func TestMaintenanceScheduleAndFailedTest(t *testing.T) {
	e := maintTestEnv(t)
	writeJSONFile(maintConfigFile, MaintenanceConfig{Short: maintWeekly{true, 6, "03:00"}, Long: maintMonthly{true, 1, "01:00"}, Scrub: maintMonthly{true, 8, "02:00"}}, 0o644)
	at := time.Date(2026, 12, 20, 3, 0, 30, 0, time.Local) // niedziela
	maintNow = func() time.Time { return at }
	maintenanceTick()
	maintenanceTick()
	short := 0
	for _, c := range e.calls {
		if strings.HasPrefix(c, "smartctl -t short") {
			short++
		}
	}
	if short != 2 {
		t.Fatalf("testy krótkie: %d (%v)", short, e.calls)
	}
	st := readMaintState()
	if st.Tests["WD-1"].Status != "running" || st.Tests["USB-2"].Status != "error" || !strings.Contains(st.Tests["USB-2"].Result, "Unsupported") {
		t.Fatalf("stan: %+v", st.Tests)
	}
	// po 10 min: test sda nieudany → powiadomienie krytyczne
	e.selfTe["sda"] = `{"ata_smart_data":{"self_test":{"status":{"value":121}}},"ata_smart_self_test_log":{"standard":{"table":[{"status":{"string":"Completed: read failure","passed":false}}]}}}`
	at = at.Add(11 * time.Minute)
	maintenanceTick()
	st = readMaintState()
	if st.Tests["WD-1"].Status != "failed" || len(e.notes) != 1 || !strings.HasPrefix(e.notes[0], "crit: Test SMART nieudany: sda (WDC WD40EFRX)") {
		t.Fatalf("wynik: %+v %v", st.Tests["WD-1"], e.notes)
	}
	// 1. dzień miesiąca: długi test zamiast krótkiego
	e.calls = nil
	at = time.Date(2027, 1, 1, 1, 0, 30, 0, time.Local)
	maintenanceTick()
	if !strings.Contains(strings.Join(e.calls, "|"), "smartctl -t long /dev/sda") {
		t.Fatalf("długi test: %v", e.calls)
	}
	// zaległy termin (serwer był wyłączony) — bez uruchamiania
	e.calls = nil
	at = time.Date(2027, 1, 3, 20, 0, 0, 0, time.Local)
	maintenanceTick()
	if strings.Contains(strings.Join(e.calls, "|"), "-t short") {
		t.Fatal("uruchomił zaległy test")
	}
}

func TestMaintenanceScrubScheduleAndAlerts(t *testing.T) {
	e := maintTestEnv(t)
	writeJSONFile(maintConfigFile, MaintenanceConfig{Short: maintWeekly{false, 6, "03:00"}, Long: maintMonthly{false, 1, "01:00"}, Scrub: maintMonthly{true, 8, "02:00"}}, 0o644)
	os.WriteFile(maintSystemScrubFile, []byte("# scrub co miesiąc\n24 0 8-14 * * root if [ $(date +\\%w) -eq 0 ] && [ -x /usr/lib/zfs-linux/scrub ]; then /usr/lib/zfs-linux/scrub; fi\n"), 0o644)
	at := time.Date(2027, 1, 8, 2, 0, 30, 0, time.Local)
	maintNow = func() time.Time { return at }
	maintenanceTick()
	if strings.Contains(strings.Join(e.calls, "|"), "zpool scrub") {
		t.Fatal("system już robi scrub — panel nie powinien")
	}
	os.Remove(maintSystemScrubFile)
	at = time.Date(2027, 2, 8, 2, 0, 30, 0, time.Local)
	maintenanceTick()
	if !strings.Contains(strings.Join(e.calls, "|"), "zpool scrub tank") {
		t.Fatalf("scrub panelu: %v", e.calls)
	}
	// scrub w toku → zakończony z naprawą → ostrzeżenie; potem z błędami → krytyczne
	e.scan["tank"] = "scrub in progress since Mon Feb  8 02:00:31 2027"
	at = at.Add(20 * time.Minute)
	maintenanceTick()
	e.scan["tank"] = "scrub repaired 128K in 05:12:00 with 0 errors on Mon Feb  8 07:12:31 2027"
	at = at.Add(20 * time.Minute)
	maintenanceTick()
	e.scan["tank"] = "scrub repaired 0B in 05:12:00 with 3 errors on Mon Mar  8 07:12:31 2027"
	at = at.Add(20 * time.Minute)
	maintenanceTick()
	if len(e.notes) != 2 || !strings.HasPrefix(e.notes[0], "warn: Scrub puli tank: naprawiono") || !strings.HasPrefix(e.notes[1], "crit: Scrub puli tank: błędy") {
		t.Fatalf("powiadomienia: %v", e.notes)
	}
}
