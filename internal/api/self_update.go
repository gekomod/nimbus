package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Aktualizacja panelu z poziomu panelu. Panel instaluje się z klonu repozytorium
// (git clone + install.sh), więc nowa wersja = nowe commity na gałęzi. Aktualizację
// wykonuje osobna, przejściowa usługa systemd (przeżywa restart panelu):
// kopia obecnych plików → git pull --ff-only → update.sh --yes → sprawdzenie, czy
// nowy panel działa; jeśli nie — przywrócenie poprzednich plików i commita.

var (
	selfUpdSourceFile = "/etc/nas-panel/source-dir"
	selfUpdConfigFile = "/etc/nas-panel/self-update.json"
	selfUpdStateFile  = "/var/lib/nimbus/self-update-state.json"
	selfUpdScriptFile = "/var/lib/nimbus/self-update.sh"
	selfUpdLogFile    = "/var/log/nimbus-self-update.log"
	selfUpdInstallDir = "/opt/nimbus"
	selfUpdUnit       = "nimbus-self-update"
	selfUpdRun        = runCmd
	selfUpdNow        = time.Now
	selfUpdActive     = func() bool { return serviceActive(selfUpdUnit) }
	selfUpdHaveRun    = func() bool { return isInstalled("systemd-run") }
	selfUpdCandidates = []string{"/root/nimbus", "/opt/nimbus-src", "/usr/local/src/nimbus", "/srv/nimbus", "/home/*/nimbus", "/home/*/*/nimbus"}
	selfUpdVersion    = "dev"
)

type selfUpdConfig struct {
	AutoCheck    bool      `json:"auto_check"`
	LastCheck    time.Time `json:"last_check"`
	NotifiedHash string    `json:"notified_hash"`
	ResultSeen   time.Time `json:"result_seen"` // ostatni wynik, o którym już powiadomiono
}

type selfUpdState struct {
	Stage    string    `json:"stage"`  // fetch | backup | pull | build | verify | rollback | done
	Status   string    `json:"status"` // running | ok | failed | rolled_back
	Message  string    `json:"message"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
}

type gitCommit struct {
	Hash    string `json:"hash"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
}

func readSelfUpdConfig() selfUpdConfig {
	c := selfUpdConfig{AutoCheck: true}
	if b, err := os.ReadFile(selfUpdConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func readSelfUpdState() (selfUpdState, bool) {
	var s selfUpdState
	b, err := os.ReadFile(selfUpdStateFile)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

func selfUpdValidSource(dir string) error {
	if dir == "" || !filepath.IsAbs(dir) {
		return errors.New("podaj pełną ścieżkę katalogu ze źródłami (sklonowanym repozytorium)")
	}
	for _, f := range []string{".git", "update.sh", "install.sh", filepath.Join("cmd", "nimbus", "main.go")} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("w %s nie ma %s — to nie jest katalog ze źródłami panelu (git clone)", dir, f)
		}
	}
	return nil
}

// selfUpdSource: katalog zapisany przez install.sh albo wykryty w typowych miejscach.
func selfUpdSource() (string, bool) {
	if b, err := os.ReadFile(selfUpdSourceFile); err == nil {
		if d := strings.TrimSpace(string(b)); selfUpdValidSource(d) == nil {
			return d, false
		}
	}
	for _, pat := range selfUpdCandidates {
		matches, _ := filepath.Glob(pat)
		for _, m := range matches {
			if selfUpdValidSource(m) == nil {
				return m, true
			}
		}
	}
	return "", false
}

func selfUpdGit(dir string, args ...string) (string, error) {
	// panel działa jako root, a klon zwykle należy do innego konta — bez tego git odmawia („dubious ownership”)
	return selfUpdRun("git", append([]string{"-c", "safe.directory=" + dir, "-C", dir}, args...)...)
}

func parseGitLog(out string) []gitCommit {
	res := []gitCommit{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) == 3 {
			res = append(res, gitCommit{f[0], f[1], f[2]})
		}
	}
	return res
}

type selfUpdInfo struct {
	Branch   string      `json:"branch"`
	Current  *gitCommit  `json:"current"`
	Remote   *gitCommit  `json:"remote"`
	Behind   int         `json:"behind"`
	Ahead    int         `json:"ahead"`
	Commits  []gitCommit `json:"commits"`
	Dirty    []string    `json:"dirty"`
	GitError string      `json:"git_error,omitempty"`
}

