package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Replikacja ZFS: migawka zbioru → zfs send (przyrostowo od ostatniej wspólnej
// migawki) → ssh drugi-serwer zfs receive (albo lokalnie na inną pulę).
// Kopia na celu jest tylko do odczytu i nie nadpisuje punktów montowania.

type ReplJob struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Source     string `json:"source"`
	Recursive  bool   `json:"recursive"`
	Mode       string `json:"mode"` // ssh | local
	Host       string `json:"host"`
	User       string `json:"user"`
	Port       int    `json:"port"`
	Target     string `json:"target"`
	Schedule   string `json:"schedule"` // hourly | daily | weekly | manual
	Time       string `json:"time"`     // HH:MM (hourly: liczą się minuty)
	Weekday    int    `json:"weekday"`
	KeepTarget int    `json:"keep_target"` // ile migawek replikacji trzymać na celu
	LimitMBs   int    `json:"limit_mbs"`   // 0 = bez limitu
	Notify     bool   `json:"notify"`
}

type ReplState struct {
	Status        string    `json:"status"` // "" | running | ok | error | cancelled
	Message       string    `json:"message"`
	Started       time.Time `json:"started"`
	Finished      time.Time `json:"finished"`
	LastOK        time.Time `json:"last_ok"`
	LastScheduled time.Time `json:"last_scheduled"`
	LastSnap      string    `json:"last_snap"`
	Bytes         int64     `json:"bytes"`
	Total         int64     `json:"total"`
	Full          bool      `json:"full"` // pierwsza (pełna) wysyłka
	Failures      int       `json:"failures"`
}

