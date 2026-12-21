package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kopie zapasowe przez restic: szyfrowane, z deduplikacją, na dysk lokalny/USB,
// drugi serwer (SFTP), S3 albo Backblaze B2. Zadanie = co kopiować, dokąd, kiedy
// i ile kopii trzymać. Hasła i klucze są tylko w /etc/nas-panel/backup.json (0600)
// i nigdy nie wracają do przeglądarki.

type BackupJob struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Sources  []string `json:"sources"`
	Excludes []string `json:"excludes"`

	DestType  string `json:"dest_type"` // local | sftp | s3 | b2
	DestPath  string `json:"dest_path"` // local: katalog; sftp: ścieżka na serwerze; s3/b2: ścieżka w kubełku
	Host      string `json:"host"`
	User      string `json:"user"`
	Port      int    `json:"port"`
	Endpoint  string `json:"endpoint"` // s3: np. s3.eu-central-003.backblazeb2.com
	Bucket    string `json:"bucket"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key,omitempty"`
	Password  string `json:"password,omitempty"` // hasło szyfrowania repozytorium

	Schedule string `json:"schedule"` // daily | weekly | manual
	Time     string `json:"time"`     // HH:MM
	Weekday  int    `json:"weekday"`  // 0 = poniedziałek … 6 = niedziela

	KeepDaily   int  `json:"keep_daily"`
	KeepWeekly  int  `json:"keep_weekly"`
	KeepMonthly int  `json:"keep_monthly"`
	Notify      bool `json:"notify"`
	RestoreTest string `json:"restore_test"` // weekly | monthly | off ("" = weekly)

	HasPassword  bool `json:"has_password"`
	HasSecretKey bool `json:"has_secret_key"`
}

type BackupState struct {
	Status        string    `json:"status"` // "" | running | ok | error | cancelled
	Message       string    `json:"message"`
	Started       time.Time `json:"started"`
	Finished      time.Time `json:"finished"`
	LastScheduled time.Time `json:"last_scheduled"`
	LastOK        time.Time `json:"last_ok"`
	SnapshotID    string    `json:"snapshot_id"`
	DataAdded     int64     `json:"data_added"`
	FilesTotal    int64     `json:"files_total"`
	Trigger       string    `json:"trigger"` // ręcznie | harmonogram
}

var (
	backupConfigFile = "/etc/nas-panel/backup.json"
	backupStateFile  = "/var/lib/nimbus/backup-state.json"
	backupLogDir     = "/var/log/nimbus"
	backupKeyFile    = "/etc/nas-panel/backup_ed25519"
	backupCacheDir   = "/var/cache/nimbus-restic"
	backupNow        = time.Now
	backupPathExists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	// backupExec uruchamia restic z podanym środowiskiem; wyjście (stdout+stderr) idzie do log.
	backupExec = func(ctx context.Context, env []string, log *os.File, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "restic", args...)
		cmd.Env = append(os.Environ(), env...)
		var buf strings.Builder
		if log != nil {
			cmd.Stdout = &teeWriter{&buf, log}
			cmd.Stderr = &teeWriter{&buf, log}
		} else {
			cmd.Stdout, cmd.Stderr = &buf, &buf
		}
		err := cmd.Run()
		return buf.String(), err
	}

	backupMu      sync.Mutex // konfiguracja i stan
	backupRunning = map[string]context.CancelFunc{}
	backupSlot    = make(chan struct{}, 1) // naraz jedna kopia — nie dławimy dysków i łącza

	backupNameRE   = regexp.MustCompile(`^[\p{L}0-9 _.()→>-]{1,60}$`)
	backupHostRE   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252})$`)
	backupUserRE   = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	backupBucketRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,62}$`)
	backupKeyRE    = regexp.MustCompile(`^[A-Za-z0-9/+=._-]{1,256}$`)
	backupTimeRE   = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	backupSubRE    = regexp.MustCompile(`^[A-Za-z0-9_./-]*$`)
	backupSnapRE   = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
)

type teeWriter struct {
	a *strings.Builder
	b *os.File
}

func (t *teeWriter) Write(p []byte) (int, error) {
	if t.a.Len() < 4<<20 { t.a.Write(p) }
	return t.b.Write(p)
}

