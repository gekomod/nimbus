package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Automatyczne aktualizacje kontenerów (jak Watchtower): o ustalonej porze panel
// pobiera nowsze wersje obrazów wybranych kontenerów i przełącza je na nie
// tym samym mechanizmem co ręczny „Pull” (compose up / odtworzenie z rollbackiem).

type DockerAutoUpdateConfig struct {
	Enabled  bool     `json:"enabled"`
	Schedule string   `json:"schedule"` // daily | weekly
	Time     string   `json:"time"`     // HH:MM
	Weekday  int      `json:"weekday"`  // 0 = poniedziałek
	All      bool     `json:"all"`      // wszystkie kontenery (także nowe) poza wykluczonymi
	Include  []string `json:"include"`  // gdy !All
	Exclude  []string `json:"exclude"`  // gdy All
	Prune    bool     `json:"prune"`    // usuń nieużywane stare obrazy po aktualizacji
	Notify   bool     `json:"notify"`
}

type DockerAutoUpdateResult struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	Status string `json:"status"` // updated | current | skipped | failed
	Note   string `json:"note,omitempty"`
}

type DockerAutoUpdateState struct {
	Running       bool                     `json:"running"`
	Started       time.Time                `json:"started"`
	Finished      time.Time                `json:"finished"`
	LastScheduled time.Time                `json:"last_scheduled"`
	Trigger       string                   `json:"trigger"`
	Results       []DockerAutoUpdateResult `json:"results"`
	Error         string                   `json:"error,omitempty"`
}

var (
	dockerAutoConfigFile = "/etc/nas-panel/docker-autoupdate.json"
	dockerAutoStateFile  = "/var/lib/nimbus/docker-autoupdate-state.json"
	dockerAutoMu         sync.Mutex // chroni plik stanu
	dockerAutoRunMu      sync.Mutex // jedno przebieganie naraz
	dockerAutoNow        = time.Now
	dockerAutoTimeRe     = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
)

func defaultDockerAutoConfig() DockerAutoUpdateConfig {
	return DockerAutoUpdateConfig{Schedule: "daily", Time: "04:00", All: true, Prune: true, Notify: true, Include: []string{}, Exclude: []string{}}
}

func readDockerAutoConfig() DockerAutoUpdateConfig {
	c := defaultDockerAutoConfig()
	if b, err := os.ReadFile(dockerAutoConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Include == nil {
		c.Include = []string{}
	}
	if c.Exclude == nil {
		c.Exclude = []string{}
	}
	return c
}

func validateDockerAutoConfig(c DockerAutoUpdateConfig) error {
	if c.Schedule != "daily" && c.Schedule != "weekly" {
		return fmt.Errorf("harmonogram: codziennie albo co tydzień")
	}
	if !dockerAutoTimeRe.MatchString(c.Time) {
		return fmt.Errorf("godzina w formacie GG:MM")
	}
	if c.Weekday < 0 || c.Weekday > 6 {
		return fmt.Errorf("nieprawidłowy dzień tygodnia")
	}
	for _, n := range append(append([]string{}, c.Include...), c.Exclude...) {
		if !dockerContainerName.MatchString(n) {
			return fmt.Errorf("nieprawidłowa nazwa kontenera: %q", n)
		}
	}
	return nil
}

var dockerBareImageID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

var dockerContainerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func readDockerAutoState() DockerAutoUpdateState {
	var st DockerAutoUpdateState
	if b, err := os.ReadFile(dockerAutoStateFile); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if st.Results == nil {
		st.Results = []DockerAutoUpdateResult{}
	}
	return st
}

func updateDockerAutoState(fn func(*DockerAutoUpdateState)) DockerAutoUpdateState {
	dockerAutoMu.Lock()
	defer dockerAutoMu.Unlock()
	st := readDockerAutoState()
	fn(&st)
	b, _ := json.MarshalIndent(st, "", "  ")
	_ = os.MkdirAll(filepath.Dir(dockerAutoStateFile), 0o755)
	_ = writeFileAtomicMode(dockerAutoStateFile, b, 0o644)
	return st
}

func (c DockerAutoUpdateConfig) covers(name string) bool {
	if c.All {
		for _, n := range c.Exclude {
			if n == name {
				return false
			}
		}
		return true
	}
	for _, n := range c.Include {
		if n == name {
			return true
		}
	}
	return false
}

type dockerListed struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	State   string            `json:"State"`
	Labels  map[string]string `json:"Labels"`
}

func (c dockerListed) name() string {
	if len(c.Names) > 0 {
		return strings.TrimPrefix(c.Names[0], "/")
	}
	return c.ID
}

