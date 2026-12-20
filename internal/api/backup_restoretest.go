package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Automatyczny test odtwarzania kopii: raz w tygodniu (albo w miesiącu), w nocy, panel
// wybiera z najnowszej kopii kilkanaście losowych plików i odtwarza je przez „restic dump”
// prosto do sumy kontrolnej — nic nie trafia na dysk. Sprawdza, że da się je odszyfrować
// i rozpakować, że rozmiar się zgadza, a jeśli oryginał na serwerze się od tamtej pory nie
// zmienił — że treść jest identyczna. Kopia, której nikt nie próbował odtworzyć, to nadzieja.

type RestoreTestFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Result string `json:"result"` // same | changed | gone | differs | failed
	Note   string `json:"note,omitempty"`
}

type RestoreTestState struct {
	Status       string            `json:"status"` // running | ok | warn | error | cancelled
	Message      string            `json:"message"`
	Started      time.Time         `json:"started"`
	Finished     time.Time         `json:"finished"`
	LastOK       time.Time         `json:"last_ok"`
	Snapshot     string            `json:"snapshot"`
	SnapshotTime time.Time         `json:"snapshot_time"`
	FilesInSnap  int64             `json:"files_in_snapshot"`
	Bytes        int64             `json:"bytes"`
	Files        []RestoreTestFile `json:"files"`
	Trigger      string            `json:"trigger"`
}

const (
	restoreTestCount   = 12
	restoreTestMaxFile = 256 << 20 // pojedynczy plik do 256 MiB
	restoreTestBudget  = 1 << 30   // razem najwyżej 1 GiB (ważne przy chmurze)
)

var (
	restoreTestStateFile = "/var/lib/nimbus/restore-test-state.json"
	restoreTestRunning   = map[string]context.CancelFunc{}
	restoreTestRand      = rand.New(rand.NewSource(time.Now().UnixNano()))

	// restoreTestLs przegląda pliki kopii („restic ls --json”) strumieniowo — kopia może mieć
	// miliony plików, więc nic nie jest trzymane w pamięci poza próbką.
	restoreTestLs = func(ctx context.Context, env []string, args []string, each func(line []byte)) (string, error) {
		cmd := exec.CommandContext(ctx, "restic", args...)
		cmd.Env = append(os.Environ(), env...)
		var stderr limitedBuf
		cmd.Stderr = &stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return "", err
		}
		if err := cmd.Start(); err != nil {
			return "", err
		}
		rd := bufio.NewReaderSize(out, 1<<20)
		for {
			line, rerr := rd.ReadBytes('\n')
			if len(line) > 0 {
				each(line)
			}
			if rerr != nil {
				break
			}
		}
		err = cmd.Wait()
		return stderr.String(), err
	}
	// restoreTestDump odtwarza jeden plik („restic dump”) do SHA-256, bez zapisu na dysk.
	restoreTestDump = func(ctx context.Context, env []string, args []string) (sum string, n int64, errOut string, err error) {
		cmd := exec.CommandContext(ctx, "restic", args...)
		cmd.Env = append(os.Environ(), env...)
		h := sha256.New()
		cw := &countWriter{w: h}
		var stderr limitedBuf
		cmd.Stdout, cmd.Stderr = cw, &stderr
		err = cmd.Run()
		return hex.EncodeToString(h.Sum(nil)), cw.n, stderr.String(), err
	}
	restoreTestHashFile = func(p string) (string, error) {
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
)

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return c.w.Write(p)
}

type limitedBuf struct{ bytes.Buffer }

func (l *limitedBuf) Write(p []byte) (int, error) {
	if l.Len() < 64<<10 {
		l.Buffer.Write(p)
	}
	return len(p), nil
}

// ── Stan ─────────────────────────────────────────────────────────────────────

func readRestoreTestStates() map[string]RestoreTestState {
	st := map[string]RestoreTestState{}
	if b, err := os.ReadFile(restoreTestStateFile); err == nil {
		json.Unmarshal(b, &st)
	}
	return st
}