// ── Konfiguracja i stan ──────────────────────────────────────────────────────

func readBackupJobs() []BackupJob {
	var cfg struct{ Jobs []BackupJob `json:"jobs"` }
	if b, err := os.ReadFile(backupConfigFile); err == nil { json.Unmarshal(b, &cfg) }
	if cfg.Jobs == nil { cfg.Jobs = []BackupJob{} }
	return cfg.Jobs
}

func writeBackupJobs(jobs []BackupJob) error {
	for i := range jobs { jobs[i].HasPassword, jobs[i].HasSecretKey = false, false }
	b, _ := json.MarshalIndent(map[string]any{"jobs": jobs}, "", "  ")
	os.MkdirAll(filepath.Dir(backupConfigFile), 0750)
	return writeFileAtomicMode(backupConfigFile, b, 0600)
}

func readBackupStates() map[string]BackupState {
	st := map[string]BackupState{}
	if b, err := os.ReadFile(backupStateFile); err == nil { json.Unmarshal(b, &st) }
	return st
}

func writeBackupStates(st map[string]BackupState) {
	b, _ := json.MarshalIndent(st, "", "  ")
	os.MkdirAll(filepath.Dir(backupStateFile), 0750)
	writeFileAtomicMode(backupStateFile, b, 0600)
}

func updateBackupState(id string, fn func(*BackupState)) BackupState {
	backupMu.Lock()
	defer backupMu.Unlock()
	st := readBackupStates()
	s := st[id]
	fn(&s)
	st[id] = s
	writeBackupStates(st)
	return s
}

// redacted: bez haseł i kluczy, z informacją, czy są ustawione.
func (j BackupJob) redacted() BackupJob {
	j.HasPassword, j.HasSecretKey = j.Password != "", j.SecretKey != ""
	j.Password, j.SecretKey = "", ""
	return j
}

func cleanAbsPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" { return "" }
	return path.Clean(filepath.ToSlash(p))
}

func pathInside(child, parent string) bool {
	if parent == "/" { return true }
	return child == parent || strings.HasPrefix(child, parent+"/")
}

