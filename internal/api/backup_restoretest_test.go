package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rtFake struct {
	files   map[string][]byte // ścieżka w kopii → treść w kopii
	mtimes  map[string]time.Time
	dumpErr map[string]bool
	snapAt  time.Time
	dumps   []string
}

func rtSetup(t *testing.T, f *rtFake) (string, BackupJob) {
	t.Helper()
	dir := t.TempDir()
	oldState, oldLog, oldExec, oldLs, oldDump, oldRand, oldNow, oldNotify :=
		restoreTestStateFile, backupLogDir, backupExec, restoreTestLs, restoreTestDump, restoreTestRand, backupNow, dataProtectNotify
	restoreTestStateFile, backupLogDir = filepath.Join(dir, "rt.json"), dir
	restoreTestRand = rand.New(rand.NewSource(1))
	backupExec = func(ctx context.Context, env []string, log *os.File, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "snapshots --json") {
			return fmt.Sprintf(`[{"id":"1111111111111111","time":"2026-01-01T00:00:00Z"},{"id":"abcdef0123456789","time":%q}]`, f.snapAt.Format(time.RFC3339)), nil
		}
		return "", errors.New("nieoczekiwane")
	}
	restoreTestLs = func(ctx context.Context, env []string, args []string, each func([]byte)) (string, error) {
		if args[len(args)-1] != "abcdef0123456789" {
			return "zła kopia", errors.New("exit 1")
		}
		each([]byte(`{"time":"2026-12-20T02:30:00Z","struct_type":"snapshot","id":"abcdef0123456789"}`))
		each([]byte(`{"name":"x","type":"dir","path":"/dane","struct_type":"node"}`))
		each([]byte(`{"name":"pusty","type":"file","path":"/dane/pusty","size":0,"struct_type":"node"}`))
		for p, b := range f.files {
			line, _ := json.Marshal(map[string]any{"type": "file", "path": p, "size": len(b), "mtime": f.mtimes[p], "message_type": "node"})
			each(line)
		}
		return "", nil
	}
	restoreTestDump = func(ctx context.Context, env []string, args []string) (string, int64, string, error) {
		p := args[len(args)-1]
		f.dumps = append(f.dumps, p)
		if f.dumpErr[p] {
			return "", 0, "Fatal: blob 1234 not found in index", errors.New("exit 1")
		}
		s := sha256.Sum256(f.files[p])
		return hex.EncodeToString(s[:]), int64(len(f.files[p])), "", nil
	}
	notes := []string{}
	dataProtectNotify = func(title, msg, sev string) { notes = append(notes, sev+": "+title) }
	backupNow = func() time.Time { return f.snapAt.Add(3 * time.Hour) }
	t.Cleanup(func() {
		restoreTestStateFile, backupLogDir, backupExec, restoreTestLs, restoreTestDump, restoreTestRand, backupNow, dataProtectNotify =
			oldState, oldLog, oldExec, oldLs, oldDump, oldRand, oldNow, oldNotify
	})
	j := goodBackupJob()
	j.ID, j.Name = "job1", "Zdjęcia"
	return dir, j
}

// rtLive zapisuje plik „na serwerze” z tą samą datą zmiany co w kopii.
func rtLive(t *testing.T, f *rtFake, p string, content []byte, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, content, 0o644)
	os.Chtimes(p, mt, mt)
	f.files[p] = content
	f.mtimes[p] = mt
}

func TestRestoreTestComparesWithOriginals(t *testing.T) {
	f := &rtFake{files: map[string][]byte{}, mtimes: map[string]time.Time{}, dumpErr: map[string]bool{}, snapAt: time.Date(2026, 12, 20, 2, 30, 0, 0, time.UTC)}
	dir, j := rtSetup(t, f)
	mt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	same := filepath.Join(dir, "src", "same.jpg")
	rtLive(t, f, same, []byte("zdjęcie"), mt)
	changed := filepath.Join(dir, "src", "changed.txt")
	rtLive(t, f, changed, []byte("stara treść"), mt)
	os.WriteFile(changed, []byte("nowa treść, dłuższa"), 0o644) // zmieniony po kopii
	gone := filepath.Join(dir, "src", "gone.pdf")
	f.files[gone], f.mtimes[gone] = []byte("usunięty"), mt
	f.files["/duzy.iso"], f.mtimes["/duzy.iso"] = make([]byte, 0), mt // rozmiar 0 — pomijany

	st := runRestoreTest(context.Background(), j, "ręcznie")
	if st.Status != "ok" || st.Snapshot != "abcdef01" || len(st.Files) != 3 {
		t.Fatalf("stan: %+v", st)
	}
	got := map[string]string{}
	for _, x := range st.Files {
		got[x.Path] = x.Result
	}
	if got[same] != "same" || got[changed] != "changed" || got[gone] != "gone" {
		t.Fatalf("wyniki: %v", got)
	}
	if !strings.Contains(st.Message, "Odtworzono 3 z 3") || !strings.Contains(st.Message, "1 identycznych") || st.LastOK.IsZero() {
		t.Fatalf("komunikat: %s", st.Message)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "backup-job1-restore-test.log")); !strings.Contains(string(b), "same  "+same) {
		t.Fatalf("log:\n%s", b)
	}
	// stan przetrwał na dysku
	if readRestoreTestStates()["job1"].Status != "ok" {
		t.Fatal("stan nie zapisany")
	}
}

