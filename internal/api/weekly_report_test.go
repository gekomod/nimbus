package api

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nimbus/internal/sys"
)

func reportTestEnv(t *testing.T, realloc string) (sentTexts *[]string) {
	t.Helper()
	dir := t.TempDir()
	old := []any{reportConfigFile, reportStateFile, reportRebootFile, reportRun, reportNow, reportHave, reportMounts, reportSystem, reportSend, backupConfigFile, backupStateFile, zfsAutoConfigFile, notifConfigPath}
	t.Cleanup(func() {
		reportConfigFile, reportStateFile, reportRebootFile = old[0].(string), old[1].(string), old[2].(string)
		reportRun, reportNow, reportHave = old[3].(func(string, ...string) (string, error)), old[4].(func() time.Time), old[5].(func(string) bool)
		reportMounts, reportSystem = old[6].(func() []sys.MountPoint), old[7].(func() (time.Duration, float64, float64, float64))
		reportSend = old[8].(func(string, string) (int, int))
		backupConfigFile, backupStateFile, zfsAutoConfigFile, notifConfigPath = old[9].(string), old[10].(string), old[11].(string), old[12].(string)
	})
	reportConfigFile, reportStateFile, reportRebootFile = filepath.Join(dir, "cfg.json"), filepath.Join(dir, "st.json"), filepath.Join(dir, "reboot-required")
	backupConfigFile, backupStateFile, zfsAutoConfigFile, notifConfigPath = filepath.Join(dir, "b.json"), filepath.Join(dir, "bs.json"), filepath.Join(dir, "z.json"), filepath.Join(dir, "n.json")
	reportNow = func() time.Time { return time.Date(2026, 12, 21, 8, 0, 30, 0, time.Local) } // poniedziałek
	reportHave = func(string) bool { return true }
	reportMounts = func() []sys.MountPoint {
		return []sys.MountPoint{{MountAt: "/", FS: "ext4", TotalB: 100e9, UsedB: 40e9, FreeB: 60e9}, {MountAt: "/mnt/usb", FS: "ext4", TotalB: 100e9, UsedB: 85e9, FreeB: 15e9}, {MountAt: "/tank", FS: "zfs", TotalB: 1, UsedB: 1}}
	}
	reportSystem = func() (time.Duration, float64, float64, float64) { return 23 * 24 * time.Hour, 0.42, 41, 47.6 }
	reportRun = func(name string, args ...string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case name == "zpool" && args[0] == "list":
			return "tank\t10000000000000\t9200000000000\tONLINE\nbackup\t4000000000000\t1000000000000\tDEGRADED\n", nil
		case name == "zpool" && args[0] == "status":
			return "  pool: x\n state: ONLINE\n  scan: scrub repaired 0B in 03:12:44 with 0 errors on Sun Dec 13 03:36:45 2026\nconfig:\n", nil
		case name == "lsblk":
			return `{"blockdevices":[{"name":"sda","type":"disk","model":"WDC WD40EFRX","serial":"WD-1"},{"name":"sdb","type":"disk","model":"ST8000","serial":"ZA-2"},{"name":"nvme0n1","type":"disk","model":"Samsung 980","serial":"S-3"},{"name":"zram0","type":"disk"}]}`, nil
		case name == "smartctl" && strings.HasSuffix(a, "/dev/sda"):
			return `{"smart_status":{"passed":true},"temperature":{"current":34},"ata_smart_attributes":{"table":[{"id":5,"raw":{"value":` + realloc + `}},{"id":197,"raw":{"value":0}}]}}`, nil
		case name == "smartctl" && strings.HasSuffix(a, "/dev/sdb"):
			return "Device is in STANDBY mode, exit(2)", errors.New("exit 2")
		case name == "smartctl":
			return `{"smart_status":{"passed":true},"temperature":{"current":41},"nvme_smart_health_information_log":{"critical_warning":0,"percentage_used":3,"media_errors":0}}`, nil
		case name == "docker":
			return "jellyfin\trunning\tUp 3 days\nimmich\trestarting\tRestarting (1) 5 seconds ago\nstary\texited\tExited (0) 2 weeks ago\nzepsuty\texited\tExited (1) 2 days ago\n", nil
		case name == "apt":
			return "Listing...\nopenssl/stable-security 3.0.15 amd64 [upgradable from: 3.0.14]\ncurl/stable 7.88 amd64 [upgradable from: 7.87]\n", nil
		}
		return "", nil
	}
	os.WriteFile(backupConfigFile, []byte(`{"jobs":[{"id":"j1","name":"Zdjęcia → B2","enabled":true,"schedule":"daily","time":"03:00"},{"id":"j2","name":"Dokumenty","enabled":true,"schedule":"daily","time":"02:00"}]}`), 0o644)
	os.WriteFile(backupStateFile, []byte(`{"j1":{"status":"error","message":"Fatal: unable to open repository: 403 Forbidden","last_ok":"2026-12-14T03:10:00Z"},"j2":{"status":"ok","last_ok":"2026-12-21T02:05:00+01:00"}}`), 0o644)
	var texts []string
	reportSend = func(title, text string) (int, int) { texts = append(texts, text); return 1, 0 }
	return &texts
}