func validateBackupJob(j *BackupJob, existing []BackupJob) error {
	j.Name = strings.TrimSpace(j.Name)
	if !backupNameRE.MatchString(j.Name) { return fmt.Errorf("nazwa: do 60 znaków, litery, cyfry, spacje i . _ - ( ) →") }
	for _, e := range existing {
		if e.ID != j.ID && strings.EqualFold(e.Name, j.Name) { return fmt.Errorf("zadanie o nazwie %s już istnieje", j.Name) }
	}
	srcs := []string{}
	for _, s := range j.Sources {
		s = cleanAbsPath(s)
		if s == "" { continue }
		if !strings.HasPrefix(s, "/") || s == "/" { return fmt.Errorf("źródło %s: podaj pełną ścieżkę folderu (nie cały system /)", s) }
		if !backupPathExists(s) { return fmt.Errorf("źródło %s nie istnieje", s) }
		srcs = append(srcs, s)
	}
	if len(srcs) == 0 { return fmt.Errorf("wybierz co najmniej jeden folder do kopii") }
	j.Sources = srcs
	ex := []string{}
	for _, e := range j.Excludes {
		if e = strings.TrimSpace(e); e != "" {
			if strings.ContainsAny(e, "\n\r\x00") { return fmt.Errorf("nieprawidłowy wzorzec wykluczenia") }
			ex = append(ex, e)
		}
	}
	j.Excludes = ex
	j.DestPath = strings.TrimSpace(j.DestPath)
	switch j.DestType {
	case "local":
		j.DestPath = cleanAbsPath(j.DestPath)
		if !strings.HasPrefix(j.DestPath, "/") || j.DestPath == "/" { return fmt.Errorf("cel: pełna ścieżka katalogu, np. /media/usb/kopie") }
		for _, s := range j.Sources {
			if pathInside(j.DestPath, s) { return fmt.Errorf("cel nie może leżeć wewnątrz kopiowanego folderu %s", s) }
		}
		if !backupPathExists(path.Dir(j.DestPath)) { return fmt.Errorf("katalog %s nie istnieje — podłącz dysk albo utwórz folder", path.Dir(j.DestPath)) }
	case "sftp":
		j.Host, j.User = strings.TrimSpace(j.Host), strings.TrimSpace(j.User)
		if !backupHostRE.MatchString(j.Host) { return fmt.Errorf("nieprawidłowy adres serwera") }
		if !backupUserRE.MatchString(j.User) { return fmt.Errorf("nieprawidłowy użytkownik SSH") }
		if j.Port == 0 { j.Port = 22 }
		if j.Port < 1 || j.Port > 65535 { return fmt.Errorf("nieprawidłowy port") }
		if !backupSubRE.MatchString(j.DestPath) || j.DestPath == "" || strings.Contains(j.DestPath, "..") { return fmt.Errorf("ścieżka na serwerze: litery, cyfry, / . _ -") }
	case "s3", "b2":
		j.Bucket, j.Endpoint, j.AccessKey = strings.TrimSpace(j.Bucket), strings.TrimSpace(j.Endpoint), strings.TrimSpace(j.AccessKey)
		if !backupBucketRE.MatchString(j.Bucket) { return fmt.Errorf("nieprawidłowa nazwa kubełka (bucket)") }
		j.DestPath = strings.Trim(j.DestPath, "/")
		if !backupSubRE.MatchString(j.DestPath) || strings.Contains(j.DestPath, "..") { return fmt.Errorf("ścieżka w kubełku: litery, cyfry, / . _ -") }
		if j.DestType == "s3" {
			j.Endpoint = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(j.Endpoint, "https://"), "http://"), "/")
			if j.Endpoint != "" && !backupHostRE.MatchString(strings.SplitN(j.Endpoint, ":", 2)[0]) { return fmt.Errorf("nieprawidłowy adres S3") }
		}
		if !backupKeyRE.MatchString(j.AccessKey) { return fmt.Errorf("podaj identyfikator klucza dostępu") }
		if j.SecretKey == "" { return fmt.Errorf("podaj klucz tajny") }
		if !backupKeyRE.MatchString(j.SecretKey) { return fmt.Errorf("nieprawidłowy klucz tajny") }
	default:
		return fmt.Errorf("wybierz, dokąd kopiować")
	}
	if n := len([]rune(j.Password)); n < 8 || n > 256 { return fmt.Errorf("hasło szyfrowania kopii: co najmniej 8 znaków") }
	switch j.Schedule {
	case "daily", "weekly":
		if !backupTimeRE.MatchString(j.Time) { return fmt.Errorf("godzina w formacie GG:MM") }
		if j.Weekday < 0 || j.Weekday > 6 { return fmt.Errorf("nieprawidłowy dzień tygodnia") }
	case "manual":
	default:
		return fmt.Errorf("wybierz harmonogram")
	}
	for _, k := range []int{j.KeepDaily, j.KeepWeekly, j.KeepMonthly} {
		if k < 0 || k > 1000 { return fmt.Errorf("liczba przechowywanych kopii: od 0 do 1000") }
	}
	switch j.RestoreTest {
	case "":
		j.RestoreTest = "weekly"
	case "weekly", "monthly", "off":
	default:
		return fmt.Errorf("test odtwarzania: co tydzień, co miesiąc albo wyłączony")
	}
	return nil
}

// ── restic ───────────────────────────────────────────────────────────────────

func backupRepo(j BackupJob) (repo string, env []string, extra []string) {
	env = []string{"RESTIC_PASSWORD=" + j.Password, "RESTIC_CACHE_DIR=" + backupCacheDir}
	switch j.DestType {
	case "local":
		repo = j.DestPath
	case "sftp":
		dir := j.DestPath
		if !strings.HasPrefix(dir, "/") { dir = "/" + dir }
		repo = fmt.Sprintf("sftp:%s@%s:%s", j.User, j.Host, dir)
		extra = []string{"-o", fmt.Sprintf("sftp.command=ssh -p %d -i %s -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ServerAliveInterval=60 %s@%s -s sftp", j.Port, backupKeyFile, j.User, j.Host)}
	case "s3":
		ep := j.Endpoint
		if ep == "" { ep = "s3.amazonaws.com" }
		repo = "s3:https://" + ep + "/" + j.Bucket
		if j.DestPath != "" { repo += "/" + j.DestPath }
		env = append(env, "AWS_ACCESS_KEY_ID="+j.AccessKey, "AWS_SECRET_ACCESS_KEY="+j.SecretKey)
	case "b2":
		repo = "b2:" + j.Bucket + ":" + j.DestPath
		env = append(env, "B2_ACCOUNT_ID="+j.AccessKey, "B2_ACCOUNT_KEY="+j.SecretKey)
	}
	return
}