var (
	replConfigFile = "/etc/nas-panel/replication.json"
	replStateFile  = "/var/lib/nimbus/replication-state.json"
	replNow        = time.Now
	replZFS        = func(args ...string) (string, error) { return runCmd("zfs", args...) }
	replRemoteZFS  = func(j ReplJob, args ...string) (string, error) {
		if j.Mode == "local" {
			return runCmd("zfs", args...)
		}
		return runCmd("ssh", replSSHArgs(j, "zfs "+strings.Join(args, " "))...)
	}
	replPipe   = replPipeExec
	replMu     sync.Mutex
	replCancel = map[string]context.CancelFunc{}
	replIDRe   = regexp.MustCompile(`^[a-z0-9]{6,16}$`)
	replHostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$`)
	replUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	replSizeRe = regexp.MustCompile(`(?m)^size\s+(\d+)`)
)

const replSnapPrefix = "nimbus-repl-"

func replSSHArgs(j ReplJob, remote string) []string {
	port := j.Port
	if port == 0 {
		port = 22
	}
	return []string{"-i", backupKeyFile, "-p", strconv.Itoa(port), "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new",
		"-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=60", j.User + "@" + j.Host, "PATH=$PATH:/usr/sbin:/sbin " + remote}
}

func readReplJobs() []ReplJob {
	var c struct {
		Jobs []ReplJob `json:"jobs"`
	}
	if b, err := os.ReadFile(replConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Jobs == nil {
		c.Jobs = []ReplJob{}
	}
	return c.Jobs
}

func writeReplJobs(jobs []ReplJob) error {
	return writeJSONFile(replConfigFile, map[string]any{"jobs": jobs}, 0o600)
}

func readReplStates() map[string]ReplState {
	st := map[string]ReplState{}
	if b, err := os.ReadFile(replStateFile); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

var replStateMu sync.Mutex

func updateReplState(id string, f func(*ReplState)) ReplState {
	replStateMu.Lock()
	defer replStateMu.Unlock()
	st := readReplStates()
	s := st[id]
	f(&s)
	st[id] = s
	_ = writeJSONFile(replStateFile, st, 0o644)
	return s
}

func validateReplJob(j *ReplJob, jobs []ReplJob) error {
	j.Name = strings.TrimSpace(j.Name)
	j.Host = strings.TrimSpace(j.Host)
	j.Target = strings.Trim(strings.TrimSpace(j.Target), "/")
	j.Source = strings.Trim(strings.TrimSpace(j.Source), "/")
	if j.Name == "" || len([]rune(j.Name)) > 60 {
		return errors.New("podaj nazwę (do 60 znaków)")
	}
	if !zfsDatasetRE.MatchString(j.Source) || strings.Contains(j.Source, "@") {
		return errors.New("nieprawidłowy zbiór źródłowy")
	}
	if !zfsDatasetRE.MatchString(j.Target) || !strings.Contains(j.Target, "/") || strings.Contains(j.Target, "@") {
		return errors.New("cel musi być zbiorem wewnątrz puli, np. backup/" + strings.ReplaceAll(j.Source, "/", "-"))
	}
	switch j.Mode {
	case "local":
		if j.Target == j.Source || strings.HasPrefix(j.Target+"/", j.Source+"/") || strings.HasPrefix(j.Source+"/", j.Target+"/") {
			return errors.New("cel nie może być źródłem ani leżeć w nim (i odwrotnie)")
		}
		j.Host, j.User, j.Port = "", "", 0
	case "ssh":
		if !replHostRe.MatchString(j.Host) {
			return errors.New("nieprawidłowy adres serwera")
		}
		if j.User == "" {
			j.User = "root"
		}
		if !replUserRe.MatchString(j.User) {
			return errors.New("nieprawidłowy użytkownik")
		}
		if j.Port == 0 {
			j.Port = 22
		}
		if j.Port < 1 || j.Port > 65535 {
			return errors.New("nieprawidłowy port")
		}
	default:
		return errors.New("wybierz: inny serwer albo lokalna pula")
	}
	switch j.Schedule {
	case "hourly", "daily", "weekly", "manual":
	default:
		return errors.New("nieprawidłowy harmonogram")
	}
	if j.Schedule != "manual" && !powerTimeRe.MatchString(j.Time) {
		return errors.New("godzina w formacie GG:MM")
	}
	if j.Weekday < 0 || j.Weekday > 6 {
		return errors.New("nieprawidłowy dzień tygodnia")
	}
	if j.KeepTarget == 0 {
		j.KeepTarget = 14
	}
	if j.KeepTarget < 1 || j.KeepTarget > 1000 {
		return errors.New("liczba przechowywanych migawek: 1–1000")
	}
	if j.LimitMBs < 0 || j.LimitMBs > 10000 {
		return errors.New("limit prędkości: 0–10000 MB/s")
	}
	for _, o := range jobs {
		if o.ID != j.ID && o.Target == j.Target && o.Host == j.Host && o.Mode == j.Mode {
			return fmt.Errorf("zadanie „%s” już zapisuje do tego celu", o.Name)
		}
	}
	return nil
}

type replSnap struct{ Name, GUID string }

// replSnaps: migawki tego zadania (od najstarszej), tylko z samego zbioru.
func replParseSnaps(out, dataset, jobID string) []replSnap {
	var res []replSnap
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 2 {
			continue
		}
		ds, snap, ok := strings.Cut(f[0], "@")
		if !ok || ds != dataset || !strings.HasPrefix(snap, replSnapPrefix+jobID+"-") {
			continue
		}
		res = append(res, replSnap{snap, f[1]})
	}
	return res
}

func replSnapArgs(ds string) []string {
	return []string{"list", "-H", "-p", "-t", "snapshot", "-o", "name,guid", "-s", "createtxg", "-d", "1", ds}
}

// rateCounter liczy bajty i ewentualnie ogranicza prędkość.
type rateCounter struct {
	r       io.Reader
	n       int64
	limit   int64 // B/s
	start   time.Time
	onBytes func(int64)
	last    time.Time
}

func (c *rateCounter) Read(p []byte) (int, error) {
	if c.limit > 0 && int64(len(p)) > c.limit/4 {
		p = p[:c.limit/4+1]
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.limit > 0 {
		if want := time.Duration(float64(c.n) / float64(c.limit) * float64(time.Second)); time.Since(c.start) < want {
			time.Sleep(want - time.Since(c.start))
		}
	}
	if time.Since(c.last) > time.Second || err != nil {
		c.last = time.Now()
		c.onBytes(c.n)
	}
	return n, err
}

func replPipeExec(ctx context.Context, j ReplJob, send, recv []string, onBytes func(int64)) error {
	sendCmd := exec.CommandContext(ctx, "zfs", send...)
	var recvCmd *exec.Cmd
	if j.Mode == "local" {
		recvCmd = exec.CommandContext(ctx, "zfs", recv...)
	} else {
		recvCmd = exec.CommandContext(ctx, "ssh", replSSHArgs(j, "zfs "+strings.Join(recv, " "))...)
	}
	var sendErr, recvOut bytes.Buffer
	sendCmd.Stderr = &sendErr
	recvCmd.Stdout, recvCmd.Stderr = &recvOut, &recvOut
	out, err := sendCmd.StdoutPipe()
	if err != nil {
		return err
	}
	in, err := recvCmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := recvCmd.Start(); err != nil {
		return err
	}
	if err := sendCmd.Start(); err != nil {
		in.Close()
		recvCmd.Wait()
		return err
	}
	rc := &rateCounter{r: out, limit: int64(j.LimitMBs) << 20, start: time.Now(), onBytes: onBytes}
	_, copyErr := io.Copy(in, rc)
	in.Close()
	if copyErr != nil && sendCmd.Process != nil {
		sendCmd.Process.Kill()
	}
	sErr := sendCmd.Wait()
	rErr := recvCmd.Wait()
	switch {
	case ctx.Err() != nil:
		return errors.New("przerwano")
	case rErr != nil:
		return fmt.Errorf("odbiór: %s", lastLines(recvOut.String()+" "+rErr.Error(), 3))
	case sErr != nil:
		return fmt.Errorf("wysyłanie: %s", lastLines(sendErr.String()+" "+sErr.Error(), 3))
	}
	return nil
}

func replNotExists(out string) bool {
	return strings.Contains(out, "does not exist") || strings.Contains(out, "dataset does not exist")
}

// runReplication wykonuje jedno przebieg zadania.
func runReplication(ctx context.Context, j ReplJob) error {
	now := replNow()
	r := ""
	if j.Recursive {
		r = "-r"
	}
	withR := func(args ...string) []string {
		if r == "" {
			return args
		}
		return append([]string{args[0], r}, args[1:]...)
	}
	if out, err := replZFS("list", "-H", "-o", "name", j.Source); err != nil {
		return fmt.Errorf("zbiór źródłowy %s: %s", j.Source, lastLines(out, 1))
	}
	// cel: istnieje? jakie ma migawki?
	tgtOut, tgtErr := replRemoteZFS(j, replSnapArgs(j.Target)...)
	targetExists := tgtErr == nil
	if tgtErr != nil && !replNotExists(tgtOut) {
		return fmt.Errorf("serwer docelowy: %s", lastLines(dockerCommandError(tgtOut, tgtErr), 2))
	}
	snapName := replSnapPrefix + j.ID + "-" + now.UTC().Format("20060102-150405")
	full := j.Source + "@" + snapName
	if out, err := replZFS(withR("snapshot", full)...); err != nil {
		return fmt.Errorf("migawka: %s", lastLines(dockerCommandError(out, err), 2))
	}
	cleanup := func() { replZFS(withR("destroy", full)...) }
	srcOut, _ := replZFS(replSnapArgs(j.Source)...)
	srcSnaps := replParseSnaps(srcOut, j.Source, j.ID)
	base := ""
	if targetExists {
		tgt := map[string]bool{}
		for _, s := range replParseSnaps(tgtOut, j.Target, j.ID) {
			tgt[s.GUID] = true
		}
		for i := len(srcSnaps) - 1; i >= 0; i-- {
			if srcSnaps[i].Name != snapName && tgt[srcSnaps[i].GUID] {
				base = srcSnaps[i].Name
				break
			}
		}
		if base == "" {
			cleanup()
			return fmt.Errorf("zbiór %s na celu już istnieje, ale nie ma wspólnej migawki ze źródłem — wybierz inny cel albo usuń ten zbiór na serwerze docelowym, żeby wysłać wszystko od nowa", j.Target)
		}
	}
	// zaszyfrowany zbiór idzie w postaci zaszyfrowanej (-w): cel nie potrzebuje i nie zna hasła
	send := []string{"send", "-L", "-c", "-e"}
	if enc, err := replZFS("get", "-H", "-o", "value", "encryption", j.Source); err == nil {
		if v := strings.TrimSpace(enc); v != "" && v != "off" && v != "-" {
			send = []string{"send", "-w"}
		}
	}
	if j.Recursive {
		send = append(send, "-R")
	}
	if base != "" {
		send = append(send, "-i", "@"+base)
	}
	send = append(send, full)
	var total int64
	if est, err := replZFS(append([]string{"send", "-n", "-v", "-P"}, send[1:]...)...); err == nil {
		if m := replSizeRe.FindStringSubmatch(est); m != nil {
			total, _ = strconv.ParseInt(m[1], 10, 64)
		}
	}
	updateReplState(j.ID, func(s *ReplState) { s.Total, s.Bytes, s.Full = total, 0, base == "" })
	recv := []string{"receive", "-u", "-x", "mountpoint", "-o", "readonly=on"}
	if base != "" && !j.Recursive {
		recv = append(recv, "-F") // cofnięcie drobnych zmian na celu (np. atime)
	}
	recv = append(recv, j.Target)
	if err := replPipe(ctx, j, send, recv, func(n int64) { updateReplState(j.ID, func(s *ReplState) { s.Bytes = n }) }); err != nil {
		cleanup()
		return err
	}
	updateReplState(j.ID, func(s *ReplState) { s.LastSnap = snapName })
	// porządki: na źródle zostają 2 ostatnie migawki zadania, na celu KeepTarget
	if srcOut, err := replZFS(replSnapArgs(j.Source)...); err == nil {
		s := replParseSnaps(srcOut, j.Source, j.ID)
		for i := 0; i < len(s)-2; i++ {
			replZFS(withR("destroy", j.Source+"@"+s[i].Name)...)
		}
	}
	if tOut, err := replRemoteZFS(j, replSnapArgs(j.Target)...); err == nil {
		s := replParseSnaps(tOut, j.Target, j.ID)
		for i := 0; i < len(s)-j.KeepTarget && i < len(s)-1; i++ {
			replRemoteZFS(j, withR("destroy", j.Target+"@"+s[i].Name)...)
		}
	}
	return nil
}

func startReplication(j ReplJob, trigger string) bool {
	replMu.Lock()
	if _, busy := replCancel[j.ID]; busy {
		replMu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	replCancel[j.ID] = cancel
	replMu.Unlock()
	updateReplState(j.ID, func(s *ReplState) {
		s.Status, s.Message, s.Started, s.Bytes, s.Total = "running", trigger, replNow(), 0, 0
	})
	go func() {
		defer func() { replMu.Lock(); delete(replCancel, j.ID); replMu.Unlock(); cancel() }()
		err := runReplication(ctx, j)
		st := updateReplState(j.ID, func(s *ReplState) {
			s.Finished = replNow()
			switch {
			case err == nil:
				s.Status, s.LastOK = "ok", s.Finished
				s.Message = fmt.Sprintf("Wysłano %s", plBytes(float64(s.Bytes)))
				if s.Full {
					s.Message += " (pełna kopia)"
				}
			case ctx.Err() != nil:
				s.Status, s.Message = "cancelled", "Przerwano"
			default:
				s.Status, s.Message = "error", err.Error()
			}
		})
		if !j.Notify || st.Status == "cancelled" {
			if st.Status == "ok" {
				updateReplState(j.ID, func(s *ReplState) { s.Failures = 0 })
			}
			return
		}
		if st.Status == "error" {
			updateReplState(j.ID, func(s *ReplState) { s.Failures++ })
			dataProtectNotify("Replikacja „"+j.Name+"” nieudana", st.Message, "crit")
		} else if st.Status == "ok" && st.Failures > 0 {
			updateReplState(j.ID, func(s *ReplState) { s.Failures = 0 })
			dataProtectNotify("Replikacja „"+j.Name+"” znów działa", st.Message, "info")
		}
	}()
	return true
}

func replSlot(j ReplJob, now time.Time) time.Time {
	if j.Schedule == "hourly" {
		m, _ := strconv.Atoi(j.Time[3:])
		slot := now.Truncate(time.Hour).Add(time.Duration(m) * time.Minute)
		if slot.After(now) {
			slot = slot.Add(-time.Hour)
		}
		return slot
	}
	_, slot := backupDue(BackupJob{Enabled: true, Schedule: j.Schedule, Time: j.Time, Weekday: j.Weekday}, BackupState{}, now)
	return slot
}

func replicationTick() {
	now := replNow()
	states := readReplStates()
	for _, j := range readReplJobs() {
		if !j.Enabled || j.Schedule == "manual" || !powerTimeRe.MatchString(j.Time) {
			continue
		}
		st := states[j.ID]
		if st.Status == "running" {
			replMu.Lock()
			_, live := replCancel[j.ID]
			replMu.Unlock()
			if !live {
				updateReplState(j.ID, func(s *ReplState) { s.Status, s.Message = "error", "Przerwane przez restart panelu" })
			}
		}
		slot := replSlot(j, now)
		if !slot.After(st.LastScheduled) {
			continue
		}
		if st.LastScheduled.IsZero() && now.Sub(slot) > 2*time.Hour {
			updateReplState(j.ID, func(s *ReplState) { s.LastScheduled = slot })
			continue
		}
		if startReplication(j, "harmonogram") {
			updateReplState(j.ID, func(s *ReplState) { s.LastScheduled = slot })
		}
	}
}

// /api/replication, /api/replication/test, /api/replication/<id>[/run|/cancel]
func (s *Server) handleReplication(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/replication"), "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			states := readReplStates()
			replMu.Lock()
			for id, st := range states {
				if _, live := replCancel[id]; st.Status == "running" && !live {
					st.Status, st.Message = "error", "Przerwane przez restart panelu"
					states[id] = st
				}
			}
			replMu.Unlock()
			datasets := []string{}
			if out, err := replZFS("list", "-H", "-o", "name", "-t", "filesystem"); err == nil {
				for _, l := range strings.Fields(out) {
					datasets = append(datasets, l)
				}
			}
			pub, _ := os.ReadFile(backupKeyFile + ".pub")
			jsonOK(w, map[string]any{"jobs": readReplJobs(), "states": states, "datasets": datasets, "public_key": strings.TrimSpace(string(pub))})
		case http.MethodPost:
			var j ReplJob
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&j) != nil {
				jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
				return
			}
			replMu.Lock()
			defer replMu.Unlock()
			jobs := readReplJobs()
			if j.ID == "" {
				b := make([]byte, 4)
				rand.Read(b)
				j.ID = hex.EncodeToString(b)
			} else if !replIDRe.MatchString(j.ID) {
				jsonErr(w, "nieprawidłowe zadanie", http.StatusBadRequest)
				return
			}
			if err := validateReplJob(&j, jobs); err != nil {
				jsonErr(w, err.Error(), http.StatusBadRequest)
				return
			}
			if _, err := replZFS("list", "-H", "-o", "name", j.Source); err != nil {
				jsonErr(w, "nie ma zbioru "+j.Source, http.StatusBadRequest)
				return
			}
			found := false
			for i := range jobs {
				if jobs[i].ID == j.ID {
					if _, busy := replCancel[j.ID]; busy && (jobs[i].Source != j.Source || jobs[i].Target != j.Target) {
						jsonErr(w, "replikacja trwa — nie można teraz zmienić źródła ani celu", http.StatusConflict)
						return
					}
					jobs[i], found = j, true
				}
			}
			if !found {
				jobs = append(jobs, j)
			}
			if err := writeReplJobs(jobs); err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			jsonOK(w, map[string]any{"status": "ok", "job": j})
		default:
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	if rest == "test" {
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var j ReplJob
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&j)
		j.Name, j.Source, j.Target, j.Schedule = "test", "x/y", "x/z", "manual"
		if err := validateReplJob(&j, nil); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		if j.Mode == "ssh" {
			if _, err := os.Stat(backupKeyFile); err != nil {
				jsonErr(w, "najpierw wygeneruj klucz SSH i dodaj go na serwerze docelowym", http.StatusBadRequest)
				return
			}
		}
		out, err := replRemoteZFS(j, "list", "-H", "-p", "-o", "name,avail", "-t", "filesystem", "-d", "1")
		if err != nil {
			msg := lastLines(dockerCommandError(out, err), 2)
			switch {
			case strings.Contains(out, "Permission denied"):
				msg = "serwer odrzucił klucz SSH — dodaj klucz publiczny panelu do ~/.ssh/authorized_keys użytkownika " + j.User + " na serwerze docelowym"
			case strings.Contains(out, "command not found") || strings.Contains(out, "zfs: not found"):
				msg = "na serwerze docelowym nie ma ZFS (zainstaluj zfsutils-linux)"
			case strings.Contains(out, "Could not resolve") || strings.Contains(out, "timed out") || strings.Contains(out, "Connection refused") || strings.Contains(out, "No route"):
				msg = "nie można połączyć się z " + j.Host + ": " + msg
			}
			jsonErr(w, msg, http.StatusBadGateway)
			return
		}
		type ds struct {
			Name  string `json:"name"`
			Avail int64  `json:"avail"`
		}
		list := []ds{}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(l, "\t")
			if len(f) == 2 {
				a, _ := strconv.ParseInt(f[1], 10, 64)
				list = append(list, ds{f[0], a})
			}
		}
		sort.Slice(list, func(a, b int) bool { return list[a].Name < list[b].Name })
		jsonOK(w, map[string]any{"datasets": list})
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	if !replIDRe.MatchString(id) {
		jsonErr(w, "not found", http.StatusNotFound)
		return
	}
	var job *ReplJob
	jobs := readReplJobs()
	for i := range jobs {
		if jobs[i].ID == id {
			job = &jobs[i]
		}
	}
	if job == nil {
		jsonErr(w, "nie ma takiego zadania", http.StatusNotFound)
		return
	}
	switch {
	case action == "run" && r.Method == http.MethodPost:
		if !startReplication(*job, "ręcznie") {
			jsonErr(w, "replikacja już trwa", http.StatusConflict)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	case action == "cancel" && r.Method == http.MethodPost:
		replMu.Lock()
		c, ok := replCancel[id]
		replMu.Unlock()
		if ok {
			c()
		}
		jsonOK(w, map[string]string{"status": "ok"})
	case action == "" && r.Method == http.MethodDelete:
		replMu.Lock()
		defer replMu.Unlock()
		if _, busy := replCancel[id]; busy {
			jsonErr(w, "replikacja trwa — najpierw ją przerwij", http.StatusConflict)
			return
		}
		var keep []ReplJob
		for _, j := range jobs {
			if j.ID != id {
				keep = append(keep, j)
			}
		}
		if keep == nil {
			keep = []ReplJob{}
		}
		if err := writeReplJobs(keep); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// migawki zadania na źródle zajmowałyby miejsce — usuń; kopia na celu zostaje
		if out, err := replZFS(replSnapArgs(job.Source)...); err == nil {
			for _, sn := range replParseSnaps(out, job.Source, id) {
				args := []string{"destroy"}
				if job.Recursive {
					args = append(args, "-r")
				}
				replZFS(append(args, job.Source+"@"+sn.Name)...)
			}
		}
		replStateMu.Lock()
		st := readReplStates()
		delete(st, id)
		_ = writeJSONFile(replStateFile, st, 0o644)
		replStateMu.Unlock()
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
