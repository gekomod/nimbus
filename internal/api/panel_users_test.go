package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nimbus/internal/auth"
)

type panelWorld struct {
	s                     *Server
	root, dom, filmy, out string
	chowned               []string
}

func panelTestWorld(t *testing.T, conf PanelUser) *panelWorld {
	t.Helper()
	auditTestFile(t)
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	w := &panelWorld{s: &Server{auth: &auth.Manager{}}, root: tmp,
		dom: filepath.Join(tmp, "dom"), filmy: filepath.Join(tmp, "filmy"), out: filepath.Join(tmp, "inne")}
	for _, d := range []string{w.dom, w.filmy, w.out, filepath.Join(w.dom, "zdjecia")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(w.dom, "list.txt"), []byte("hej"), 0o644)
	os.WriteFile(filepath.Join(w.filmy, "film.mkv"), []byte("film"), 0o644)
	os.WriteFile(filepath.Join(w.out, "tajne.txt"), []byte("TAJNE"), 0o644)
	oldF, oldC, oldL, oldK := panelUsersFile, panelChown, shareLinksFile, shareKeyFile
	t.Cleanup(func() {
		panelUsersFile, panelChown, shareLinksFile, shareKeyFile = oldF, oldC, oldL, oldK
		panelUsersData = nil
	})
	panelUsersFile = filepath.Join(tmp, "panel-users.json")
	shareLinksFile, shareKeyFile = filepath.Join(tmp, "links.json"), filepath.Join(tmp, "key")
	panelChown = func(p, u string) { w.chowned = append(w.chowned, u+":"+p) }
	if conf.Folders == nil {
		conf = PanelUser{Enabled: true, ShareLinks: true, Folders: []PanelFolder{{w.dom, true}, {w.filmy, false}}}
	}
	if err := writePanelUsers(map[string]PanelUser{"ola": conf}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *panelWorld) call(method, target string, body any) (int, map[string]any, string) {
	var rd *bytes.Reader
	if body == nil {
		rd = bytes.NewReader(nil)
	} else if b, ok := body.([]byte); ok {
		rd = bytes.NewReader(b)
	} else {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, target, rd)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.s.userGate(rec, r, "tok", "ola")
	var m map[string]any
	json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m, rec.Body.String()
}

func q(p string) string { return strings.ReplaceAll(filepath.ToSlash(p), " ", "%20") }

func TestPanelUserReadScope(t *testing.T) {
	w := panelTestWorld(t, PanelUser{})
	if c, _, _ := w.call("GET", "/api/files/list?path="+q(w.dom), nil); c != 200 {
		t.Fatal("własny folder", c)
	}
	if c, _, _ := w.call("GET", "/api/files/list?path="+q(filepath.Join(w.dom, "zdjecia")), nil); c != 200 {
		t.Fatal("podfolder", c)
	}
	for name, p := range map[string]string{
		"poza":          w.out,
		"rodzic":        w.root,
		"główny":        "/",
		"przez ..":      w.dom + "/../inne",
		"względna":      "inne",
		"pusta":         "",
		"podobna nazwa": w.dom + "2",
	} {
		if c, m, _ := w.call("GET", "/api/files/list?path="+q(p), nil); c != 403 {
			t.Errorf("%s: %d %v", name, c, m)
		}
	}
	if c, _, body := w.call("GET", "/api/files/download?path="+q(filepath.Join(w.out, "tajne.txt")), nil); c != 403 || strings.Contains(body, "TAJNE") {
		t.Fatal("pobranie spoza folderu")
	}
	if c, _, body := w.call("GET", "/api/files/download?path="+q(filepath.Join(w.filmy, "film.mkv")), nil); c != 200 || body != "film" {
		t.Fatal("pobranie z folderu tylko do odczytu", c)
	}
	if c, _, _ := w.call("GET", "/api/files/preview?path="+q(filepath.Join(w.out, "tajne.txt")), nil); c != 403 {
		t.Fatal("podgląd spoza folderu")
	}
	// dowiązanie w folderze użytkownika wskazujące na zewnątrz (np. utworzone przez SMB)
	link := filepath.Join(w.dom, "skrot")
	if os.Symlink(w.out, link) == nil {
		if c, _, body := w.call("GET", "/api/files/download?path="+q(filepath.Join(link, "tajne.txt")), nil); c != 403 || strings.Contains(body, "TAJNE") {
			t.Fatal("ucieczka przez dowiązanie")
		}
		if c, _, _ := w.call("GET", "/api/files/list?path="+q(link), nil); c != 403 {
			t.Fatal("lista przez dowiązanie")
		}
	}
}

func TestPanelUserWriteScope(t *testing.T) {
	w := panelTestWorld(t, PanelUser{})
	j := func(p ...string) string { return filepath.ToSlash(filepath.Join(p...)) }
	if c, m, _ := w.call("POST", "/api/files/mkdir", map[string]any{"path": j(w.dom, "nowy")}); c != 200 || len(w.chowned) != 1 || w.chowned[0] != "ola:"+filepath.Join(w.dom, "nowy") {
		t.Fatalf("mkdir: %d %v %v", c, m, w.chowned)
	}
	if c, m, _ := w.call("POST", "/api/files/mkdir", map[string]any{"path": j(w.filmy, "nowy")}); c != 403 || m["error"] != "ten folder jest tylko do odczytu" {
		t.Fatalf("mkdir w ro: %d %v", c, m)
	}
	if c, _, _ := w.call("POST", "/api/files/mkdir", map[string]any{"path": j(w.out, "x")}); c != 403 {
		t.Fatal("mkdir poza")
	}
	if c, m, _ := w.call("POST", "/api/files/delete", map[string]any{"paths": []string{j(w.dom)}}); c != 403 || !strings.Contains(m["error"].(string), "nie można usunąć") {
		t.Fatalf("usunięcie samego folderu: %d %v", c, m)
	}
	// cała paczka sprawdzana przed usunięciem czegokolwiek
	if c, _, _ := w.call("POST", "/api/files/delete", map[string]any{"paths": []string{j(w.dom, "list.txt"), j(w.out, "tajne.txt")}}); c != 403 {
		t.Fatal("paczka z obcą ścieżką")
	}
	if _, err := os.Stat(filepath.Join(w.dom, "list.txt")); err != nil {
		t.Fatal("usunięto plik mimo odrzucenia paczki")
	}
	if c, _, _ := w.call("POST", "/api/files/delete", map[string]any{"paths": []string{j(w.filmy, "film.mkv")}}); c != 403 {
		t.Fatal("usunięcie w ro")
	}
	if c, _, _ := w.call("POST", "/api/files/rename", map[string]any{"from": j(w.dom, "list.txt"), "to": j(w.out, "list.txt")}); c != 403 {
		t.Fatal("zmiana nazwy na zewnątrz")
	}
	if c, _, _ := w.call("POST", "/api/files/rename", map[string]any{"from": j(w.out, "tajne.txt"), "to": j(w.dom, "mam.txt")}); c != 403 {
		t.Fatal("wyciągnięcie pliku z zewnątrz")
	}
	if c, _, _ := w.call("POST", "/api/files/rename", map[string]any{"from": j(w.dom), "to": j(w.root, "dom2")}); c != 403 {
		t.Fatal("zmiana nazwy samego folderu")
	}
	if c, m, _ := w.call("POST", "/api/files/rename", map[string]any{"from": j(w.dom, "list.txt"), "to": j(w.dom, "lista.txt")}); c != 200 {
		t.Fatalf("zmiana nazwy w środku: %d %v", c, m)
	}
	if c, _, _ := w.call("POST", "/api/files/move", map[string]any{"paths": []string{j(w.dom, "lista.txt")}, "destination": j(w.filmy)}); c != 403 {
		t.Fatal("przeniesienie do ro")
	}
	if c, _, _ := w.call("POST", "/api/files/move", map[string]any{"paths": []string{j(w.out, "tajne.txt")}, "destination": j(w.dom)}); c != 403 {
		t.Fatal("przeniesienie z zewnątrz")
	}
	if c, m, _ := w.call("POST", "/api/files/move", map[string]any{"paths": []string{j(w.dom, "lista.txt")}, "destination": j(w.dom, "zdjecia")}); c != 200 || m["moved"] != float64(1) {
		t.Fatalf("przeniesienie w środku: %d %v", c, m)
	}
	upload := func(dir string) int {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, _ := mw.CreateFormFile("file", "../../wgrany.txt")
		fw.Write([]byte("dane"))
		mw.Close()
		r := httptest.NewRequest("POST", "/api/files/upload?path="+q(dir), &b)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		w.s.userGate(rec, r, "tok", "ola")
		return rec.Code
	}
	if upload(w.filmy) != 403 || upload(w.out) != 403 {
		t.Fatal("wysłanie do ro / poza")
	}
	if upload(w.dom) != 200 || w.chowned[len(w.chowned)-1] != "ola:"+filepath.Join(w.dom, "wgrany.txt") {
		t.Fatalf("wysłanie: %v", w.chowned)
	}
}

func TestPanelUserOnlyAllowedEndpoints(t *testing.T) {
	w := panelTestWorld(t, PanelUser{})
	for _, p := range []string{"/api/system-restart", "/api/panel-users", "/api/files/chmod", "/api/storage/exec-command", "/api/docker/exec", "/api/audit", "/api/filesystems/list-directories", "/api/files/mounts", "/api/quotas"} {
		if c, m, _ := w.call("POST", p, map[string]any{"path": w.dom}); c != 403 || !strings.Contains(m["error"].(string), "ograniczony dostęp") {
			t.Errorf("%s: %d %v", p, c, m)
		}
	}
	c, m, _ := w.call("GET", "/api/me", nil)
	if c != 200 || m["role"] != "user" || m["username"] != "ola" || len(m["folders"].([]any)) != 2 {
		t.Fatalf("me: %d %v", c, m)
	}
	// zapisy w dzienniku z nazwą konta, łącznie z odmowami
	n := 0
	for _, e := range auditRead() {
		if e.User == "ola" && !e.OK && e.Status == 403 {
			n++
		}
	}
	if n != 7 { // 9 ścieżek; /api/audit i /api/filesystems/ to odczyty, dziennik ich nie zapisuje
		t.Fatalf("odmowy w dzienniku: %d", n)
	}
}

func TestPanelUserDisabledAndShareLinks(t *testing.T) {
	w := panelTestWorld(t, PanelUser{})
	j := func(p ...string) string { return filepath.ToSlash(filepath.Join(p...)) }
	if c, m, _ := w.call("POST", "/api/share-links", map[string]any{"path": j(w.filmy, "film.mkv")}); c != 200 || m["link"].(map[string]any)["owner"] != "ola" {
		t.Fatalf("link w ro: %d %v", c, m)
	}
	if c, _, _ := w.call("POST", "/api/share-links", map[string]any{"path": j(w.out, "tajne.txt")}); c != 403 {
		t.Fatal("link spoza folderów")
	}
	// link administratora
	links := readShareLinks()
	writeShareLinks(append(links, ShareLink{ID: "AAAAAAAAAAAAAAAAAAAAAA", Path: filepath.ToSlash(w.out)}))
	_, m, _ := w.call("GET", "/api/share-links", nil)
	if ls := m["links"].([]any); len(ls) != 1 || ls[0].(map[string]any)["owner"] != "ola" {
		t.Fatalf("lista tylko własnych: %v", ls)
	}
	if c, _, _ := w.call("DELETE", "/api/share-links/AAAAAAAAAAAAAAAAAAAAAA", nil); c != 404 || len(readShareLinks()) != 2 {
		t.Fatal("usunięcie cudzego linku")
	}
	conf := readPanelUsers()["ola"]
	conf.ShareLinks = false
	writePanelUsers(map[string]PanelUser{"ola": conf})
	if c, _, _ := w.call("POST", "/api/share-links", map[string]any{"path": j(w.dom, "list.txt")}); c != 403 {
		t.Fatal("tworzenie linków wyłączone")
	}
	conf.Enabled = false
	writePanelUsers(map[string]PanelUser{"ola": conf})
	if c, _, _ := w.call("GET", "/api/files/list?path="+q(w.dom), nil); c != 401 {
		t.Fatal("wyłączone konto")
	}
	if panelUserAllowed("ola") || panelUserAllowed("kuba") {
		t.Fatal("panelUserAllowed")
	}
}

func TestPanelUsersAdminSave(t *testing.T) {
	w := panelTestWorld(t, PanelUser{})
	oldA := panelIsAdmin
	defer func() { panelIsAdmin = oldA }()
	panelIsAdmin = func(u string) bool { return u == "jan" }
	post := func(body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		w.s.handlePanelUsers(rec, httptest.NewRequest("POST", "/api/panel-users", bytes.NewReader(b)))
		var m map[string]any
		json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	for name, body := range map[string]map[string]any{
		"administrator":   {"username": "jan", "enabled": true, "folders": []any{map[string]any{"path": w.dom}}},
		"root":            {"username": "root", "enabled": true, "folders": []any{map[string]any{"path": w.dom}}},
		"bez folderów":    {"username": "kuba", "enabled": true},
		"nie istnieje":    {"username": "kuba", "enabled": true, "folders": []any{map[string]any{"path": w.dom + "/brak"}}},
		"względna":        {"username": "kuba", "enabled": true, "folders": []any{map[string]any{"path": "dom"}}},
		"zła nazwa konta": {"username": "ku ba", "enabled": true, "folders": []any{map[string]any{"path": w.dom}}},
	} {
		if c, m := post(body); c != 400 {
			t.Errorf("%s: %d %v", name, c, m)
		}
	}
	if c, m := post(map[string]any{"username": "kuba", "enabled": true, "share_links": true, "folders": []any{map[string]any{"path": w.dom + "/zdjecia/../zdjecia", "write": true}, map[string]any{"path": w.dom + "/zdjecia"}}}); c != 200 {
		t.Fatalf("zapis: %d %v", c, m)
	}
	k := readPanelUsers()["kuba"]
	if !k.Enabled || !k.ShareLinks || len(k.Folders) != 1 || k.Folders[0].Path != filepath.Join(w.dom, "zdjecia") || !k.Folders[0].Write {
		t.Fatalf("zapisane: %+v", k)
	}
	if !panelUserAllowed("kuba") {
		t.Fatal("kuba powinien móc się zalogować")
	}
}
