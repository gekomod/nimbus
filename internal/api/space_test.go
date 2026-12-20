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

	"nimbus/internal/sys"
)

func spaceSetup(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "dane")
	os.MkdirAll(root, 0o755)
	oldDir, oldCfg, oldRun, oldDF, oldMounts, oldShares, oldChown, oldNow := spaceDir, spaceCfgFile, spaceRun, spaceDF, spaceMountsFn, spaceShareRoots, spaceChown, spaceNow
	spaceDir = filepath.Join(t.TempDir(), "space")
	spaceCfgFile = filepath.Join(t.TempDir(), "space.json")
	spaceRun = func(name string, args ...string) (string, error) { return "", errors.New("brak zfs") }
	spaceDF = func() []sys.MountPoint {
		return []sys.MountPoint{{MountAt: root, FS: "ext4", TotalB: 10 << 30, FreeB: 9 << 30}}
	}
	spaceMountsFn = func() []spaceMount {
		return []spaceMount{{Path: root, FS: "ext4", Device: "/dev/sdb1"}, {Path: filepath.Join(root, "usb"), FS: "vfat", Device: "/dev/sdc1"}}
	}
	spaceShareRoots = func() []string { return nil }
	spaceChown = func(string, int, int) error { return nil }
	spaceCache = map[string]*spaceScan{}
	spaceLast = map[string]*spaceProgress{}
	spaceJob, spaceQueue = nil, nil
	t.Cleanup(func() {
		spaceDir, spaceCfgFile, spaceRun, spaceDF, spaceMountsFn, spaceShareRoots, spaceChown, spaceNow = oldDir, oldCfg, oldRun, oldDF, oldMounts, oldShares, oldChown, oldNow
		spaceCache = map[string]*spaceScan{}
		spaceJob, spaceQueue = nil, nil
	})
	return root
}

