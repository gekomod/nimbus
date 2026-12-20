package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func monSetup(t *testing.T) *[]string {
	t.Helper()
	dir := t.TempDir()
	oldCfg, oldState, oldNow, oldNotify, oldProbe, oldPing, oldGw := monConfigFile, monStateFile, monNow, monNotify, monProbe, monPingRun, monGateway
	monConfigFile, monStateFile = filepath.Join(dir, "monitor.json"), filepath.Join(dir, "state.json")
	monStates, monInflight = nil, map[string]bool{}
	notes := &[]string{}
	monNotify = func(title, msg, sev string) { *notes = append(*notes, sev+"|"+title+"|"+msg) }
	monGateway = func() string { return "192.168.1.1" }
	t.Cleanup(func() {
		monConfigFile, monStateFile, monNow, monNotify, monProbe, monPingRun, monGateway = oldCfg, oldState, oldNow, oldNotify, oldProbe, oldPing, oldGw
		monStates, monInflight = nil, map[string]bool{}
	})
	return notes
}

func TestMonitorTransitionsAndIncidents(t *testing.T) {
	c := MonCheck{ID: "a", Name: "Jellyfin", Type: "http", Target: "http://192.168.1.10:8096", Threshold: 2, Interval: 1, Enabled: true, Notify: true}
	st := &MonState{Status: "unknown"}
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if title, _, _ := monApply(c, st, monResult{OK: true, Ms: 40}, t0); title != "" || st.Status != "up" {
		t.Fatalf("pierwsza udana: %q %+v", title, st)
	}
	// jeden błąd poniżej progu — bez alarmu
	if title, _, _ := monApply(c, st, monResult{Err: "połączenie odrzucone"}, t0.Add(time.Minute)); title != "" || st.Status != "up" || st.Fails != 1 {
		t.Fatalf("1 błąd: %q %+v", title, st)
	}
	// drugi — awaria od pierwszego błędu
	title, msg, sev := monApply(c, st, monResult{Err: "połączenie odrzucone"}, t0.Add(2*time.Minute))
	if sev != "crit" || title != "Nie odpowiada: Jellyfin" || !strings.Contains(msg, "odrzucone") || st.Status != "down" || !st.Since.Equal(t0.Add(time.Minute)) {
		t.Fatalf("awaria: %q %q %+v", title, msg, st)
	}
	// kolejne błędy nie powtarzają alarmu
	if title, _, _ := monApply(c, st, monResult{Err: "x"}, t0.Add(3*time.Minute)); title != "" {
		t.Fatal("powtórny alarm")
	}
	title, msg, sev = monApply(c, st, monResult{OK: true, Ms: 50}, t0.Add(13*time.Minute))
	if sev != "info" || !strings.Contains(msg, "12 min") || st.Status != "up" || len(st.Incidents) != 1 || st.Incidents[0].End == nil {
		t.Fatalf("powrót: %q %q %+v", title, msg, st.Incidents)
	}
	if h := st.Hours[0]; len(st.Hours) != 1 || h.OK != 2 || h.Fail != 3 || h.Ms != 90 {
		t.Fatalf("godziny: %+v", st.Hours)
	}
	if u := monUptimeFor(st, t0.Add(-time.Hour)); *u.Pct != 40 || u.AvgMs != 45 {
		t.Fatalf("dostępność: %+v", u)
	}
	// certyfikat: ostrzeżenie raz w tygodniu
	d := 9
	if title, _, sev := monApply(c, st, monResult{OK: true, CertDays: &d}, t0.Add(2*time.Hour)); sev != "warn" || !strings.Contains(title, "certyfikat") {
		t.Fatalf("certyfikat: %q", title)
	}
	if title, _, _ := monApply(c, st, monResult{OK: true, CertDays: &d}, t0.Add(3*time.Hour)); title != "" {
		t.Fatal("ostrzeżenie o certyfikacie powtórzone")
	}
	if len(st.Hours) != 3 {
		t.Fatalf("nowe godziny: %d", len(st.Hours))
	}
}