func resticArgs(j BackupJob, args ...string) ([]string, []string) {
	repo, env, extra := backupRepo(j)
	return append(append([]string{"-r", repo}, extra...), args...), env
}

func resticRepoMissing(out string) bool {
	o := strings.ToLower(out)
	return strings.Contains(o, "is there a repository at the following location") ||
		strings.Contains(o, "unable to open config file") ||
		strings.Contains(o, "repository does not exist")
}

func backupForgetArgs(j BackupJob) []string {
	if j.KeepDaily+j.KeepWeekly+j.KeepMonthly == 0 { return nil }
	args := []string{"forget", "--prune", "--tag", "nimbus"}
	if j.KeepDaily > 0 { args = append(args, "--keep-daily", strconv.Itoa(j.KeepDaily)) }
	if j.KeepWeekly > 0 { args = append(args, "--keep-weekly", strconv.Itoa(j.KeepWeekly)) }
	if j.KeepMonthly > 0 { args = append(args, "--keep-monthly", strconv.Itoa(j.KeepMonthly)) }
	return args
}

// resticSummary wyciąga podsumowanie z wyjścia "restic backup --json".
func resticSummary(out string) (snap string, added, files int64) {
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `"summary"`) { continue }
		var s struct {
			Type    string `json:"message_type"`
			Snap    string `json:"snapshot_id"`
			Added   int64  `json:"data_added"`
			Files   int64  `json:"total_files_processed"`
		}
		if json.Unmarshal([]byte(line), &s) == nil && s.Type == "summary" { return s.Snap, s.Added, s.Files }
	}
	return "", 0, 0
}

// lastResticError: ostatnie sensowne linie błędu (bez linii postępu JSON).
func lastResticError(out string, err error) string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "{") { continue }
		lines = append(lines, l)
	}
	if len(lines) > 4 { lines = lines[len(lines)-4:] }
	msg := strings.Join(lines, " · ")
	if msg == "" && err != nil { msg = err.Error() }
	return msg
}