func updateRestoreTestState(id string, fn func(*RestoreTestState)) RestoreTestState {
	backupMu.Lock()
	defer backupMu.Unlock()
	st := readRestoreTestStates()
	s := st[id]
	fn(&s)
	st[id] = s
	b, _ := json.MarshalIndent(st, "", "  ")
	os.MkdirAll(filepath.Dir(restoreTestStateFile), 0750)
	writeFileAtomicMode(restoreTestStateFile, b, 0600)
	return s
}

func deleteRestoreTestState(id string) {
	backupMu.Lock()
	defer backupMu.Unlock()
	st := readRestoreTestStates()
	if _, ok := st[id]; !ok {
		return
	}
	delete(st, id)
	b, _ := json.MarshalIndent(st, "", "  ")
	writeFileAtomicMode(restoreTestStateFile, b, 0600)
}

// restoreTestPeriod: "" (zadania sprzed tej funkcji) = co tydzień.
func restoreTestPeriod(j BackupJob) time.Duration {
	switch j.RestoreTest {
	case "off":
		return 0
	case "monthly":
		return 30 * 24 * time.Hour
	}
	return 7 * 24 * time.Hour
}

// ── Przebieg ─────────────────────────────────────────────────────────────────

type resticNode struct {
	StructType  string    `json:"struct_type"`
	MessageType string    `json:"message_type"`
	Type        string    `json:"type"`
	Path        string    `json:"path"`
	Size        int64     `json:"size"`
	Mtime       time.Time `json:"mtime"`
}

func restoreTestFiles(f []RestoreTestFile, result string) int {
	n := 0
	for _, x := range f {
		if x.Result == result {
			n++
		}
	}
	return n
}

