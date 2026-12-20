package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ── Snapshoty ZFS ────────────────────────────────────────────────────────────

func TestZFSAutoPeriodStart(t *testing.T) {
	now := time.Date(2026, 12, 20, 15, 42, 0, 0, time.Local) // niedziela
	cases := map[string]time.Time{
		"hourly":  time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local),
		"daily":   time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local),
		"weekly":  time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local), // poniedziałek
		"monthly": time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local),
	}
	for k, want := range cases {
		if got := zfsAutoPeriodStart(k, now); !got.Equal(want) { t.Errorf("%s: %v, chcę %v", k, got, want) }
	}
}

func TestZFSAutoTakesMissingAndPrunes(t *testing.T) {
	now := time.Date(2026, 12, 20, 15, 42, 0, 0, time.Local)
	hourStart := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local).Unix()
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local).Unix()
	list := strings.Join([]string{
		"tank/dane@reczny-backup\t1000",                                     // ręczny — nie ruszamy
		"tank/dane@nimbus-auto-hourly-a\t" + i64s(hourStart-3*3600),          // stare godzinowe
		"tank/dane@nimbus-auto-hourly-b\t" + i64s(hourStart-2*3600),
		"tank/dane@nimbus-auto-hourly-c\t" + i64s(hourStart-3600),
		"tank/dane@nimbus-auto-daily-x\t" + i64s(day+60),                     // dzienny już jest
		"tank/dane/dziecko@nimbus-auto-hourly-z\t" + i64s(hourStart-3600),    // dziecko — nie liczymy
	}, "\n")
	var ran []string
	old := zfsAutoRun
	zfsAutoRun = func(name string, args ...string) (string, error) {
		c := name + " " + strings.Join(args, " ")
		ran = append(ran, c)
		if strings.HasPrefix(c, "zfs list") { return list, nil }
		return "", nil
	}
	defer func() { zfsAutoRun = old }()
	p := ZFSAutoPolicy{Dataset: "tank/dane", Enabled: true, Recursive: true, Hourly: 2, Daily: 7}
	if err := runZFSAutoPolicy(p, now); err != nil { t.Fatal(err) }
	all := strings.Join(ran, "\n")
	if !strings.Contains(all, "zfs snapshot -r tank/dane@nimbus-auto-hourly-2026-12-20_15-42") { t.Errorf("brak nowego godzinowego:\n%s", all) }
	if strings.Contains(all, "snapshot -r tank/dane@nimbus-auto-daily") { t.Errorf("dzienny już był w tej dobie:\n%s", all) }
	// trzymamy 2: nowy + c; usuwamy a i b, nie ruszamy ręcznego ani dziecka
	for _, want := range []string{"zfs destroy -r tank/dane@nimbus-auto-hourly-a", "zfs destroy -r tank/dane@nimbus-auto-hourly-b"} {
		if !strings.Contains(all, want) { t.Errorf("brak %q:\n%s", want, all) }
	}
	for _, bad := range []string{"hourly-c", "reczny", "dziecko"} {
		if strings.Contains(all, "destroy -r tank/dane@nimbus-auto-"+bad) || strings.Contains(all, "destroy -r tank/dane@"+bad) || strings.Contains(all, "destroy -r tank/dane/"+bad) {
			t.Errorf("nie wolno usuwać %s:\n%s", bad, all)
		}
	}
}

func i64s(n int64) string { return strconv.FormatInt(n, 10) }

func TestZFSAutoValidationAndScan(t *testing.T) {
	bad := [][]ZFSAutoPolicy{
		{{Dataset: "tank@snap", Enabled: true, Daily: 1}},
		{{Dataset: "tank; rm", Enabled: true, Daily: 1}},
		{{Dataset: "tank", Enabled: true}},
		{{Dataset: "tank", Enabled: true, Daily: -1}},
		{{Dataset: "tank", Daily: 1}, {Dataset: "tank", Daily: 2}},
	}
	for i, b := range bad {
		if validateZFSAutoPolicies(b) == nil { t.Errorf("zły %d przeszedł", i) }
	}
	if err := validateZFSAutoPolicies([]ZFSAutoPolicy{{Dataset: "tank/dane", Enabled: true, Hourly: 24}}); err != nil { t.Error(err) }
	st := "  pool: tank\n state: ONLINE\n  scan: scrub repaired 0B in 01:02:03 with 0 errors on Sun Dec 13 01:26:04 2026\nconfig:\n"
	if got := parseZpoolScan(st); !strings.Contains(got, "0 errors") { t.Errorf("scan: %q", got) }
	if got := parseZpoolScan("  pool: x\nconfig:\n"); got != "nigdy nie sprawdzano" { t.Errorf("brak scan: %q", got) }
}

