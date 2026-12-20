package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Konserwacja dysków: testy SMART według harmonogramu (krótki co tydzień, długi
// co miesiąc) z powiadomieniem o nieudanym teście, scrub pul co miesiąc (gdy nie
// robi tego system) i powiadomienie, gdy scrub znajdzie lub naprawi błędy.

type maintWeekly struct {
	Enabled bool   `json:"enabled"`
	Weekday int    `json:"weekday"` // 0 = poniedziałek
	Time    string `json:"time"`
}

type maintMonthly struct {
	Enabled bool   `json:"enabled"`
	Day     int    `json:"day"` // 1–28
	Time    string `json:"time"`
}

type MaintenanceConfig struct {
	Short maintWeekly  `json:"short"`
	Long  maintMonthly `json:"long"`
	Scrub maintMonthly `json:"scrub"` // używane tylko, gdy system sam nie uruchamia scrubu
}

type maintTest struct {
	Disk     string    `json:"disk"`
	Serial   string    `json:"serial"`
	Model    string    `json:"model"`
	Type     string    `json:"type"`   // short | long
	Status   string    `json:"status"` // running | passed | failed | error
	Progress int       `json:"progress"`
	Result   string    `json:"result"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
}

type maintState struct {
	ShortSlot time.Time            `json:"short_slot"`
	LongSlot  time.Time            `json:"long_slot"`
	ScrubSlot time.Time            `json:"scrub_slot"`
	Tests     map[string]maintTest `json:"tests"` // numer seryjny (albo nazwa) → ostatni test
	Scans     map[string]string    `json:"scans"` // pula → ostatnio widziany wynik scrubu
	LastPoll  time.Time            `json:"last_poll"`
}

var (
	maintConfigFile      = "/etc/nas-panel/maintenance.json"
	maintStateFile       = "/var/lib/nimbus/maintenance-state.json"
	maintSystemScrubFile = "/etc/cron.d/zfsutils-linux"
	maintRun             = runCmd
	maintNow             = time.Now
	maintResolve         = resolveSmartArgs
	maintHave            = isInstalled
	maintNotify          = func(title, msg, sev string) { dataProtectNotify(title, msg, sev) }
	maintMu              sync.Mutex
	maintRepairedRe      = regexp.MustCompile(`scrub repaired (\S+)`)
)

func readMaintenanceConfig() MaintenanceConfig {
	c := MaintenanceConfig{
		Short: maintWeekly{Enabled: true, Weekday: 6, Time: "03:00"},
		Long:  maintMonthly{Enabled: true, Day: 1, Time: "01:00"},
		Scrub: maintMonthly{Enabled: true, Day: 8, Time: "02:00"},
	}
	if b, err := os.ReadFile(maintConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func readMaintState() maintState {
	var s maintState
	if b, err := os.ReadFile(maintStateFile); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Tests == nil {
		s.Tests = map[string]maintTest{}
	}
	if s.Scans == nil {
		s.Scans = map[string]string{}
	}
	return s
}

func maintSystemScrub() bool {
	b, err := os.ReadFile(maintSystemScrubFile)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") && strings.Contains(t, "scrub") {
			return true
		}
	}
	return false
}

func monthlySlot(m maintMonthly, now time.Time) time.Time {
	h, _ := strconv.Atoi(m.Time[:2])
	mi, _ := strconv.Atoi(m.Time[3:])
	slot := time.Date(now.Year(), now.Month(), m.Day, h, mi, 0, 0, now.Location())
	if slot.After(now) {
		slot = slot.AddDate(0, -1, 0)
	}
	return slot
}

func weeklySlot(w maintWeekly, now time.Time) time.Time {
	_, slot := backupDue(BackupJob{Enabled: true, Schedule: "weekly", Time: w.Time, Weekday: w.Weekday}, BackupState{}, now)
	return slot
}

type maintDisk struct {
	Name, Model, Serial, Tran string
}

func maintDisks() []maintDisk {
	out, err := maintRun("lsblk", "-J", "-d", "-o", "NAME,TYPE,MODEL,SERIAL,TRAN")
	if err != nil {
		return nil
	}
	var lb struct {
		Blockdevices []struct{ Name, Type, Model, Serial, Tran string } `json:"blockdevices"`
	}
	_ = json.Unmarshal([]byte(out), &lb)
	var disks []maintDisk
	for _, d := range lb.Blockdevices {
		if d.Type != "disk" || strings.HasPrefix(d.Name, "zram") || strings.HasPrefix(d.Name, "loop") || strings.HasPrefix(d.Name, "nbd") {
			continue
		}
		disks = append(disks, maintDisk{d.Name, strings.TrimSpace(d.Model), strings.TrimSpace(d.Serial), d.Tran})
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].Name < disks[j].Name })
	return disks
}

func (d maintDisk) key() string {
	if d.Serial != "" {
		return d.Serial
	}
	return d.Name
}

// smartSelfTest odczytuje stan testu: running + postęp albo wynik ostatniego testu.
type smartSelfTest struct {
	Running  bool
	Progress int
	Has      bool // jest wpis w dzienniku testów
	Passed   bool
	Result   string
}

func parseSmartSelfTest(out string) smartSelfTest {
	var d struct {
		Ata struct {
			SelfTest struct {
				Status struct {
					Value     int    `json:"value"`
					String    string `json:"string"`
					Remaining int    `json:"remaining_percent"`
				} `json:"status"`
			} `json:"self_test"`
		} `json:"ata_smart_data"`
		AtaLog struct {
			Standard struct {
				Table []struct {
					Status struct {
						String string `json:"string"`
						Passed *bool  `json:"passed"`
					} `json:"status"`
				} `json:"table"`
			} `json:"standard"`
		} `json:"ata_smart_self_test_log"`
		Nvme *struct {
			Current struct {
				Value int `json:"value"`
			} `json:"current_self_test_operation"`
			Percent int `json:"current_self_test_completion_percent"`
			Table   []struct {
				Result struct {
					Value  int    `json:"value"`
					String string `json:"string"`
				} `json:"self_test_result"`
			} `json:"table"`
		} `json:"nvme_self_test_log"`
	}
	var r smartSelfTest
	if json.Unmarshal([]byte(safeJSON(out)), &d) != nil {
		return r
	}
	if d.Nvme != nil {
		if d.Nvme.Current.Value != 0 {
			r.Running, r.Progress = true, d.Nvme.Percent
			return r
		}
		if len(d.Nvme.Table) > 0 {
			r.Has, r.Passed, r.Result = true, d.Nvme.Table[0].Result.Value == 0, d.Nvme.Table[0].Result.String
		}
		return r
	}
	// ATA: wartość 0xF0–0xFF = test w toku, niższe 4 bity = pozostało ×10%
	if v := d.Ata.SelfTest.Status.Value; v>>4 == 15 {
		r.Running = true
		r.Progress = 100 - (v&0xF)*10
		if d.Ata.SelfTest.Status.Remaining > 0 {
			r.Progress = 100 - d.Ata.SelfTest.Status.Remaining
		}
		return r
	}
	if t := d.AtaLog.Standard.Table; len(t) > 0 {
		r.Has, r.Result = true, t[0].Status.String
		r.Passed = t[0].Status.Passed != nil && *t[0].Status.Passed
	}
	return r
}

// maintStartTests uruchamia test każdego dysku (poza tymi, na których test trwa).
func maintStartTests(kind string) (started int, errs []string) {
	now := maintNow()
	st := readMaintState()
	for _, d := range maintDisks() {
		if prev, ok := st.Tests[d.key()]; ok && prev.Status == "running" && now.Sub(prev.Started) < 30*time.Hour {
			continue
		}
		t := maintTest{Disk: d.Name, Serial: d.Serial, Model: d.Model, Type: kind, Started: now, Status: "running"}
		args, err := maintResolve(d.Name, []string{"-t", kind})
		var out string
		if err == nil {
			out, err = maintRun("smartctl", args...)
		}
		if err != nil {
			msg := err.Error()
			if out != "" {
				msg = lastLines(dockerCommandError(out, err), 1)
			}
			t.Status, t.Result, t.Finished = "error", "nie udało się uruchomić testu: "+msg, now
			errs = append(errs, d.Name+": "+msg)
		} else {
			started++
		}
		st.Tests[d.key()] = t
	}
	st.LastPoll = now
	_ = writeJSONFile(maintStateFile, st, 0o644)
	return
}

// maintPoll sprawdza testy w toku; nieudany test → powiadomienie.
func maintPoll() {
	now := maintNow()
	st := readMaintState()
	names := map[string]string{}
	for _, d := range maintDisks() {
		names[d.key()] = d.Name
	}
	for k, t := range st.Tests {
		if t.Status != "running" {
			continue
		}
		name := names[k]
		if name == "" {
			continue // dysk zniknął — spróbujemy później
		}
		args, err := maintResolve(name, []string{"-c", "-l", "selftest", "-j"})
		if err != nil {
			continue
		}
		out, _ := maintRun("smartctl", args...)
		r := parseSmartSelfTest(out)
		switch {
		case r.Running:
			t.Progress = r.Progress
		case r.Has:
			t.Finished, t.Progress, t.Result = now, 100, r.Result
			if r.Passed {
				t.Status = "passed"
			} else {
				t.Status = "failed"
				what := "krótki"
				if t.Type == "long" {
					what = "długi"
				}
				label := name
				if t.Model != "" {
					label += " (" + t.Model + ")"
				}
				maintNotify("Test SMART nieudany: "+label, fmt.Sprintf("Test %s dysku %s zakończył się błędem: %s. Dysk może się psuć — sprawdź kopię zapasową i przygotuj wymianę.", what, label, r.Result), "crit")
			}
		case now.Sub(t.Started) > 30*time.Hour:
			t.Status, t.Finished, t.Result = "error", now, "test się nie zakończył (przerwany — np. uśpienie albo restart dysku)"
		}
		st.Tests[k] = t
	}
	st.LastPoll = now
	_ = writeJSONFile(maintStateFile, st, 0o644)
}

// maintWatchScrubs: zakończony scrub z błędami albo naprawami → powiadomienie.
func maintWatchScrubs() {
	if !maintHave("zpool") {
		return
	}
	out, err := maintRun("zpool", "list", "-H", "-o", "name")
	if err != nil {
		return
	}
	st := readMaintState()
	for _, pool := range strings.Fields(out) {
		status, _ := maintRun("zpool", "status", pool)
		scan := parseZpoolScan(status)
		prev, seen := st.Scans[pool]
		st.Scans[pool] = scan
		if !seen || prev == scan {
			continue
		}
		if strings.HasPrefix(scan, "resilvered") && strings.Contains(prev, "resilver in progress") {
			n := 0
			if m := reportScrubRe.FindStringSubmatch(scan); m != nil {
				n, _ = strconv.Atoi(m[1])
			}
			if n > 0 {
				maintNotify("Odbudowa puli "+pool+" zakończona z błędami", fmt.Sprintf("Odbudowa (resilver) puli %s skończyła się, ale %d bloków nie dało się odtworzyć. Uszkodzone pliki: zpool status -v %s.", pool, n, pool), "crit")
			} else {
				maintNotify("Odbudowa puli "+pool+" zakończona", "Nowy dysk ma już komplet danych — pula znów ma pełną nadmiarowość.", "info")
			}
			continue
		}
		if !strings.HasPrefix(scan, "scrub repaired") {
			continue
		}
		errorsN := 0
		if m := reportScrubRe.FindStringSubmatch(scan); m != nil {
			errorsN, _ = strconv.Atoi(m[1])
		}
		repaired := ""
		if m := maintRepairedRe.FindStringSubmatch(scan); m != nil && m[1] != "0B" && m[1] != "0" {
			repaired = m[1]
		}
		switch {
		case errorsN > 0:
			maintNotify("Scrub puli "+pool+": błędy danych", fmt.Sprintf("Sprawdzanie puli %s znalazło %d błędów, których nie dało się naprawić. Uszkodzone pliki: zpool status -v %s. Przywróć je z kopii zapasowej i sprawdź dyski.", pool, errorsN, pool), "crit")
		case repaired != "":
			maintNotify("Scrub puli "+pool+": naprawiono błędy", fmt.Sprintf("Sprawdzanie puli %s naprawiło %s uszkodzonych danych z kopii nadmiarowej. Dane są całe, ale któryś dysk mógł zwracać błędy — sprawdź SMART.", pool, repaired), "warn")
		}
	}
	_ = writeJSONFile(maintStateFile, st, 0o644)
}

func maintStartScrubs() []string {
	var errs []string
	out, err := maintRun("zpool", "list", "-H", "-o", "name")
	if err != nil {
		return []string{"zpool: " + lastLines(out, 1)}
	}
	for _, pool := range strings.Fields(out) {
		status, _ := maintRun("zpool", "status", pool)
		if strings.Contains(parseZpoolScan(status), "in progress") {
			continue
		}
		if o, err := maintRun("zpool", "scrub", pool); err != nil {
			errs = append(errs, pool+": "+lastLines(dockerCommandError(o, err), 1))
		}
	}
	return errs
}

// maintDue: termin przypada, gdy slot jest nowszy niż zapisany. Zaległy o ponad
// 6 godzin (serwer był wyłączony) jest tylko zapisywany — bez uruchamiania.
func maintDue(slot time.Time, last *time.Time, now time.Time) bool {
	if !slot.After(*last) {
		return false
	}
	*last = slot
	return now.Sub(slot) <= 6*time.Hour
}

// maintenanceTick — co minutę.
func maintenanceTick() {
	if !maintMu.TryLock() {
		return
	}
	defer maintMu.Unlock()
	c := readMaintenanceConfig()
	now := maintNow()
	st := readMaintState()
	runShort, runLong, runScrub := false, false, false
	if c.Short.Enabled && powerTimeRe.MatchString(c.Short.Time) {
		runShort = maintDue(weeklySlot(c.Short, now), &st.ShortSlot, now)
	}
	if c.Long.Enabled && powerTimeRe.MatchString(c.Long.Time) && c.Long.Day >= 1 && c.Long.Day <= 28 {
		runLong = maintDue(monthlySlot(c.Long, now), &st.LongSlot, now)
	}
	if c.Scrub.Enabled && !maintSystemScrub() && powerTimeRe.MatchString(c.Scrub.Time) && c.Scrub.Day >= 1 && c.Scrub.Day <= 28 {
		runScrub = maintDue(monthlySlot(c.Scrub, now), &st.ScrubSlot, now)
	}
	_ = writeJSONFile(maintStateFile, st, 0o644)
	hasSmart := maintHave("smartctl")
	if runLong && hasSmart {
		maintStartTests("long")
	} else if runShort && hasSmart { // długi test obejmuje krótki
		maintStartTests("short")
	}
	if runScrub && maintHave("zpool") {
		if errs := maintStartScrubs(); len(errs) > 0 {
			maintNotify("Nie udało się uruchomić scrubu", strings.Join(errs, "\n"), "warn")
		}
	}
	st = readMaintState()
	if now.Sub(st.LastPoll) >= 10*time.Minute {
		running := false
		for _, t := range st.Tests {
			running = running || t.Status == "running"
		}
		if running && hasSmart {
			maintPoll()
		} else {
			st.LastPoll = now
			_ = writeJSONFile(maintStateFile, st, 0o644)
		}
		maintWatchScrubs()
	}
}

// GET/POST /api/maintenance, POST /api/maintenance/run {kind: short|long|scrub}
func (s *Server) handleMaintenance(w http.ResponseWriter, r *http.Request) {
	switch strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/maintenance"), "/") {
	case "":
		switch r.Method {
		case http.MethodGet:
			maintMu.Lock()
			if st := readMaintState(); maintHave("smartctl") {
				for _, t := range st.Tests {
					if t.Status == "running" {
						maintPoll() // świeży postęp przy otwarciu ekranu
						break
					}
				}
			}
			st := readMaintState()
			maintMu.Unlock()
			type diskRow struct {
				Name   string     `json:"name"`
				Model  string     `json:"model"`
				Serial string     `json:"serial"`
				Tran   string     `json:"tran"`
				Last   *maintTest `json:"last"`
			}
			rows := []diskRow{}
			for _, d := range maintDisks() {
				row := diskRow{Name: d.Name, Model: d.Model, Serial: d.Serial, Tran: d.Tran}
				if t, ok := st.Tests[d.key()]; ok {
					t := t
					row.Last = &t
				}
				rows = append(rows, row)
			}
			c := readMaintenanceConfig()
			now := maintNow()
			next := map[string]any{}
			if c.Short.Enabled && powerTimeRe.MatchString(c.Short.Time) {
				next["short"] = weeklySlot(c.Short, now).AddDate(0, 0, 7)
			}
			if c.Long.Enabled && powerTimeRe.MatchString(c.Long.Time) && c.Long.Day >= 1 && c.Long.Day <= 28 {
				next["long"] = monthlySlot(c.Long, now).AddDate(0, 1, 0)
			}
			jsonOK(w, map[string]any{"config": c, "disks": rows, "next": next, "system_scrub": maintSystemScrub(),
				"smartctl": maintHave("smartctl"), "zfs": maintHave("zpool")})
		case http.MethodPost:
			var c MaintenanceConfig
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&c) != nil {
				jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
				return
			}
			if !powerTimeRe.MatchString(c.Short.Time) || !powerTimeRe.MatchString(c.Long.Time) || !powerTimeRe.MatchString(c.Scrub.Time) ||
				c.Short.Weekday < 0 || c.Short.Weekday > 6 || c.Long.Day < 1 || c.Long.Day > 28 || c.Scrub.Day < 1 || c.Scrub.Day > 28 {
				jsonErr(w, "nieprawidłowy dzień lub godzina (dzień miesiąca 1–28)", http.StatusBadRequest)
				return
			}
			if err := writeJSONFile(maintConfigFile, c, 0o644); err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			// nowy harmonogram nie uruchamia od razu „zaległych” terminów
			maintMu.Lock()
			st := readMaintState()
			now := maintNow()
			for _, p := range []struct {
				slot time.Time
				last *time.Time
			}{{weeklySlot(c.Short, now), &st.ShortSlot}, {monthlySlot(c.Long, now), &st.LongSlot}, {monthlySlot(c.Scrub, now), &st.ScrubSlot}} {
				if p.slot.After(*p.last) {
					*p.last = p.slot
				}
			}
			_ = writeJSONFile(maintStateFile, st, 0o644)
			maintMu.Unlock()
			jsonOK(w, map[string]string{"status": "ok"})
		default:
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	case "run":
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Kind string `json:"kind"`
		}
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req)
		maintMu.Lock()
		defer maintMu.Unlock()
		switch req.Kind {
		case "short", "long":
			if !maintHave("smartctl") {
				jsonErr(w, "brak smartctl — doinstaluj moduł smartmontools", http.StatusBadRequest)
				return
			}
			n, errs := maintStartTests(req.Kind)
			jsonOK(w, map[string]any{"started": n, "errors": errs})
		case "scrub":
			if !maintHave("zpool") {
				jsonErr(w, "brak ZFS", http.StatusBadRequest)
				return
			}
			jsonOK(w, map[string]any{"errors": maintStartScrubs()})
		default:
			jsonErr(w, "nieznany rodzaj", http.StatusBadRequest)
		}
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}
