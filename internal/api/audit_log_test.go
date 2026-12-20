package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() {
	// testy całego pakietu nie mogą pisać do prawdziwego dziennika
	auditFile = filepath.Join(os.TempDir(), "nimbus-audit-tests", "audit.jsonl")
}

func auditTestFile(t *testing.T) {
	t.Helper()
	old := auditFile
	auditFile = filepath.Join(t.TempDir(), "audit.jsonl")
	t.Cleanup(func() { auditFile = old })
}

func TestAuditWrapRecordsChangesNotReads(t *testing.T) {
	auditTestFile(t)
	var gotBody string
	h := auditWrap("jan", func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		gotBody = m["name"].(string)
		if m["password"] == "x" {
			jsonErr(w, "nie można usunąć — udział jest w użyciu", http.StatusConflict)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	})
	req := func(method, path, body string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "192.168.1.20:5555"
		h(httptest.NewRecorder(), r)
	}
	req("GET", "/api/replication", `{"name":"a"}`)
	req("POST", "/api/files/list", `{"name":"a"}`)
	req("POST", "/api/replication/abc123/run", `{"name":"Zdjęcia","passphrase":"tajne-haslo","api_key":"K1"}`)
	req("DELETE", "/api/share-links/xyz", `{"name":"film.mkv","password":"x"}`)
	if gotBody != "film.mkv" {
		t.Fatal("handler nie dostał pełnej treści żądania")
	}
	all := auditRead()
	if len(all) != 2 {
		t.Fatalf("wpisy: %+v", all)
	}
	raw, _ := os.ReadFile(auditFile)
	if strings.Contains(string(raw), "tajne-haslo") || strings.Contains(string(raw), "K1") || strings.Contains(string(raw), `"x"`) {
		t.Fatalf("w dzienniku wyciekło hasło: %s", raw)
	}
	a, b := all[0], all[1]
	if a.User != "jan" || a.IP != "192.168.1.20" || a.Category != "Replikacja ZFS" || a.Action != "Uruchomienie" || a.Object != "name: Zdjęcia" || !a.OK {
		t.Fatalf("wpis 1: %+v", a)
	}
	if b.Category != "Linki do udostępniania" || b.Action != "Usunięcie" || b.OK || b.Status != 409 || b.Error != "nie można usunąć — udział jest w użyciu" || b.Object != "name: film.mkv" {
		t.Fatalf("wpis 2: %+v", b)
	}
}

func TestAuditDescribe(t *testing.T) {
	for _, c := range []struct{ m, p, cat, act, rest string }{
		{"POST", "/api/system-restart", "System", "Restart serwera", ""},
		{"POST", "/api/encryption/unlock", "Szyfrowane foldery", "Odblokowanie", ""},
		{"DELETE", "/api/replication/abc123", "Replikacja ZFS", "Usunięcie", "abc123"},
		{"POST", "/api/docker/compose/deploy", "Kontenery", "Wdrożenie", "compose"},
		{"POST", "/api/packages/install", "Pakiety", "Instalacja", ""},
		{"PUT", "/api/nowe-cos/x", "nowe-cos", "Zmiana", "x"},
		{"DELETE", "/api/backup/jobs", "Kopie zapasowe", "Usunięcie: zadania", ""},
	} {
		cat, act, rest := auditDescribe(c.m, c.p)
		if cat != c.cat || act != c.act || rest != c.rest {
			t.Errorf("%s %s → %q %q %q", c.m, c.p, cat, act, rest)
		}
	}
}

func TestAuditObjectFieldsAndQuery(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/files/delete?path=/tank/x", nil)
	got := auditObject([]byte(`{"paths":["/a","/b","/c","/d","/e"],"secret_code":"1234","enabled":true}`), r, "")
	if got != "paths: /a, /b, /c, … (+2) · enabled: tak · path: /tank/x" {
		t.Fatalf("obiekt: %q", got)
	}
	if got := auditObject(nil, httptest.NewRequest("DELETE", "/api/x/y", nil), "y"); got != "y" {
		t.Fatalf("reszta ścieżki: %q", got)
	}
}

func TestAuditFilterExportRotation(t *testing.T) {
	auditTestFile(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	oldNow, oldMax := auditNow, auditMaxSize
	defer func() { auditNow, auditMaxSize = oldNow, oldMax }()
	auditNow = func() time.Time { return now }
	auditWrite(AuditEntry{Time: now.Add(-40 * 24 * time.Hour), User: "ola", Category: "Pliki", Action: "Usunięcie", Object: "path: /stare", OK: true})
	auditMaxSize = 10 // następny zapis przeniesie plik do .1
	auditWrite(AuditEntry{Time: now.Add(-time.Hour), User: "jan", Category: "Logowanie", Action: "Nieudane logowanie", OK: false, Error: "złe hasło"})
	auditMaxSize = oldMax
	auditWrite(AuditEntry{Time: now.Add(-time.Minute), User: "jan", Category: "Pliki", Action: "Zmiana nazwy", Object: "name: raport.pdf", OK: true})
	if _, err := os.Stat(auditFile + ".1"); err != nil {
		t.Fatal("brak rotacji")
	}
	get := func(q string) map[string]any {
		rec := httptest.NewRecorder()
		(&Server{}).handleAudit(rec, httptest.NewRequest("GET", "/api/audit?"+q, nil))
		var m map[string]any
		json.Unmarshal(rec.Body.Bytes(), &m)
		return m
	}
	m := get("")
	if m["total"] != float64(3) || m["entries"].([]any)[0].(map[string]any)["action"] != "Zmiana nazwy" {
		t.Fatalf("wszystko, od najnowszych: %v", m)
	}
	if strings.Join(toStrings(m["users"]), ",") != "jan,ola" || len(toStrings(m["categories"])) != 2 {
		t.Fatalf("listy filtrów: %v %v", m["users"], m["categories"])
	}
	for q, want := range map[string]float64{"days=7": 2, "result=error": 1, "user=ola": 1, "category=Pliki": 2, "q=RAPORT": 1, "q=złe": 1, "category=Pliki&days=7": 1} {
		if got := get(q)["total"]; got != want {
			t.Errorf("%s: %v, oczekiwano %v", q, got, want)
		}
	}
	if m := get("limit=1&offset=1"); len(m["entries"].([]any)) != 1 || m["entries"].([]any)[0].(map[string]any)["action"] != "Nieudane logowanie" {
		t.Fatalf("stronicowanie: %v", m)
	}
	rec := httptest.NewRecorder()
	(&Server{}).handleAudit(rec, httptest.NewRequest("GET", "/api/audit/export?result=error", nil))
	csv := rec.Body.String()
	if !strings.HasPrefix(csv, "\xef\xbb\xbfCzas;Użytkownik") || !strings.Contains(csv, ";jan;;Logowanie;Nieudane logowanie;;błąd;złe hasło;") || strings.Contains(csv, "raport.pdf") {
		t.Fatalf("CSV: %q", csv)
	}
}

func toStrings(v any) []string {
	var r []string
	for _, x := range v.([]any) {
		r = append(r, x.(string))
	}
	return r
}