// ── Kopie zapasowe ───────────────────────────────────────────────────────────

func goodBackupJob() BackupJob {
	return BackupJob{Name: "Zdjęcia → USB", Enabled: true, Sources: []string{"/tank/zdjecia/"}, Excludes: []string{"*.tmp", " "},
		DestType: "local", DestPath: "/media/usb/kopie", Password: "bardzo-tajne", Schedule: "daily", Time: "02:30",
		KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, Notify: true}
}

func withBackupFS(t *testing.T, existing ...string) {
	old := backupPathExists
	set := map[string]bool{}
	for _, e := range existing { set[e] = true }
	backupPathExists = func(p string) bool { return set[p] }
	t.Cleanup(func() { backupPathExists = old })
}

func TestBackupValidation(t *testing.T) {
	withBackupFS(t, "/tank/zdjecia", "/media/usb", "/tank")
	j := goodBackupJob()
	if err := validateBackupJob(&j, nil); err != nil { t.Fatal(err) }
	if j.Sources[0] != "/tank/zdjecia" || len(j.Excludes) != 1 { t.Errorf("normalizacja: %+v", j) }

	bad := map[string]func(*BackupJob){
		"nazwa":          func(j *BackupJob) { j.Name = "a;b" },
		"brak źródła":    func(j *BackupJob) { j.Sources = []string{"/nie/ma"} },
		"cały system":    func(j *BackupJob) { j.Sources = []string{"/"} },
		"cel w źródle":   func(j *BackupJob) { j.Sources = []string{"/tank"}; j.DestPath = "/tank/kopie" },
		"cel bez dysku":  func(j *BackupJob) { j.DestPath = "/media/brak/kopie" },
		"hasło":          func(j *BackupJob) { j.Password = "krótkie" },
		"godzina":        func(j *BackupJob) { j.Time = "25:00" },
		"keep":           func(j *BackupJob) { j.KeepDaily = -1 },
		"typ":            func(j *BackupJob) { j.DestType = "ftp" },
		"s3 bez klucza":  func(j *BackupJob) { j.DestType = "s3"; j.Bucket = "moje-kopie"; j.AccessKey = "AK" },
		"s3 kubełek":     func(j *BackupJob) { j.DestType = "s3"; j.Bucket = "Złe Imię"; j.AccessKey = "AK"; j.SecretKey = "SK" },
		"sftp host":      func(j *BackupJob) { j.DestType = "sftp"; j.Host = "-oProxyCommand=x"; j.User = "kopia"; j.DestPath = "kopie" },
		"sftp ścieżka":   func(j *BackupJob) { j.DestType = "sftp"; j.Host = "nas2.lan"; j.User = "kopia"; j.DestPath = "../etc" },
	}
	for name, mod := range bad {
		c := goodBackupJob()
		mod(&c)
		if err := validateBackupJob(&c, nil); err == nil { t.Errorf("%s: przeszło", name) }
	}
	dup := goodBackupJob()
	if validateBackupJob(&dup, []BackupJob{{ID: "x", Name: "zdjęcia → usb"}}) == nil { t.Error("duplikat nazwy przeszedł") }
}

func TestBackupRepoAndArgs(t *testing.T) {
	j := BackupJob{DestType: "s3", Endpoint: "s3.eu-central-003.backblazeb2.com", Bucket: "kopie", DestPath: "nas", AccessKey: "AK", SecretKey: "SK", Password: "haslo123"}
	a, env := resticArgs(j, "snapshots")
	if strings.Join(a, " ") != "-r s3:https://s3.eu-central-003.backblazeb2.com/kopie/nas snapshots" { t.Errorf("s3: %v", a) }
	if !containsStr(env, "AWS_SECRET_ACCESS_KEY=SK") || !containsStr(env, "RESTIC_PASSWORD=haslo123") { t.Errorf("env: %v", env) }
	j = BackupJob{DestType: "sftp", Host: "nas2.lan", User: "kopia", Port: 2222, DestPath: "kopie/nimbus", Password: "x"}
	a, _ = resticArgs(j, "init")
	s := strings.Join(a, " ")
	if !strings.HasPrefix(s, "-r sftp:kopia@nas2.lan:/kopie/nimbus -o sftp.command=ssh -p 2222 -i ") || !strings.Contains(s, "BatchMode=yes") { t.Errorf("sftp: %s", s) }
	j = BackupJob{DestType: "b2", Bucket: "kopie", DestPath: "nas", AccessKey: "id", SecretKey: "key"}
	a, env = resticArgs(j)
	if a[1] != "b2:kopie:nas" || !containsStr(env, "B2_ACCOUNT_KEY=key") { t.Errorf("b2: %v %v", a, env) }

	if got := strings.Join(backupForgetArgs(goodBackupJob()), " "); got != "forget --prune --tag nimbus --keep-daily 7 --keep-weekly 4 --keep-monthly 12" { t.Errorf("forget: %s", got) }
	if backupForgetArgs(BackupJob{}) != nil { t.Error("bez retencji nie usuwamy niczego") }
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s { return true }
	}
	return false
}