// selfUpdInspect porównuje lokalny klon z gałęzią na GitHubie (fetch=true pobiera nowe zmiany).
func selfUpdInspect(dir string, fetch bool) selfUpdInfo {
	info := selfUpdInfo{Commits: []gitCommit{}, Dirty: []string{}}
	br, err := selfUpdGit(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		info.GitError = lastLines(dockerCommandError(br, err), 2)
		return info
	}
	info.Branch = strings.TrimSpace(br)
	if info.Branch == "HEAD" {
		info.GitError = "źródła nie są na żadnej gałęzi (odłączony HEAD) — przełącz je na master: git checkout master"
		return info
	}
	if c := parseGitLog(must1(selfUpdGit(dir, "log", "-1", "--format=%h%x09%cI%x09%s"))); len(c) > 0 {
		info.Current = &c[0]
	}
	if fetch {
		if out, err := selfUpdGit(dir, "fetch", "--quiet", "origin", info.Branch); err != nil {
			info.GitError = "nie udało się pobrać informacji z GitHuba: " + lastLines(dockerCommandError(out, err), 2)
		}
		// fetch jako root — oddaj pliki w .git właścicielowi klonu, żeby jego „git pull” dalej działał
		selfUpdRun("chown", "-R", "--reference="+dir, filepath.Join(dir, ".git"))
	}
	up := "origin/" + info.Branch
	if c := parseGitLog(must1(selfUpdGit(dir, "log", "-1", "--format=%h%x09%cI%x09%s", up))); len(c) > 0 {
		info.Remote = &c[0]
	}
	if out, err := selfUpdGit(dir, "rev-list", "--left-right", "--count", "HEAD..."+up); err == nil {
		if f := strings.Fields(out); len(f) == 2 {
			info.Ahead, _ = strconv.Atoi(f[0])
			info.Behind, _ = strconv.Atoi(f[1])
		}
	}
	if info.Behind > 0 {
		info.Commits = parseGitLog(must1(selfUpdGit(dir, "log", "--no-merges", "-n", "50", "--format=%h%x09%cI%x09%s", "HEAD.."+up)))
	}
	if out, err := selfUpdGit(dir, "status", "--porcelain", "--untracked-files=no"); err == nil {
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				info.Dirty = append(info.Dirty, l)
			}
		}
	}
	return info
}

func must1(s string, err error) string {
	if err != nil {
		return ""
	}
	return s
}

// selfUpdateTick: raz dziennie sprawdź GitHub i powiadom o nowej wersji; po aktualizacji powiadom o wyniku.
func selfUpdateTick() {
	c := readSelfUpdConfig()
	changed := false
	if st, ok := readSelfUpdState(); ok && st.Status != "running" && !st.Finished.IsZero() && st.Finished.After(c.ResultSeen) && !selfUpdActive() {
		switch st.Status {
		case "ok":
			dataProtectNotify("Panel zaktualizowany", "Nimbus działa w nowej wersji ("+st.To+").", "info")
		case "rolled_back":
			dataProtectNotify("Aktualizacja panelu wycofana", st.Message+" Przywrócono poprzednią wersję ("+st.From+").", "warn")
		case "failed":
			dataProtectNotify("Aktualizacja panelu nieudana", st.Message, "warn")
		}
		c.ResultSeen, changed = st.Finished, true
	}
	now := selfUpdNow()
	if c.AutoCheck && now.Sub(c.LastCheck) > 24*time.Hour && now.Hour() >= 6 {
		c.LastCheck, changed = now, true
		if dir, _ := selfUpdSource(); dir != "" {
			if info := selfUpdInspect(dir, true); info.GitError == "" && info.Behind > 0 && info.Remote != nil && info.Remote.Hash != c.NotifiedHash {
				c.NotifiedHash = info.Remote.Hash
				msg := fmt.Sprintf("Na GitHubie są nowe zmiany: %d. Zaktualizujesz jednym kliknięciem w System → Aktualizacja panelu.", info.Behind)
				if len(info.Commits) > 0 {
					msg += " Najnowsza: „" + info.Commits[0].Subject + "”."
				}
				dataProtectNotify("Dostępna nowa wersja panelu", msg, "info")
			}
		}
	}
	if changed {
		_ = writeJSONFile(selfUpdConfigFile, c, 0o644)
	}
}

func tailFile(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > 64<<10 {
		b = b[len(b)-64<<10:]
	}
	return lastLines(string(b), n)
}