// runBackupJob wykonuje kopię: (init) → unlock → backup → forget/prune.
func runBackupJob(ctx context.Context, j BackupJob, trigger string) BackupState {
	start := backupNow()
	updateBackupState(j.ID, func(s *BackupState) {
		s.Status, s.Message, s.Started, s.Finished, s.Trigger = "running", "Przygotowanie…", start, time.Time{}, trigger
	})
	os.MkdirAll(backupLogDir, 0750)
	log, _ := os.Create(filepath.Join(backupLogDir, "backup-"+j.ID+".log"))
	if log != nil { defer log.Close(); fmt.Fprintf(log, "== %s · %s (%s)\n", j.Name, start.Format("2006-01-02 15:04:05"), trigger) }
	fail := func(msg string) BackupState {
		status := "error"
		if ctx.Err() != nil { status, msg = "cancelled", "Przerwano" }
		if log != nil { fmt.Fprintf(log, "\n== BŁĄD: %s\n", msg) }
		return updateBackupState(j.ID, func(s *BackupState) { s.Status, s.Message, s.Finished = status, msg, backupNow() })
	}
	run := func(step string, args ...string) (string, error) {
		updateBackupState(j.ID, func(s *BackupState) { s.Message = step })
		a, env := resticArgs(j, args...)
		if log != nil { fmt.Fprintf(log, "\n== %s\n", step) }
		return backupExec(ctx, env, log, a...)
	}
	if j.DestType == "local" { os.MkdirAll(j.DestPath, 0700) }
	if out, err := run("Sprawdzanie repozytorium", "cat", "config"); err != nil {
		if !resticRepoMissing(out) { return fail("repozytorium niedostępne: " + lastResticError(out, err)) }
		if out, err := run("Tworzenie zaszyfrowanego repozytorium", "init"); err != nil { return fail("tworzenie repozytorium: " + lastResticError(out, err)) }
	}
	run("Zdejmowanie starych blokad", "unlock")
	args := []string{"backup", "--json", "--tag", "nimbus"}
	for _, e := range j.Excludes { args = append(args, "--exclude", e) }
	args = append(args, j.Sources...)
	out, err := run("Kopiowanie danych", args...)
	snap, added, files := resticSummary(out)
	if err != nil && snap == "" { return fail(lastResticError(out, err)) }
	warn := ""
	if err != nil { warn = "kopia zrobiona, ale części plików nie dało się odczytać (szczegóły w logu)" }
	if fa := backupForgetArgs(j); fa != nil {
		if out, err := run("Usuwanie starych kopii", fa...); err != nil && warn == "" {
			warn = "kopia zrobiona, ale nie usunięto starych: " + lastResticError(out, err)
		}
	}
	msg := fmt.Sprintf("Gotowe: %d plików, dodano %s", files, humanBytes(added))
	status := "ok"
	if warn != "" { msg, status = warn, "error" }
	if log != nil { fmt.Fprintf(log, "\n== %s\n", msg) }
	return updateBackupState(j.ID, func(s *BackupState) {
		s.Status, s.Message, s.Finished, s.SnapshotID, s.DataAdded, s.FilesTotal = status, msg, backupNow(), snap, added, files
		if snap != "" { s.LastOK = s.Finished }
	})
}

func humanBytes(n int64) string {
	u := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(u)-1 { f /= 1024; i++ }
	if i == 0 { return fmt.Sprintf("%d B", n) }
	return fmt.Sprintf("%.1f %s", f, u[i])
}

// startBackupRun uruchamia kopię w tle; false, gdy to zadanie już trwa.
func startBackupRun(j BackupJob, trigger string) bool {
	backupMu.Lock()
	if _, busy := backupRunning[j.ID]; busy { backupMu.Unlock(); return false }
	ctx, cancel := context.WithCancel(context.Background())
	backupRunning[j.ID] = cancel
	backupMu.Unlock()
	updateBackupState(j.ID, func(s *BackupState) { s.Status, s.Message, s.Trigger = "running", "W kolejce — czeka na inną kopię", trigger })
	go func() {
		defer func() { backupMu.Lock(); delete(backupRunning, j.ID); backupMu.Unlock(); cancel() }()
		select {
		case backupSlot <- struct{}{}:
		case <-ctx.Done():
			updateBackupState(j.ID, func(s *BackupState) { s.Status, s.Message, s.Finished = "cancelled", "Przerwano", backupNow() })
			return
		}
		defer func() { <-backupSlot }()
		prev := readBackupStates()[j.ID]
		st := runBackupJob(ctx, j, trigger)
		if j.Notify && st.Status == "error" {
			dataProtectNotify("Kopia zapasowa nieudana: "+j.Name, st.Message, "crit")
		} else if j.Notify && st.Status == "ok" && prev.Status == "error" {
			dataProtectNotify("Kopia zapasowa znów działa: "+j.Name, st.Message, "info")
		}
	}()
	return true
}

// backupDue: czy zaplanowana kopia powinna ruszyć (raz na okres; zaległa po przerwie).
func backupDue(j BackupJob, st BackupState, now time.Time) (bool, time.Time) {
	if !j.Enabled || j.Schedule == "manual" { return false, time.Time{} }
	h, _ := strconv.Atoi(j.Time[:2])
	m, _ := strconv.Atoi(j.Time[3:])
	y, mo, d := now.Date()
	slot := time.Date(y, mo, d, h, m, 0, 0, now.Location())
	if j.Schedule == "weekly" {
		wd := (int(now.Weekday()) + 6) % 7
		slot = slot.AddDate(0, 0, j.Weekday-wd)
		if slot.After(now) { slot = slot.AddDate(0, 0, -7) }
	} else if slot.After(now) {
		slot = slot.AddDate(0, 0, -1)
	}
	return st.LastScheduled.Before(slot), slot
}

