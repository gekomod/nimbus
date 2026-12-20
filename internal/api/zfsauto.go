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

// Automatyczne snapshoty ZFS. Zasada dla zbioru danych mówi, ile snapshotów
// każdego rodzaju zachować (0 = rodzaj wyłączony). Co minutę sprawdzamy, czy w
// bieżącym okresie (godzina / doba / tydzień od poniedziałku / miesiąc) jest już
// snapshot danego rodzaju — jeśli nie, robimy go i usuwamy nadmiarowe.
// Liczymy wyłącznie snapshoty z naszym przedrostkiem; ręczne zostają nietknięte.
// Po przerwie (serwer wyłączony) powstaje jeden zaległy snapshot, nie seria.

type ZFSAutoPolicy struct {
	Dataset   string `json:"dataset"`
	Enabled   bool   `json:"enabled"`
	Recursive bool   `json:"recursive"`
	Hourly    int    `json:"hourly"`
	Daily     int    `json:"daily"`
	Weekly    int    `json:"weekly"`
	Monthly   int    `json:"monthly"`
}

type zfsAutoRunState struct {
	LastRun   time.Time `json:"last_run"`
	LastError string    `json:"last_error"`
}

const zfsAutoPrefix = "nimbus-auto-"

var (
	zfsAutoConfigFile = "/etc/nas-panel/zfs-auto.json"
	zfsAutoRun        = runCmd
	zfsAutoNow        = time.Now
	zfsAutoMu         sync.Mutex
	zfsAutoState      = map[string]zfsAutoRunState{}
	zfsDatasetRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,250}$`)
	zfsAutoKinds      = []string{"hourly", "daily", "weekly", "monthly"}
)

func (p ZFSAutoPolicy) keep(kind string) int {
	switch kind {
	case "hourly":
		return p.Hourly
	case "daily":
		return p.Daily
	case "weekly":
		return p.Weekly
	case "monthly":
		return p.Monthly
	}
	return 0
}

// zfsAutoPeriodStart: początek bieżącego okresu dla rodzaju (czas lokalny).
func zfsAutoPeriodStart(kind string, now time.Time) time.Time {
	y, m, d := now.Date()
	loc := now.Location()
	switch kind {
	case "hourly":
		return time.Date(y, m, d, now.Hour(), 0, 0, 0, loc)
	case "daily":
		return time.Date(y, m, d, 0, 0, 0, 0, loc)
	case "weekly":
		wd := (int(now.Weekday()) + 6) % 7 // poniedziałek = 0
		return time.Date(y, m, d-wd, 0, 0, 0, 0, loc)
	default:
		return time.Date(y, m, 1, 0, 0, 0, 0, loc)
	}
}

func readZFSAutoPolicies() []ZFSAutoPolicy {
	var cfg struct {
		Policies []ZFSAutoPolicy `json:"policies"`
	}
	if b, err := os.ReadFile(zfsAutoConfigFile); err == nil {
		json.Unmarshal(b, &cfg)
	}
	if cfg.Policies == nil {
		cfg.Policies = []ZFSAutoPolicy{}
	}
	return cfg.Policies
}

func validateZFSAutoPolicies(list []ZFSAutoPolicy) error {
	seen := map[string]bool{}
	for _, p := range list {
		if !zfsDatasetRE.MatchString(p.Dataset) || strings.Contains(p.Dataset, "@") || strings.Contains(p.Dataset, "..") {
			return fmt.Errorf("nieprawidłowy zbiór danych: %s", p.Dataset)
		}
		if seen[p.Dataset] {
			return fmt.Errorf("zbiór %s ma już zasadę", p.Dataset)
		}
		seen[p.Dataset] = true
		for _, k := range zfsAutoKinds {
			if n := p.keep(k); n < 0 || n > 1000 {
				return fmt.Errorf("%s: liczba snapshotów od 0 do 1000", p.Dataset)
			}
		}
		if p.Enabled && p.Hourly+p.Daily+p.Weekly+p.Monthly == 0 {
			return fmt.Errorf("%s: włącz co najmniej jeden rodzaj snapshotów", p.Dataset)
		}
	}
	return nil
}

type zfsSnap struct {
	Name    string // część po @
	Created int64
}

// listAutoSnaps zwraca snapshoty naszego przedrostka bezpośrednio na zbiorze (bez dzieci).
func listAutoSnaps(dataset string) ([]zfsSnap, error) {
	out, err := zfsAutoRun("zfs", "list", "-H", "-p", "-t", "snapshot", "-d", "1", "-o", "name,creation", dataset)
	if err != nil {
		return nil, fmt.Errorf("%s", dockerCommandError(out, err))
	}
	var snaps []zfsSnap
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		i := strings.Index(f[0], "@")
		if i < 0 || f[0][:i] != dataset || !strings.HasPrefix(f[0][i+1:], zfsAutoPrefix) {
			continue
		}
		c, _ := strconv.ParseInt(strings.TrimSpace(f[1]), 10, 64)
		snaps = append(snaps, zfsSnap{Name: f[0][i+1:], Created: c})
	}
	return snaps, nil
}

// runZFSAutoPolicy robi brakujące snapshoty i usuwa nadmiarowe; zwraca pierwszy błąd.
func runZFSAutoPolicy(p ZFSAutoPolicy, now time.Time) error {
	snaps, err := listAutoSnaps(p.Dataset)
	if err != nil {
		return err
	}
	var firstErr error
	note := func(e error) {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}
	for _, kind := range zfsAutoKinds {
		keep := p.keep(kind)
		pre := zfsAutoPrefix + kind + "-"
		var mine []zfsSnap
		for _, s := range snaps {
			if strings.HasPrefix(s.Name, pre) {
				mine = append(mine, s)
			}
		}
		if keep == 0 {
			continue
		} // rodzaj wyłączony: istniejących nie ruszamy
		start := zfsAutoPeriodStart(kind, now).Unix()
		have := false
		for _, s := range mine {
			if s.Created >= start {
				have = true
				break
			}
		}
		if !have {
			name := pre + now.Format("2006-01-02_15-04")
			args := []string{"snapshot"}
			if p.Recursive {
				args = append(args, "-r")
			}
			args = append(args, p.Dataset+"@"+name)
			if out, err := zfsAutoRun("zfs", args...); err != nil {
				note(fmt.Errorf("snapshot %s: %s", kind, dockerCommandError(out, err)))
				continue
			}
			mine = append(mine, zfsSnap{Name: name, Created: now.Unix()})
		}
		sort.Slice(mine, func(i, j int) bool { return mine[i].Created > mine[j].Created })
		for _, s := range mine[min(keep, len(mine)):] {
			args := []string{"destroy"}
			if p.Recursive {
				args = append(args, "-r")
			}
			args = append(args, p.Dataset+"@"+s.Name)
			if out, err := zfsAutoRun("zfs", args...); err != nil {
				note(fmt.Errorf("usuwanie %s: %s", s.Name, dockerCommandError(out, err)))
			}
		}
	}
	return firstErr
}

func zfsAutoTick() {
	zfsAutoMu.Lock()
	defer zfsAutoMu.Unlock()
	now := zfsAutoNow()
	policies := readZFSAutoPolicies()
	// Najpierw zbiory wyżej w drzewie: "zfs snapshot -r tank@X" musi powstać, zanim
	// zasada dla tank/dane zrobi własne tank/dane@X — inaczej -r kończy się
	// "dataset already exists". Podzbiór widzi wtedy migawkę z bieżącego okresu i nie dubluje jej.
	sort.SliceStable(policies, func(i, j int) bool {
		return strings.Count(policies[i].Dataset, "/") < strings.Count(policies[j].Dataset, "/")
	})
	for _, p := range policies {
		if !p.Enabled {
			continue
		}
		err := runZFSAutoPolicy(p, now)
		st := zfsAutoRunState{LastRun: now}
		if err != nil {
			st.LastError = err.Error()
			if prev := zfsAutoState[p.Dataset]; prev.LastError != st.LastError {
				dataProtectNotify("Snapshoty ZFS: błąd", p.Dataset+": "+st.LastError, "warn")
			}
		}
		zfsAutoState[p.Dataset] = st
	}
}

// ── Handlery ─────────────────────────────────────────────────────────────────

// GET/POST /api/zfs/auto
func (s *Server) handleZFSAuto(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		datasets := []map[string]any{}
		if out, err := zfsAutoRun("zfs", "list", "-H", "-p", "-t", "filesystem,volume", "-o", "name,used,avail,type,mountpoint"); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				f := strings.Split(line, "\t")
				if len(f) < 5 {
					continue
				}
				used, _ := strconv.ParseInt(f[1], 10, 64)
				avail, _ := strconv.ParseInt(f[2], 10, 64)
				datasets = append(datasets, map[string]any{"name": f[0], "used": used, "avail": avail, "type": f[3], "mountpoint": f[4]})
			}
		}
		zfsAutoMu.Lock()
		state := map[string]zfsAutoRunState{}
		for k, v := range zfsAutoState {
			state[k] = v
		}
		zfsAutoMu.Unlock()
		policies := readZFSAutoPolicies()
		counts := map[string]map[string]int{}
		for _, p := range policies {
			c := map[string]int{}
			if snaps, err := listAutoSnaps(p.Dataset); err == nil {
				for _, sn := range snaps {
					for _, k := range zfsAutoKinds {
						if strings.HasPrefix(sn.Name, zfsAutoPrefix+k+"-") {
							c[k]++
						}
					}
				}
			}
			counts[p.Dataset] = c
		}
		jsonOK(w, map[string]any{"policies": policies, "datasets": datasets, "state": state, "counts": counts, "zfs": isInstalled("zfs")})
	case http.MethodPost:
		var req struct {
			Policies []ZFSAutoPolicy `json:"policies"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		if req.Policies == nil {
			req.Policies = []ZFSAutoPolicy{}
		}
		if err := validateZFSAutoPolicies(req.Policies); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		b, _ := json.MarshalIndent(map[string]any{"policies": req.Policies}, "", "  ")
		os.MkdirAll("/etc/nas-panel", 0750)
		if err := writeFileAtomicMode(zfsAutoConfigFile, b, 0600); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		go zfsAutoTick() // pierwszy snapshot od razu, nie za minutę
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// GET /api/zfs/scrub — stan ostatniego sprawdzania pul; POST {pool} — uruchom teraz.
func (s *Server) handleZFSScrub(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		pools := []map[string]string{}
		out, err := zfsAutoRun("zpool", "list", "-H", "-o", "name,health")
		if err == nil {
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				f := strings.Split(line, "\t")
				if len(f) < 2 {
					continue
				}
				st, _ := zfsAutoRun("zpool", "status", f[0])
				pools = append(pools, map[string]string{"name": f[0], "health": f[1], "scan": parseZpoolScan(st)})
			}
		}
		jsonOK(w, map[string]any{"pools": pools})
	case http.MethodPost:
		var req struct {
			Pool string `json:"pool"`
		}
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req)
		if !zfsDatasetRE.MatchString(req.Pool) || strings.Contains(req.Pool, "/") {
			jsonErr(w, "nieprawidłowa pula", http.StatusBadRequest)
			return
		}
		if out, err := zfsAutoRun("zpool", "scrub", req.Pool); err != nil {
			jsonErr(w, dockerCommandError(out, err), http.StatusConflict)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// parseZpoolScan wyciąga linię "scan:" (z kontynuacjami) z zpool status.
func parseZpoolScan(status string) string {
	var parts []string
	in := false
	for _, l := range strings.Split(status, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "scan:") {
			in = true
			parts = append(parts, strings.TrimSpace(strings.TrimPrefix(t, "scan:")))
			continue
		}
		if in {
			if t == "" || strings.HasSuffix(strings.SplitN(t, " ", 2)[0], ":") {
				break
			}
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return "nigdy nie sprawdzano"
	}
	return strings.Join(parts, " ")
}

// Stary przełącznik „Auto-migawki co godzinę” w Dyskach zapisywał do crontaba roota linię
// "0 * * * * zfs snapshot <pula>@auto-<data>" (data rozwinięta już przy zapisie, więc każde
// kolejne uruchomienie kończyło się błędem „dataset already exists”), zastępując przy tym
// cały crontab. Teraz te migawki robi zasada w zfs-auto.json — stare linie usuwamy.
var legacyAutoSnapCron = regexp.MustCompile(`^\s*0 \* \* \* \* zfs snapshot \S+@auto-(\d{8,14}|\$\(date .*)\s*$`)

func stripLegacyAutoSnapCron(crontab string) (string, bool) {
	lines := strings.Split(crontab, "\n")
	kept := lines[:0]
	removed := false
	for _, l := range lines {
		if legacyAutoSnapCron.MatchString(l) {
			removed = true
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n"), removed
}

func cleanupLegacyAutoSnapCron() {
	if !isInstalled("crontab") {
		return
	}
	cur, err := runCmd("crontab", "-l")
	if err != nil {
		return
	} // brak crontaba roota
	next, removed := stripLegacyAutoSnapCron(cur)
	if !removed {
		return
	}
	f, err := os.CreateTemp("", "nimbus-crontab-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	if strings.TrimSpace(next) != "" && !strings.HasSuffix(next, "\n") {
		next += "\n"
	}
	if _, err := f.WriteString(next); err != nil {
		f.Close()
		return
	}
	f.Close()
	if strings.TrimSpace(next) == "" {
		runCmd("crontab", "-r")
	} else {
		runCmd("crontab", f.Name())
	}
}