func TestMonitorValidation(t *testing.T) {
	ok := []MonCheck{
		{Name: "Router", Type: "ping", Target: "192.168.1.1", Interval: 1, Threshold: 3},
		{Name: "Home Assistant", Type: "http", Target: "https://ha.local:8123/", Interval: 5, Threshold: 2, Keyword: "Home"},
		{Name: "SSH na NAS-ie 2", Type: "tcp", Target: "nas2.lan", Port: 22, Interval: 15, Threshold: 1},
		{Name: "IPv6", Type: "ping", Target: "[2001:db8::1]", Interval: 60, Threshold: 2},
	}
	for _, c := range ok {
		if err := validateMonCheck(&c); err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
	bad := []MonCheck{
		{Name: "x", Type: "http", Target: "ftp://a", Interval: 1, Threshold: 1},
		{Name: "x", Type: "http", Target: "192.168.1.1", Interval: 1, Threshold: 1},
		{Name: "x", Type: "tcp", Target: "a", Port: 0, Interval: 1, Threshold: 1},
		{Name: "x", Type: "ping", Target: "a;rm -rf /", Interval: 1, Threshold: 1},
		{Name: "x", Type: "ping", Target: "-f", Interval: 1, Threshold: 1},
		{Name: "x", Type: "ping", Target: "a", Interval: 2, Threshold: 1},
		{Name: "x", Type: "ping", Target: "a", Interval: 1, Threshold: 0},
		{Name: "", Type: "ping", Target: "a", Interval: 1, Threshold: 1},
		{Name: "x", Type: "udp", Target: "a", Interval: 1, Threshold: 1},
	}
	for _, c := range bad {
		if validateMonCheck(&c) == nil {
			t.Errorf("przeszło: %+v", c)
		}
	}
}

func TestMonitorRealProbes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zle" {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("<title>Jellyfin</title>"))
	}))
	defer srv.Close()
	ctx := context.Background()
	if r := monProbeReal(ctx, MonCheck{Type: "http", Target: srv.URL, Keyword: "Jellyfin"}); !r.OK {
		t.Fatalf("http: %+v", r)
	}
	if r := monProbeReal(ctx, MonCheck{Type: "http", Target: srv.URL, Keyword: "Plex"}); r.OK || !strings.Contains(r.Err, "Plex") {
		t.Fatalf("słowo: %+v", r)
	}
	if r := monProbeReal(ctx, MonCheck{Type: "http", Target: srv.URL + "/zle"}); r.OK || r.Err != "odpowiedź HTTP 503" {
		t.Fatalf("503: %+v", r)
	}
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tls.Close()
	if r := monProbeReal(ctx, MonCheck{Type: "http", Target: tls.URL}); r.OK || !strings.Contains(r.Err, "certyfikat") {
		t.Fatalf("samopodpisany: %+v", r)
	}
	if r := monProbeReal(ctx, MonCheck{Type: "http", Target: tls.URL, Insecure: true}); !r.OK || r.CertDays == nil {
		t.Fatalf("insecure: %+v", r)
	}
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	p, _ := strconv.Atoi(port)
	if r := monProbeReal(ctx, MonCheck{Type: "tcp", Target: host, Port: p}); !r.OK {
		t.Fatalf("tcp: %+v", r)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if r := monProbeReal(ctx, MonCheck{Type: "tcp", Target: "127.0.0.1", Port: closed}); r.OK || !strings.Contains(r.Err, "odrzucone") {
		t.Fatalf("zamknięty port: %+v", r)
	}
	oldPing := monPingRun
	defer func() { monPingRun = oldPing }()
	monPingRun = func(ctx context.Context, host string) (string, error) {
		if host == "10.0.0.9" {
			return "1 packets transmitted, 0 received, 100% packet loss", errors.New("exit 1")
		}
		return "64 bytes from 192.168.1.1: icmp_seq=1 ttl=64 time=0.412 ms", nil
	}
	if r := monProbeReal(ctx, MonCheck{Type: "ping", Target: "192.168.1.1"}); !r.OK || r.Ms != 0 {
		t.Fatalf("ping: %+v", r)
	}
	if r := monProbeReal(ctx, MonCheck{Type: "ping", Target: "10.0.0.9"}); r.OK || r.Err != "brak odpowiedzi na ping" {
		t.Fatalf("ping bez odpowiedzi: %+v", r)
	}
}