func backupTick() {
	now := backupNow()
	states := readBackupStates()
	for _, j := range readBackupJobs() {
		due, slot := backupDue(j, states[j.ID], now)
		if !due { continue }
		// Pierwsze uruchomienie po dodaniu zadania nie nadrabia okresów sprzed jego utworzenia.
		if states[j.ID].LastScheduled.IsZero() && now.Sub(slot) > 2*time.Hour {
			updateBackupState(j.ID, func(s *BackupState) { s.LastScheduled = slot })
			continue
		}
		if startBackupRun(j, "harmonogram") {
			updateBackupState(j.ID, func(s *BackupState) { s.LastScheduled = slot })
		}
	}
}

// ── Wspólne: harmonogram i powiadomienia ─────────────────────────────────────

var dataProtectNotify = func(title, msg, severity string) {
	cfg := loadNotifConfig()
	sent := 0
	for _, ch := range cfg.Channels {
		if !ch.Enabled { continue }
		if ok, _ := sendNotifChannel(ch, title+"\n"+msg); ok { sent++ }
	}
	notifAddHistory(title, severity, msg, "nimbus", sent > 0)
}

func (s *Server) startDataProtection() {
	if runtime.GOOS != "linux" { return }
	// Stan "running" po restarcie panelu jest nieaktualny.
	backupMu.Lock()
	st := readBackupStates()
	changed := false
	for id, v := range st {
		if v.Status == "running" { v.Status, v.Message = "error", "Przerwane przez restart panelu"; st[id] = v; changed = true }
	}
	if changed { writeBackupStates(st) }
	backupMu.Unlock()
	cleanupLegacyAutoSnapCron()
	startPowerSaving()
	if readDockerAutoState().Running {
		updateDockerAutoState(func(s *DockerAutoUpdateState) { s.Running, s.Error = false, "Przerwane przez restart panelu" })
	}
	t := time.NewTicker(time.Minute)
	for {
		zfsAutoTick()
		backupTick()
		recycleTick()
		dockerAutoTick()
		quotaTick(time.Now().Unix())
		powerTick()
		weeklyReportTick()
		maintenanceTick()
		replicationTick()
		encryptionTick()
		selfUpdateTick()
		spaceTick()
		restoreTestTick()
		searchTick()
		monitorTick()
		ransomwareTick()
		forecastTick()
		netDevicesTick()
		trafficTick()
		<-t.C
	}
}

// ── Handlery ─────────────────────────────────────────────────────────────────

func newBackupID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// GET/POST /api/backup/jobs
func (s *Server) handleBackupJobs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jobs := readBackupJobs()
		out := []BackupJob{}
		for _, j := range jobs { out = append(out, j.redacted()) }
		backupMu.Lock()
		st := readBackupStates()
		backupMu.Unlock()
		pub, _ := os.ReadFile(backupKeyFile + ".pub")
		jsonOK(w, map[string]any{"jobs": out, "state": st, "restore_tests": readRestoreTestStates(), "installed": isInstalled("restic"), "ssh_key": strings.TrimSpace(string(pub))})
	case http.MethodPost:
		var j BackupJob
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&j); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		backupMu.Lock()
		defer backupMu.Unlock()
		jobs := readBackupJobs()
		idx := -1
		for i := range jobs {
			if j.ID != "" && jobs[i].ID == j.ID { idx = i }
		}
		if j.ID != "" && idx < 0 { jsonErr(w, "nie ma takiego zadania", http.StatusNotFound); return }
		if idx >= 0 {
			old := jobs[idx]
			if j.Password == "" { j.Password = old.Password }
			if j.SecretKey == "" && j.DestType == old.DestType { j.SecretKey = old.SecretKey }
			// Zmiana celu albo hasła = nowe repozytorium; stare zostaje tam, gdzie było.
		} else {
			j.ID = newBackupID()
		}
		if err := validateBackupJob(&j, jobs); err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		if j.DestType == "sftp" {
			if _, err := os.Stat(backupKeyFile); err != nil { jsonErr(w, "najpierw wygeneruj klucz SSH i dodaj go na serwerze docelowym", http.StatusBadRequest); return }
		}
		if idx >= 0 { jobs[idx] = j } else { jobs = append(jobs, j) }
		if err := writeBackupJobs(jobs); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status": "ok", "job": j.redacted()})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func findBackupJob(id string) (BackupJob, bool) {
	for _, j := range readBackupJobs() {
		if j.ID == id { return j, true }
	}
	return BackupJob{}, false
}

