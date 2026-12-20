package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func fakeLookupUser(names ...string) func(string) (*user.User, error) {
	return func(n string) (*user.User, error) {
		for _, x := range names {
			if x == n { return &user.User{Username: n, Uid: "1000", Gid: "1000"}, nil }
		}
		return nil, user.UnknownUserError(n)
	}
}

// ── Time Machine ─────────────────────────────────────────────────────────────

func TestTimeMachineShareLifecycle(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "smb.conf")
	os.WriteFile(conf, []byte("[global]\n   workgroup = WORKGROUP\n\n[media]\n   path = /mnt/media\n"), 0644)
	oldConf, oldLookup := smbConfPath, tmLookupUser
	smbConfPath, tmLookupUser = conf, fakeLookupUser("kuba", "ania")
	defer func() { smbConfPath, tmLookupUser = oldConf, oldLookup }()

	base := filepath.ToSlash(filepath.Join(dir, "tm"))
	sh, err := validateTimeMachineShare(TimeMachineShare{Name: "TimeMachine", Path: base, MaxSize: "500g", Users: []string{"kuba", "ania", "kuba"}})
	if err != nil { t.Fatal(err) }
	if sh.MaxSize != "500G" || len(sh.Users) != 2 { t.Fatalf("normalizacja: %+v", sh) }
	if err := saveTimeMachineShare(sh); err != nil { t.Fatal(err) }

	b, _ := os.ReadFile(conf)
	text := string(b)
	for _, want := range []string{"[TimeMachine]", "path = " + base + "/%U", "fruit:time machine = yes", "fruit:time machine max size = 500G", "valid users = kuba ania", "[media]"} {
		if !strings.Contains(text, want) { t.Errorf("smb.conf nie zawiera %q:\n%s", want, text) }
	}
	for _, u := range []string{"kuba", "ania"} {
		if fi, err := os.Stat(filepath.Join(base, u)); err != nil || !fi.IsDir() { t.Errorf("brak katalogu użytkownika %s", u) }
	}

	list, err := listTimeMachineShares()
	if err != nil || len(list) != 1 || list[0].Path != base || list[0].MaxSize != "500G" {
		t.Fatalf("lista: %+v %v", list, err)
	}

	// Zwykły udział Samby nie może zostać nadpisany udziałem Time Machine.
	if err := saveTimeMachineShare(TimeMachineShare{Name: "media", Path: base, Users: []string{"kuba"}}); err == nil {
		t.Error("nadpisano zwykły udział media")
	}
	if err := deleteTimeMachineShare("media"); !os.IsNotExist(err) { t.Errorf("usunięto zwykły udział: %v", err) }

	if err := deleteTimeMachineShare("TimeMachine"); err != nil { t.Fatal(err) }
	b, _ = os.ReadFile(conf)
	if strings.Contains(string(b), "TimeMachine") || !strings.Contains(string(b), "[media]") { t.Errorf("po usunięciu:\n%s", b) }
}

func TestTimeMachineValidation(t *testing.T) {
	old := tmLookupUser
	tmLookupUser = fakeLookupUser("kuba")
	defer func() { tmLookupUser = old }()
	bad := []TimeMachineShare{
		{Name: "", Path: "/mnt/tm", Users: []string{"kuba"}},
		{Name: "global", Path: "/mnt/tm", Users: []string{"kuba"}},
		{Name: "tm", Path: "mnt/tm", Users: []string{"kuba"}},
		{Name: "tm", Path: "/", Users: []string{"kuba"}},
		{Name: "tm", Path: "/mnt/%U", Users: []string{"kuba"}},
		{Name: "tm", Path: "/mnt/tm\nroot preexec = x", Users: []string{"kuba"}},
		{Name: "tm", Path: "/mnt/tm", MaxSize: "dużo", Users: []string{"kuba"}},
		{Name: "tm", Path: "/mnt/tm"},
		{Name: "tm", Path: "/mnt/tm", Users: []string{"nieznany"}},
		{Name: "tm", Path: "/mnt/tm", Users: []string{"root"}},
	}
	for i, sh := range bad {
		if _, err := validateTimeMachineShare(sh); err == nil { t.Errorf("przypadek %d przeszedł: %+v", i, sh) }
	}
}

// ── rsync ────────────────────────────────────────────────────────────────────

