package api

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeZFSSide struct {
	datasets map[string]bool
	snaps    map[string][]replSnap // zbiór → migawki (od najstarszej)
}

type replWorld struct {
	src, tgt   *fakeZFSSide
	guid       int
	sends      [][]string
	recvs      [][]string
	failPipe   bool
	notes      []string
	srcDestroy []string
}

func (s *fakeZFSSide) list(args []string) (string, error) {
	ds := args[len(args)-1]
	if !s.datasets[ds] {
		return "cannot open '" + ds + "': dataset does not exist", errors.New("exit 1")
	}
	if strings.Contains(strings.Join(args, " "), "snapshot") {
		var b strings.Builder
		for _, sn := range s.snaps[ds] {
			fmt.Fprintf(&b, "%s@%s\t%s\n", ds, sn.Name, sn.GUID)
		}
		return b.String(), nil
	}
	return ds + "\n", nil
}

func (s *fakeZFSSide) destroy(full string) {
	ds, name, _ := strings.Cut(full, "@")
	var keep []replSnap
	for _, sn := range s.snaps[ds] {
		if sn.Name != name {
			keep = append(keep, sn)
		}
	}
	s.snaps[ds] = keep
}

func replTestWorld(t *testing.T) *replWorld {
	t.Helper()
	dir := t.TempDir()
	w := &replWorld{
		src: &fakeZFSSide{datasets: map[string]bool{"tank/dane": true}, snaps: map[string][]replSnap{}},
		tgt: &fakeZFSSide{datasets: map[string]bool{"backup": true}, snaps: map[string][]replSnap{}},
	}
	oldC, oldS, oldNow, oldZ, oldR, oldP, oldN := replConfigFile, replStateFile, replNow, replZFS, replRemoteZFS, replPipe, dataProtectNotify
	t.Cleanup(func() {
		replConfigFile, replStateFile, replNow, replZFS, replRemoteZFS, replPipe, dataProtectNotify = oldC, oldS, oldNow, oldZ, oldR, oldP, oldN
	})
	replConfigFile, replStateFile = filepath.Join(dir, "r.json"), filepath.Join(dir, "rs.json")
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	replNow = func() time.Time { at = at.Add(time.Minute); return at }
	dataProtectNotify = func(title, msg, sev string) { w.notes = append(w.notes, sev+": "+title) }
	replZFS = func(args ...string) (string, error) {
		switch args[0] {
		case "list":
			return w.src.list(args)
		case "snapshot":
			full := args[len(args)-1]
			ds, name, _ := strings.Cut(full, "@")
			w.guid++
			w.src.snaps[ds] = append(w.src.snaps[ds], replSnap{name, fmt.Sprint(w.guid)})
			return "", nil
		case "destroy":
			w.srcDestroy = append(w.srcDestroy, strings.Join(args[1:], " "))
			w.src.destroy(args[len(args)-1])
			return "", nil
		case "send":
			return "incremental\tx\ty\nsize\t1048576\n", nil
		}
		return "", nil
	}
	replRemoteZFS = func(j ReplJob, args ...string) (string, error) {
		switch args[0] {
		case "list":
			return w.tgt.list(args)
		case "destroy":
			w.tgt.destroy(args[len(args)-1])
		}
		return "", nil
	}
	replPipe = func(ctx context.Context, j ReplJob, send, recv []string, onBytes func(int64)) error {
		w.sends, w.recvs = append(w.sends, send), append(w.recvs, recv)
		if w.failPipe {
			return errors.New("odbiór: cannot receive: connection reset")
		}
		onBytes(1048576)
		full := send[len(send)-1]
		ds, name, _ := strings.Cut(full, "@")
		var guid string
		for _, sn := range w.src.snaps[ds] {
			if sn.Name == name {
				guid = sn.GUID
			}
		}
		tgt := recv[len(recv)-1]
		w.tgt.datasets[tgt] = true
		w.tgt.snaps[tgt] = append(w.tgt.snaps[tgt], replSnap{name, guid})
		return nil
	}
	return w
}

func replTestJob() ReplJob {
	return ReplJob{ID: "abc123", Name: "Dane → backup", Enabled: true, Source: "tank/dane", Mode: "ssh", Host: "192.168.1.50", User: "root", Port: 22, Target: "backup/tank-dane", Schedule: "hourly", Time: "00:15", KeepTarget: 2, Notify: true}
}