// /api/backup/jobs/<id>[/run|/cancel|/snapshots|/restore|/check|/log]
func (s *Server) handleBackupJobItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/backup/jobs/"), "/")
	parts := strings.SplitN(rest, "/", 2)
	id, action := parts[0], ""
	if len(parts) == 2 { action = parts[1] }
	j, ok := findBackupJob(id)
	if !ok { jsonErr(w, "nie ma takiego zadania", http.StatusNotFound); return }
	method := map[string]string{"": http.MethodDelete, "run": http.MethodPost, "cancel": http.MethodPost, "restore": http.MethodPost,
		"check": http.MethodPost, "snapshots": http.MethodGet, "log": http.MethodGet,
		"restore-test": http.MethodPost, "restore-test-cancel": http.MethodPost, "restore-test-log": http.MethodGet}
	if m, known := method[action]; !known || m != r.Method { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	switch action {
	case "":
		backupMu.Lock()
		if _, busy := backupRunning[id]; busy { backupMu.Unlock(); jsonErr(w, "kopia trwa — najpierw ją przerwij", http.StatusConflict); return }
		if _, busy := restoreTestRunning[id]; busy { backupMu.Unlock(); jsonErr(w, "trwa test odtwarzania — najpierw go przerwij", http.StatusConflict); return }
		jobs := readBackupJobs()
		kept := []BackupJob{}
		for _, x := range jobs {
			if x.ID != id { kept = append(kept, x) }
		}
		err := writeBackupJobs(kept)
		st := readBackupStates()
		delete(st, id)
		writeBackupStates(st)
		backupMu.Unlock()
		if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		deleteRestoreTestState(id)
		jsonOK(w, map[string]string{"status": "ok"})
	case "restore-test":
		if !isInstalled("restic") { jsonErr(w, "restic nie jest zainstalowany", http.StatusConflict); return }
		if !startRestoreTest(j, "ręcznie") { jsonErr(w, "test odtwarzania już trwa", http.StatusConflict); return }
		jsonOK(w, map[string]string{"status": "started"})
	case "restore-test-cancel":
		backupMu.Lock()
		cancel, busy := restoreTestRunning[id]
		backupMu.Unlock()
		if !busy { jsonErr(w, "test nie trwa", http.StatusConflict); return }
		cancel()
		jsonOK(w, map[string]string{"status": "ok"})
	case "restore-test-log":
		b, err := os.ReadFile(filepath.Join(backupLogDir, "backup-"+id+"-restore-test.log"))
		if err != nil { jsonOK(w, map[string]string{"log": ""}); return }
		if len(b) > 256<<10 { b = b[len(b)-256<<10:] }
		jsonOK(w, map[string]string{"log": string(b)})
	case "run":
		if !isInstalled("restic") { jsonErr(w, "restic nie jest zainstalowany", http.StatusConflict); return }
		if !startBackupRun(j, "ręcznie") { jsonErr(w, "ta kopia już trwa", http.StatusConflict); return }
		jsonOK(w, map[string]string{"status": "started"})
	case "cancel":
		backupMu.Lock()
		cancel, busy := backupRunning[id]
		backupMu.Unlock()
		if !busy { jsonErr(w, "kopia nie trwa", http.StatusConflict); return }
		cancel()
		jsonOK(w, map[string]string{"status": "ok"})
	case "log":
		b, err := os.ReadFile(filepath.Join(backupLogDir, "backup-"+id+".log"))
		if err != nil { jsonOK(w, map[string]string{"log": ""}); return }
		if len(b) > 256<<10 { b = b[len(b)-256<<10:] }
		jsonOK(w, map[string]string{"log": filterResticLog(string(b))})
	case "snapshots":
		a, env := resticArgs(j, "snapshots", "--json", "--tag", "nimbus")
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		out, err := backupExec(ctx, env, nil, a...)
		if err != nil {
			if resticRepoMissing(out) { jsonOK(w, map[string]any{"snapshots": []any{}}); return }
			jsonErr(w, lastResticError(out, err), http.StatusBadGateway); return
		}
		var snaps []map[string]any
		if i := strings.Index(out, "["); i >= 0 { json.Unmarshal([]byte(out[i:]), &snaps) }
		if snaps == nil { snaps = []map[string]any{} }
		jsonOK(w, map[string]any{"snapshots": snaps})
	case "check":
		a, env := resticArgs(j, "check")
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
		defer cancel()
		out, err := backupExec(ctx, env, nil, a...)
		if err != nil { jsonErr(w, lastResticError(out, err), http.StatusBadGateway); return }
		jsonOK(w, map[string]string{"status": "ok", "output": "Repozytorium jest spójne — kopie da się odtworzyć."})
	case "restore":
		var req struct {
			Snapshot string `json:"snapshot"`
			Include  string `json:"include"`
			Target   string `json:"target"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil { jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return }
		args, err := backupRestoreArgs(req.Snapshot, req.Include, req.Target)
		if err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		os.MkdirAll(cleanAbsPath(req.Target), 0750)
		a, env := resticArgs(j, args...)
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
		defer cancel()
		out, err := backupExec(ctx, env, nil, a...)
		if err != nil { jsonErr(w, lastResticError(out, err), http.StatusBadGateway); return }
		jsonOK(w, map[string]string{"status": "ok", "target": cleanAbsPath(req.Target)})
	}
}

// backupRestoreArgs: przywracamy zawsze do NOWEGO folderu (nie nadpisujemy danych).
func backupRestoreArgs(snapshot, include, target string) ([]string, error) {
	if snapshot != "latest" && !backupSnapRE.MatchString(snapshot) { return nil, fmt.Errorf("wybierz kopię") }
	t := cleanAbsPath(target)
	if !strings.HasPrefix(t, "/") || t == "/" { return nil, fmt.Errorf("folder docelowy: pełna ścieżka") }
	for _, sys := range []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib64", "/proc", "/run", "/sbin", "/sys", "/usr", "/var/lib"} {
		if pathInside(t, sys) { return nil, fmt.Errorf("nie przywracaj do katalogu systemowego %s", sys) }
	}
	if backupPathExists(t) {
		if entries, err := os.ReadDir(t); err != nil || len(entries) > 0 { return nil, fmt.Errorf("folder %s nie jest pusty — wybierz nowy", t) }
	}
	args := []string{"restore", snapshot, "--target", t}
	if inc := strings.TrimSpace(include); inc != "" {
		if strings.ContainsAny(inc, "\n\r\x00") || !strings.HasPrefix(inc, "/") { return nil, fmt.Errorf("ścieżka do przywrócenia: pełna, np. /tank/zdjecia/2024") }
		args = append(args, "--include", inc)
	}
	return args, nil
}

// filterResticLog usuwa z logu linie postępu JSON (status co sekundę).
func filterResticLog(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, `{"message_type":"status"`) { continue }
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// GET /api/backup/sshkey — publiczny klucz do wpisania na serwerze docelowym (POST = wygeneruj).
func (s *Server) handleBackupSSHKey(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if _, err := os.Stat(backupKeyFile); os.IsNotExist(err) {
			os.MkdirAll(filepath.Dir(backupKeyFile), 0750)
			if out, err := runCmd("ssh-keygen", "-t", "ed25519", "-N", "", "-C", "nimbus-backup", "-f", backupKeyFile); err != nil {
				jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return
			}
		}
	} else if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return
	}
	pub, _ := os.ReadFile(backupKeyFile + ".pub")
	jsonOK(w, map[string]string{"public_key": strings.TrimSpace(string(pub))})
}

// POST /api/backup/install
func (s *Server) handleBackupInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if out, err := runCmd("apt-get", "install", "-y", "-q", "restic"); err != nil {
		jsonErr(w, "instalacja nieudana: "+dockerCommandError(out, err), http.StatusInternalServerError); return
	}
	jsonOK(w, map[string]string{"status": "ok"})
}
