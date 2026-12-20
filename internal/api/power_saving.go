package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Oszczędzanie energii:
//   - usypianie dysków HDD po bezczynności (hdparm -S), trwale przez regułę udev,
//   - tryb pracy procesora (cpufreq governor / EPP), trwale przez tmpfiles.d,
//   - harmonogram: wyłączenie serwera o danej porze i automatyczne włączenie
//     (rtcwake — budzik w zegarze płyty głównej).

type PowerSchedule struct {
	Enabled bool    `json:"enabled"`
	Off     string  `json:"off"`  // HH:MM
	On      string  `json:"on"`   // HH:MM
	Days    [7]bool `json:"days"` // dni wyłączania, 0 = poniedziałek
}

type PowerConfig struct {
	Disks    map[string]int `json:"disks"` // numer seryjny → minuty do uśpienia (0 = nigdy)
	Governor string         `json:"governor"`
	EPP      string         `json:"epp"`
	Schedule PowerSchedule  `json:"schedule"`
}

type powerState struct {
	LastOff time.Time `json:"last_off"` // pora wyłączenia już obsłużona
}

var (
	powerConfigFile = "/etc/nas-panel/power.json"
	powerStateFile  = "/var/lib/nimbus/power-state.json"
	powerUdevFile   = "/etc/udev/rules.d/69-nimbus-spindown.rules"
	powerTmpfiles   = "/etc/tmpfiles.d/nimbus-cpu.conf"
	powerSysCPU     = "/sys/devices/system/cpu"
	powerWakeAlarm  = "/sys/class/rtc/rtc0/wakealarm"
	powerRunCmd     = runCmd
	powerNow        = time.Now
	powerMu         sync.Mutex
	powerSerialRe   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	powerWordRe     = regexp.MustCompile(`^[a-z_]{1,40}$`)
	powerTimeRe     = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	powerSpinValues = []int{0, 10, 20, 30, 60, 120, 240}
	// rtcwake wywołane — serwer zaraz się wyłączy (podmieniane w testach)
	powerShutdown = func(wake time.Time) error {
		out, err := runCmd("rtcwake", "-m", "off", "-t", strconv.FormatInt(wake.Unix(), 10))
		if err != nil {
			return fmt.Errorf("rtcwake: %s", dockerCommandError(out, err))
		}
		return nil
	}
)

func readPowerConfig() PowerConfig {
	c := PowerConfig{Disks: map[string]int{}, Schedule: PowerSchedule{Off: "01:00", On: "07:00", Days: [7]bool{true, true, true, true, true, true, true}}}
	if b, err := os.ReadFile(powerConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Disks == nil {
		c.Disks = map[string]int{}
	}
	return c
}

func writeJSONFile(p string, v any, mode os.FileMode) error {
	b, _ := json.MarshalIndent(v, "", "  ")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return writeFileAtomicMode(p, b, mode)
}

// spindownValue: minuty → argument hdparm -S (1–240 = ×5 s, 241–251 = (n−240)×30 min).
func spindownValue(min int) int {
	switch {
	case min <= 0:
		return 0
	case min <= 20:
		return min * 12
	default:
		return 240 + min/30
	}
}

// ── Dyski ────────────────────────────────────────────────────────────────────

type powerDisk struct {
	Name    string `json:"name"`
	Model   string `json:"model"`
	Serial  string `json:"serial"`
	Size    int64  `json:"size"`
	Tran    string `json:"tran"`
	State   string `json:"state"` // active | standby | unknown
	Minutes int    `json:"minutes"`
}

func listPowerDisks(cfg PowerConfig) []powerDisk {
	out, err := powerRunCmd("lsblk", "-J", "-d", "-b", "-o", "NAME,ROTA,TYPE,MODEL,SERIAL,SIZE,TRAN")
	if err != nil {
		return []powerDisk{}
	}
	var lb struct {
		Blockdevices []struct {
			Name   string `json:"name"`
			Rota   any    `json:"rota"`
			Type   string `json:"type"`
			Model  string `json:"model"`
			Serial string `json:"serial"`
			Size   any    `json:"size"`
			Tran   string `json:"tran"`
		} `json:"blockdevices"`
	}
	_ = json.Unmarshal([]byte(out), &lb)
	disks := []powerDisk{}
	for _, d := range lb.Blockdevices {
		rota := fmt.Sprint(d.Rota)
		if d.Type != "disk" || !(rota == "true" || rota == "1") || !powerSerialRe.MatchString(d.Serial) {
			continue // tylko talerzowe HDD; SSD/NVMe nie trzeba usypiać
		}
		size, _ := strconv.ParseInt(fmt.Sprint(d.Size), 10, 64)
		pd := powerDisk{Name: d.Name, Model: strings.TrimSpace(d.Model), Serial: d.Serial, Size: size, Tran: d.Tran, State: "unknown", Minutes: cfg.Disks[d.Serial]}
		// hdparm -C nie budzi dysku
		if s, err := powerRunCmd("hdparm", "-C", "/dev/"+d.Name); err == nil {
			switch {
			case strings.Contains(s, "standby"):
				pd.State = "standby"
			case strings.Contains(s, "active") || strings.Contains(s, "idle"):
				pd.State = "active"
			}
		}
		disks = append(disks, pd)
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].Name < disks[j].Name })
	return disks
}