func runRestoreTest(ctx context.Context, j BackupJob, trigger string) RestoreTestState {
	start := backupNow()
	updateRestoreTestState(j.ID, func(s *RestoreTestState) {
		*s = RestoreTestState{Status: "running", Message: "Szukanie najnowszej kopii…", Started: start, Trigger: trigger, LastOK: s.LastOK}
	})
	os.MkdirAll(backupLogDir, 0750)
	log, _ := os.Create(filepath.Join(backupLogDir, "backup-"+j.ID+"-restore-test.log"))
	logf := func(format string, a ...any) {
		if log != nil {
			fmt.Fprintf(log, format+"\n", a...)
		}
	}
	if log != nil {
		defer log.Close()
	}
	logf("== Test odtwarzania: %s · %s (%s)", j.Name, start.Format("2006-01-02 15:04:05"), trigger)
	finish := func(status, msg string, mod func(*RestoreTestState)) RestoreTestState {
		if ctx.Err() != nil {
			status, msg = "cancelled", "Przerwano"
		}
		logf("\n== %s", msg)
		return updateRestoreTestState(j.ID, func(s *RestoreTestState) {
			if mod != nil {
				mod(s)
			}
			s.Status, s.Message, s.Finished = status, msg, backupNow()
			if status == "ok" || status == "warn" {
				s.LastOK = s.Finished
			}
		})
	}
	step := func(msg string) {
		updateRestoreTestState(j.ID, func(s *RestoreTestState) { s.Message = msg })
		logf("\n== %s", msg)
	}

	// 1. najnowsza kopia
	a, env := resticArgs(j, "snapshots", "--json", "--tag", "nimbus")
	out, err := backupExec(ctx, env, nil, a...)
	if err != nil {
		if resticRepoMissing(out) {
			return finish("error", "Repozytorium nie istnieje — kopia ani razu się nie wykonała", nil)
		}
		return finish("error", "Nie udało się odczytać listy kopii: "+lastResticError(out, err), nil)
	}
	var snaps []struct {
		ID   string    `json:"id"`
		Time time.Time `json:"time"`
	}
	if i := strings.Index(out, "["); i >= 0 {
		json.Unmarshal([]byte(out[i:]), &snaps)
	}
	if len(snaps) == 0 {
		return finish("error", "W repozytorium nie ma jeszcze żadnej kopii", nil)
	}
	sort.Slice(snaps, func(a, b int) bool { return snaps[a].Time.After(snaps[b].Time) })
	snap := snaps[0]
	if !backupSnapRE.MatchString(snap.ID) {
		return finish("error", "Nieprawidłowy identyfikator kopii: "+snap.ID, nil)
	}
	updateRestoreTestState(j.ID, func(s *RestoreTestState) { s.Snapshot, s.SnapshotTime = snap.ID[:8], snap.Time })

	// 2. losowa próbka plików (reservoir sampling — jedno przejście, stała pamięć)
	step(fmt.Sprintf("Wybieranie plików z kopii z %s…", snap.Time.In(start.Location()).Format("02.01 15:04")))
	sample := []resticNode{}
	var seen int64
	a, env = resticArgs(j, "ls", "--json", snap.ID)
	errOut, err := restoreTestLs(ctx, env, a, func(line []byte) {
		var n resticNode
		if json.Unmarshal(line, &n) != nil || n.Type != "file" || n.Path == "" || (n.StructType != "node" && n.MessageType != "node") {
			return
		}
		seen++
		if n.Size <= 0 || n.Size > restoreTestMaxFile {
			return
		}
		if len(sample) < restoreTestCount*2 {
			sample = append(sample, n)
		} else if k := restoreTestRand.Int63n(seen); k < int64(len(sample)) {
			sample[k] = n
		}
	})
	if err != nil {
		return finish("error", "Nie udało się przejrzeć kopii: "+lastResticError(errOut, err), nil)
	}
	if len(sample) == 0 {
		return finish("error", "W najnowszej kopii nie ma plików do sprawdzenia", func(s *RestoreTestState) { s.FilesInSnap = seen })
	}
	// z podwójnej próbki: tyle, ile zmieści się w limicie — najpierw losowo przemieszane
	restoreTestRand.Shuffle(len(sample), func(a, b int) { sample[a], sample[b] = sample[b], sample[a] })
	picked, total := []resticNode{}, int64(0)
	for _, n := range sample {
		if len(picked) >= restoreTestCount {
			break
		}
		if total+n.Size > restoreTestBudget && len(picked) > 0 {
			continue
		}
		picked = append(picked, n)
		total += n.Size
	}

	// 3. odtwarzanie i porównanie
	results := []RestoreTestFile{}
	var restored int64
	for i, n := range picked {
		if ctx.Err() != nil {
			break
		}
		step(fmt.Sprintf("Odtwarzanie pliku %d z %d…", i+1, len(picked)))
		r := RestoreTestFile{Path: n.Path, Size: n.Size}
		a, env = resticArgs(j, "dump", snap.ID, n.Path)
		dctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
		sum, got, errOut, err := restoreTestDump(dctx, env, a)
		cancel()
		switch {
		case err != nil:
			r.Result, r.Note = "failed", "nie dało się odtworzyć: "+lastResticError(errOut, err)
		case got != n.Size:
			r.Result, r.Note = "failed", fmt.Sprintf("odtworzono %d B zamiast %d B", got, n.Size)
		default:
			restored += got
			fi, lerr := os.Lstat(n.Path)
			switch {
			case lerr != nil:
				r.Result, r.Note = "gone", "odtworzony; oryginału już nie ma na serwerze"
			case !fi.Mode().IsRegular() || fi.Size() != n.Size || !fi.ModTime().Truncate(time.Second).Equal(n.Mtime.Truncate(time.Second)):
				r.Result, r.Note = "changed", "odtworzony; oryginał zmienił się od czasu kopii"
			default:
				live, herr := restoreTestHashFile(n.Path)
				if herr != nil {
					r.Result, r.Note = "changed", "odtworzony; oryginału nie dało się odczytać do porównania"
				} else if live == sum {
					r.Result, r.Note = "same", "identyczny z oryginałem"
				} else {
					r.Result, r.Note = "differs", "treść różni się od oryginału, choć data zmiany i rozmiar są te same"
				}
			}
		}
		logf("%s  %s  %s", r.Result, n.Path, r.Note)
		results = append(results, r)
	}
	mod := func(s *RestoreTestState) { s.Files, s.Bytes, s.FilesInSnap = results, restored, seen }
	if ctx.Err() != nil {
		return finish("cancelled", "Przerwano", mod)
	}

	failed, same, differs := restoreTestFiles(results, "failed"), restoreTestFiles(results, "same"), restoreTestFiles(results, "differs")
	ok := len(results) - failed
	when := snap.Time.In(start.Location()).Format("02.01 15:04")
	msg := fmt.Sprintf("Odtworzono %d z %d losowych plików (%s) z kopii z %s", ok, len(results), humanBytes(restored), when)
	if same > 0 {
		msg += fmt.Sprintf(" · %d identycznych z oryginałem", same)
	}
	if failed > 0 {
		return finish("error", fmt.Sprintf("Nie udało się odtworzyć %d z %d plików z kopii z %s — kopia może być uszkodzona", failed, len(results), when), mod)
	}
	status := "ok"
	if differs > 0 {
		status = "warn"
		msg += fmt.Sprintf(" · %d różni się od oryginału mimo tej samej daty zmiany — sprawdź te pliki", differs)
	}
	// najnowsza kopia sprzed wielu dni = harmonogram kopii nie działa
	if limit := backupFreshLimit(j); limit > 0 && start.Sub(snap.Time) > limit {
		status = "warn"
		msg += " · uwaga: najnowsza kopia ma " + plAgo(start.Sub(snap.Time)) + " — kopie się nie wykonują?"
	}
	return finish(status, msg, mod)
}

