package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Limity miejsca dla użytkowników i grup na zbiorach danych ZFS
// (userquota@ / groupquota@). Limit liczy pliki, których właścicielem jest
// użytkownik (grupa) — niezależnie od tego, czy zapisał je przez SMB, NFS czy FTP.
// Po przekroczeniu zapis kończy się błędem „brak miejsca” (EDQUOT).

var (
	quotaRun        = runCmd
	quotaPasswdFile = "/etc/passwd"
	quotaGroupFile  = "/etc/group"
	quotaHaveZFS    = func() bool { return isInstalled("zfs") }
)

type quotaEntry struct {
	Type  string `json:"type"` // user | group
	Name  string `json:"name"`
	Used  int64  `json:"used"`
	Quota int64  `json:"quota"` // 0 = bez limitu
}

type quotaDataset struct {
	Name       string `json:"name"`
	Mountpoint string `json:"mountpoint"`
	Used       int64  `json:"used"`
	Avail      int64  `json:"avail"`
}

// localAccounts zwraca zwykłe konta (UID/GID 1000–60000) z /etc/passwd lub /etc/group.
func localAccounts(file string) []string {
	f, err := os.Open(file)
	if err != nil {
		return []string{}
	}
	defer f.Close()
	out := []string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ":")
		if len(p) < 3 {
			continue
		}
		id, err := strconv.Atoi(p[2])
		if err != nil || id < 1000 || id > 60000 {
			continue
		}
		out = append(out, p[0])
	}
	sort.Strings(out)
	return out
}

func quotaDatasets() ([]quotaDataset, error) {
	out, err := quotaRun("zfs", "list", "-H", "-p", "-t", "filesystem", "-o", "name,mountpoint,used,avail")
	if err != nil {
		return nil, fmt.Errorf("zfs list: %s", dockerCommandError(out, err))
	}
	ds := []quotaDataset{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 4 {
			continue
		}
		u, _ := strconv.ParseInt(f[2], 10, 64)
		a, _ := strconv.ParseInt(f[3], 10, 64)
		ds = append(ds, quotaDataset{Name: f[0], Mountpoint: f[1], Used: u, Avail: a})
	}
	return ds, nil
}

