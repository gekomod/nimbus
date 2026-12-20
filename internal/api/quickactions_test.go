package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func qaSetup(t *testing.T) *[]string {
	t.Helper()
	dir := t.TempDir()
	wolSetup(t)
	monSetup(t)
	oldCfg, oldRun, oldDocker, oldPools, oldPower, oldNow := qaConfigFile, qaRun, qaDocker, qaPools, powerActionAsync, qaNow
	oldBCfg, oldBState := backupConfigFile, backupStateFile
	qaConfigFile = filepath.Join(dir, "qa.json")
	backupConfigFile, backupStateFile = filepath.Join(dir, "backup.json"), filepath.Join(dir, "backup-state.json")
	cmds := &[]string{}
	qaRun = func(name string, args ...string) (string, error) {
		c := name + " " + strings.Join(args, " ")
		*cmds = append(*cmds, c)
		if strings.Contains(c, "scrub tank") {
			return "cannot scrub tank: currently scrubbing", errors.New("exit 1")
		}
		return "", nil
	}
	qaDocker = func() []string { return []string{"jellyfin", "pihole"} }
	qaPools = func() []string { return []string{"tank"} }
	powerActionAsync = func(a string) { *cmds = append(*cmds, "power "+a) }
	qaNow = func() time.Time { return time.Date(2026, 12, 21, 9, 30, 0, 0, time.Local) }
	qaRunning = map[string]bool{}
	os.WriteFile(backupConfigFile, []byte(`{"jobs":[{"id":"b1","name":"Dokumenty","enabled":true}]}`), 0o600)
	os.WriteFile(backupStateFile, []byte(`{"b1":{"status":"ok","last_ok":"`+qaNow().Add(-3*time.Hour).Format(time.RFC3339)+`"}}`), 0o600)
	os.WriteFile(wolConfigFile, []byte(`{"devices":[{"id":"w1","name":"Komputer Ani","mac":"a4:bb:6d:12:34:56"}]}`), 0o600)
	t.Cleanup(func() {
		qaConfigFile, qaRun, qaDocker, qaPools, powerActionAsync, qaNow = oldCfg, oldRun, oldDocker, oldPools, oldPower, oldNow
		backupConfigFile, backupStateFile = oldBCfg, oldBState
	})
	return cmds
}

func qaCall(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{}).handleQuickActions(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestQuickActionsCatalogAndPinning(t *testing.T) {
	qaSetup(t)
	_, g := qaCall(t, "GET", "/api/quick-actions", "")
	ids := map[string]map[string]any{}
	for _, a := range g["catalog"].([]any) {
		m := a.(map[string]any)
		ids[m["id"].(string)] = m
	}
	for _, want := range []string{"backup:b1", "snap:tank", "scrub:tank", "wake:w1", "restart:jellyfin", "search:rebuild", "power:reboot", "power:poweroff"} {
		if ids[want] == nil {
			t.Errorf("brak %s", want)
		}
	}
	if ids["monitor:all"] != nil {
		t.Error("monitor bez sprawdzeń w katalogu")
	}
	if b := ids["backup:b1"]; b["tone"] != "ok" || !strings.Contains(b["sub"].(string), "3 godz.") {
		t.Errorf("stan kopii: %v", b)
	}
	if ids["power:poweroff"]["confirm"] == nil || ids["restart:jellyfin"]["confirm"] == nil || ids["wake:w1"]["confirm"] != nil {
		t.Error("pytania o potwierdzenie")
	}
	// domyślnie przypięte: kopia, budzenie, migawka — bez zasilania
	if p := g["pinned"].([]any); len(p) != 3 || p[0] != "backup:b1" {
		t.Fatalf("domyślne: %v", p)
	}
	// zapis: nieznane i powtórzone odrzucone, kolejność zachowana
	code, out := qaCall(t, "POST", "/api/quick-actions/pin", `{"pinned":["wake:w1","power:reboot","bzdura:1","wake:w1"]}`)
	if code != 200 || len(out["pinned"].([]any)) != 2 || out["pinned"].([]any)[1] != "power:reboot" {
		t.Fatalf("pin: %d %v", code, out)
	}
	_, g = qaCall(t, "GET", "/api/quick-actions", "")
	if p := g["pinned"].([]any); len(p) != 2 || p[0] != "wake:w1" {
		t.Fatalf("po zapisie: %v", p)
	}
	// pusta lista też jest wyborem (nie wracają domyślne)
	qaCall(t, "POST", "/api/quick-actions/pin", `{"pinned":[]}`)
	if _, g = qaCall(t, "GET", "/api/quick-actions", ""); len(g["pinned"].([]any)) != 0 {
		t.Fatalf("pusta: %v", g["pinned"])
	}
}

func TestQuickActionsRun(t *testing.T) {
	cmds := qaSetup(t)
	var sent int
	wolSend = func(p []byte, ts []wolTarget) error { sent++; return nil }
	run := func(id string) (int, map[string]any) {
		return qaCall(t, "POST", "/api/quick-actions/run", `{"id":"`+id+`"}`)
	}
	if code, out := run("snap:tank"); code != 200 || !strings.Contains(out["message"].(string), "tank@reczna-20261221-093000") {
		t.Fatalf("migawka: %d %v", code, out)
	}
	if code, out := run("scrub:tank"); code != 409 || out["error"] != "sprawdzanie tej puli już trwa" {
		t.Fatalf("scrub: %d %v", code, out)
	}
	if code, _ := run("wake:w1"); code != 200 || sent != 1 {
		t.Fatalf("wake: %d %d", code, sent)
	}
	if code, _ := run("restart:jellyfin"); code != 200 {
		t.Fatalf("restart: %d", code)
	}
	if code, _ := run("power:reboot"); code != 200 {
		t.Fatalf("power: %d", code)
	}
	// dowolne argumenty spoza katalogu — odmowa, nic nie uruchomione
	before := len(*cmds)
	for _, id := range []string{"restart:--rm", "snap:tank;reboot", "restart:nieznany", "power:hibernate"} {
		if code, _ := run(id); code != 404 {
			t.Errorf("%s: %d", id, code)
		}
	}
	if len(*cmds) != before {
		t.Fatalf("uruchomiono spoza katalogu: %v", (*cmds)[before:])
	}
	want := []string{"zfs snapshot -r tank@reczna-20261221-093000", "zpool scrub tank", "docker restart jellyfin", "power reboot"}
	got := strings.Join(*cmds, "|")
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("brak polecenia %q w %s", w, got)
		}
	}
	// monitor: równolegle, z listą niedziałających
	os.WriteFile(monConfigFile, []byte(`{"checks":[{"id":"m1","name":"Router","type":"ping","target":"192.168.1.1","interval":1,"threshold":1,"enabled":true},{"id":"m2","name":"Jellyfin","type":"tcp","target":"192.168.1.10","port":8096,"interval":1,"threshold":1,"enabled":true}]}`), 0o640)
	monProbe = func(ctx context.Context, c MonCheck) monResult {
		if c.ID == "m2" {
			return monResult{Err: "połączenie odrzucone"}
		}
		return monResult{OK: true, Ms: 1}
	}
	if code, out := run("monitor:all"); code != 409 || out["error"] != "nie odpowiada: Jellyfin" {
		t.Fatalf("monitor: %d %v", code, out)
	}
}
