package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type lgFake struct {
	mu      sync.Mutex
	now     time.Time
	notes   []string
	scripts []string
	nft     bool
}

func (f *lgFake) notesN() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.notes) }

func lgSetup(t *testing.T) *lgFake {
	t.Helper()
	dir := t.TempDir()
	f := &lgFake{now: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), nft: true}
	oldCfg, oldSt, oldNow, oldNotify, oldAvail, oldRun := lgConfigFile, lgStateFile, lgNow, lgNotify, lgNftAvail, lgNftRun
	lgConfigFile, lgStateFile = filepath.Join(dir, "cfg.json"), filepath.Join(dir, "st.json")
	lgNow = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	lgNotify = func(title, msg string) { f.mu.Lock(); f.notes = append(f.notes, title+" | "+msg); f.mu.Unlock() }
	lgNftAvail = func() bool { return f.nft }
	lgNftRun = func(s string) error { f.mu.Lock(); f.scripts = append(f.scripts, s); f.mu.Unlock(); return nil }
	lgReset := func() {
		lgLoaded, lgFails, lgAccFails, lgNotes, lgFwErr, lgDirty = false, map[string][]time.Time{}, map[string][]time.Time{}, nil, "", false
	}
	lgReset()
	t.Cleanup(func() {
		lgConfigFile, lgStateFile, lgNow, lgNotify, lgNftAvail, lgNftRun = oldCfg, oldSt, oldNow, oldNotify, oldAvail, oldRun
		lgReset()
	})
	return f
}

func (f *lgFake) advance(d time.Duration) { f.mu.Lock(); f.now = f.now.Add(d); f.mu.Unlock() }

// fail: pełna nieudana próba hasłem; zwraca komunikat odmowy (gdy zablokowano przed PAM).
func lgTry(ip, user string) (string, loginGuardResult) {
	if msg := loginGuardBegin(ip, user, "hasło"); msg != "" {
		return msg, loginGuardResult{}
	}
	return "", loginGuardFail(ip, user, "hasło")
}

