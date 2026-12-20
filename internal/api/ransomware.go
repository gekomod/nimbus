package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Ochrona przed ransomware: w każdym zapisywalnym udziale SMB leżą ukryte pliki-pułapki
// (wyglądają jak dokument i zdjęcie). Nikt ich nie otwiera — jeśli ktoś je zmieni, zaszyfruje,
// zmieni nazwę albo usunie, to najpewniej program szyfrujący przechodzi po udziale.
// Wtedy panel od razu: robi migawkę wszystkich pul (tylko do odczytu — ransomware przez
// SMB jej nie ruszy), zatrzymuje udostępnianie SMB i wysyła alarm (także na telefon).

type rwConfig struct {
	Enabled  bool     `json:"enabled"`
	StopSMB  bool     `json:"stop_smb"`
	Snapshot bool     `json:"snapshot"`
	Skip     []string `json:"skip"` // udziały bez pułapek
}

type rwCanary struct {
	Share string    `json:"share"`
	Path  string    `json:"path"`
	SHA   string    `json:"sha"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
	Dev   uint64    `json:"dev"` // urządzenie katalogu — inne = pula odmontowana, nie alarm
}

type rwAlarm struct {
	Time       time.Time `json:"time"`
	Share      string    `json:"share"`
	File       string    `json:"file"`
	What       string    `json:"what"`
	Suspects   []string  `json:"suspects"`
	Actions    []string  `json:"actions"`
	StoppedSMB bool      `json:"stopped_smb"`
}

type rwState struct {
	Canaries  []rwCanary `json:"canaries"`
	Alarm     *rwAlarm   `json:"alarm,omitempty"`
	LastCheck time.Time  `json:"last_check"`
}

var (
	rwConfigFile = "/etc/nas-panel/ransomware.json"
	rwStateFile  = "/var/lib/nimbus/ransomware.json"
	rwRun        = runCmd
	rwNow        = time.Now
	rwShares     = func() []map[string]any { return getSambaShares() }
	rwMu         sync.Mutex
	rwLoopOnce   sync.Once
	rwNames      = []string{".nimbus-straznik.docx", ".nimbus-straznik.jpg"}
)

func readRwConfig() rwConfig {
	c := rwConfig{StopSMB: true, Snapshot: true}
	if b, err := os.ReadFile(rwConfigFile); err == nil {
		json.Unmarshal(b, &c)
	}
	return c
}

func readRwState() rwState {
	var s rwState
	if b, err := os.ReadFile(rwStateFile); err == nil {
		json.Unmarshal(b, &s)
	}
	return s
}

func writeRwState(s rwState) { writeJSONFile(rwStateFile, s, 0o600) }

// rwContent: losowa treść z nagłówkiem prawdziwego formatu (programy szyfrujące
// czasem sprawdzają, czy plik wygląda na dokument).
func rwContent(name string) []byte {
	b := make([]byte, 48<<10)
	rand.Read(b)
	if strings.HasSuffix(name, ".jpg") {
		copy(b, []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0})
	} else {
		copy(b, []byte("PK\x03\x04\x14\x00\x06\x00"))
	}
	return b
}

func rwHash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// rwDirDev: urządzenie katalogu; ok=false gdy katalogu nie ma.
func rwDirDev(dir string) (uint64, bool) {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return 0, false
	}
	dev, _ := dupeInode(fi)
	return dev, true
}

type rwShare struct {
	Name, Path, Status string
}

// rwShareList: udziały i czy da się w nich trzymać pułapki.
func rwShareList(cfg rwConfig) []rwShare {
	var out []rwShare
	for _, sh := range rwShares() {
		name, _ := sh["name"].(string)
		p, _ := sh["path"].(string)
		ro, _ := sh["read_only"].(bool)
		s := rwShare{Name: name, Path: p, Status: "ok"}
		switch {
		case name == "" || strings.EqualFold(name, "homes") || strings.EqualFold(name, "printers") || strings.Contains(p, "%"):
			continue
		case ro:
			s.Status = "readonly"
		case containsStrFold(cfg.Skip, name):
			s.Status = "skipped"
		case !filepath.IsAbs(p):
			s.Status = "missing"
		default:
			if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
				s.Status = "missing"
			}
		}
		out = append(out, s)
	}
	return out
}

func containsStrFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// rwSync: pułapki dla nowych udziałów, sprzątanie po usuniętych/pominiętych.
// Nie odtwarza pułapki, która ma wpis — brak pliku to sygnał dla rwCheck.
func rwSync(cfg rwConfig, st *rwState) {
	want := map[string]rwShare{}
	if cfg.Enabled {
		for _, s := range rwShareList(cfg) {
			if s.Status == "ok" {
				want[s.Name] = s
			}
		}
	}
	keep := st.Canaries[:0]
	have := map[string]bool{}
	for _, c := range st.Canaries {
		if _, ok := want[c.Share]; ok && filepath.Dir(c.Path) == filepath.Clean(want[c.Share].Path) {
			keep = append(keep, c)
			have[c.Path] = true
			continue
		}
		if b, err := os.ReadFile(c.Path); err == nil && rwHash(b) == c.SHA {
			os.Remove(c.Path) // nasza, nietknięta — sprzątamy
		}
	}
	st.Canaries = keep
	for _, s := range want {
		for _, n := range rwNames {
			p := filepath.Join(filepath.Clean(s.Path), n)
			if have[p] {
				continue
			}
			b := rwContent(n)
			if err := os.WriteFile(p, b, 0o666); err != nil {
				continue
			}
			os.Chmod(p, 0o666) // umask — każdy, kto może pisać w udziale, musi móc „zaszyfrować” pułapkę
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			dev, _ := rwDirDev(s.Path)
			st.Canaries = append(st.Canaries, rwCanary{Share: s.Name, Path: p, SHA: rwHash(b), Size: fi.Size(), MTime: fi.ModTime(), Dev: dev})
		}
	}
}

// rwCheckOne: "" gdy w porządku, inaczej opis tego, co się stało.
func rwCheckOne(c *rwCanary) string {
	dir := filepath.Dir(c.Path)
	if d, ok := rwDirDev(dir); !ok || (c.Dev != 0 && d != c.Dev) {
		return "" // udział niedostępny albo pula odmontowana — to nie atak
	}
	fi, err := os.Lstat(c.Path)
	if os.IsNotExist(err) {
		base := filepath.Base(c.Path)
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				if n := e.Name(); !containsStrFold(rwNames, n) && strings.HasPrefix(n, stem) {
					return "zmieniono nazwę na „" + n + "”"
				}
			}
		}
		return "plik usunięto"
	}
	if err != nil {
		return ""
	}
	if !fi.Mode().IsRegular() {
		return "plik podmieniono"
	}
	if fi.Size() == c.Size && fi.ModTime().Equal(c.MTime) {
		return ""
	}
	if fi.Size() != c.Size {
		return "zmieniono zawartość"
	}
	b, err := os.ReadFile(c.Path)
	if err != nil {
		return ""
	}
	if rwHash(b) != c.SHA {
		return "zmieniono zawartość"
	}
	c.MTime = fi.ModTime() // tylko „dotknięty” (np. antywirus) — treść ta sama
	return ""
}

// rwSuspects: kto ma teraz otwarte pliki w tym udziale (smbstatus), np. „jan z 192.168.1.23”.
func rwSuspects(sharePath string) []string {
	locks, _ := rwRun("smbstatus", "-L")
	pids := map[string]bool{}
	for _, l := range strings.Split(locks, "\n") {
		f := strings.Fields(l)
		if len(f) > 6 && strings.Contains(l, " "+filepath.Clean(sharePath)) {
			pids[f[0]] = true
		}
	}
	sess, _ := rwRun("smbstatus", "-b")
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.Split(sess, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 || !pids[f[0]] {
			continue
		}
		who := f[1] + " z " + f[3]
		if !seen[who] {
			seen[who] = true
			out = append(out, who)
		}
	}
	return out
}

func rwTrigger(cfg rwConfig, c rwCanary, what string) *rwAlarm {
	a := &rwAlarm{Time: rwNow(), Share: c.Share, File: filepath.Base(c.Path), What: what}
	a.Suspects = rwSuspects(filepath.Dir(c.Path))
	if cfg.Snapshot {
		if out, err := rwRun("zpool", "list", "-H", "-o", "name"); err == nil {
			tag := "ransomware-" + a.Time.Format("20060102-150405")
			for _, p := range strings.Fields(out) {
				if !zfsDatasetRE.MatchString(p) {
					continue
				}
				if o, err := rwRun("zfs", "snapshot", "-r", p+"@"+tag); err != nil {
					a.Actions = append(a.Actions, "Migawka "+p+" nieudana: "+dockerCommandError(o, err))
				} else {
					a.Actions = append(a.Actions, "Migawka "+p+"@"+tag)
				}
			}
		}
	}
	if cfg.StopSMB {
		if o, err := rwRun("systemctl", "stop", "smbd"); err != nil {
			a.Actions = append(a.Actions, "Nie udało się zatrzymać SMB: "+dockerCommandError(o, err))
		} else {
			a.StoppedSMB = true
			a.Actions = append(a.Actions, "Zatrzymano udostępnianie SMB")
		}
	}
	msg := fmt.Sprintf("Udział „%s”: plik-pułapka %s — %s.", c.Share, a.File, what)
	if len(a.Suspects) > 0 {
		msg += " Otwarte pliki w udziale: " + strings.Join(a.Suspects, ", ") + "."
	}
	if len(a.Actions) > 0 {
		msg += " " + strings.Join(a.Actions, "; ") + "."
	}
	msg += " Odłącz podejrzany komputer od sieci, zanim odblokujesz udziały."
	dataProtectNotify("Możliwy atak ransomware!", msg, "crit")
	return a
}

// rwCheck: jedno przejście po pułapkach (co 10 s).
func rwCheck() {
	cfg := readRwConfig()
	if !cfg.Enabled {
		return
	}
	rwMu.Lock()
	defer rwMu.Unlock()
	st := readRwState()
	if st.Alarm != nil {
		return
	}
	changed := false
	for i := range st.Canaries {
		before := st.Canaries[i].MTime
		if what := rwCheckOne(&st.Canaries[i]); what != "" {
			st.Alarm = rwTrigger(cfg, st.Canaries[i], what)
			changed = true
			break
		}
		changed = changed || !before.Equal(st.Canaries[i].MTime)
	}
	now := rwNow()
	if changed || now.Sub(st.LastCheck) > time.Minute {
		st.LastCheck = now
		writeRwState(st)
	}
}

// ransomwareTick: co minutę — pułapki dla nowych udziałów; pierwsze wywołanie uruchamia
// częste sprawdzanie.
func ransomwareTick() {
	rwLoopOnce.Do(func() {
		go func() {
			for {
				rwCheck()
				time.Sleep(10 * time.Second)
			}
		}()
	})
	cfg := readRwConfig()
	rwMu.Lock()
	defer rwMu.Unlock()
	st := readRwState()
	if st.Alarm != nil || (!cfg.Enabled && len(st.Canaries) == 0) {
		return
	}
	n := len(st.Canaries)
	rwSync(cfg, &st)
	if len(st.Canaries) != n || !cfg.Enabled {
		writeRwState(st)
	}
}

// GET  /api/ransomware            stan
// POST /api/ransomware/config     {enabled, stop_smb, snapshot, skip}
// POST /api/ransomware/unlock     po alarmie: nowe pułapki, SMB z powrotem
// POST /api/ransomware/test       próbny alarm (tylko powiadomienie)
func (s *Server) handleRansomware(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/ransomware"), "/")
	if action == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cfg := readRwConfig()
		rwMu.Lock()
		st := readRwState()
		rwMu.Unlock()
		count := map[string]int{}
		for _, c := range st.Canaries {
			count[c.Share]++
		}
		shares := []map[string]any{}
		for _, sh := range rwShareList(cfg) {
			status := sh.Status
			if status == "ok" && cfg.Enabled && count[sh.Name] == 0 {
				status = "pending"
			}
			if !cfg.Enabled && status == "ok" {
				status = "off"
			}
			shares = append(shares, map[string]any{"name": sh.Name, "path": sh.Path, "status": status, "canaries": count[sh.Name]})
		}
		if cfg.Skip == nil {
			cfg.Skip = []string{}
		}
		jsonOK(w, map[string]any{"config": cfg, "alarm": st.Alarm, "shares": shares, "last_check": st.LastCheck,
			"smb_active": serviceActive("smbd") || serviceActive("samba"), "files": rwNames})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch action {
	case "config":
		var c rwConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&c); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		if c.Skip == nil {
			c.Skip = []string{}
		}
		if err := writeJSONFile(rwConfigFile, c, 0o640); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		rwMu.Lock()
		st := readRwState()
		if st.Alarm == nil {
			rwSync(c, &st)
			writeRwState(st)
		}
		rwMu.Unlock()
		jsonOK(w, map[string]string{"status": "ok"})
	case "unlock":
		rwMu.Lock()
		defer rwMu.Unlock()
		st := readRwState()
		if st.Alarm == nil {
			jsonErr(w, "nie ma alarmu", http.StatusConflict)
			return
		}
		if st.Alarm.StoppedSMB {
			if o, err := rwRun("systemctl", "start", "smbd"); err != nil {
				jsonErr(w, "nie udało się uruchomić SMB: "+dockerCommandError(o, err), http.StatusConflict)
				return
			}
		}
		// nowe pułapki wszędzie (stare wpisy usunięte bez kasowania plików — mogą być dowodem)
		st.Alarm, st.Canaries = nil, nil
		rwSync(readRwConfig(), &st)
		st.LastCheck = rwNow()
		writeRwState(st)
		jsonOK(w, map[string]string{"status": "ok"})
	case "test":
		dataProtectNotify("Próbny alarm: ochrona przed ransomware", "To tylko test — tak będzie wyglądać powiadomienie, gdy ktoś zaszyfruje pliki-pułapki w udziale.", "info")
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}