func TestRestoreTestFailuresAndWarnings(t *testing.T) {
	f := &rtFake{files: map[string][]byte{}, mtimes: map[string]time.Time{}, dumpErr: map[string]bool{}, snapAt: time.Date(2026, 12, 20, 2, 30, 0, 0, time.UTC)}
	dir, j := rtSetup(t, f)
	mt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	p := filepath.Join(dir, "src", "a.bin")
	rtLive(t, f, p, []byte("dobre dane"), mt)

	// treść różna przy tej samej dacie i rozmiarze → ostrzeżenie (np. cicho uszkodzony oryginał)
	os.WriteFile(p, []byte("ZEPSUTE dan"[:10]), 0o644)
	os.Chtimes(p, mt, mt)
	st := runRestoreTest(context.Background(), j, "ręcznie")
	if st.Status != "warn" || st.Files[0].Result != "differs" || !strings.Contains(st.Message, "różni się") {
		t.Fatalf("różnica: %+v", st)
	}

	// plik nie do odtworzenia → błąd, LastOK bez zmian
	lastOK := st.LastOK
	f.dumpErr[p] = true
	st = runRestoreTest(context.Background(), j, "ręcznie")
	if st.Status != "error" || st.Files[0].Result != "failed" || !strings.Contains(st.Files[0].Note, "blob 1234") || !st.LastOK.Equal(lastOK) {
		t.Fatalf("błąd: %+v", st)
	}
	if !strings.Contains(st.Message, "kopia może być uszkodzona") {
		t.Fatal(st.Message)
	}

	// stara najnowsza kopia → ostrzeżenie o niedziałającym harmonogramie
	delete(f.dumpErr, p)
	rtLive(t, f, p, []byte("dobre dane"), mt)
	backupNow = func() time.Time { return f.snapAt.Add(5 * 24 * time.Hour) }
	st = runRestoreTest(context.Background(), j, "ręcznie")
	if st.Status != "warn" || !strings.Contains(st.Message, "kopie się nie wykonują") {
		t.Fatalf("stara kopia: %+v", st)
	}
}

func TestRestoreTestSampleLimits(t *testing.T) {
	f := &rtFake{files: map[string][]byte{}, mtimes: map[string]time.Time{}, dumpErr: map[string]bool{}, snapAt: time.Date(2026, 12, 20, 2, 30, 0, 0, time.UTC)}
	_, j := rtSetup(t, f)
	for i := 0; i < 500; i++ {
		f.files[fmt.Sprintf("/dane/p%03d", i)] = []byte("x")
	}
	st := runRestoreTest(context.Background(), j, "ręcznie")
	if len(st.Files) != restoreTestCount || len(f.dumps) != restoreTestCount || st.FilesInSnap != 501 {
		t.Fatalf("próbka: %d plików, %d odtworzeń, w kopii %d", len(st.Files), len(f.dumps), st.FilesInSnap)
	}
	// losowa, a nie pierwsze z brzegu
	inFirst := 0
	for _, x := range st.Files {
		if x.Path < "/dane/p050" {
			inFirst++
		}
	}
	if inFirst == restoreTestCount {
		t.Fatal("próbka to same początkowe pliki")
	}
}

func TestRestoreTestEmptyRepo(t *testing.T) {
	f := &rtFake{snapAt: time.Now()}
	_, j := rtSetup(t, f)
	backupExec = func(ctx context.Context, env []string, log *os.File, args ...string) (string, error) {
		return "[]", nil
	}
	if st := runRestoreTest(context.Background(), j, "ręcznie"); st.Status != "error" || !strings.Contains(st.Message, "nie ma jeszcze żadnej kopii") {
		t.Fatalf("%+v", st)
	}
}

func TestRestoreTestDue(t *testing.T) {
	j := goodBackupJob()
	j.Enabled = true
	night := time.Date(2026, 12, 20, 4, 30, 0, 0, time.Local)
	ok := BackupState{Status: "ok", LastOK: night.Add(-2 * time.Hour)}
	if !restoreTestDue(j, ok, RestoreTestState{}, night) {
		t.Fatal("pierwszy test powinien ruszyć")
	}
	if restoreTestDue(j, ok, RestoreTestState{}, night.Add(3*time.Hour)) {
		t.Fatal("w dzień nie")
	}
	if restoreTestDue(j, BackupState{}, RestoreTestState{}, night) {
		t.Fatal("bez udanej kopii nie ma czego testować")
	}
	if restoreTestDue(j, ok, RestoreTestState{Status: "ok", Started: night.Add(-3 * 24 * time.Hour)}, night) {
		t.Fatal("tydzień jeszcze nie minął")
	}
	if !restoreTestDue(j, ok, RestoreTestState{Status: "ok", Started: night.Add(-7 * 24 * time.Hour)}, night) {
		t.Fatal("po tygodniu tak")
	}
	if !restoreTestDue(j, ok, RestoreTestState{Status: "error", Started: night.Add(-24 * time.Hour)}, night) {
		t.Fatal("po błędzie — następnej nocy")
	}
	j.RestoreTest = "monthly"
	if restoreTestDue(j, ok, RestoreTestState{Status: "ok", Started: night.Add(-8 * 24 * time.Hour)}, night) {
		t.Fatal("miesięczny po 8 dniach nie")
	}
	j.RestoreTest = "off"
	if restoreTestDue(j, ok, RestoreTestState{}, night) {
		t.Fatal("wyłączony")
	}
}

func TestRestoreTestJobValidation(t *testing.T) {
	withBackupFS(t, "/tank/zdjecia", "/media/usb", "/tank")
	j := goodBackupJob()
	j.RestoreTest = ""
	if err := validateBackupJob(&j, nil); err != nil || j.RestoreTest != "weekly" {
		t.Fatalf("domyślnie co tydzień: %v %q", err, j.RestoreTest)
	}
	j.RestoreTest = "hourly"
	if err := validateBackupJob(&j, nil); err == nil {
		t.Fatal("zła wartość przeszła")
	}
}