func powerUdevRules(disks map[string]int, hdparm string) string {
	var serials []string
	for s, m := range disks {
		if m > 0 && powerSerialRe.MatchString(s) {
			serials = append(serials, s)
		}
	}
	if len(serials) == 0 {
		return ""
	}
	sort.Strings(serials)
	var b strings.Builder
	b.WriteString("# Zarządzane przez panel Nimbus (Oszczędzanie energii) — nie edytuj ręcznie.\n")
	for _, s := range serials {
		fmt.Fprintf(&b, "ACTION==\"add|change\", SUBSYSTEM==\"block\", ENV{DEVTYPE}==\"disk\", ENV{ID_SERIAL_SHORT}==\"%s\", RUN+=\"%s -S %d /dev/%%k\"\n", s, hdparm, spindownValue(disks[s]))
	}
	return b.String()
}

func applyDiskSpindown(cfg PowerConfig, disks []powerDisk) []string {
	var errs []string
	for _, d := range disks {
		if out, err := powerRunCmd("hdparm", "-S", strconv.Itoa(spindownValue(cfg.Disks[d.Serial])), "/dev/"+d.Name); err != nil {
			errs = append(errs, d.Name+": "+dockerCommandError(out, err))
		}
	}
	hdparm, err := exec.LookPath("hdparm")
	if err != nil {
		hdparm = "/usr/sbin/hdparm"
	}
	rules := powerUdevRules(cfg.Disks, hdparm)
	if rules == "" {
		_ = os.Remove(powerUdevFile)
	} else if err := os.MkdirAll(filepath.Dir(powerUdevFile), 0o755); err == nil {
		if err := writeFileAtomicMode(powerUdevFile, []byte(rules), 0o644); err != nil {
			errs = append(errs, "reguła udev: "+err.Error())
		}
	}
	return errs
}

// ── Procesor ─────────────────────────────────────────────────────────────────

func readSysWords(p string) []string {
	b, err := os.ReadFile(p)
	if err != nil {
		return []string{}
	}
	return strings.Fields(string(b))
}