func TestMonitorHandlerAndTick(t *testing.T) {
	notes := monSetup(t)
	up := map[string]bool{"192.168.1.1": true}
	monProbe = func(ctx context.Context, c MonCheck) monResult {
		if up[c.Target] {
			return monResult{OK: true, Ms: 3}
		}
		return monResult{Err: "brak odpowiedzi na ping"}
	}
	s := &Server{}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleMonitor(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call("POST", "/api/monitor", `{"name":"Router","type":"ping","target":"192.168.1.1","interval":1,"threshold":1,"enabled":true,"notify":true}`)
	if rec.Code != 200 {
		t.Fatalf("zapis: %s", rec.Body)
	}
	var saved struct{ Check MonCheck }
	json.Unmarshal(rec.Body.Bytes(), &saved)
	if rec := call("POST", "/api/monitor", `{"name":"router","type":"ping","target":"10.0.0.2","interval":1,"threshold":1,"enabled":true}`); rec.Code != 400 {
		t.Fatalf("duplikat nazwy: %d", rec.Code)
	}
	// pierwsza próba idzie w tle — poczekaj
	for i := 0; i < 200; i++ {
		monMu.Lock()
		busy := monInflight[saved.Check.ID]
		monMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	up["192.168.1.1"] = false
	rec = call("POST", "/api/monitor/"+saved.Check.ID+"/check", "")
	var res struct{ State MonState }
	json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || res.State.Status != "down" || len(*notes) != 1 || !strings.HasPrefix((*notes)[0], "crit|Nie odpowiada: Router") {
		t.Fatalf("sprawdź teraz: %d %+v %v", rec.Code, res.State, *notes)
	}
	// GET: stan, dostępność, propozycja routera
	rec = call("GET", "/api/monitor", "")
	var g struct {
		States      map[string]map[string]any
		Suggestions []MonCheck
	}
	json.Unmarshal(rec.Body.Bytes(), &g)
	if g.States[saved.Check.ID]["status"] != "down" || g.States[saved.Check.ID]["up_24h"].(map[string]any)["pct"].(float64) != 50 {
		t.Fatalf("GET: %s", rec.Body)
	}
	if len(g.Suggestions) != 2 || g.Suggestions[0].Target != "192.168.1.1" {
		t.Fatalf("propozycje: %+v", g.Suggestions)
	}
	// tick: świeżo sprawdzone — nie uruchamia; po minucie — tak
	monitorTick()
	monMu.Lock()
	busy := monInflight[saved.Check.ID]
	monMu.Unlock()
	if busy {
		t.Fatal("tick uruchomił zbyt wcześnie")
	}
	monNow = func() time.Time { return time.Now().Add(2 * time.Minute) }
	monitorTick()
	monMu.Lock()
	busy = monInflight[saved.Check.ID]
	monMu.Unlock()
	if !busy {
		// mogło już się skończyć — sprawdź, że była nowa próba
		monMu.Lock()
		n := len(monLoad()[saved.Check.ID].Hours)
		monMu.Unlock()
		if n == 0 {
			t.Fatal("tick nie uruchomił próby")
		}
	}
	for i := 0; i < 200; i++ {
		monMu.Lock()
		b := monInflight[saved.Check.ID]
		monMu.Unlock()
		if !b {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rec := call("POST", "/api/monitor/"+saved.Check.ID+"/delete", ""); rec.Code != 200 || len(readMonChecks()) != 0 {
		t.Fatalf("usuń: %d", rec.Code)
	}
	if rec := call("POST", "/api/monitor/nie-ma/check", ""); rec.Code != 404 {
		t.Fatalf("nieznane: %d", rec.Code)
	}
}