func listDockerContainers() ([]dockerListed, error) {
	b, err := dockerAPIDo("GET", "/containers/json?all=1", nil, 200)
	if err != nil {
		return nil, err
	}
	var list []dockerListed
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// unpullable mówi, czy obrazu nie da się zaktualizować z rejestru:
// przypięty skrótem (@sha256), sam identyfikator obrazu albo obraz zbudowany lokalnie.
func unpullable(image string) string {
	switch {
	case strings.Contains(image, "@"):
		return "obraz przypięty do konkretnej wersji (@sha256)"
	case strings.HasPrefix(image, "sha256:") || dockerBareImageID.MatchString(image):
		return "kontener utworzony z identyfikatora obrazu, bez nazwy"
	}
	return ""
}

func dockerImageID(ref string) string {
	b, err := dockerAPIDo("GET", "/images/"+url.PathEscape(ref)+"/json", nil, 200)
	if err != nil {
		return ""
	}
	var img struct {
		ID string `json:"Id"`
	}
	_ = json.Unmarshal(b, &img)
	return img.ID
}

// runDockerAutoUpdate sprawdza i aktualizuje kontenery objęte konfiguracją.
func runDockerAutoUpdate(c DockerAutoUpdateConfig) ([]DockerAutoUpdateResult, error) {
	list, err := listDockerContainers()
	if err != nil {
		return nil, fmt.Errorf("Docker nie odpowiada: %v", err)
	}
	results := []DockerAutoUpdateResult{}
	byImage := map[string][]dockerListed{}
	var images []string
	for _, ct := range list {
		n := ct.name()
		if strings.HasSuffix(n, "-nimbus-old") || !c.covers(n) {
			continue
		}
		if why := unpullable(ct.Image); why != "" {
			results = append(results, DockerAutoUpdateResult{Name: n, Image: ct.Image, Status: "skipped", Note: why})
			continue
		}
		// "nginx", "nginx:latest" i "docker.io/library/nginx:latest" to ten sam obraz
		key := normalizeImageRef(ct.Image)
		if _, ok := byImage[key]; !ok {
			images = append(images, key)
		}
		byImage[key] = append(byImage[key], ct)
	}
	sort.Strings(images)
	for _, key := range images {
		cts := byImage[key]
		ref := cts[0].Image // pobieramy pod nazwą, której używa kontener
		names := map[string]bool{}
		for _, ct := range cts {
			names[ct.name()] = true
		}
		if out, err := dockerRun("docker", "pull", ref); err != nil {
			msg := dockerCommandError(out, err)
			st, note := "failed", "pobieranie: "+msg
			low := strings.ToLower(msg)
			if strings.Contains(low, "pull access denied") || strings.Contains(low, "manifest unknown") || strings.Contains(low, "not found") || strings.Contains(low, "repository does not exist") {
				st, note = "skipped", "obrazu nie ma w rejestrze (zbudowany lokalnie?)"
			}
			for _, ct := range cts {
				results = append(results, DockerAutoUpdateResult{Name: ct.name(), Image: ref, Status: st, Note: note})
			}
			continue
		}
		newID := dockerImageID(ref)
		ups := updateContainersForImageFiltered(ref, func(n string) bool { return names[n] })
		touched := map[string]bool{}
		for _, u := range ups {
			r := DockerAutoUpdateResult{Name: u.Name, Image: ref, Status: u.Status, Note: u.Error}
			if u.Status == "updated" && u.Method == "compose" {
				r.Note = "przez docker compose"
			}
			results = append(results, r)
			touched[u.Name] = true
		}
		for _, ct := range cts {
			if touched[ct.name()] {
				continue
			}
			// compose odtwarza usługę raz — pozostałe repliki tej samej usługi też są nowe
			if newID != "" && ct.ImageID != newID && ct.Labels["com.docker.compose.service"] != "" {
				results = append(results, DockerAutoUpdateResult{Name: ct.name(), Image: ref, Status: "updated", Note: "przez docker compose"})
				continue
			}
			results = append(results, DockerAutoUpdateResult{Name: ct.name(), Image: ref, Status: "current"})
		}
	}
	if c.Prune {
		for _, r := range results {
			if r.Status == "updated" {
				dockerRun("docker", "image", "prune", "-f")
				break
			}
		}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Name < results[j].Name })
	return results, nil
}