func TestReplicationFullThenIncrementalAndPrune(t *testing.T) {
	w := replTestWorld(t)
	j := replTestJob()
	if err := runReplication(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	s0, r0 := strings.Join(w.sends[0], " "), strings.Join(w.recvs[0], " ")
	if strings.Contains(s0, "-i") || !strings.HasPrefix(s0, "send -L -c -e tank/dane@nimbus-repl-abc123-") {
		t.Fatalf("pełna wysyłka: %s", s0)
	}
	if r0 != "receive -u -x mountpoint -o readonly=on backup/tank-dane" {
		t.Fatalf("odbiór pełny: %s", r0)
	}
	for i := 0; i < 3; i++ {
		if err := runReplication(context.Background(), j); err != nil {
			t.Fatal(err)
		}
	}
	s1, r1 := strings.Join(w.sends[1], " "), strings.Join(w.recvs[1], " ")
	first := w.tgt.snaps["backup/tank-dane"]
	_ = first
	if !strings.Contains(s1, "-i @nimbus-repl-abc123-") || !strings.HasSuffix(r1, "-F backup/tank-dane") {
		t.Fatalf("przyrostowa: %s | %s", s1, r1)
	}
	if n := len(w.src.snaps["tank/dane"]); n != 2 {
		t.Fatalf("na źródle %d migawek, oczekiwano 2", n)
	}
	if n := len(w.tgt.snaps["backup/tank-dane"]); n != 2 {
		t.Fatalf("na celu %d migawek, oczekiwano 2 (KeepTarget)", n)
	}
	// najnowsze są wspólne
	src, tgt := w.src.snaps["tank/dane"], w.tgt.snaps["backup/tank-dane"]
	if src[1].GUID != tgt[1].GUID {
		t.Fatal("najnowsza migawka różna na źródle i celu")
	}
}

func TestReplicationNoCommonSnapshotAndFailureCleanup(t *testing.T) {
	w := replTestWorld(t)
	j := replTestJob()
	w.tgt.datasets["backup/tank-dane"] = true
	w.tgt.snaps["backup/tank-dane"] = []replSnap{{"nimbus-repl-abc123-obca", "999"}}
	err := runReplication(context.Background(), j)
	if err == nil || !strings.Contains(err.Error(), "nie ma wspólnej migawki") || len(w.src.snaps["tank/dane"]) != 0 || len(w.sends) != 0 {
		t.Fatalf("brak wspólnej: %v, migawki źródła %v", err, w.src.snaps)
	}
	delete(w.tgt.datasets, "backup/tank-dane")
	w.failPipe = true
	if err := runReplication(context.Background(), j); err == nil || len(w.src.snaps["tank/dane"]) != 0 {
		t.Fatalf("błąd wysyłki powinien usunąć nową migawkę: %v %v", err, w.src.snaps)
	}
}

func TestReplicationNotifiesFailureAndRecovery(t *testing.T) {
	w := replTestWorld(t)
	j := replTestJob()
	wait := func() {
		for i := 0; i < 300; i++ {
			replMu.Lock()
			_, busy := replCancel[j.ID]
			replMu.Unlock()
			if !busy {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	w.failPipe = true
	startReplication(j, "ręcznie")
	wait()
	st := readReplStates()[j.ID]
	if st.Status != "error" || !strings.Contains(st.Message, "connection reset") {
		t.Fatalf("stan: %+v", st)
	}
	w.failPipe = false
	startReplication(j, "ręcznie")
	wait()
	st = readReplStates()[j.ID]
	if st.Status != "ok" || !st.Full || !strings.Contains(st.Message, "pełna kopia") {
		t.Fatalf("stan po sukcesie: %+v", st)
	}
	if len(w.notes) != 2 || w.notes[0] != "crit: Replikacja „Dane → backup” nieudana" || w.notes[1] != "info: Replikacja „Dane → backup” znów działa" {
		t.Fatalf("powiadomienia: %v", w.notes)
	}
}

func TestReplicationRecursive(t *testing.T) {
	w := replTestWorld(t)
	j := replTestJob()
	j.Recursive = true
	runReplication(context.Background(), j)
	runReplication(context.Background(), j)
	if s := strings.Join(w.sends[1], " "); !strings.Contains(s, "-R -i @") {
		t.Fatalf("rekurencyjna: %s", s)
	}
	if r := strings.Join(w.recvs[1], " "); strings.Contains(r, "-F") {
		t.Fatalf("przy -R bez -F (usunąłby starsze migawki celu): %s", r)
	}
}

func TestReplicationValidationAndSchedule(t *testing.T) {
	base := replTestJob()
	for name, mod := range map[string]func(*ReplJob){
		"cel = pula":       func(j *ReplJob) { j.Target = "backup" },
		"cel w źródle":     func(j *ReplJob) { j.Mode, j.Target = "local", "tank/dane/kopia" },
		"źródło w celu":    func(j *ReplJob) { j.Mode, j.Target = "local", "tank" },
		"zły host":         func(j *ReplJob) { j.Host = "a;rm -rf /" },
		"zły użytkownik":   func(j *ReplJob) { j.User = "root$(id)" },
		"zła nazwa zbioru": func(j *ReplJob) { j.Source = "tank/da ne" },
		"migawka jako cel": func(j *ReplJob) { j.Target = "backup/x@y" },
		"bez nazwy":        func(j *ReplJob) { j.Name = " " },
		"zły harmonogram":  func(j *ReplJob) { j.Schedule = "yearly" },
	} {
		j := base
		mod(&j)
		if err := validateReplJob(&j, nil); err == nil {
			t.Errorf("%s: przeszło", name)
		}
	}
	j := base
	j.Mode, j.Target = "local", "usb/tank-dane"
	if err := validateReplJob(&j, nil); err != nil || j.Host != "" {
		t.Fatalf("lokalna: %v", err)
	}
	if err := validateReplJob(&base, []ReplJob{{ID: "other1", Name: "Inne", Mode: "ssh", Host: "192.168.1.50", Target: "backup/tank-dane"}}); err == nil {
		t.Error("dwa zadania do tego samego celu")
	}
	now := time.Date(2026, 12, 20, 10, 7, 0, 0, time.Local)
	if s := replSlot(base, now); !s.Equal(time.Date(2026, 12, 20, 9, 15, 0, 0, time.Local)) {
		t.Fatalf("slot godzinowy: %v", s)
	}
	if s := replSlot(base, now.Add(10*time.Minute)); !s.Equal(time.Date(2026, 12, 20, 10, 15, 0, 0, time.Local)) {
		t.Fatalf("slot godzinowy 2: %v", s)
	}
}