// /api/self-update  GET stan · POST /check · POST /start · POST /source · POST /settings
func (s *Server) handleSelfUpdate(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/self-update"), "/")
	if action == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		dir, detected := selfUpdSource()
		st, hasState := readSelfUpdState()
		running := selfUpdActive()
		if hasState && st.Status == "running" && !running {
			st.Status, st.Message = "failed", "Aktualizacja została przerwana (np. restart serwera). Sprawdź dziennik poniżej."
		}
		resp := map[string]any{"version": selfUpdVersion, "source_dir": dir, "source_detected": detected,
			"settings": readSelfUpdConfig(), "running": running, "systemd_run": selfUpdHaveRun()}
		if hasState {
			resp["state"] = st
			resp["log"] = tailFile(selfUpdLogFile, 40)
		}
		if dir != "" && !running {
			resp["info"] = selfUpdInspect(dir, false)
		}
		jsonOK(w, resp)
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch action {
	case "check":
		dir, _ := selfUpdSource()
		if dir == "" {
			jsonErr(w, "nie znaleziono katalogu ze źródłami panelu — wskaż go poniżej", http.StatusBadRequest)
			return
		}
		info := selfUpdInspect(dir, true)
		c := readSelfUpdConfig()
		c.LastCheck = selfUpdNow()
		_ = writeJSONFile(selfUpdConfigFile, c, 0o644)
		jsonOK(w, map[string]any{"info": info})
	case "source":
		var req struct {
			Path string `json:"path"`
		}
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req)
		p := filepath.Clean(strings.TrimSpace(req.Path))
		if err := selfUpdValidSource(p); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := writeFileAtomicMode(selfUpdSourceFile, []byte(p+"\n"), 0o644); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok", "source_dir": p})
	case "settings":
		var req struct {
			AutoCheck bool `json:"auto_check"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req) != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		c := readSelfUpdConfig()
		c.AutoCheck = req.AutoCheck
		if err := writeJSONFile(selfUpdConfigFile, c, 0o644); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	case "start":
		if selfUpdActive() {
			jsonErr(w, "aktualizacja już trwa", http.StatusConflict)
			return
		}
		if !selfUpdHaveRun() {
			jsonErr(w, "brak systemd-run — zaktualizuj ręcznie: sudo bash update.sh", http.StatusBadRequest)
			return
		}
		dir, _ := selfUpdSource()
		if dir == "" {
			jsonErr(w, "nie znaleziono katalogu ze źródłami panelu — wskaż go poniżej", http.StatusBadRequest)
			return
		}
		info := selfUpdInspect(dir, true)
		switch {
		case info.GitError != "":
			jsonErr(w, info.GitError, http.StatusBadGateway)
			return
		case len(info.Dirty) > 0:
			jsonErr(w, fmt.Sprintf("w źródłach są lokalne zmiany (%d plików) — aktualizacja mogłaby je nadpisać. Zatwierdź je albo cofnij (git -C %s stash)", len(info.Dirty), dir), http.StatusConflict)
			return
		case info.Ahead > 0:
			jsonErr(w, fmt.Sprintf("źródła mają %d lokalnych commitów, których nie ma na GitHubie — aktualizuj ręcznie", info.Ahead), http.StatusConflict)
			return
		case info.Behind == 0:
			jsonErr(w, "masz już najnowszą wersję", http.StatusConflict)
			return
		}
		if err := writeFileAtomicMode(selfUpdScriptFile, []byte(selfUpdScript), 0o700); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		from, to := "", ""
		if info.Current != nil {
			from = info.Current.Hash
		}
		if info.Remote != nil {
			to = info.Remote.Hash
		}
		_ = writeJSONFile(selfUpdStateFile, selfUpdState{Stage: "start", Status: "running", Message: "Uruchamianie", From: from, To: to, Started: selfUpdNow()}, 0o644)
		port := s.cfg.Port
		if port == 0 {
			port = 80
		}
		out, err := selfUpdRun("systemd-run", "--unit="+selfUpdUnit, "--collect", "--quiet",
			"--description=Nimbus: aktualizacja panelu", "/bin/bash", selfUpdScriptFile,
			dir, info.Branch, strconv.Itoa(port), selfUpdInstallDir, selfUpdStateFile, selfUpdLogFile)
		if err != nil {
			_ = writeJSONFile(selfUpdStateFile, selfUpdState{Stage: "done", Status: "failed", Message: "Nie udało się uruchomić aktualizacji: " + lastLines(out, 1), From: from, To: to, Started: selfUpdNow(), Finished: selfUpdNow()}, 0o644)
			jsonErr(w, "nie udało się uruchomić aktualizacji: "+lastLines(dockerCommandError(out, err), 2), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]any{"status": "ok", "from": from, "to": to, "behind": info.Behind})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}

// selfUpdScript działa poza panelem (systemd-run). Argumenty: źródła, gałąź, port, katalog instalacji, plik stanu, log.
const selfUpdScript = `#!/bin/bash
set -uo pipefail
SRC="$1"; BRANCH="$2"; PORT="$3"; INST="$4"; STATE="$5"; LOG="$6"
BK="$INST/.rollback"
# usługa przejściowa nie ma HOME — bez niego „go build” nie znajdzie katalogu cache
export HOME="${HOME:-/root}" PATH="$PATH:/usr/local/go/bin:/usr/local/bin"
# klon zwykle należy do innego konta: git (także „git describe” w Makefile) bez tego odmawia pracy jako root
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0="$SRC"
# na koniec oddaj źródła (git, pliki z kompilacji) właścicielowi klonu
trap 'chown -R --reference="$SRC" "$SRC" 2>/dev/null' EXIT
exec >>"$LOG" 2>&1
G() { git -c safe.directory="$SRC" -C "$SRC" "$@"; }
STARTED=$(date -Iseconds)
FROM=$(G rev-parse --short HEAD 2>/dev/null || echo "?")
TO="?"
st() { # etap status komunikat [koniec]
  local fin="0001-01-01T00:00:00Z"; [ "${4:-}" = "end" ] && fin=$(date -Iseconds)
  printf '{"stage":"%s","status":"%s","message":"%s","from":"%s","to":"%s","started":"%s","finished":"%s"}\n' \
    "$1" "$2" "$3" "$FROM" "$TO" "$STARTED" "$fin" > "$STATE.tmp" && mv -f "$STATE.tmp" "$STATE"
  echo "== [$(date '+%F %T')] $1: $3"
}
alive() { # czy panel działa stabilnie przez ~10 s (maks. 60 s czekania)
  local ok=0 i
  for i in $(seq 1 60); do
    if systemctl is-active --quiet nimbus && { ! command -v curl >/dev/null || curl -fsSk -m 3 -o /dev/null "http://127.0.0.1:$PORT/api/status" || curl -fsSk -m 3 -o /dev/null "https://127.0.0.1:$PORT/api/status"; }; then
      ok=$((ok+1)); [ $ok -ge 10 ] && return 0
    else ok=0; fi
    sleep 1
  done
  return 1
}
rollback() {
  st rollback running "$1 Przywracanie poprzedniej wersji…"
  systemctl stop nimbus 2>/dev/null
  [ -f "$BK/nimbus" ] && install -m 750 "$BK/nimbus" "$INST/nimbus"
  [ -f "$BK/nimbus-dl" ] && install -m 750 "$BK/nimbus-dl" "$INST/nimbus-dl"
  if [ -d "$BK/web" ]; then rm -rf "$INST/web.failed"; mv "$INST/web" "$INST/web.failed" 2>/dev/null; cp -a "$BK/web" "$INST/web" && rm -rf "$INST/web.failed"; fi
  [ "$FROM" != "?" ] && G reset --hard --quiet "$FROM"
  systemctl start nimbus
  [ -f "$INST/nimbus-dl" ] && systemctl start nimbus-dl 2>/dev/null
  if alive; then st done rolled_back "$1" end; else st done failed "$1 Przywrócenie też się nie powiodło — uruchom ręcznie: sudo bash $SRC/update.sh" end; fi
  exit 1
}
echo; echo "==================== $(date '+%F %T') aktualizacja panelu ===================="
st fetch running "Pobieranie zmian z GitHuba"
if ! G fetch --quiet origin "$BRANCH"; then st done failed "Nie udało się pobrać zmian z GitHuba (sieć?)." end; exit 1; fi
TO=$(G rev-parse --short "origin/$BRANCH")
st backup running "Kopia obecnej wersji"
rm -rf "$BK"; mkdir -p "$BK"
if ! cp -a "$INST/nimbus" "$BK/" || ! cp -a "$INST/web" "$BK/web"; then st done failed "Nie udało się zrobić kopii obecnej wersji (miejsce na dysku?)." end; exit 1; fi
[ -f "$INST/nimbus-dl" ] && cp -a "$INST/nimbus-dl" "$BK/"
st pull running "Wczytywanie nowej wersji źródeł"
if ! G merge --ff-only --quiet "origin/$BRANCH"; then st done failed "Źródeł nie da się przewinąć do nowej wersji (lokalne zmiany?)." end; exit 1; fi
st build running "Kompilacja i instalacja (kilka minut)"
if ! bash "$SRC/update.sh" --yes </dev/null; then rollback "Kompilacja albo instalacja nowej wersji nie powiodła się."; fi
st verify running "Sprawdzanie, czy nowa wersja działa"
if ! alive; then rollback "Nowa wersja panelu nie uruchomiła się poprawnie."; fi
st done ok "Zaktualizowano do $TO" end
`
