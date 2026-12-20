package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func shareTestEnv(t *testing.T) string {
	dir := t.TempDir()
	oldL, oldK, oldNow, oldF := shareLinksFile, shareKeyFile, shareNow, shareForbidden
	// t.TempDir() na Linuksie leży w /tmp, który panel blokuje
	shareForbidden = []string{"/etc", "/root", "/proc", "/sys"}
	shareLinksFile, shareKeyFile = filepath.Join(dir, "links.json"), filepath.Join(dir, "key")
	shareLimiter = &loginLimiter{fails: map[string][]time.Time{}}
	t.Cleanup(func() { shareLinksFile, shareKeyFile, shareNow, shareForbidden = oldL, oldK, oldNow, oldF })
	data := filepath.Join(dir, "dane")
	os.MkdirAll(filepath.Join(data, "zdjecia", "2024"), 0o755)
	os.MkdirAll(filepath.Join(data, ".ssh"), 0o755)
	os.WriteFile(filepath.Join(data, ".ssh", "id_rsa"), []byte("SEKRET"), 0o600)
	os.WriteFile(filepath.Join(data, "zdjecia", "a.jpg"), []byte("JPEGDATA"), 0o644)
	os.WriteFile(filepath.Join(data, "zdjecia", "2024", "b.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(data, "zdjecia", ".ukryty"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(data, "strona.html"), []byte("<script>alert(1)</script>"), 0o644)
	return data
}

func createShare(t *testing.T, body map[string]any) shareLinkView {
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	(&Server{}).handleShareLinks(rec, httptest.NewRequest("POST", "/api/share-links", bytes.NewReader(b)))
	if rec.Code != 200 {
		t.Fatalf("tworzenie linku %v: %d %s", body, rec.Code, rec.Body)
	}
	var out struct{ Link shareLinkView }
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Link
}

func shareGet(target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	(&Server{}).handleSharePublic(rec, req)
	return rec
}

func TestShareLinkFileWithLimit(t *testing.T) {
	data := shareTestEnv(t)
	l := createShare(t, map[string]any{"path": filepath.Join(data, "strona.html"), "max_downloads": 2})
	if len(l.ID) != 22 || l.URL != "/s/"+l.ID {
		t.Fatalf("link: %+v", l)
	}
	page := shareGet(l.URL)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "strona.html") || page.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("strona: %d %s", page.Code, page.Body)
	}
	for i := 0; i < 2; i++ {
		dl := shareGet(l.URL + "/dl")
		if dl.Code != 200 || dl.Body.String() != "<script>alert(1)</script>" {
			t.Fatalf("pobranie %d: %d", i, dl.Code)
		}
		if cd := dl.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") || dl.Header().Get("Content-Type") != "application/octet-stream" || dl.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("HTML musi iść jako załącznik: %v", dl.Header())
		}
	}
	if c := shareGet(l.URL + "/dl").Code; c != http.StatusGone {
		t.Fatalf("po limicie: %d", c)
	}
	if c := shareGet(l.URL + "/dl?p=../.ssh/id_rsa").Code; c == 200 {
		t.Fatal("link do pliku nie może przyjmować ścieżki")
	}
}