// startDockerAutoUpdate uruchamia przebieg w tle; false, gdy już trwa.
func startDockerAutoUpdate(c DockerAutoUpdateConfig, trigger string, slot time.Time) bool {
	if !dockerAutoRunMu.TryLock() {
		return false
	}
	updateDockerAutoState(func(s *DockerAutoUpdateState) {
		s.Running, s.Started, s.Trigger, s.Error = true, dockerAutoNow(), trigger, ""
		if !slot.IsZero() {
			s.LastScheduled = slot
		}
	})
	go func() {
		defer dockerAutoRunMu.Unlock()
		res, err := runDockerAutoUpdate(c)
		updateDockerAutoState(func(s *DockerAutoUpdateState) {
			s.Running, s.Finished = false, dockerAutoNow()
			s.Results = res
			if res == nil {
				s.Results = []DockerAutoUpdateResult{}
			}
			if err != nil {
				s.Error = err.Error()
			}
		})
		if c.Notify {
			if msg, sev := dockerAutoSummary(res, err); msg != "" {
				dataProtectNotify("Aktualizacje kontenerów", msg, sev)
			}
		}
	}()
	return true
}

// dockerAutoSummary: treść powiadomienia — tylko gdy coś zaktualizowano albo się nie udało.
func dockerAutoSummary(res []DockerAutoUpdateResult, err error) (string, string) {
	if err != nil {
		return err.Error(), "warn"
	}
	var up, bad []string
	for _, r := range res {
		switch r.Status {
		case "updated":
			up = append(up, r.Name)
		case "failed":
			bad = append(bad, r.Name+" ("+r.Note+")")
		}
	}
	var parts []string
	if len(up) > 0 {
		parts = append(parts, "Zaktualizowano: "+strings.Join(up, ", "))
	}
	if len(bad) > 0 {
		parts = append(parts, "Nie udało się: "+strings.Join(bad, "; "))
	}
	sev := "info"
	if len(bad) > 0 {
		sev = "warn"
	}
	return strings.Join(parts, "\n"), sev
}

func dockerAutoTick() {
	c := readDockerAutoConfig()
	if !c.Enabled || !isInstalled("docker") {
		return
	}
	now := dockerAutoNow()
	st := readDockerAutoState()
	due, slot := backupDue(BackupJob{Enabled: true, Schedule: c.Schedule, Time: c.Time, Weekday: c.Weekday}, BackupState{LastScheduled: st.LastScheduled}, now)
	if !due {
		return
	}
	// Po włączeniu nie nadrabiamy pory sprzed dłuższego czasu — czekamy na najbliższą.
	if st.LastScheduled.IsZero() && now.Sub(slot) > 2*time.Hour {
		updateDockerAutoState(func(s *DockerAutoUpdateState) { s.LastScheduled = slot })
		return
	}
	startDockerAutoUpdate(c, "harmonogram", slot)
}

// GET/POST /services/docker/autoupdate, POST /services/docker/autoupdate/run
func (s *Server) handleDockerAutoUpdate(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/run") {
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !startDockerAutoUpdate(readDockerAutoConfig(), "ręcznie", time.Time{}) {
			jsonErr(w, "sprawdzanie aktualizacji już trwa", http.StatusConflict)
			return
		}
		jsonOK(w, map[string]string{"status": "started"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		type item struct {
			Name   string `json:"name"`
			Image  string `json:"image"`
			State  string `json:"state"`
			Note   string `json:"note,omitempty"`
			Covers bool   `json:"covered"`
		}
		c := readDockerAutoConfig()
		items := []item{}
		list, err := listDockerContainers()
		for _, ct := range list {
			n := ct.name()
			if strings.HasSuffix(n, "-nimbus-old") {
				continue
			}
			items = append(items, item{Name: n, Image: ct.Image, State: ct.State, Note: unpullable(ct.Image), Covers: c.covers(n)})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
		resp := map[string]any{"config": c, "state": readDockerAutoState(), "containers": items}
		if err != nil {
			resp["docker_error"] = err.Error()
		}
		jsonOK(w, resp)
	case http.MethodPost:
		var c DockerAutoUpdateConfig
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			jsonErr(w, "invalid request", http.StatusBadRequest)
			return
		}
		if c.Include == nil {
			c.Include = []string{}
		}
		if c.Exclude == nil {
			c.Exclude = []string{}
		}
		if err := validateDockerAutoConfig(c); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		old := readDockerAutoConfig()
		b, _ := json.MarshalIndent(c, "", "  ")
		if err := os.MkdirAll(filepath.Dir(dockerAutoConfigFile), 0o755); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := writeFileAtomicMode(dockerAutoConfigFile, b, 0o644); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Zmiana pory albo włączenie: liczymy od najbliższej pory, bez nadrabiania.
		if !old.Enabled || old.Time != c.Time || old.Schedule != c.Schedule || old.Weekday != c.Weekday {
			_, slot := backupDue(BackupJob{Enabled: true, Schedule: c.Schedule, Time: c.Time, Weekday: c.Weekday}, BackupState{}, dockerAutoNow())
			updateDockerAutoState(func(s *DockerAutoUpdateState) { s.LastScheduled = slot })
		}
		jsonOK(w, map[string]any{"status": "ok", "config": c})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