func parseQuotaNum(s string) int64 {
	if s == "none" || s == "-" || s == "" {
		return 0
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// quotaUsage czyta "zfs userspace/groupspace" (z -p liczby w bajtach).
func quotaUsage(dataset string) ([]quotaEntry, error) {
	res := []quotaEntry{}
	for _, kind := range []string{"user", "group"} {
		out, err := quotaRun("zfs", kind+"space", "-H", "-p", "-o", "name,used,quota", dataset)
		if err != nil {
			return nil, fmt.Errorf("zfs %sspace: %s", kind, dockerCommandError(out, err))
		}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(l, "\t")
			if len(f) < 3 {
				continue
			}
			res = append(res, quotaEntry{Type: kind, Name: f[0], Used: parseQuotaNum(f[1]), Quota: parseQuotaNum(f[2])})
		}
	}
	return res, nil
}

// mergeQuotaEntries dokłada konta bez zajętego miejsca, żeby dało się im ustawić limit
// zanim cokolwiek zapiszą. Wpisy root/systemowe bez limitu pomija.
func mergeQuotaEntries(usage []quotaEntry, users, groups []string) []quotaEntry {
	known := map[string]bool{}
	for _, u := range users {
		known["user/"+u] = true
	}
	for _, g := range groups {
		known["group/"+g] = true
	}
	seen := map[string]bool{}
	out := []quotaEntry{}
	for _, e := range usage {
		k := e.Type + "/" + e.Name
		if !known[k] && e.Quota == 0 {
			continue // root, konta usług itp. — bez limitu nie ma czego pokazywać
		}
		seen[k] = true
		out = append(out, e)
	}
	for _, u := range users {
		if !seen["user/"+u] {
			out = append(out, quotaEntry{Type: "user", Name: u})
		}
	}
	for _, g := range groups {
		if !seen["group/"+g] {
			out = append(out, quotaEntry{Type: "group", Name: g})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type == "user"
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// GET /api/quotas[?dataset=X], POST /api/quotas {dataset,type,name,quota}
func (s *Server) handleQuotas(w http.ResponseWriter, r *http.Request) {
	if !quotaHaveZFS() {
		if r.Method == http.MethodGet {
			jsonOK(w, map[string]any{"zfs": false, "datasets": []quotaDataset{}})
			return
		}
		jsonErr(w, "ZFS nie jest zainstalowany", http.StatusBadRequest)
		return
	}
	datasets, err := quotaDatasets()
	if err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hasDS := func(n string) bool {
		for _, d := range datasets {
			if d.Name == n {
				return true
			}
		}
		return false
	}
	users, groups := localAccounts(quotaPasswdFile), localAccounts(quotaGroupFile)
	switch r.Method {
	case http.MethodGet:
		resp := map[string]any{"zfs": true, "datasets": datasets}
		if ds := r.URL.Query().Get("dataset"); ds != "" {
			if !hasDS(ds) {
				jsonErr(w, "nie ma zbioru danych "+ds, http.StatusNotFound)
				return
			}
			usage, err := quotaUsage(ds)
			if err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			resp["entries"] = mergeQuotaEntries(usage, users, groups)
		}
		jsonOK(w, resp)
	case http.MethodPost:
		var req struct {
			Dataset string `json:"dataset"`
			Type    string `json:"type"`
			Name    string `json:"name"`
			Quota   int64  `json:"quota"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErr(w, "invalid request", http.StatusBadRequest)
			return
		}
		if !hasDS(req.Dataset) {
			jsonErr(w, "nie ma zbioru danych "+req.Dataset, http.StatusBadRequest)
			return
		}
		list := users
		if req.Type == "group" {
			list = groups
		} else if req.Type != "user" {
			jsonErr(w, "typ: user albo group", http.StatusBadRequest)
			return
		}
		if !quotaHasName(list, req.Name) {
			jsonErr(w, "nie ma takiego konta: "+req.Name, http.StatusBadRequest)
			return
		}
		if req.Quota < 0 || (req.Quota > 0 && req.Quota < 1<<20) {
			jsonErr(w, "limit: co najmniej 1 MB albo 0 (bez limitu)", http.StatusBadRequest)
			return
		}
		val := "none"
		if req.Quota > 0 {
			val = strconv.FormatInt(req.Quota, 10)
		}
		prop := req.Type + "quota@" + req.Name + "=" + val
		if out, err := quotaRun("zfs", "set", prop, req.Dataset); err != nil {
			jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError)
			return
		}
		quotaAlertMu.Lock()
		delete(quotaAlerted, req.Dataset+"|"+req.Type+"/"+req.Name)
		quotaAlertMu.Unlock()
		jsonOK(w, map[string]any{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func quotaHasName(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ── Ostrzeżenie o zapełnieniu ────────────────────────────────────────────────

var (
	quotaAlertMu  sync.Mutex
	quotaAlerted  = map[string]bool{} // zbiór|typ/nazwa → wysłano ostrzeżenie
	quotaLastTick int64
)

// quotaAlerts zwraca ostrzeżenia dla wpisów ≥90% limitu; ponownie ostrzega dopiero,
// gdy zajętość spadnie poniżej 85%.
func quotaAlerts(dataset string, entries []quotaEntry) []string {
	quotaAlertMu.Lock()
	defer quotaAlertMu.Unlock()
	var msgs []string
	for _, e := range entries {
		if e.Quota <= 0 {
			continue
		}
		k := dataset + "|" + e.Type + "/" + e.Name
		pct := float64(e.Used) * 100 / float64(e.Quota)
		switch {
		case pct >= 90 && !quotaAlerted[k]:
			quotaAlerted[k] = true
			who := "Użytkownik " + e.Name
			if e.Type == "group" {
				who = "Grupa " + e.Name
			}
			msgs = append(msgs, fmt.Sprintf("%s: %s zajmuje %.0f%% limitu (%s z %s)", dataset, who, pct, shareSizeText(e.Used), shareSizeText(e.Quota)))
		case pct < 85:
			delete(quotaAlerted, k)
		}
	}
	return msgs
}

// quotaTick co godzinę sprawdza zbiory z ustawionymi limitami.
func quotaTick(nowUnix int64) {
	if nowUnix-quotaLastTick < 3600 || !quotaHaveZFS() {
		return
	}
	quotaLastTick = nowUnix
	ds, err := quotaDatasets()
	if err != nil {
		return
	}
	var msgs []string
	for _, d := range ds {
		usage, err := quotaUsage(d.Name)
		if err != nil {
			continue
		}
		msgs = append(msgs, quotaAlerts(d.Name, usage)...)
	}
	if len(msgs) > 0 {
		dataProtectNotify("Limit miejsca prawie wyczerpany", strings.Join(msgs, "\n"), "warn")
	}
}