func readSysValue(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func cpuFreqDirs() []string {
	dirs, _ := filepath.Glob(filepath.Join(powerSysCPU, "cpu[0-9]*", "cpufreq"))
	sort.Strings(dirs)
	return dirs
}

func applyCPUPower(cfg PowerConfig) []string {
	var errs []string
	var tmp strings.Builder
	if cfg.Governor != "" || cfg.EPP != "" {
		tmp.WriteString("# Zarządzane przez panel Nimbus (Oszczędzanie energii).\n")
	}
	for _, d := range cpuFreqDirs() {
		if cfg.Governor != "" {
			if err := os.WriteFile(filepath.Join(d, "scaling_governor"), []byte(cfg.Governor), 0o644); err != nil {
				errs = append(errs, filepath.Base(filepath.Dir(d))+": "+err.Error())
			}
		}
		// EPP da się ustawić tylko przy governorze innym niż "performance"
		if cfg.EPP != "" && cfg.Governor != "performance" {
			if _, err := os.Stat(filepath.Join(d, "energy_performance_preference")); err == nil {
				_ = os.WriteFile(filepath.Join(d, "energy_performance_preference"), []byte(cfg.EPP), 0o644)
			}
		}
	}
	if cfg.Governor != "" {
		fmt.Fprintf(&tmp, "w /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor - - - - %s\n", cfg.Governor)
	}
	if cfg.EPP != "" && cfg.Governor != "performance" {
		fmt.Fprintf(&tmp, "w /sys/devices/system/cpu/cpu*/cpufreq/energy_performance_preference - - - - %s\n", cfg.EPP)
	}
	if tmp.Len() == 0 {
		_ = os.Remove(powerTmpfiles)
	} else if err := os.MkdirAll(filepath.Dir(powerTmpfiles), 0o755); err == nil {
		if err := writeFileAtomicMode(powerTmpfiles, []byte(tmp.String()), 0o644); err != nil {
			errs = append(errs, "tmpfiles: "+err.Error())
		}
	}
	return errs
}

// ── Harmonogram wyłączania ───────────────────────────────────────────────────

func atClock(day time.Time, hhmm string) time.Time {
	h, _ := strconv.Atoi(hhmm[:2])
	m, _ := strconv.Atoi(hhmm[3:])
	y, mo, d := day.Date()
	return time.Date(y, mo, d, h, m, 0, 0, day.Location())
}

// powerOffSlot: ostatnia pora wyłączenia ≤ now w dniu objętym harmonogramem.
func powerOffSlot(s PowerSchedule, now time.Time) (time.Time, bool) {
	for back := 0; back < 8; back++ {
		day := now.AddDate(0, 0, -back)
		slot := atClock(day, s.Off)
		if slot.After(now) {
			continue
		}
		if s.Days[(int(day.Weekday())+6)%7] {
			return slot, true
		}
	}
	return time.Time{}, false
}

// powerWakeTime: najbliższa pora włączenia po wyłączeniu.
func powerWakeTime(s PowerSchedule, off time.Time) time.Time {
	w := atClock(off, s.On)
	if !w.After(off.Add(time.Minute)) {
		w = w.AddDate(0, 0, 1)
	}
	return w
}

func powerBusy() string {
	backupMu.Lock()
	n := len(backupRunning)
	backupMu.Unlock()
	if n > 0 {
		return "trwa kopia zapasowa"
	}
	if readDockerAutoState().Running {
		return "trwa aktualizacja kontenerów"
	}
	return ""
}

func powerScheduleSupported() bool {
	if !isInstalled("rtcwake") {
		return false
	}
	_, err := os.Stat(powerWakeAlarm)
	return err == nil
}

var powerWaitNoted time.Time

// powerTick (co minutę): wyłącza serwer o zaplanowanej porze. Gdy trwa kopia albo
// aktualizacja, czeka do 2 godzin; pora sprzed ponad 2 godzin (np. po włączeniu
// ręcznym) jest pomijana — serwer nie wyłączy się zaraz po starcie.
func powerTick() {
	c := readPowerConfig()
	s := c.Schedule
	if !s.Enabled || !powerTimeRe.MatchString(s.Off) || !powerTimeRe.MatchString(s.On) || s.Off == s.On {
		return
	}
	now := powerNow()
	slot, ok := powerOffSlot(s, now)
	if !ok {
		return
	}
	powerMu.Lock()
	var st powerState
	if b, err := os.ReadFile(powerStateFile); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if !st.LastOff.Before(slot) {
		powerMu.Unlock()
		return
	}
	if now.Sub(slot) > 2*time.Hour {
		st.LastOff = slot
		_ = writeJSONFile(powerStateFile, st, 0o644)
		powerMu.Unlock()
		return
	}
	if why := powerBusy(); why != "" {
		powerMu.Unlock()
		if powerWaitNoted.Before(slot) {
			powerWaitNoted = slot
			dataProtectNotify("Wyłączenie serwera wstrzymane", why+" — serwer wyłączy się po zakończeniu (najpóźniej do "+slot.Add(2*time.Hour).Format("15:04")+").", "info")
		}
		return
	}
	st.LastOff = slot
	_ = writeJSONFile(powerStateFile, st, 0o644)
	powerMu.Unlock()
	wake := powerWakeTime(s, now)
	dataProtectNotify("Serwer wyłącza się", "Zgodnie z harmonogramem. Włączy się "+wake.Format("02.01 o 15:04")+".", "info")
	saveStartupState()
	if err := powerShutdown(wake); err != nil {
		dataProtectNotify("Nie udało się wyłączyć serwera", err.Error(), "warn")
	}
}

// startPowerSaving przywraca ustawienia po starcie panelu (udev/tmpfiles robią to
// przy starcie systemu, ale dysk podłączony bez reguły też dostaje swój czas).
func startPowerSaving() {
	c := readPowerConfig()
	if len(c.Disks) > 0 && isInstalled("hdparm") {
		applyDiskSpindown(c, listPowerDisks(c))
	}
}

// ── API ──────────────────────────────────────────────────────────────────────

// GET/POST /api/power-saving
func (s *Server) handlePowerSaving(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c := readPowerConfig()
		dirs := cpuFreqDirs()
		cpu := map[string]any{"supported": len(dirs) > 0, "governors": []string{}, "epps": []string{}}
		if len(dirs) > 0 {
			cpu["governors"] = readSysWords(filepath.Join(dirs[0], "scaling_available_governors"))
			cpu["governor"] = readSysValue(filepath.Join(dirs[0], "scaling_governor"))
			cpu["driver"] = readSysValue(filepath.Join(dirs[0], "scaling_driver"))
			cpu["epps"] = readSysWords(filepath.Join(dirs[0], "energy_performance_available_preferences"))
			cpu["epp"] = readSysValue(filepath.Join(dirs[0], "energy_performance_preference"))
			cpu["count"] = len(dirs)
		}
		disks := []powerDisk{}
		if isInstalled("hdparm") {
			disks = listPowerDisks(c)
		}
		jsonOK(w, map[string]any{"config": c, "disks": disks, "hdparm": isInstalled("hdparm"), "cpu": cpu,
			"schedule_supported": powerScheduleSupported()})
	case http.MethodPost:
		var c PowerConfig
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			jsonErr(w, "invalid request", http.StatusBadRequest)
			return
		}
		if c.Disks == nil {
			c.Disks = map[string]int{}
		}
		for serial, m := range c.Disks {
			if !powerSerialRe.MatchString(serial) {
				jsonErr(w, "nieprawidłowy numer seryjny dysku", http.StatusBadRequest)
				return
			}
			ok := false
			for _, v := range powerSpinValues {
				ok = ok || v == m
			}
			if !ok {
				jsonErr(w, "czas uśpienia: 0, 10, 20, 30, 60, 120 albo 240 minut", http.StatusBadRequest)
				return
			}
			if m == 0 {
				delete(c.Disks, serial)
			}
		}
		dirs := cpuFreqDirs()
		if c.Governor != "" {
			if len(dirs) == 0 || !powerWordRe.MatchString(c.Governor) || !containsWord(readSysWords(filepath.Join(dirs[0], "scaling_available_governors")), c.Governor) {
				jsonErr(w, "ten tryb procesora nie jest dostępny", http.StatusBadRequest)
				return
			}
		}
		if c.EPP != "" {
			if len(dirs) == 0 || !powerWordRe.MatchString(c.EPP) || !containsWord(readSysWords(filepath.Join(dirs[0], "energy_performance_available_preferences")), c.EPP) {
				jsonErr(w, "to ustawienie wydajności nie jest dostępne", http.StatusBadRequest)
				return
			}
		}
		sc := c.Schedule
		if sc.Enabled {
			if !powerTimeRe.MatchString(sc.Off) || !powerTimeRe.MatchString(sc.On) {
				jsonErr(w, "godziny w formacie GG:MM", http.StatusBadRequest)
				return
			}
			if sc.Off == sc.On {
				jsonErr(w, "pora wyłączenia i włączenia nie mogą być takie same", http.StatusBadRequest)
				return
			}
			anyDay := false
			for _, d := range sc.Days {
				anyDay = anyDay || d
			}
			if !anyDay {
				jsonErr(w, "wybierz co najmniej jeden dzień", http.StatusBadRequest)
				return
			}
			if !powerScheduleSupported() {
				jsonErr(w, "ten serwer nie obsługuje budzenia przez zegar płyty głównej (rtcwake) — harmonogram nie zadziała", http.StatusBadRequest)
				return
			}
		}
		old := readPowerConfig()
		if err := writeJSONFile(powerConfigFile, c, 0o644); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Włączenie lub zmiana harmonogramu nie wyłącza serwera od razu za „zaległą” porę.
		if sc.Enabled && (!old.Schedule.Enabled || old.Schedule.Off != sc.Off || old.Schedule.Days != sc.Days) {
			if slot, ok := powerOffSlot(sc, powerNow()); ok {
				powerMu.Lock()
				_ = writeJSONFile(powerStateFile, powerState{LastOff: slot}, 0o644)
				powerMu.Unlock()
			}
		}
		var errs []string
		if isInstalled("hdparm") {
			errs = append(errs, applyDiskSpindown(c, listPowerDisks(c))...)
		}
		if c.Governor != "" || c.EPP != "" || old.Governor != "" || old.EPP != "" {
			errs = append(errs, applyCPUPower(c)...)
		}
		resp := map[string]any{"status": "ok"}
		if len(errs) > 0 {
			resp["warnings"] = errs
		}
		jsonOK(w, resp)
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func containsWord(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
