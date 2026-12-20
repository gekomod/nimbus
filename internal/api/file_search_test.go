package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func searchSetup(t *testing.T) string {
	t.Helper()
	root := spaceSetup(t)
	old := searchDir
	searchDir = filepath.Join(t.TempDir(), "search")
	t.Cleanup(func() { searchDir = old })
	mt := time.Now().Add(-400 * 24 * time.Hour)
	for p, size := range map[string]int{
		"Zdjęcia/2024/Wakacje w Zakopanem/IMG_001.jpg": 3000,
		"Zdjęcia/2024/Wakacje w Zakopanem/IMG_002.jpg": 3100,
		"Dokumenty/Umowa najmu.pdf":                    500,
		"Dokumenty/umowa-zalacznik.docx":               200,
		"Filmy/Zakopane 2024.mkv":                      90000,
		".kosz/root/Stara umowa.pdf":                   10,
		"usb/umowa na usb.pdf":                         10, // osobny system plików — poza indeksem
	} {
		spaceWrite(t, filepath.Join(root, p), size)
		os.Chtimes(filepath.Join(root, p), mt, mt)
	}
	fresh := filepath.Join(root, "Dokumenty", "umowa-zalacznik.docx")
	os.Chtimes(fresh, time.Now(), time.Now())
	if !startSearchBuild() {
		t.Fatal("budowanie nie ruszyło")
	}
	for i := 0; i < 500; i++ {
		searchMu.Lock()
		running := searchState.Running
		searchMu.Unlock()
		if !running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if searchState.Error != "" || searchState.Count != 6 {
		t.Fatalf("budowanie: %+v", searchState)
	}
	return root
}

type searchResp struct {
	Results []searchResult `json:"results"`
	Total   int            `json:"total"`
	Index   map[string]any `json:"index"`
}

func searchGet(t *testing.T, scope *userScope, params string) searchResp {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/files/search?"+params, nil)
	if scope != nil {
		req = req.WithContext(context.WithValue(req.Context(), scopeCtxKey{}, scope))
	}
	rec := httptest.NewRecorder()
	(&Server{}).handleFileSearch(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var r searchResp
	json.Unmarshal(rec.Body.Bytes(), &r)
	return r
}

func searchNames(r searchResp) string {
	n := []string{}
	for _, x := range r.Results {
		n = append(n, x.Name)
	}
	return strings.Join(n, "|")
}

func TestFileSearchMatching(t *testing.T) {
	root := searchSetup(t)
	// bez polskich znaków i bez wielkości liter; kosz na końcu; usb (inny dysk) pominięty
	r := searchGet(t, nil, "q=UMOWA")
	if searchNames(r) != "umowa-zalacznik.docx|Umowa najmu.pdf|Stara umowa.pdf" || r.Total != 3 {
		t.Fatalf("umowa: %s", searchNames(r))
	}
	if !r.Results[2].Trash || r.Results[0].Path != filepath.Join(root, "Dokumenty", "umowa-zalacznik.docx") {
		t.Fatalf("kosz/ścieżka: %+v", r.Results)
	}
	// kilka słów — wszystkie muszą wystąpić; foldery też są wynikami
	if n := searchNames(searchGet(t, nil, "q="+url.QueryEscape("zakopane wakacje"))); n != "Wakacje w Zakopanem" {
		t.Fatalf("dwa słowa: %s", n)
	}
	if n := searchNames(searchGet(t, nil, "q=zdjecia")); n != "Zdjęcia" {
		t.Fatalf("folder z ę: %s", n)
	}
	// gwiazdki jak w Windows
	if n := searchNames(searchGet(t, nil, "q=*.mkv")); n != "Zakopane 2024.mkv" {
		t.Fatalf("*.mkv: %s", n)
	}
	// filtry: rodzaj, rozmiar, data, folder
	if n := searchNames(searchGet(t, nil, "kind=Wideo")); n != "Zakopane 2024.mkv" {
		t.Fatalf("rodzaj: %s", n)
	}
	if n := searchNames(searchGet(t, nil, "q=img&min=3050")); n != "IMG_002.jpg" {
		t.Fatalf("rozmiar: %s", n)
	}
	if n := searchNames(searchGet(t, nil, "q=umowa&days=7")); n != "umowa-zalacznik.docx" {
		t.Fatalf("data: %s", n)
	}
	if n := searchNames(searchGet(t, nil, "q=2024&under="+url.QueryEscape(filepath.Join(root, "Filmy")))); n != "Zakopane 2024.mkv" {
		t.Fatalf("w folderze: %s", n)
	}
	if n := searchNames(searchGet(t, nil, "kind=Foldery&q=wakacje")); n != "Wakacje w Zakopanem" {
		t.Fatalf("foldery: %s", n)
	}
	// puste zapytanie nie zwraca całego serwera
	if r := searchGet(t, nil, "q=+"); len(r.Results) != 0 || r.Index["entries"] == nil {
		t.Fatalf("puste: %+v", r)
	}
}

func TestFileSearchRestrictedAccount(t *testing.T) {
	root := searchSetup(t)
	sc := &userScope{User: "ania", Conf: PanelUser{Enabled: true, Folders: []PanelFolder{{Path: filepath.Join(root, "Dokumenty")}}}}
	r := searchGet(t, sc, "q=umowa")
	if searchNames(r) != "umowa-zalacznik.docx|Umowa najmu.pdf" || r.Total != 2 {
		t.Fatalf("konto ograniczone: %s", searchNames(r))
	}
	if r.Index["entries"] != nil {
		t.Fatal("konto ograniczone nie powinno widzieć rozmiaru indeksu")
	}
	// „w folderze” poza jego folderami nic nie daje
	if n := searchNames(searchGet(t, sc, "q=2024&under="+url.QueryEscape(root))); n != "" {
		t.Fatalf("poza zakresem: %s", n)
	}
	// odświeżanie indeksu tylko dla administratora
	req := httptest.NewRequest("POST", "/api/files/search/rebuild", nil)
	req = req.WithContext(context.WithValue(req.Context(), scopeCtxKey{}, sc))
	rec := httptest.NewRecorder()
	(&Server{}).handleFileSearch(rec, req)
	if rec.Code != 403 {
		t.Fatalf("rebuild: %d", rec.Code)
	}
}

func TestFileSearchTickAndFold(t *testing.T) {
	searchSetup(t)
	if searchFold("ŻÓŁĆ Gęślą Jaźń") != "zolc gesla jazn" {
		t.Fatal(searchFold("ŻÓŁĆ Gęślą Jaźń"))
	}
	// indeks świeży — w nocy nie przebudowuje
	searchTriedOnce = true
	searchNow = func() time.Time { return time.Now().Truncate(24 * time.Hour).Add(4*time.Hour + 45*time.Minute) }
	defer func() { searchNow = time.Now }()
	infos := readSearchInfos()
	for k, v := range infos {
		v.Built = searchNow().Add(-time.Hour)
		infos[k] = v
	}
	b, _ := json.Marshal(infos)
	os.WriteFile(filepath.Join(searchDir, "index.json"), b, 0o640)
	searchTick()
	if searchState.Running {
		t.Fatal("świeży indeks przebudowany")
	}
}