func TestWeeklyReportContent(t *testing.T) {
	reportTestEnv(t, "8")
	rep := buildHealthReport(map[string]smartCounters{"WD-1": {Realloc: 5}})
	txt := rep.Text()
	for _, want := range []string{
		"📊 Raport tygodniowy",
		"Wymaga uwagi",
		"🔴 Pula backup: DEGRADED",
		"🔴 Pula tank: ONLINE, zajęte 92% (9,2 TB z 10 TB), scrub 13.12 bez błędów — prawie pełna",
		"⚠️ /mnt/usb: zajęte 85%",
		"✅ /: zajęte 40%",
		"⚠️ Dysk sda (WDC WD40EFRX): realokowane sektory: 8 (+3 od poprzedniego raportu), 34°C",
		"💤 Dysk sdb (ST8000): uśpiony",
		"✅ Dysk nvme0n1 (Samsung 980): SMART OK, 41°C",
		"🔴 Kopia „Zdjęcia → B2”: ostatnia próba nieudana (Fatal: unable to open repository: 403 Forbidden), ostatnia udana: 7 dni temu",
		"✅ Kopia „Dokumenty”: OK, ostatnia 21.12 02:05",
		"🔴 Kontener immich: ciągle się restartuje",
		"⚠️ Kontener zepsuty: zatrzymał się z błędem (kod 1)",
		"Kontenery: 1 działa, 2 zatrzymane",
		"⚠️ Aktualizacje: 2 dostępnych, w tym 1 bezpieczeństwa",
		"Działa od 23 dni, RAM 41%, obciążenie 0,42, CPU 48°C",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("brak %q", want)
		}
	}
	if strings.Contains(txt, "zram") || strings.Contains(txt, "Kontener stary") {
		t.Error("zbędne pozycje")
	}
	// krytyczne na początku listy spraw
	if rep.Issues[0].Level != "crit" || rep.Issues[len(rep.Issues)-1].Level != "warn" {
		t.Errorf("kolejność: %+v", rep.Issues)
	}
	if rep.smartNext["WD-1"].Realloc != 8 {
		t.Error("liczniki SMART nie zapamiętane")
	}
	if !strings.Contains(txt, "Auto-migawki") && !strings.Contains(txt, "Kopia") {
		t.Error("sekcja ochrony danych")
	}
}

func TestWeeklyReportScheduleAndState(t *testing.T) {
	texts := reportTestEnv(t, "8")
	writeJSONFile(reportConfigFile, WeeklyReportConfig{Enabled: true, Weekday: 0, Time: "08:00"}, 0o644)
	wait := func() {
		for i := 0; i < 200; i++ {
			reportMu.Lock()
			r := reportRunning
			reportMu.Unlock()
			if !r {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	weeklyReportTick()
	wait()
	weeklyReportTick() // ten sam termin — drugi raz nie
	wait()
	if len(*texts) != 1 {
		t.Fatalf("wysłano %d razy", len(*texts))
	}
	st := readWeeklyReportState()
	if st.Smart["WD-1"].Realloc != 8 || st.LastResult != "wysłano (1 kanał)" {
		t.Fatalf("stan: %+v", st)
	}
	// tydzień później: liczniki porównane z zapisanymi
	reportNow = func() time.Time { return time.Date(2026, 12, 28, 8, 1, 0, 0, time.Local) }
	weeklyReportTick()
	wait()
	if len(*texts) != 2 || strings.Contains((*texts)[1], "od poprzedniego raportu") {
		t.Fatalf("drugi raport: %d", len(*texts))
	}
	// zaległy termin (serwer był wyłączony) — pomijany
	reportNow = func() time.Time { return time.Date(2027, 1, 4, 20, 0, 0, 0, time.Local) }
	weeklyReportTick()
	wait()
	if len(*texts) != 2 {
		t.Fatal("wysłał zaległy raport")
	}
}

func TestWeeklyReportOnlyIssues(t *testing.T) {
	texts := reportTestEnv(t, "0")
	reportRun = func(name string, args ...string) (string, error) {
		if name == "apt" {
			return "Listing...\n", nil
		}
		return "", errors.New("brak")
	}
	reportMounts = func() []sys.MountPoint { return nil }
	os.WriteFile(backupStateFile, []byte(`{"j1":{"status":"ok","last_ok":"2026-12-21T03:05:00+01:00"},"j2":{"status":"ok","last_ok":"2026-12-21T02:05:00+01:00"}}`), 0o644)
	writeJSONFile(reportConfigFile, WeeklyReportConfig{Enabled: true, Time: "08:00", OnlyIssues: true}, 0o644)
	_, _, skipped, rep := sendWeeklyReport(false)
	if !skipped || len(*texts) != 0 || len(rep.Issues) != 0 {
		t.Fatalf("bez problemów nie powinien wysyłać: %v %+v", skipped, rep.Issues)
	}
	if !strings.Contains(rep.Text(), "Wszystko w porządku") {
		t.Error(rep.Text())
	}
	if _, _, skipped, _ := sendWeeklyReport(true); skipped || len(*texts) != 1 {
		t.Fatal("„Wyślij teraz” wysyła zawsze")
	}
}
