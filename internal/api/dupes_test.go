package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dupeSetup(t *testing.T) string {
	t.Helper()
	root := spaceSetup(t)
	oldOut, oldRoots := dupeFileOut, dupeRoots
	dupeFileOut = filepath.Join(t.TempDir(), "dupes.json")
	dupeRoots = func() []string { return []string{root} }
	dupeJob = nil
	t.Cleanup(func() { dupeFileOut, dupeRoots, dupeJob = oldOut, oldRoots, nil })
	return root
}

func dupeWriteData(t *testing.T, p string, data []byte, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, mt, mt)
}

func dupeScanWait(t *testing.T, s *Server, body string) dupeResult {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleDupes(rec, httptest.NewRequest("POST", "/api/dupes/scan", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("scan: %s", rec.Body)
	}
	for i := 0; i < 500; i++ {
		dupeMu.Lock()
		running := dupeJob.Running
		errS := dupeJob.Error
		dupeMu.Unlock()
		if !running {
			if errS != "" {
				t.Fatal(errS)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return *dupeLoad()
}

func TestDupesFindAndTrash(t *testing.T) {
	root := dupeSetup(t)
	mb := 1 << 20
	a := bytes.Repeat([]byte("zdjęcie-wakacje-"), 2*mb/16)
	old, mid, newT := time.Now().Add(-72*time.Hour), time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour)
	dupeWriteData(t, filepath.Join(root, "Zdjęcia", "IMG_1.jpg"), a, old)
	dupeWriteData(t, filepath.Join(root, "Kopia", "IMG_1 (kopia).jpg"), a, mid)
	dupeWriteData(t, filepath.Join(root, "Pobrane", "IMG_1.jpg"), a, newT)
	dupeWriteData(t, filepath.Join(root, ".kosz", "jan", "IMG_1.jpg"), a, newT) // kosz — pomijany
	dupeWriteData(t, filepath.Join(root, "usb", "IMG_1.jpg"), a, newT)          // inny dysk — pomijany
	// ten sam rozmiar, ten sam początek i koniec, inny środek — to nie duplikat
	b1 := bytes.Repeat([]byte{7}, 3*mb)
	b2 := append([]byte(nil), b1...)
	b2[3*mb/2] = 8
	dupeWriteData(t, filepath.Join(root, "Filmy", "a.mkv"), b1, old)
	dupeWriteData(t, filepath.Join(root, "Filmy", "b.mkv"), b2, old)
	// poniżej minimalnego rozmiaru
	dupeWriteData(t, filepath.Join(root, "x.txt"), []byte("abc"), old)
	dupeWriteData(t, filepath.Join(root, "y.txt"), []byte("abc"), old)

	s := &Server{}
	r := dupeScanWait(t, s, `{"min":1048576}`)
	if len(r.Groups) != 1 || len(r.Groups[0].Files) != 3 || r.Wasted != int64(2*len(a)) || r.Groups[0].Kind != "Zdjęcia" {
		t.Fatalf("wynik: %+v", r)
	}
	g := r.Groups[0]
	if g.Files[0].Path != filepath.Join(root, "Zdjęcia", "IMG_1.jpg") {
		t.Fatalf("najstarsza pierwsza: %+v", g.Files)
	}
	trash := func(paths ...string) map[string]any {
		b, _ := json.Marshal(map[string]any{"paths": paths})
		rec := httptest.NewRecorder()
		s.handleDupes(rec, httptest.NewRequest("POST", "/api/dupes/trash", bytes.NewReader(b)))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	// wszystkie kopie — odmowa
	out := trash(g.Files[0].Path, g.Files[1].Path, g.Files[2].Path)
	if len(out["failed"].(map[string]any)) != 3 || out["moved"] != nil {
		t.Fatalf("wszystkie: %v", out)
	}
	// zmieniony od skanu — odmowa
	os.Chtimes(g.Files[2].Path, time.Now(), time.Now())
	out = trash(g.Files[1].Path, g.Files[2].Path)
	if f := out["failed"].(map[string]any); len(f) != 1 || !strings.Contains(f[g.Files[2].Path].(string), "zmienił") {
		t.Fatalf("zmieniony: %v", out)
	}
	if m := out["moved"].([]any); len(m) != 1 || m[0] != g.Files[1].Path {
		t.Fatalf("przeniesione: %v", out)
	}
	if _, err := os.Stat(g.Files[1].Path); !os.IsNotExist(err) {
		t.Fatal("plik nadal jest na miejscu")
	}
	if _, err := os.Stat(filepath.Join(root, ".kosz")); err != nil {
		t.Fatal("brak kosza")
	}
	r2 := dupeLoad()
	if len(r2.Groups) != 1 || len(r2.Groups[0].Files) != 2 || r2.Wasted != int64(len(a)) {
		t.Fatalf("po: %+v", r2)
	}
	// nieznana ścieżka
	if out := trash(filepath.Join(root, "x.txt")); len(out["failed"].(map[string]any)) != 1 {
		t.Fatalf("nieznana: %v", out)
	}
}

func TestDupesScanValidation(t *testing.T) {
	root := dupeSetup(t)
	s := &Server{}
	for _, body := range []string{`{"min":5}`, `{"root":"/etc","min":1048576}`, `{"root":"` + filepath.ToSlash(filepath.Join(root, "nie-ma")) + `","min":1048576}`, `{"root":"wzgledna","min":1048576}`} {
		rec := httptest.NewRecorder()
		s.handleDupes(rec, httptest.NewRequest("POST", "/api/dupes/scan", strings.NewReader(body)))
		if rec.Code != 400 {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	// folder w woluminie — działa; wynik zawiera korzeń
	os.MkdirAll(filepath.Join(root, "Zdjęcia"), 0o755)
	b, _ := json.Marshal(map[string]any{"root": filepath.Join(root, "Zdjęcia"), "min": 1 << 20})
	r := dupeScanWait(t, s, string(b))
	if r.Root != filepath.Join(root, "Zdjęcia") || len(r.Groups) != 0 {
		t.Fatalf("folder: %+v", r)
	}
}
