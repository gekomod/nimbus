package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type selfUpdWorld struct {
	cmds    []string
	behind  int
	ahead   int
	dirty   string
	fetchOK bool
	runErr  bool
	notes   []string
	active  bool
	src     string
}

func selfUpdTestWorld(t *testing.T) *selfUpdWorld {
	t.Helper()
	dir := t.TempDir()
	w := &selfUpdWorld{behind: 3, fetchOK: true, src: filepath.Join(dir, "nimbus")}
	for _, f := range []string{".git/HEAD", "update.sh", "install.sh", "cmd/nimbus/main.go"} {
		os.MkdirAll(filepath.Dir(filepath.Join(w.src, f)), 0o755)
		os.WriteFile(filepath.Join(w.src, f), []byte("x"), 0o644)
	}
	o := []any{selfUpdSourceFile, selfUpdConfigFile, selfUpdStateFile, selfUpdScriptFile, selfUpdLogFile, selfUpdRun, selfUpdNow, selfUpdActive, selfUpdCandidates, dataProtectNotify, selfUpdHaveRun}
	t.Cleanup(func() {
		selfUpdSourceFile, selfUpdConfigFile, selfUpdStateFile, selfUpdScriptFile, selfUpdLogFile = o[0].(string), o[1].(string), o[2].(string), o[3].(string), o[4].(string)
		selfUpdRun, selfUpdNow, selfUpdActive = o[5].(func(string, ...string) (string, error)), o[6].(func() time.Time), o[7].(func() bool)
		selfUpdCandidates, dataProtectNotify = o[8].([]string), o[9].(func(string, string, string))
		selfUpdHaveRun = o[10].(func() bool)
	})
	selfUpdSourceFile = filepath.Join(dir, "source-dir")
	selfUpdConfigFile = filepath.Join(dir, "self-update.json")
	selfUpdStateFile = filepath.Join(dir, "state.json")
	selfUpdScriptFile = filepath.Join(dir, "self-update.sh")
	selfUpdLogFile = filepath.Join(dir, "log")
	selfUpdCandidates = []string{filepath.Join(dir, "*")}
	selfUpdNow = func() time.Time { return time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local) }
	selfUpdActive = func() bool { return w.active }
	selfUpdHaveRun = func() bool { return true }
	dataProtectNotify = func(title, msg, sev string) { w.notes = append(w.notes, sev+": "+title+" | "+msg) }
	selfUpdRun = func(name string, args ...string) (string, error) {
		cmd := name + " " + strings.Join(args, " ")
		w.cmds = append(w.cmds, cmd)
		if name == "chown" {
			return "", nil
		}
		if name == "systemd-run" {
			if w.runErr {
				return "Failed to start transient service unit: Unit nimbus-self-update.service already exists.", errors.New("exit 1")
			}
			return "", nil
		}
		git := args[4:] // -c safe.directory=X -C dir ...
		switch git[0] {
		case "rev-parse":
			return "master\n", nil
		case "fetch":
			if !w.fetchOK {
				return "fatal: unable to access 'https://github.com/gekomod/nimbus/': Could not resolve host", errors.New("exit 128")
			}
		case "log":
			if git[len(git)-1] == "origin/master" {
				return "bf8993e\t2026-12-20T20:00:00+01:00\tOgraniczone konta w panelu\n", nil
			}
			if strings.HasPrefix(git[len(git)-1], "HEAD..") {
				return "bf8993e\t2026-12-20T20:00:00+01:00\tOgraniczone konta w panelu\ndf36fba\t2026-12-20T19:00:00+01:00\tDziennik zdarzeń panelu\n1d12d2c\t2026-12-20T18:00:00+01:00\tSzyfrowane foldery\n", nil
			}
			return "15d1f6c\t2026-12-19T12:00:00+01:00\tReplikacja ZFS na drugi serwer\n", nil
		case "rev-list":
			return strconv.Itoa(w.ahead) + "\t" + strconv.Itoa(w.behind), nil
		case "status":
			return w.dirty, nil
		}
		return "", nil
	}
	return w
}

func selfUpdCall(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	(&Server{cfg: Config{Port: 8080}}).handleSelfUpdate(rec, httptest.NewRequest(method, path, bytes.NewReader(b)))
	var m map[string]any
	json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m
}

func TestSelfUpdateStatusAndCheck(t *testing.T) {
	w := selfUpdTestWorld(t)
	code, m := selfUpdCall(t, "GET", "/api/self-update", nil)
	if code != 200 || m["source_dir"] != w.src || m["source_detected"] != true {
		t.Fatalf("stan: %d %v", code, m)
	}
	info := m["info"].(map[string]any)
	if info["behind"] != float64(3) || info["branch"] != "master" || info["current"].(map[string]any)["subject"] != "Replikacja ZFS na drugi serwer" || len(info["commits"].([]any)) != 3 {
		t.Fatalf("info: %v", info)
	}
	for _, c := range w.cmds {
		if strings.Contains(c, "fetch") {
			t.Fatal("GET nie powinien łączyć się z GitHubem")
		}
		if strings.HasPrefix(c, "chown") {
			continue
		}
		if !strings.HasPrefix(c, "git -c safe.directory="+w.src+" -C "+w.src) {
			t.Fatalf("git bez safe.directory: %s", c)
		}
	}
	if last := w.cmds[len(w.cmds)-1]; strings.HasPrefix(last, "chown") {
		t.Fatal("chown bez fetch")
	}
	selfUpdCall(t, "POST", "/api/self-update/check", nil)
	found := false
	for _, c := range w.cmds {
		found = found || c == "chown -R --reference="+w.src+" "+filepath.Join(w.src, ".git")
	}
	if !found {
		t.Fatalf("po fetch nie oddano .git właścicielowi: %v", w.cmds)
	}
	w.fetchOK = false
	if _, m = selfUpdCall(t, "POST", "/api/self-update/check", nil); !strings.Contains(m["info"].(map[string]any)["git_error"].(string), "Could not resolve host") {
		t.Fatalf("błąd sieci: %v", m)
	}
}