func waitNotes(t *testing.T, f *lgFake, n int) {
	t.Helper()
	for i := 0; i < 200 && f.notesN() < n; i++ {
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLoginGuardBansAfterMaxFailsAndEscalates(t *testing.T) {
	f := lgSetup(t)
	for i := 0; i < 4; i++ {
		if msg, res := lgTry("203.0.113.5", "root"); msg != "" || res.Banned {
			t.Fatalf("próba %d: zablokowano za wcześnie (%q %+v)", i+1, msg, res)
		}
	}
	_, res := lgTry("203.0.113.5", "root")
	if !res.Banned || res.BanFor != 15*time.Minute {
		t.Fatalf("5. błąd powinien dać blokadę 15 min, jest %+v", res)
	}
	if msg := loginGuardBegin("203.0.113.5", "root", "hasło"); !strings.Contains(msg, "15 min") {
		t.Fatalf("zablokowany adres: %q", msg)
	}
	// inny adres działa dalej
	if msg := loginGuardBegin("203.0.113.6", "root", "hasło"); msg != "" {
		t.Fatalf("inny adres zablokowany: %q", msg)
	}
	loginGuardRelease("203.0.113.6")
	waitNotes(t, f, 1)
	if f.notesN() != 1 || !strings.Contains(f.notes[0], "203.0.113.5") {
		t.Fatalf("powiadomienie: %v", f.notes)
	}

	// druga blokada w tygodniu: co najmniej godzina, trzecia: doba
	f.advance(16 * time.Minute)
	for i := 0; i < 5; i++ {
		_, res = lgTry("203.0.113.5", "root")
	}
	if !res.Banned || res.BanFor != time.Hour {
		t.Fatalf("druga blokada: %+v", res)
	}
	f.advance(61 * time.Minute)
	for i := 0; i < 5; i++ {
		_, res = lgTry("203.0.113.5", "root")
	}
	if !res.Banned || res.BanFor != 24*time.Hour {
		t.Fatalf("trzecia blokada: %+v", res)
	}
	// po tygodniu spokoju licznik powtórek się zeruje
	f.advance(24*time.Hour + 8*24*time.Hour)
	for i := 0; i < 5; i++ {
		_, res = lgTry("203.0.113.5", "root")
	}
	if !res.Banned || res.BanFor != 15*time.Minute {
		t.Fatalf("po tygodniu: %+v", res)
	}
}

func TestLoginGuardParallelAttemptsCannotExceedLimit(t *testing.T) {
	lgSetup(t)
	// 50 równoległych prób, PAM jeszcze nie odpowiedział na żadną
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if loginGuardBegin("198.51.100.7", "admin", "hasło") == "" {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 5 {
		t.Fatalf("przepuszczono %d równoległych prób, limit to 5", allowed)
	}
}

func TestLoginGuardCorrectPasswordDoesNotResetBefore2FA(t *testing.T) {
	lgSetup(t)
	ip := "192.0.2.10"
	// atakujący zna hasło: po każdym poprawnym haśle zgaduje kod 2FA
	banned := false
	for round := 0; round < 10 && !banned; round++ {
		if msg := loginGuardBegin(ip, "admin", "hasło"); msg != "" {
			banned = true
			break
		}
		loginGuardRelease(ip) // hasło poprawne, czeka na 2FA
		if msg := loginGuardBegin(ip, "admin", "2FA"); msg != "" {
			banned = true
			break
		}
		if loginGuardFail(ip, "admin", "2FA").Banned {
			banned = true
		}
	}
	if !banned {
		t.Fatal("zgadywanie kodu 2FA po poprawnym haśle nie jest ograniczone")
	}
	// pełne logowanie z 2FA zeruje licznik
	f2 := "192.0.2.11"
	for i := 0; i < 4; i++ {
		lgTry(f2, "admin")
	}
	loginGuardBegin(f2, "admin", "hasło")
	loginGuardSuccess(f2, "admin")
	for i := 0; i < 4; i++ {
		if _, res := lgTry(f2, "admin"); res.Banned {
			t.Fatal("licznik nie został wyzerowany po udanym logowaniu")
		}
	}
}

func TestLoginGuardAccountLockSparesKnownAddresses(t *testing.T) {
	f := lgSetup(t)
	// administrator logował się kiedyś z domu
	loginGuardBegin("192.168.1.20", "admin", "hasło")
	loginGuardSuccess("192.168.1.20", "admin")

	// botnet: po 2 próby z każdego adresu
	var locked bool
	for i := 0; i < 20; i++ {
		ip := "203.0.113." + itoaLG(10+i)
		for j := 0; j < 2; j++ {
			if _, res := lgTry(ip, "admin"); res.AccountLocked {
				locked = true
			}
		}
	}
	if !locked {
		t.Fatal("atak rozproszony nie zablokował konta")
	}
	if msg := loginGuardBegin("203.0.113.200", "admin", "hasło"); !strings.Contains(msg, "nowych adresów") {
		t.Fatalf("nowy adres powinien być odrzucony: %q", msg)
	}
	if msg := loginGuardBegin("192.168.1.20", "admin", "hasło"); msg != "" {
		t.Fatalf("znany adres administratora odrzucony: %q", msg)
	}
	loginGuardRelease("192.168.1.20")
	// inne konta działają normalnie
	if msg := loginGuardBegin("203.0.113.201", "jan", "hasło"); msg != "" {
		t.Fatalf("inne konto zablokowane: %q", msg)
	}
	f.advance(31 * time.Minute)
	if msg := loginGuardBegin("203.0.113.202", "admin", "hasło"); msg != "" {
		t.Fatalf("blokada konta nie wygasła: %q", msg)
	}
}

func itoaLG(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestLoginGuardAllowlistAndIPv6Prefix(t *testing.T) {
	lgSetup(t)
	writeJSONFile(lgConfigFile, LoginGuardConfig{Allowlist: []string{"192.168.1.0/24"}}, 0o600)
	for i := 0; i < 20; i++ {
		if msg, res := lgTry("192.168.1.50", "admin"); msg != "" || res.Banned {
			t.Fatalf("adres z białej listy zablokowany: %q %+v", msg, res)
		}
	}
	// IPv6: różne adresy z tej samej sieci /64 liczą się razem
	var res loginGuardResult
	for i := 0; i < 5; i++ {
		_, res = lgTry("2001:db8:1:2::"+itoaLG(i+1), "admin")
	}
	if !res.Banned {
		t.Fatal("adresy z jednej sieci /64 nie zostały policzone razem")
	}
	if msg := loginGuardBegin("2001:db8:1:2:ffff::9", "admin", "hasło"); msg == "" {
		t.Fatal("inny adres z zablokowanej sieci /64 przechodzi")
	}
	if msg := loginGuardBegin("2001:db8:1:3::1", "admin", "hasło"); msg != "" {
		t.Fatalf("sąsiednia sieć /64 zablokowana: %q", msg)
	}
}

func TestLoginGuardPersistsAcrossRestart(t *testing.T) {
	f := lgSetup(t)
	for i := 0; i < 5; i++ {
		lgTry("203.0.113.9", "root")
	}
	lgMu.Lock()
	lgLoaded, lgFails = false, map[string][]time.Time{} // „restart” panelu
	lgMu.Unlock()
	if msg := loginGuardBegin("203.0.113.9", "root", "hasło"); msg == "" {
		t.Fatal("blokada zniknęła po restarcie")
	}
	f.advance(16 * time.Minute)
	if msg := loginGuardBegin("203.0.113.9", "root", "hasło"); msg != "" {
		t.Fatalf("blokada nie wygasła: %q", msg)
	}
}

func TestLoginGuardNewIPNotification(t *testing.T) {
	f := lgSetup(t)
	if loginGuardSuccess("192.168.1.20", "admin") {
		t.Fatal("pierwsze logowanie w ogóle nie jest „nowym adresem”")
	}
	if loginGuardSuccess("192.168.1.20", "admin") {
		t.Fatal("znany adres zgłoszony jako nowy")
	}
	if !loginGuardSuccess("198.51.100.44", "admin") {
		t.Fatal("nowy adres niewykryty")
	}
	waitNotes(t, f, 1)
	if f.notesN() != 1 || !strings.Contains(f.notes[0], "198.51.100.44") {
		t.Fatalf("powiadomienia: %v", f.notes)
	}
}

func TestLoginGuardNotificationsAreRateLimited(t *testing.T) {
	f := lgSetup(t)
	for i := 0; i < 30; i++ {
		ip := "203.0.113." + itoaLG(i+1)
		for j := 0; j < 5; j++ {
			lgTry(ip, "u"+itoaLG(i))
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := f.notesN(); n != lgNotifyPerHour {
		t.Fatalf("wysłano %d powiadomień, limit %d na godzinę", n, lgNotifyPerHour)
	}
}

func TestLoginGuardFirewallScript(t *testing.T) {
	f := lgSetup(t)
	writeJSONFile(lgConfigFile, LoginGuardConfig{Firewall: true, Allowlist: []string{"10.0.0.0/8"}}, 0o600)
	// adres znany (ktoś się z niego logował) — nie trafi do zapory
	loginGuardSuccess("198.51.100.1", "admin")
	for _, ip := range []string{"203.0.113.5", "10.1.2.3", "198.51.100.1", "2001:db8::1"} {
		for i := 0; i < 5; i++ {
			lgTry(ip, "root")
		}
	}
	f.mu.Lock()
	last := f.scripts[len(f.scripts)-1]
	f.mu.Unlock()
	if !strings.HasPrefix(last, "add table inet nimbus_guard\ndelete table inet nimbus_guard\n") {
		t.Fatalf("tabela nie jest odtwarzana atomowo:\n%s", last)
	}
	if !strings.Contains(last, "203.0.113.5 timeout 900s") || !strings.Contains(last, "2001:db8::/64 timeout") {
		t.Fatalf("brak zablokowanych adresów:\n%s", last)
	}
	if strings.Contains(last, "10.1.2.3") || strings.Contains(last, "198.51.100.1") {
		t.Fatalf("do zapory trafił adres z białej listy albo znany:\n%s", last)
	}
	if strings.Contains(last, "flush ruleset") || strings.Count(last, "table ") != 3 {
		t.Fatalf("skrypt rusza coś poza własną tabelą:\n%s", last)
	}

	// wyłączenie: zostaje samo usunięcie tabeli
	rec := httptest.NewRecorder()
	(&Server{}).handleLoginGuard(rec, httptest.NewRequest("POST", "/api/security/login-guard", strings.NewReader(`{"firewall":false}`)))
	if rec.Code != 200 {
		t.Fatalf("zapis ustawień: %d %s", rec.Code, rec.Body)
	}
	f.mu.Lock()
	last = f.scripts[len(f.scripts)-1]
	f.mu.Unlock()
	if last != "add table inet nimbus_guard\ndelete table inet nimbus_guard\n" {
		t.Fatalf("wyłączenie zapory:\n%s", last)
	}
}

func lgCall(t *testing.T, h http.HandlerFunc, method, path, body, remote string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if remote != "" {
		req.RemoteAddr = remote
	}
	h(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestLoginGuardAPI(t *testing.T) {
	lgSetup(t)
	s := &Server{}
	for i := 0; i < 5; i++ {
		lgTry("203.0.113.5", "root")
	}
	code, g := lgCall(t, s.handleLoginGuard, "GET", "/api/security/login-guard", "", "192.168.1.20:5000")
	if code != 200 || len(g["bans"].([]any)) != 1 || g["your_ip"] != "192.168.1.20" || g["failed_24h"].(float64) != 5 {
		t.Fatalf("GET: %d %v", code, g)
	}

	// ręczna blokada: nie własnego adresu, nie lokalnego, nie z białej listy
	if code, _ := lgCall(t, s.handleLoginGuardBan, "POST", "/x", `{"ip":"192.168.1.20"}`, "192.168.1.20:5000"); code != 400 {
		t.Fatalf("pozwolono zablokować własny adres: %d", code)
	}
	if code, _ := lgCall(t, s.handleLoginGuardBan, "POST", "/x", `{"ip":"127.0.0.1"}`, "192.168.1.20:5000"); code != 400 {
		t.Fatalf("pozwolono zablokować localhost: %d", code)
	}
	if code, _ := lgCall(t, s.handleLoginGuardBan, "POST", "/x", `{"ip":"nie-adres"}`, "192.168.1.20:5000"); code != 400 {
		t.Fatalf("przyjęto błędny adres: %d", code)
	}
	if code, out := lgCall(t, s.handleLoginGuardBan, "POST", "/x", `{"ip":"198.51.100.66","minutes":0,"reason":"skaner"}`, "192.168.1.20:5000"); code != 200 {
		t.Fatalf("ręczna blokada: %d %v", code, out)
	}
	if msg := loginGuardBegin("198.51.100.66", "x", "hasło"); !strings.Contains(msg, "administratora") {
		t.Fatalf("ręczna blokada nie działa: %q", msg)
	}

	// odblokowanie
	if code, _ := lgCall(t, s.handleLoginGuardUnban, "POST", "/x", `{"key":"203.0.113.5"}`, ""); code != 200 {
		t.Fatalf("odblokowanie: %d", code)
	}
	if msg := loginGuardBegin("203.0.113.5", "root", "hasło"); msg != "" {
		t.Fatalf("po odblokowaniu: %q", msg)
	}
	if code, _ := lgCall(t, s.handleLoginGuardUnban, "POST", "/x", `{"key":"203.0.113.77"}`, ""); code != 404 {
		t.Fatalf("odblokowanie nieistniejącej blokady: %d", code)
	}

	// ustawienia: walidacja białej listy i zakresów
	if code, _ := lgCall(t, s.handleLoginGuard, "POST", "/x", `{"allowlist":["zła sieć"]}`, ""); code != 400 {
		t.Fatalf("przyjęto błędną białą listę: %d", code)
	}
	if code, _ := lgCall(t, s.handleLoginGuard, "POST", "/x", `{"max_fails":1,"ban_min":99999,"allowlist":["192.168.1.0/24"," 10.8.0.1 "]}`, ""); code != 200 {
		t.Fatalf("zapis ustawień: %d", code)
	}
	_, g = lgCall(t, s.handleLoginGuard, "GET", "/x", "", "")
	c := g["config"].(map[string]any)
	if c["max_fails"].(float64) != 3 || c["ban_min"].(float64) != 1440 || len(c["allowlist"].([]any)) != 2 {
		t.Fatalf("ustawienia po normalizacji: %v", c)
	}
	lgFake := lgNftAvail
	lgNftAvail = func() bool { return false }
	if code, _ := lgCall(t, s.handleLoginGuard, "POST", "/x", `{"firewall":true}`, ""); code != 400 {
		t.Fatalf("włączono zaporę bez nft: %d", code)
	}
	lgNftAvail = lgFake
}

func TestRequestIPTrustsOnlyLocalProxy(t *testing.T) {
	cases := []struct{ remote, xff, real, want string }{
		{"203.0.113.5:1234", "1.2.3.4", "", "203.0.113.5"},                  // z internetu: nagłówki ignorowane
		{"127.0.0.1:1234", "6.6.6.6, 192.168.1.57", "", "192.168.1.57"},    // lokalne proxy: ostatni wpis
		{"[::1]:1234", "", "192.168.1.58", "192.168.1.58"},
		{"127.0.0.1:1234", "śmieci", "", "127.0.0.1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.real != "" {
			r.Header.Set("X-Real-IP", c.real)
		}
		if got := requestIP(r); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestPanelSecurityHeadersAndSecureCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	panelSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY") // handler może zaostrzyć
	})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	h := rec.Header()
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "same-origin" {
		t.Fatalf("nagłówki: %v", h)
	}
	r := httptest.NewRequest("GET", "/", nil)
	if sessionCookie(r, "t").Secure {
		t.Fatal("Secure bez HTTPS")
	}
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("X-Forwarded-Proto", "https")
	if !sessionCookie(r, "t").Secure {
		t.Fatal("brak Secure za lokalnym proxy HTTPS")
	}
	r.RemoteAddr = "203.0.113.5:1"
	if sessionCookie(r, "t").Secure {
		t.Fatal("zaufano X-Forwarded-Proto z internetu")
	}
}