func TestBackupDue(t *testing.T) {
	j := goodBackupJob()
	j.Enabled = true
	now := time.Date(2026, 12, 20, 2, 31, 0, 0, time.Local)
	slot := time.Date(2026, 12, 20, 2, 30, 0, 0, time.Local)
	if due, s := backupDue(j, BackupState{}, now); !due || !s.Equal(slot) { t.Errorf("powinna ruszyć: %v %v", due, s) }
	if due, _ := backupDue(j, BackupState{LastScheduled: slot}, now); due { t.Error("już była w tym okresie") }
	early := time.Date(2026, 12, 20, 1, 0, 0, 0, time.Local)
	if due, s := backupDue(j, BackupState{LastScheduled: slot.AddDate(0, 0, -1)}, early); due { t.Errorf("przed godziną: %v", s) }
	// tygodniowa: poniedziałek 03:00; dziś niedziela → slot to poprzedni poniedziałek
	j.Schedule, j.Time, j.Weekday = "weekly", "03:00", 0
	if _, s := backupDue(j, BackupState{}, now); !s.Equal(time.Date(2026, 12, 14, 3, 0, 0, 0, time.Local)) { t.Errorf("weekly slot: %v", s) }
	j.Schedule = "manual"
	if due, _ := backupDue(j, BackupState{}, now); due { t.Error("ręczna nie rusza sama") }
}

func TestBackupRunInitsRepoAndPrunes(t *testing.T) {
	dir := t.TempDir()
	oldState, oldLog, oldExec := backupStateFile, backupLogDir, backupExec
	backupStateFile, backupLogDir = filepath.Join(dir, "state.json"), dir
	var calls []string
	backupExec = func(ctx context.Context, env []string, log *os.File, args ...string) (string, error) {
		c := strings.Join(args, " ")
		calls = append(calls, c)
		switch {
		case strings.Contains(c, " cat config"):
			return "Fatal: unable to open config file: stat /media/usb/kopie/config: no such file or directory\nIs there a repository at the following location?", errors.New("exit 1")
		case strings.Contains(c, " backup "):
			return `{"message_type":"status","percent_done":0.5}` + "\n" + `{"message_type":"summary","data_added":1048576,"total_files_processed":42,"snapshot_id":"abcdef1234567890"}`, nil
		}
		return "", nil
	}
	t.Cleanup(func() { backupStateFile, backupLogDir, backupExec = oldState, oldLog, oldExec })
	j := goodBackupJob()
	j.ID, j.DestPath, j.Sources = "job1", filepath.Join(dir, "repo"), []string{"/tank/zdjecia"}
	j.Excludes = []string{"*.tmp"}
	st := runBackupJob(context.Background(), j, "ręcznie")
	if st.Status != "ok" || st.SnapshotID != "abcdef1234567890" || st.FilesTotal != 42 || !strings.Contains(st.Message, "1.0 MB") { t.Errorf("stan: %+v", st) }
	all := strings.Join(calls, "\n")
	for _, want := range []string{" init", " unlock", "backup --json --tag nimbus --exclude *.tmp /tank/zdjecia", "forget --prune --tag nimbus --keep-daily 7"} {
		if !strings.Contains(all, want) { t.Errorf("brak %q w:\n%s", want, all) }
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "backup-job1.log")); !strings.Contains(string(b), "Gotowe: 42 plików") { t.Errorf("log:\n%s", b) }

	// Repozytorium nieosiągalne (inny błąd niż brak repo) → błąd, bez init.
	calls = nil
	backupExec = func(ctx context.Context, env []string, log *os.File, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "Fatal: unable to open repository: wrong password or no key found", errors.New("exit 1")
	}
	st = runBackupJob(context.Background(), j, "harmonogram")
	if st.Status != "error" || !strings.Contains(st.Message, "wrong password") || strings.Contains(strings.Join(calls, "\n"), " init") { t.Errorf("%+v %v", st, calls) }
}

