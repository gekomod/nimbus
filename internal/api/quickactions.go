package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Szybkie akcje na pulpicie: kafelki z najczęstszymi czynnościami (kopia teraz, migawka,
// obudź komputer, restart kontenera, sprawdź usługi…). Katalog budowany z tego, co jest
// skonfigurowane na serwerze; użytkownik wybiera, które przypiąć. Uruchomić można tylko
// akcję, która jest w bieżącym katalogu — żadnych dowolnych argumentów z przeglądarki.

type quickAction struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	Label   string `json:"label"`
	Sub     string `json:"sub,omitempty"`  // stan: „ostatnio OK 2 godz. temu”
	Tone    string `json:"tone,omitempty"` // ok | warn | err | busy
	Icon    string `json:"icon"`
	Confirm string `json:"confirm,omitempty"` // pytanie przed uruchomieniem (akcje ryzykowne)
}

var (
	qaConfigFile = "/etc/nas-panel/quick-actions.json"
	qaRun        = runCmd
	qaNow        = time.Now
	qaMu         sync.Mutex
	qaRunning    = map[string]bool{}
	qaDocker     = func() []string {
		if !isInstalled("docker") {
			return nil
		}
		out, err := qaRun("docker", "ps", "-a", "--format", "{{.Names}}")
		if err != nil {
			return nil
		}
		var names []string
		for _, n := range strings.Fields(out) {
			if validDockerID(n) {
				names = append(names, n)
			}
		}
		return names
	}
	qaPools = func() []string {
		out, err := qaRun("zpool", "list", "-H", "-o", "name")
		if err != nil {
			return nil
		}
		var pools []string
		for _, p := range strings.Fields(out) {
			if zfsDatasetRE.MatchString(p) {
				pools = append(pools, p)
			}
		}
		return pools
	}
)

const qaMaxPinned = 12

// qaCatalog: wszystkie akcje możliwe na tym serwerze, z bieżącym stanem.
func qaCatalog() []quickAction {
	now := qaNow()
	var list []quickAction
	// kopie zapasowe
	states := readBackupStates()
	for _, j := range readBackupJobs() {
		a := quickAction{ID: "backup:" + j.ID, Group: "Kopie zapasowe", Label: "Kopia teraz: " + j.Name, Icon: "upload"}
		st := states[j.ID]
		switch {
		case st.Status == "running":
			a.Sub, a.Tone = "trwa…", "busy"
		case st.Status == "error":
			a.Sub, a.Tone = "ostatnia nieudana", "err"
		case !st.LastOK.IsZero():
			a.Sub, a.Tone = "ostatnio OK "+plAgo(now.Sub(st.LastOK)), "ok"
		default:
			a.Sub = "jeszcze nie wykonana"
		}
		list = append(list, a)
	}
	// ZFS
	for _, p := range qaPools() {
		list = append(list,
			quickAction{ID: "snap:" + p, Group: "Pule ZFS", Label: "Migawka teraz: " + p, Sub: "cała pula, z podzbiorami", Icon: "camera"},
			quickAction{ID: "scrub:" + p, Group: "Pule ZFS", Label: "Sprawdź pulę: " + p, Sub: "scrub — czyta wszystkie dane", Icon: "shield"})
	}
	// Wake-on-LAN
	for _, d := range readWolDevices() {
		list = append(list, quickAction{ID: "wake:" + d.ID, Group: "Wake-on-LAN", Label: "Obudź: " + d.Name, Sub: d.MAC, Icon: "bolt"})
	}
	// monitor dostępności
	if checks := readMonChecks(); len(checks) > 0 {
		a := quickAction{ID: "monitor:all", Group: "Sieć", Label: "Sprawdź usługi teraz", Icon: "signal"}
		monMu.Lock()
		states := monLoad()
		down, active := 0, 0
		for _, c := range checks {
			if !c.Enabled {
				continue
			}
			active++
			if st := states[c.ID]; st != nil && st.Status == "down" {
				down++
			}
		}
		monMu.Unlock()
		if down > 0 {
			a.Sub, a.Tone = fmt.Sprintf("%d z %d nie odpowiada", down, active), "err"
		} else if active > 0 {
			a.Sub, a.Tone = fmt.Sprintf("wszystko działa (%d)", active), "ok"
		}
		list = append(list, a)
	}
	// kontenery
	for _, n := range qaDocker() {
		list = append(list, quickAction{ID: "restart:" + n, Group: "Kontenery", Label: "Restart: " + n, Icon: "restart", Confirm: "Zrestartować kontener „" + n + "”? Na chwilę przestanie działać."})
	}
	// wyszukiwarka
	list = append(list, quickAction{ID: "search:rebuild", Group: "Pliki", Label: "Odśwież indeks wyszukiwarki", Sub: "nowe pliki w wynikach", Icon: "search"})
	// zasilanie
	list = append(list,
		quickAction{ID: "power:reboot", Group: "Zasilanie", Label: "Uruchom ponownie serwer", Icon: "restart", Confirm: "Uruchomić serwer ponownie? Udziały, kontenery i maszyny wirtualne przestaną na chwilę działać."},
		quickAction{ID: "power:poweroff", Group: "Zasilanie", Label: "Wyłącz serwer", Icon: "stop", Confirm: "Wyłączyć serwer? Włączysz go z powrotem tylko przyciskiem, przez BMC/iLO albo Wake-on-LAN."})
	for i := range list {
		if qaRunning[list[i].ID] {
			list[i].Sub, list[i].Tone = "trwa…", "busy"
		}
	}
	return list
}