func spaceWrite(t *testing.T, p string, size int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, bytes.Repeat([]byte{1}, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func spaceScanNow(t *testing.T, root string) {
	t.Helper()
	if _, err := spaceStart(root); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		spaceMu.Lock()
		st := spaceJob.Status
		spaceMu.Unlock()
		if st != "running" {
			if st != "done" {
				t.Fatalf("skan: %s %s", st, spaceJob.Error)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("skan nie skończył się")
}

type spaceViewResp struct {
	Path     string        `json:"path"`
	Children []spaceChild  `json:"children"`
	Largest  []spaceFile   `json:"largest"`
	Types    []spaceType   `json:"types"`
	Growth   []spaceGrowth `json:"growth"`
	Node     struct {
		Size  int64  `json:"size"`
		Delta *int64 `json:"delta"`
	} `json:"node"`
	Scan *struct {
		Dirty bool `json:"dirty"`
	} `json:"scan"`
}

func spaceGetView(t *testing.T, root, p string) spaceViewResp {
	t.Helper()
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleSpace(rec, httptest.NewRequest("GET", "/api/space/view?root="+root+"&path="+p, nil))
	if rec.Code != 200 {
		t.Fatalf("view %d: %s", rec.Code, rec.Body)
	}
	var v spaceViewResp
	json.Unmarshal(rec.Body.Bytes(), &v)
	return v
}

func spaceChildNamed(v spaceViewResp, name string) *spaceChild {
	for i := range v.Children {
		if v.Children[i].Name == name {
			return &v.Children[i]
		}
	}
	return nil
}

func TestSpaceScanTree(t *testing.T) {
	root := spaceSetup(t)
	spaceWrite(t, filepath.Join(root, "Filmy", "a.mkv"), 3<<20)
	spaceWrite(t, filepath.Join(root, "Filmy", "b.mp4"), 2<<20)
	spaceWrite(t, filepath.Join(root, "Zdjęcia", "2024", "x.jpg"), 1<<20+10)
	for i := 0; i < 30; i++ { // drobne pliki trafiają do „pozostałe”
		spaceWrite(t, filepath.Join(root, "Dokumenty", "d"+strconv.Itoa(i)+".txt"), 100)
	}
	spaceWrite(t, filepath.Join(root, "usb", "obcy.bin"), 5<<20) // osobny system plików — nie liczony
	spaceScanNow(t, root)

	v := spaceGetView(t, root, "")
	want := int64(3<<20 + 2<<20 + 1<<20 + 10 + 30*100)
	if v.Node.Size != want {
		t.Fatalf("rozmiar %d, chcę %d", v.Node.Size, want)
	}
	if v.Children[0].Name != "Filmy" || v.Children[0].Size != 5<<20 || !v.Children[0].More {
		t.Fatalf("pierwszy: %+v", v.Children[0])
	}
	if usb := spaceChildNamed(v, "usb"); usb == nil || !strings.Contains(usb.Skip, "vfat") {
		t.Fatalf("usb: %+v", usb)
	}
	// Dokumenty (3000 B) < progu 1 MiB → razem w „pozostałe”, ostatnie
	last := v.Children[len(v.Children)-1]
	if last.Other != 1 || last.Files != 30 || last.Path != "" {
		t.Fatalf("pozostałe: %+v", last)
	}
	if len(v.Largest) != 33 || v.Largest[0].Path != filepath.Join(root, "Filmy", "a.mkv") {
		t.Fatalf("największe: %+v", v.Largest[:2])
	}
	if v.Types[0].Kind != "Wideo" || v.Types[0].Files != 2 {
		t.Fatalf("typy: %+v", v.Types)
	}
	f := spaceGetView(t, root, filepath.Join(root, "Filmy"))
	if f.Path != filepath.Join(root, "Filmy") || len(f.Children) != 2 || f.Children[0].Name != "a.mkv" || f.Children[0].Dir {
		t.Fatalf("Filmy: %+v", f)
	}
	// nieznana ścieżka → korzeń
	if g := spaceGetView(t, root, filepath.Join(root, "nie-ma")); g.Path != root {
		t.Fatalf("fallback: %s", g.Path)
	}
}

func TestSpaceGrowthBetweenScans(t *testing.T) {
	root := spaceSetup(t)
	spaceWrite(t, filepath.Join(root, "Kopie", "pc", "stara.bak"), 2<<20)
	spaceWrite(t, filepath.Join(root, "Filmy", "a.mkv"), 2<<20)
	spaceScanNow(t, root)
	spaceWrite(t, filepath.Join(root, "Kopie", "pc", "nowa.bak"), 4<<20)
	spaceScanNow(t, root)

	v := spaceGetView(t, root, "")
	if v.Node.Delta == nil || *v.Node.Delta != 4<<20 {
		t.Fatalf("przyrost korzenia: %v", v.Node.Delta)
	}
	if k := spaceChildNamed(v, "Kopie"); k.Delta == nil || *k.Delta != 4<<20 {
		t.Fatalf("Kopie: %+v", k)
	}
	if m := spaceChildNamed(v, "Filmy"); m.Delta == nil || *m.Delta != 0 {
		t.Fatalf("Filmy: %+v", m)
	}
	// najgłębszy folder wyjaśniający przyrost: Kopie/pc, nie korzeń ani Kopie
	if len(v.Growth) != 1 || v.Growth[0].Path != filepath.Join(root, "Kopie", "pc") || v.Growth[0].Delta != 4<<20 {
		t.Fatalf("rośnie: %+v", v.Growth)
	}
}

func TestSpaceTrashAndEmpty(t *testing.T) {
	root := spaceSetup(t)
	old := time.Now().Add(-400 * 24 * time.Hour)
	movie := filepath.Join(root, "Filmy", "stary.mkv")
	spaceWrite(t, movie, 3<<20)
	os.Chtimes(movie, old, old)
	spaceWrite(t, filepath.Join(root, "Filmy", "zostaje.mkv"), 2<<20)
	spaceScanNow(t, root)

	dest, err := spaceTrash(movie)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dest, filepath.Join(root, ".kosz")+string(filepath.Separator)) || !strings.HasSuffix(dest, filepath.Join("Filmy", "stary.mkv")) {
		t.Fatalf("cel: %s", dest)
	}
	if _, err := os.Stat(movie); !os.IsNotExist(err) {
		t.Fatal("plik został na miejscu")
	}
	fi, _ := os.Stat(dest)
	if time.Since(fi.ModTime()) > time.Hour {
		t.Fatal("czas modyfikacji nieodświeżony — czyszczenie kosza usunęłoby go od razu")
	}
	// drzewo poprawione bez ponownego skanu: Filmy mniejsze, .kosz widoczny jako kosz
	v := spaceGetView(t, root, "")
	if !v.Scan.Dirty || spaceChildNamed(v, "Filmy").Size != 2<<20 {
		t.Fatalf("po koszu: %+v", v)
	}
	k := spaceChildNamed(v, ".kosz")
	if k == nil || !k.Trash || k.Size != 3<<20 {
		t.Fatalf(".kosz: %+v", k)
	}
	if v.Node.Size != 5<<20 {
		t.Fatalf("suma zmieniła się: %d", v.Node.Size)
	}
	// drugi raz ten sam plik — nie istnieje
	if _, err := spaceTrash(movie); err == nil {
		t.Fatal("drugi raz powinien być błąd")
	}
	// kolizja nazw: drugi plik o tej samej ścieżce dostaje „ (2)”
	spaceWrite(t, movie, 10)
	if d2, err := spaceTrash(movie); err != nil || !strings.HasSuffix(d2, "stary.mkv (2)") {
		t.Fatalf("kolizja: %s %v", d2, err)
	}
	// nie wolno: cały wolumin, punkt montowania, wnętrze kosza, ścieżka spoza woluminów
	for _, bad := range []string{root, filepath.Join(root, "usb"), dest, filepath.Join(filepath.Dir(root), "inne"), "wzgledna"} {
		os.MkdirAll(filepath.Join(root, "usb"), 0o755)
		if _, err := spaceTrash(bad); err == nil {
			t.Fatalf("%s powinno być odrzucone", bad)
		}
	}
	// opróżnianie: tylko folder .kosz
	if _, err := spaceEmptyTrash(filepath.Join(root, "Filmy")); err == nil {
		t.Fatal("opróżnić można tylko .kosz")
	}
	freed, err := spaceEmptyTrash(filepath.Join(root, ".kosz"))
	if err != nil || freed < 3<<20 {
		t.Fatalf("opróżnienie: %d %v", freed, err)
	}
	if ents, _ := os.ReadDir(filepath.Join(root, ".kosz")); len(ents) != 0 {
		t.Fatal("kosz nie jest pusty")
	}
	if v := spaceGetView(t, root, ""); v.Node.Size != 2<<20 {
		t.Fatalf("po opróżnieniu: %d", v.Node.Size)
	}
}

func TestSpaceTrashUsesShareRecycle(t *testing.T) {
	root := spaceSetup(t)
	share := filepath.Join(root, "udzialy", "rodzina")
	os.MkdirAll(filepath.Join(share, ".kosz"), 0o755)
	spaceShareRoots = func() []string { return []string{share} }
	f := filepath.Join(share, "Wakacje", "film.mp4")
	spaceWrite(t, f, 100)
	dest, err := spaceTrash(f)
	if err != nil {
		t.Fatal(err)
	}
	// jak vfs_recycle: <udział>/.kosz/<użytkownik>/<ścieżka w udziale>
	if !strings.HasPrefix(dest, filepath.Join(share, ".kosz")) || !strings.HasSuffix(dest, filepath.Join("Wakacje", "film.mp4")) || strings.Contains(dest, "udzialy"+string(filepath.Separator)+"rodzina"+string(filepath.Separator)+"Wakacje") {
		t.Fatalf("cel: %s", dest)
	}
}

func TestSpaceVolumesZFS(t *testing.T) {
	spaceSetup(t)
	spaceDF = func() []sys.MountPoint {
		return []sys.MountPoint{{MountAt: "/", FS: "ext4", TotalB: 100 << 30, FreeB: 40 << 30}, {MountAt: "/boot", FS: "ext4", TotalB: 100 << 30, FreeB: 40 << 30}}
	}
	spaceRun = func(name string, args ...string) (string, error) {
		return strings.Join([]string{
			"tank\t500\t1500\t/mnt/tank\tyes",
			"tank/foto\t300\t1500\t/mnt/tank/foto\tyes",
			"fast\t10\t90\tnone\tno",
			"fast/vm\t5\t90\t/srv/vm\tyes",
			"fast/vm/a\t1\t90\t/srv/vm/a\tyes",
			"cold\t1\t9\t/mnt/cold\tno",
		}, "\n"), nil
	}
	got := []string{}
	for _, v := range spaceVolumes() {
		got = append(got, v.Path+"="+v.Name)
	}
	want := "/mnt/tank=pula tank,/srv/vm=zbiór fast/vm,/=dysk systemowy (/)"
	if strings.Join(got, ",") != want {
		t.Fatalf("woluminy: %s", strings.Join(got, ","))
	}
}

func TestSpaceHandler(t *testing.T) {
	root := spaceSetup(t)
	s := &Server{}
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleSpace(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec
	}
	if rec := post("/api/space/settings", `{"auto":"hourly"}`); rec.Code != 400 {
		t.Fatalf("zła wartość: %d", rec.Code)
	}
	if rec := post("/api/space/settings", `{"auto":"weekly"}`); rec.Code != 200 || readSpaceConfig().Auto != "weekly" {
		t.Fatalf("ustawienia: %d", rec.Code)
	}
	if rec := post("/api/space/scan", `{"root":"/etc"}`); rec.Code != 409 {
		t.Fatalf("nieznany wolumin: %d", rec.Code)
	}
	spaceScanNow(t, root)
	rec := httptest.NewRecorder()
	s.handleSpace(rec, httptest.NewRequest("GET", "/api/space", nil))
	var st struct {
		Volumes []spaceVolume `json:"volumes"`
	}
	json.Unmarshal(rec.Body.Bytes(), &st)
	if len(st.Volumes) != 1 || st.Volumes[0].Scanned == "" {
		t.Fatalf("stan: %s", rec.Body)
	}
	// nowy proces panelu czyta wynik z pliku
	spaceCache = map[string]*spaceScan{}
	if v := spaceGetView(t, root, ""); v.Scan == nil {
		t.Fatal("wynik nie wczytany z pliku")
	}
	if rec := httptest.NewRecorder(); true {
		s.handleSpace(rec, httptest.NewRequest("DELETE", "/api/space/scan", nil))
		if rec.Code != 405 {
			t.Fatalf("metoda: %d", rec.Code)
		}
	}
}

func TestSpaceTickSchedulesAllVolumes(t *testing.T) {
	root := spaceSetup(t)
	at := time.Date(2026, 12, 20, 3, 15, 0, 0, time.Local) // niedziela
	spaceNow = func() time.Time { return at }
	spaceTick()
	if len(spaceQueue) != 0 {
		t.Fatal("wyłączone — nic nie planuje")
	}
	writeJSONFile(spaceCfgFile, spaceConfig{Auto: "weekly"}, 0o644)
	spaceTick()
	if len(spaceQueue) != 1 || spaceQueue[0] != root {
		t.Fatalf("kolejka: %v", spaceQueue)
	}
	spaceTick() // następna minuta: startuje skan z kolejki
	if spaceJob == nil || spaceJob.Root != root {
		t.Fatal("skan nie wystartował")
	}
	for spaceJob.snapshot().Status == "running" {
		time.Sleep(10 * time.Millisecond)
	}
	spaceTick() // ten sam dzień — nie planuje drugi raz
	if len(spaceQueue) != 0 {
		t.Fatal("zaplanowano drugi raz")
	}
}

func TestSpaceUnescape(t *testing.T) {
	if got := spaceUnescape(`/mnt/Moje\040dane`); got != "/mnt/Moje dane" {
		t.Fatal(got)
	}
}
