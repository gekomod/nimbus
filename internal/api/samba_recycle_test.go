package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecycleAndPreviousVersionsCoexist(t *testing.T) {
	conf := strings.Split("[tm]\n   path = /tank/tm\n   vfs objects = catia fruit streams_xattr\n   fruit:time machine = yes\n\n[x]\n   path = /tank/x", "\n")
	a, err := setSectionRecycle(conf, "tm", true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := setSectionPreviousVersions(a, "tm", true)
	got := strings.Join(b, "\n")
	for _, want := range []string{
		"   vfs objects = shadow_copy2 recycle catia fruit streams_xattr",
		"   recycle:repository = .kosz/%U",
		"   recycle:touch_mtime = yes",
		"   shadow:snapdir = .zfs/snapshot",
		"   fruit:time machine = yes",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("brak %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "vfs objects") != 1 {
		t.Errorf("zdublowane vfs objects:\n%s", got)
	}
	c, _ := setSectionRecycle(b, "tm", false)
	got = strings.Join(c, "\n")
	if strings.Contains(got, "recycle") || !strings.Contains(got, "vfs objects = shadow_copy2 catia fruit streams_xattr") || !strings.Contains(got, "shadow:format") {
		t.Errorf("wyłączenie kosza ruszyło co innego:\n%s", got)
	}
	d, _ := setSectionPreviousVersions(c, "tm", false)
	if strings.Join(d, "\n") != strings.Join(conf, "\n") {
		t.Errorf("po wyłączeniu obu sekcja różni się od oryginału:\n%s", strings.Join(d, "\n"))
	}
}

func TestWalkRecycleRemovesOldOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".kosz")
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	old := recycleNow
	recycleNow = func() time.Time { return now }
	defer func() { recycleNow = old }()
	mk := func(rel string, age time.Duration, size int) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, make([]byte, size), 0o600)
		os.Chtimes(p, now.Add(-age), now.Add(-age))
		return p
	}
	stary := mk("jan/zdjecia/2024/a.jpg", 40*24*time.Hour, 100)
	nowy := mk("jan/dokumenty/b.docx", 2*24*time.Hour, 50)
	// pusty, stary katalog po usunięciu pliku znika
	os.Chtimes(filepath.Join(root, "jan/zdjecia/2024"), now.Add(-40*24*time.Hour), now.Add(-40*24*time.Hour))

	u, removed := walkRecycle(root, 0)
	if u.Files != 2 || u.Bytes != 150 || removed != 0 {
		t.Fatalf("liczenie: %+v removed=%d", u, removed)
	}
	u, removed = walkRecycle(root, 30*24*time.Hour)
	if removed != 1 || u.Files != 1 || u.Bytes != 50 {
		t.Fatalf("czyszczenie: %+v removed=%d", u, removed)
	}
	if _, err := os.Stat(stary); !os.IsNotExist(err) {
		t.Error("stary plik został")
	}
	if _, err := os.Stat(nowy); err != nil {
		t.Error("usunięto świeży plik")
	}
	if err := emptyRecycle(root); err != nil {
		t.Fatal(err)
	}
	if e, _ := os.ReadDir(root); len(e) != 0 {
		t.Errorf("kosz nie jest pusty: %v", e)
	}
	if _, err := os.Stat(root); err != nil {
		t.Error("opróżnianie usunęło sam katalog .kosz")
	}
}

func TestRecycleRootRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	share := filepath.Join(dir, "udzial")
	os.MkdirAll(share, 0o755)
	cel := filepath.Join(dir, "wazne")
	os.MkdirAll(cel, 0o755)
	os.WriteFile(filepath.Join(cel, "plik"), []byte("x"), 0o644)
	if err := os.Symlink(cel, filepath.Join(share, ".kosz")); err != nil {
		t.Skip("brak uprawnień do dowiązań:", err)
	}
	oldConf := smbConfPath
	smbConfPath = filepath.Join(dir, "smb.conf")
	defer func() { smbConfPath = oldConf }()
	os.WriteFile(smbConfPath, []byte("[u]\n   path = "+filepath.ToSlash(share)+"\n"), 0o644)
	if _, ok := recycleRoot("u"); ok {
		t.Fatal("dowiązanie .kosz uznane za kosz — opróżnienie skasowałoby obcy katalog")
	}
}