func TestBackupRestoreArgsAndRedaction(t *testing.T) {
	withBackupFS(t)
	if a, err := backupRestoreArgs("abcdef12", "/tank/zdjecia/2024", "/tank/przywrocone"); err != nil || strings.Join(a, " ") != "restore abcdef12 --target /tank/przywrocone --include /tank/zdjecia/2024" { t.Errorf("%v %v", a, err) }
	for _, bad := range [][3]string{{"x;rm", "", "/tank/p"}, {"latest", "", "/"}, {"latest", "", "/etc/x"}, {"latest", "", "/usr"}, {"latest", "wzgledna", "/tank/p"}} {
		if _, err := backupRestoreArgs(bad[0], bad[1], bad[2]); err == nil { t.Errorf("przeszło: %v", bad) }
	}
	j := goodBackupJob()
	j.SecretKey = "SK"
	r := j.redacted()
	if r.Password != "" || r.SecretKey != "" || !r.HasPassword || !r.HasSecretKey { t.Errorf("%+v", r) }
}

func TestStripLegacyAutoSnapCron(t *testing.T) {
	in := "MAILTO=\"\"\n30 2 * * * /usr/bin/rsync -a /a /b\n0 * * * * zfs snapshot tank@auto-202612201718\n0 * * * * zfs snapshot tank@auto-$(date +\n0 * * * * zfs snapshot tank/dane@reczny\n"
	out, removed := stripLegacyAutoSnapCron(in)
	if !removed { t.Fatal("stara linia nie została usunięta") }
	want := "MAILTO=\"\"\n30 2 * * * /usr/bin/rsync -a /a /b\n0 * * * * zfs snapshot tank/dane@reczny\n"
	if out != want { t.Fatalf("got %q\nwant %q", out, want) }
	if _, removed := stripLegacyAutoSnapCron("30 2 * * * backup.sh\n"); removed { t.Fatal("usunięto obcy wpis") }
}

// Zasada dla całej puli (z podzbiorami) musi zrobić migawkę przed zasadą podzbioru,
// a podzbiór nie może wtedy tworzyć drugiej o tej samej nazwie.
func TestZFSAutoTickParentBeforeChild(t *testing.T) {
	dir := t.TempDir()
	oldCfg := zfsAutoConfigFile
	zfsAutoConfigFile = filepath.Join(dir, "zfs-auto.json")
	defer func() { zfsAutoConfigFile = oldCfg }()
	cfg := `{"policies":[{"dataset":"tank/zdjecia","enabled":true,"recursive":true,"hourly":24},{"dataset":"tank","enabled":true,"recursive":true,"hourly":24}]}`
	if err := os.WriteFile(zfsAutoConfigFile, []byte(cfg), 0o600); err != nil { t.Fatal(err) }
	now := time.Date(2026, 12, 20, 15, 42, 0, 0, time.Local)
	oldNow, oldRun, oldNotify := zfsAutoNow, zfsAutoRun, dataProtectNotify
	zfsAutoNow = func() time.Time { return now }
	dataProtectNotify = func(string, string, string) {}
	snaps := map[string]bool{} // pełne nazwy istniejących migawek
	var created []string
	zfsAutoRun = func(name string, args ...string) (string, error) {
		switch args[0] {
		case "list":
			ds := args[len(args)-1]
			var out []string
			for n := range snaps {
				if strings.HasPrefix(n, ds+"@") { out = append(out, n+"\t"+i64s(now.Unix())) }
			}
			return strings.Join(out, "\n"), nil
		case "snapshot":
			full := args[len(args)-1]
			ds, sn, _ := strings.Cut(full, "@")
			targets := []string{ds}
			if args[1] == "-r" && ds == "tank" { targets = append(targets, "tank/zdjecia") }
			for _, d := range targets {
				if snaps[d+"@"+sn] { return "cannot create snapshot '" + d + "@" + sn + "': dataset already exists", errors.New("exit 1") }
			}
			for _, d := range targets { snaps[d+"@"+sn] = true }
			created = append(created, full)
		}
		return "", nil
	}
	defer func() { zfsAutoNow, zfsAutoRun, dataProtectNotify = oldNow, oldRun, oldNotify }()
	zfsAutoTick()
	for ds, st := range zfsAutoState {
		if st.LastError != "" { t.Errorf("%s: %s", ds, st.LastError) }
	}
	if len(created) != 1 || !strings.HasPrefix(created[0], "tank@") {
		t.Fatalf("oczekiwano jednej migawki tank@… z -r, są: %v", created)
	}
}