func TestSelfUpdateStartGuardsAndLaunch(t *testing.T) {
	w := selfUpdTestWorld(t)
	w.dirty = " M internal/api/server.go\n"
	if c, m := selfUpdCall(t, "POST", "/api/self-update/start", nil); c != 409 || !strings.Contains(m["error"].(string), "lokalne zmiany (1 plików)") {
		t.Fatalf("lokalne zmiany: %d %v", c, m)
	}
	w.dirty, w.ahead = "", 2
	if c, _ := selfUpdCall(t, "POST", "/api/self-update/start", nil); c != 409 {
		t.Fatal("lokalne commity")
	}
	w.ahead, w.behind = 0, 0
	if c, m := selfUpdCall(t, "POST", "/api/self-update/start", nil); c != 409 || m["error"] != "masz już najnowszą wersję" {
		t.Fatal("brak zmian", m)
	}
	w.behind, w.active = 3, true
	if c, _ := selfUpdCall(t, "POST", "/api/self-update/start", nil); c != 409 {
		t.Fatal("już trwa")
	}
	w.active = false
	w.runErr = true
	if c, m := selfUpdCall(t, "POST", "/api/self-update/start", nil); c != 500 || !strings.Contains(m["error"].(string), "already exists") {
		t.Fatalf("błąd systemd-run: %d %v", c, m)
	}
	if st, _ := readSelfUpdState(); st.Status != "failed" {
		t.Fatalf("stan po błędzie: %+v", st)
	}
	w.runErr = false
	c, m := selfUpdCall(t, "POST", "/api/self-update/start", nil)
	if c != 200 || m["to"] != "bf8993e" || m["from"] != "15d1f6c" {
		t.Fatalf("start: %d %v", c, m)
	}
	last := w.cmds[len(w.cmds)-1]
	if !strings.HasPrefix(last, "systemd-run --unit=nimbus-self-update --collect") || !strings.Contains(last, "/bin/bash "+selfUpdScriptFile+" "+w.src+" master 8080 /opt/nimbus") {
		t.Fatalf("systemd-run: %s", last)
	}
	if b, _ := os.ReadFile(selfUpdScriptFile); !strings.Contains(string(b), "update.sh\" --yes") {
		t.Fatal("skrypt nie zapisany")
	}
	if st, _ := readSelfUpdState(); st.Status != "running" || st.To != "bf8993e" {
		t.Fatalf("stan: %+v", st)
	}
}

func TestSelfUpdateSourceAndTick(t *testing.T) {
	w := selfUpdTestWorld(t)
	if c, _ := selfUpdCall(t, "POST", "/api/self-update/source", map[string]string{"path": filepath.Dir(w.src)}); c != 400 {
		t.Fatal("katalog bez źródeł")
	}
	if c, m := selfUpdCall(t, "POST", "/api/self-update/source", map[string]string{"path": w.src}); c != 200 {
		t.Fatal("źródła", m)
	}
	if d, detected := selfUpdSource(); d != w.src || detected {
		t.Fatal("zapisane źródła")
	}
	selfUpdateTick()
	selfUpdateTick() // drugi raz tego samego dnia — bez powiadomienia
	if len(w.notes) != 1 || !strings.Contains(w.notes[0], "Dostępna nowa wersja panelu") || !strings.Contains(w.notes[0], "nowe zmiany: 3") {
		t.Fatalf("powiadomienie o wersji: %v", w.notes)
	}
	// wynik aktualizacji (zapisany przez skrypt) — jedno powiadomienie
	writeJSONFile(selfUpdStateFile, selfUpdState{Stage: "done", Status: "rolled_back", Message: "Nowa wersja panelu nie uruchomiła się poprawnie.", From: "15d1f6c", To: "bf8993e", Finished: selfUpdNow()}, 0o644)
	selfUpdateTick()
	selfUpdateTick()
	if len(w.notes) != 2 || !strings.HasPrefix(w.notes[1], "warn: Aktualizacja panelu wycofana") || !strings.Contains(w.notes[1], "15d1f6c") {
		t.Fatalf("wynik: %v", w.notes)
	}
	// stan „running” bez działającej usługi = przerwana
	writeJSONFile(selfUpdStateFile, selfUpdState{Stage: "build", Status: "running"}, 0o644)
	if _, m := selfUpdCall(t, "GET", "/api/self-update", nil); m["state"].(map[string]any)["status"] != "failed" {
		t.Fatalf("przerwana: %v", m["state"])
	}
	selfUpdCall(t, "POST", "/api/self-update/settings", map[string]bool{"auto_check": false})
	if readSelfUpdConfig().AutoCheck {
		t.Fatal("wyłączenie sprawdzania")
	}
}