func TestShareLinkFolderStaysInside(t *testing.T) {
	data := shareTestEnv(t)
	l := createShare(t, map[string]any{"path": filepath.Join(data, "zdjecia")})
	page := shareGet(l.URL).Body.String()
	if !strings.Contains(page, "a.jpg") || !strings.Contains(page, "2024") || strings.Contains(page, ".ukryty") {
		t.Fatalf("lista: %s", page)
	}
	if b := shareGet(l.URL + "/dl?p=2024/b.txt"); b.Code != 200 || b.Body.String() != "hello" {
		t.Fatalf("plik w podfolderze: %d", b.Code)
	}
	for _, bad := range []string{"../.ssh/id_rsa", "/../.ssh/id_rsa", "..%2F.ssh%2Fid_rsa", "../strona.html", ".ukryty", "2024/../../strona.html"} {
		rec := shareGet(l.URL + "/dl?p=" + url.QueryEscape(bad))
		if rec.Code == 200 || strings.Contains(rec.Body.String(), "SEKRET") || strings.Contains(rec.Body.String(), "alert") {
			t.Errorf("%q: wyjście poza folder (%d)", bad, rec.Code)
		}
	}
	z := shareGet(l.URL + "/zip")
	if z.Code != 200 {
		t.Fatalf("zip: %d", z.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(z.Body.Bytes()), int64(z.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "zdjecia/,zdjecia/2024/,zdjecia/2024/b.txt,zdjecia/a.jpg" {
		t.Fatalf("zawartość zip: %v", names)
	}
}

func TestShareLinkPasswordAndExpiry(t *testing.T) {
	data := shareTestEnv(t)
	l := createShare(t, map[string]any{"path": filepath.Join(data, "zdjecia"), "password": "tajne123", "expires_days": 7})
	if r := shareGet(l.URL); r.Code != 401 || !strings.Contains(r.Body.String(), `type="password"`) || strings.Contains(r.Body.String(), "a.jpg") {
		t.Fatalf("bez hasła: %d", r.Code)
	}
	if r := shareGet(l.URL + "/dl?p=a.jpg"); r.Code == 200 {
		t.Fatal("pobranie bez hasła")
	}
	post := func(pw string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", l.URL, strings.NewReader("password="+url.QueryEscape(pw)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		(&Server{}).handleSharePublic(rec, req)
		return rec
	}
	if r := post("zle"); r.Code != 401 || !strings.Contains(r.Body.String(), "Nieprawidłowe hasło") {
		t.Fatalf("złe hasło: %d", r.Code)
	}
	ok := post("tajne123")
	if ok.Code != http.StatusSeeOther || len(ok.Result().Cookies()) != 1 {
		t.Fatalf("dobre hasło: %d", ok.Code)
	}
	ck := ok.Result().Cookies()[0]
	if !ck.HttpOnly || ck.Path != l.URL {
		t.Fatalf("ciasteczko: %+v", ck)
	}
	if r := shareGet(l.URL, ck); r.Code != 200 || !strings.Contains(r.Body.String(), "a.jpg") {
		t.Fatalf("po haśle: %d", r.Code)
	}
	if r := shareGet(l.URL, &http.Cookie{Name: ck.Name, Value: strings.Repeat("0", 64)}); r.Code != 401 {
		t.Fatal("podrobione ciasteczko przeszło")
	}
	// za dużo prób z jednego adresu
	for i := 0; i < loginMaxFails; i++ {
		post("zle")
	}
	if r := post("tajne123"); r.Code != http.StatusTooManyRequests {
		t.Fatalf("limit prób: %d", r.Code)
	}
	shareNow = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if r := shareGet(l.URL, ck); r.Code != http.StatusGone || !strings.Contains(r.Body.String(), "wygasł") {
		t.Fatalf("po terminie: %d", r.Code)
	}
}

func TestShareLinkValidationAndDelete(t *testing.T) {
	data := shareTestEnv(t)
	for _, bad := range []map[string]any{
		{"path": "/etc"}, {"path": "/"}, {"path": "wzgledna"}, {"path": filepath.Join(data, ".ssh")},
		{"path": filepath.Join(data, "nie-ma")}, {"path": filepath.Join(data, "zdjecia"), "password": "abc"},
		{"path": filepath.Join(data, "zdjecia"), "expires_days": -1},
	} {
		b, _ := json.Marshal(bad)
		rec := httptest.NewRecorder()
		(&Server{}).handleShareLinks(rec, httptest.NewRequest("POST", "/api/share-links", bytes.NewReader(b)))
		if rec.Code == 200 {
			t.Errorf("przeszło: %v", bad)
		}
	}
	l := createShare(t, map[string]any{"path": filepath.Join(data, "zdjecia")})
	raw, _ := os.ReadFile(shareLinksFile)
	if fi, _ := os.Stat(shareLinksFile); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Error("plik linków powinien mieć 0600")
	}
	if strings.Contains(string(raw), "tajne") {
		t.Error("hasło jawnym tekstem")
	}
	rec := httptest.NewRecorder()
	(&Server{}).handleShareLinks(rec, httptest.NewRequest("DELETE", "/api/share-links/"+l.ID, nil))
	if rec.Code != 200 || shareGet(l.URL).Code != 404 {
		t.Fatalf("usunięcie: %d", rec.Code)
	}
	if shareGet("/s/xyz").Code != 404 || shareGet("/s/"+strings.Repeat("A", 22)).Code != 404 {
		t.Fatal("nieistniejący kod")
	}
}

func TestShareLinkFolderSwappedForSymlink(t *testing.T) {
	data := shareTestEnv(t)
	l := createShare(t, map[string]any{"path": filepath.Join(data, "zdjecia")})
	os.RemoveAll(filepath.Join(data, "zdjecia"))
	if err := os.Symlink(filepath.Join(data, ".ssh"), filepath.Join(data, "zdjecia")); err != nil {
		t.Skip("brak uprawnień do dowiązań:", err)
	}
	if r := shareGet(l.URL + "/dl?p=id_rsa"); r.Code == 200 || strings.Contains(r.Body.String(), "SEKRET") {
		t.Fatal("podmiana folderu na dowiązanie ujawniła obce pliki")
	}
}