// backupFreshLimit: po jakim czasie najnowsza kopia jest podejrzanie stara.
func backupFreshLimit(j BackupJob) time.Duration {
	switch {
	case !j.Enabled || j.Schedule == "manual":
		return 0
	case j.Schedule == "weekly":
		return 8 * 24 * time.Hour
	}
	return 50 * time.Hour
}

// startRestoreTest: w tle, w tej samej kolejce co kopie (naraz jedno zadanie restic).
func startRestoreTest(j BackupJob, trigger string) bool {
	backupMu.Lock()
	if _, busy := restoreTestRunning[j.ID]; busy {
		backupMu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	restoreTestRunning[j.ID] = cancel
	backupMu.Unlock()
	updateRestoreTestState(j.ID, func(s *RestoreTestState) {
		s.Status, s.Message, s.Trigger, s.Started = "running", "W kolejce — czeka na inną kopię", trigger, backupNow()
	})
	go func() {
		defer func() { backupMu.Lock(); delete(restoreTestRunning, j.ID); backupMu.Unlock(); cancel() }()
		select {
		case backupSlot <- struct{}{}:
		case <-ctx.Done():
			updateRestoreTestState(j.ID, func(s *RestoreTestState) { s.Status, s.Message, s.Finished = "cancelled", "Przerwano", backupNow() })
			return
		}
		defer func() { <-backupSlot }()
		prev := readRestoreTestStates()[j.ID]
		st := runRestoreTest(ctx, j, trigger)
		if !j.Notify {
			return
		}
		switch {
		case st.Status == "error":
			dataProtectNotify("Test odtwarzania kopii nieudany: "+j.Name, st.Message, "crit")
		case st.Status == "warn" && prev.Status != "warn":
			dataProtectNotify("Test odtwarzania kopii: "+j.Name, st.Message, "warn")
		case st.Status == "ok" && prev.Status == "error":
			dataProtectNotify("Test odtwarzania kopii znów przechodzi: "+j.Name, st.Message, "info")
		}
	}()
	return true
}

// restoreTestDue: w nocy (4:00–6:00), gdy minął okres od ostatniej próby; po błędzie — następnej nocy.
func restoreTestDue(j BackupJob, bst BackupState, st RestoreTestState, now time.Time) bool {
	period := restoreTestPeriod(j)
	if period == 0 || !j.Enabled || bst.LastOK.IsZero() || bst.Status == "running" {
		return false
	}
	if h := now.Hour(); h < 4 || h >= 6 {
		return false
	}
	if st.Status == "error" || st.Status == "cancelled" {
		period = 20 * time.Hour
	}
	return now.Sub(st.Started) >= period-12*time.Hour
}

func restoreTestTick() {
	if !isInstalled("restic") {
		return
	}
	now := backupNow()
	bstates, tstates := readBackupStates(), readRestoreTestStates()
	for _, j := range readBackupJobs() {
		if restoreTestDue(j, bstates[j.ID], tstates[j.ID], now) {
			startRestoreTest(j, "harmonogram")
		}
	}
}