// qaPinned: wybrane kafelki; bez pliku — rozsądny zestaw z tego, co jest skonfigurowane.
func qaPinned(cat []quickAction) []string {
	var c struct {
		Pinned []string `json:"pinned"`
	}
	if b, err := os.ReadFile(qaConfigFile); err == nil && json.Unmarshal(b, &c) == nil && c.Pinned != nil {
		return c.Pinned
	}
	def := []string{}
	count := map[string]int{}
	for _, a := range cat {
		kind, _, _ := strings.Cut(a.ID, ":")
		lim := map[string]int{"backup": 2, "wake": 2, "monitor": 1, "snap": 1}[kind]
		if count[kind] < lim {
			def = append(def, a.ID)
			count[kind]++
		}
	}
	return def
}

func qaDo(id string) (string, error) {
	kind, arg, _ := strings.Cut(id, ":")
	switch kind {
	case "backup":
		for _, j := range readBackupJobs() {
			if j.ID == arg {
				if !isInstalled("restic") {
					return "", errors.New("restic nie jest zainstalowany")
				}
				if !startBackupRun(j, "ręcznie") {
					return "", errors.New("ta kopia już trwa")
				}
				return "Kopia „" + j.Name + "” uruchomiona — postęp w Ochronie danych", nil
			}
		}
	case "snap":
		name := arg + "@reczna-" + qaNow().Format("20060102-150405")
		if out, err := qaRun("zfs", "snapshot", "-r", name); err != nil {
			return "", errors.New(dockerCommandError(out, err))
		}
		return "Utworzono migawkę " + name + " (ręczne migawki nie są usuwane automatycznie)", nil
	case "scrub":
		if out, err := qaRun("zpool", "scrub", arg); err != nil {
			msg := dockerCommandError(out, err)
			if strings.Contains(msg, "currently scrubbing") || strings.Contains(msg, "in progress") {
				return "", errors.New("sprawdzanie tej puli już trwa")
			}
			return "", errors.New(msg)
		}
		return "Sprawdzanie puli " + arg + " rozpoczęte — może potrwać kilka godzin", nil
	case "wake":
		for _, d := range readWolDevices() {
			if d.ID == arg {
				pkt, err := wolPacket(d.MAC)
				if err == nil {
					err = wolSend(pkt, wolTargets(d.IP))
				}
				if err != nil {
					return "", err
				}
				return "Wysłano pakiet budzący do „" + d.Name + "”", nil
			}
		}
	case "monitor":
		// równolegle (monRunOne sam ogranicza liczbę jednoczesnych prób)
		var down []string
		var mu sync.Mutex
		var wg sync.WaitGroup
		n := 0
		for _, c := range readMonChecks() {
			if !c.Enabled {
				continue
			}
			monMu.Lock()
			busy := monInflight[c.ID]
			monInflight[c.ID] = true
			monMu.Unlock()
			if busy {
				continue
			}
			n++
			wg.Add(1)
			go func(c MonCheck) {
				defer wg.Done()
				if st := monRunOne(c); st.LastErr != "" {
					mu.Lock()
					down = append(down, c.Name)
					mu.Unlock()
				}
			}(c)
		}
		wg.Wait()
		sort.Strings(down)
		if len(down) > 0 {
			return "", fmt.Errorf("nie odpowiada: %s", strings.Join(down, ", "))
		}
		return fmt.Sprintf("Sprawdzono %d — wszystko działa", n), nil
	case "restart":
		if out, err := qaRun("docker", "restart", arg); err != nil {
			return "", errors.New(dockerCommandError(out, err))
		}
		return "Kontener „" + arg + "” uruchomiony ponownie", nil
	case "search":
		if !startSearchBuild() {
			return "", errors.New("odświeżanie indeksu już trwa")
		}
		return "Odświeżanie indeksu rozpoczęte", nil
	case "power":
		powerActionAsync(arg)
		if arg == "reboot" {
			return "Serwer uruchamia się ponownie — panel wróci za kilka minut", nil
		}
		return "Serwer się wyłącza", nil
	}
	return "", errors.New("nieznana akcja")
}

// GET  /api/quick-actions          katalog + przypięte
// POST /api/quick-actions/pin      {pinned: [id…]}
// POST /api/quick-actions/run      {id}
func (s *Server) handleQuickActions(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/quick-actions"), "/")
	if action == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		qaMu.Lock()
		cat := qaCatalog()
		qaMu.Unlock()
		jsonOK(w, map[string]any{"catalog": cat, "pinned": qaPinned(cat)})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID     string   `json:"id"`
		Pinned []string `json:"pinned"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
		return
	}
	qaMu.Lock()
	cat := qaCatalog()
	qaMu.Unlock()
	known := map[string]bool{}
	for _, a := range cat {
		known[a.ID] = true
	}
	switch action {
	case "pin":
		if len(req.Pinned) > qaMaxPinned {
			jsonErr(w, fmt.Sprintf("najwyżej %d kafelków", qaMaxPinned), http.StatusBadRequest)
			return
		}
		seen := map[string]bool{}
		out := []string{}
		for _, id := range req.Pinned {
			if known[id] && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		if err := writeJSONFile(qaConfigFile, map[string]any{"pinned": out}, 0o640); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]any{"pinned": out})
	case "run":
		if !known[req.ID] {
			jsonErr(w, "tej akcji nie ma (już) na tym serwerze", http.StatusNotFound)
			return
		}
		qaMu.Lock()
		if qaRunning[req.ID] {
			qaMu.Unlock()
			jsonErr(w, "ta akcja właśnie trwa", http.StatusConflict)
			return
		}
		qaRunning[req.ID] = true
		qaMu.Unlock()
		msg, err := qaDo(req.ID)
		qaMu.Lock()
		delete(qaRunning, req.ID)
		qaMu.Unlock()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusConflict)
			return
		}
		jsonOK(w, map[string]string{"status": "ok", "message": msg})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}