func TestRsyncConfigAndSecrets(t *testing.T) {
	dir := t.TempDir()
	oldJSON, oldConf, oldSec := rsyncConfigFile, rsyncConfPath, rsyncSecretsPath
	rsyncConfigFile = filepath.Join(dir, "rsyncd.json")
	rsyncConfPath = filepath.Join(dir, "rsyncd.conf")
	rsyncSecretsPath = filepath.Join(dir, "rsyncd.secrets")
	defer func() { rsyncConfigFile, rsyncConfPath, rsyncSecretsPath = oldJSON, oldConf, oldSec }()
	os.WriteFile(rsyncConfPath, []byte("[old]\npath=/x\n"), 0644)
	data := filepath.Join(dir, "data")
	os.Mkdir(data, 0755)

	s := &Server{}
	call := func(method, url, body string, h http.HandlerFunc) (int, map[string]any) {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(method, url, strings.NewReader(body)))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Moduł z użytkownikiem bez hasła jest odrzucany.
	mod := `{"port":873,"modules":[{"name":"backup","path":` + jsonStr(data) + `,"read_only":false,"hosts_allow":"192.168.1.0/24, 10.0.0.5","users":["kopia"]}]}`
	if code, _ := call("POST", "/services/rsync/config", mod, s.handleRsyncConfig); code != 400 { t.Fatalf("brak hasła: %d", code) }

	if code, _ := call("POST", "/services/rsync/users", `{"user":"kopia","password":"krótkie"}`, s.handleRsyncUsers); code != 400 { t.Errorf("krótkie hasło: %d", code) }
	if code, out := call("POST", "/services/rsync/users", `{"user":"kopia","password":"tajne-haslo-123"}`, s.handleRsyncUsers); code != 200 { t.Fatalf("dodanie: %d %v", code, out) }
	if code, out := call("POST", "/services/rsync/config", mod, s.handleRsyncConfig); code != 200 { t.Fatalf("zapis: %d %v", code, out) }

	conf, _ := os.ReadFile(rsyncConfPath)
	for _, want := range []string{rsyncManagedHeader, "[backup]", "path = " + filepath.ToSlash(data), "read only = no", "hosts allow = 192.168.1.0/24 10.0.0.5", "hosts deny = *", "auth users = kopia", "secrets file = " + rsyncSecretsPath} {
		if !strings.Contains(string(conf), want) { t.Errorf("rsyncd.conf nie zawiera %q:\n%s", want, conf) }
	}
	if bak, err := os.ReadFile(rsyncConfPath + ".nimbus-bak"); err != nil || !strings.Contains(string(bak), "[old]") {
		t.Errorf("brak kopii ręcznej konfiguracji: %v", err)
	}

	// GET nie zdradza haseł.
	code, out := call("GET", "/services/rsync/config", "", s.handleRsyncConfig)
	raw, _ := json.Marshal(out)
	if code != 200 || strings.Contains(string(raw), "tajne-haslo-123") || !strings.Contains(string(raw), `"kopia"`) {
		t.Errorf("GET: %d %s", code, raw)
	}
	// Nie można usunąć użytkownika używanego przez moduł.
	if code, _ := call("DELETE", "/services/rsync/users", `{"user":"kopia"}`, s.handleRsyncUsers); code != 409 { t.Errorf("usunięcie używanego: %d", code) }

	for i, bad := range []string{
		`{"port":873,"modules":[{"name":"a b","path":` + jsonStr(data) + `}]}`,
		`{"port":873,"modules":[{"name":"x","path":"/"}]}`,
		`{"port":873,"modules":[{"name":"x","path":` + jsonStr(filepath.Join(dir, "brak")) + `}]}`,
		`{"port":873,"modules":[{"name":"x","path":` + jsonStr(data) + `,"comment":"a\nuid = 0"}]}`,
		`{"port":873,"modules":[{"name":"x","path":` + jsonStr(data) + `,"hosts_allow":"a;b"}]}`,
		`{"port":873,"modules":[{"name":"x","path":` + jsonStr(data) + `},{"name":"X","path":` + jsonStr(data) + `}]}`,
		`{"port":0,"modules":[]}`,
	} {
		if code, _ := call("POST", "/services/rsync/config", bad, s.handleRsyncConfig); code != 400 { t.Errorf("zły config %d przeszedł: %d", i, code) }
	}
}

func jsonStr(s string) string { b, _ := json.Marshal(filepath.ToSlash(s)); return string(b) }

// ── WebDAV ───────────────────────────────────────────────────────────────────

func TestWebDAVHandlerAuthAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("ala"), 0644)
	oldCheck, oldLookup := webdavCheckPassword, webdavLookupUser
	pamCalls := 0
	webdavCheckPassword = func(u, p string) error {
		pamCalls++
		if p == "dobre" { return nil }
		return errors.New("zle")
	}
	webdavLookupUser = fakeLookupUser("kuba", "ania")
	defer func() { webdavCheckPassword, webdavLookupUser = oldCheck, oldLookup }()

	h := newWebDAVHandler(WebDAVConfig{Shares: []WebDAVShare{
		{Name: "docs", Path: dir, Users: []string{"kuba"}},
		{Name: "ro", Path: dir, ReadOnly: true, Users: []string{"kuba"}},
	}})
	do := func(method, url, user, pass string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, body)
		req.RemoteAddr = "192.0.2.1:5000"
		if user != "" { req.SetBasicAuth(user, pass) }
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("GET", "/docs/a.txt", "", "", nil); rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" { t.Errorf("bez logowania: %d", rec.Code) }
	if rec := do("GET", "/docs/a.txt", "ania", "dobre", nil); rec.Code != 401 { t.Errorf("spoza listy: %d", rec.Code) }
	if pamCalls != 0 { t.Errorf("PAM wołany dla użytkownika spoza listy") }
	if rec := do("GET", "/docs/a.txt", "kuba", "zle", nil); rec.Code != 401 { t.Errorf("złe hasło: %d", rec.Code) }
	if rec := do("GET", "/docs/a.txt", "kuba", "dobre", nil); rec.Code != 200 || rec.Body.String() != "ala" { t.Errorf("odczyt: %d %q", rec.Code, rec.Body.String()) }
	before := pamCalls
	do("GET", "/docs/a.txt", "kuba", "dobre", nil)
	if pamCalls != before { t.Errorf("brak pamięci udanego logowania") }

	if rec := do("PUT", "/docs/nowy.txt", "kuba", "dobre", bytes.NewReader([]byte("xyz"))); rec.Code != 201 { t.Errorf("zapis: %d", rec.Code) }
	if b, _ := os.ReadFile(filepath.Join(dir, "nowy.txt")); string(b) != "xyz" { t.Errorf("plik: %q", b) }
	if rec := do("PUT", "/ro/inny.txt", "kuba", "dobre", bytes.NewReader([]byte("x"))); rec.Code != 403 { t.Errorf("tylko odczyt: %d", rec.Code) }
	if rec := do("DELETE", "/ro/a.txt", "kuba", "dobre", nil); rec.Code != 403 { t.Errorf("usuwanie z ro: %d", rec.Code) }
	if rec := do("PROPFIND", "/ro/", "kuba", "dobre", nil); rec.Code != 207 { t.Errorf("PROPFIND ro: %d", rec.Code) }
	if rec := do("GET", "/docs/../../etc/passwd", "kuba", "dobre", nil); rec.Code == 200 && strings.Contains(rec.Body.String(), "root:") { t.Errorf("wyjście poza udział") }
	if rec := do("GET", "/inny/", "kuba", "dobre", nil); rec.Code != 404 { t.Errorf("nieznany udział: %d", rec.Code) }
}

func TestWebDAVBlocksBruteForce(t *testing.T) {
	old := webdavCheckPassword
	webdavCheckPassword = func(u, p string) error { return errors.New("zle") }
	defer func() { webdavCheckPassword = old }()
	a := newWebDAVAuth()
	for i := 0; i < webdavMaxFailures; i++ { a.check("192.0.2.9", "kuba", "x") }
	if err := a.check("192.0.2.9", "kuba", "x"); !errors.Is(err, errWebDAVTooMany) { t.Errorf("brak blokady: %v", err) }
	if err := a.check("192.0.2.10", "kuba", "x"); errors.Is(err, errWebDAVTooMany) { t.Errorf("zablokowano inny adres") }
}

func TestWebDAVValidation(t *testing.T) {
	dir := t.TempDir()
	old := webdavLookupUser
	webdavLookupUser = fakeLookupUser("kuba")
	defer func() { webdavLookupUser = old }()
	ok := WebDAVConfig{Port: 8443, Shares: []WebDAVShare{{Name: "docs", Path: dir, Users: []string{"kuba"}}}}
	if _, err := validateWebDAVConfig(ok, 8080); err != nil { t.Fatalf("poprawny: %v", err) }
	bad := []WebDAVConfig{
		{Port: 443}, {Port: 8080}, {Port: 0},
		{Port: 8443, Shares: []WebDAVShare{{Name: "a/b", Path: dir, Users: []string{"kuba"}}}},
		{Port: 8443, Shares: []WebDAVShare{{Name: "x", Path: "/", Users: []string{"kuba"}}}},
		{Port: 8443, Shares: []WebDAVShare{{Name: "x", Path: dir}}},
		{Port: 8443, Shares: []WebDAVShare{{Name: "x", Path: dir, Users: []string{"obcy"}}}},
		{Port: 8443, Shares: []WebDAVShare{{Name: "x", Path: dir, Users: []string{"kuba"}}, {Name: "X", Path: dir, Users: []string{"kuba"}}}},
	}
	for i, c := range bad {
		if _, err := validateWebDAVConfig(c, 8080); err == nil { t.Errorf("przypadek %d przeszedł", i) }
	}
	// HTTPS bez certyfikatu panelu nie może zostać włączone.
	withPanelDomainEnv(t)
	c := ok
	c.Enabled, c.TLS = true, true
	if _, err := validateWebDAVConfig(c, 8080); err == nil || !strings.Contains(err.Error(), "Domena i SSL") { t.Errorf("TLS bez certyfikatu: %v", err) }
}
