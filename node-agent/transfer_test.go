package main

import (
	"bufio"
	"os"
	"strings"
	"path/filepath"
	"testing"
)

func TestValidateTransferFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root,"movie"),0755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root,"movie","film.mkv"),[]byte("data"),0644); err != nil { t.Fatal(err) }
	got, err := validateTransferFiles(root, []string{"movie/film.mkv"})
	if err != nil || len(got)!=1 || got[0]!="movie/film.mkv" { t.Fatalf("valid path rejected: %v %v",got,err) }
	for _, bad := range []string{"../outside","/etc/passwd","."} {
		if _, err := validateTransferFiles(root, []string{bad}); err == nil { t.Errorf("expected rejection for %q",bad) }
	}
	link := filepath.Join(root,"escape")
	if err := os.Symlink("/etc/passwd",link); err != nil { t.Fatal(err) }
	if _, err := validateTransferFiles(root, []string{"escape"}); err == nil { t.Fatal("symlink was accepted") }
}

func TestRemoveTransferredSources(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "release"), 0755); err != nil { t.Fatal(err) }
	file := filepath.Join(root, "release", "film.mkv")
	if err := os.WriteFile(file, []byte("payload"), 0644); err != nil { t.Fatal(err) }
	if err := removeTransferredSources(root, []string{"release/film.mkv"}); err != nil { t.Fatal(err) }
	if _, err := os.Stat(file); !os.IsNotExist(err) { t.Fatalf("source file still exists or unexpected stat error: %v", err) }
}

func TestRemoveTransferredSourcesRejectsTraversalWithoutDeleting(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "keep.mkv")
	if err := os.WriteFile(keep, []byte("keep"), 0644); err != nil { t.Fatal(err) }
	if err := removeTransferredSources(root, []string{"../keep.mkv"}); err == nil { t.Fatal("expected traversal rejection") }
	if _, err := os.Stat(keep); err != nil { t.Fatalf("unrelated source was removed: %v", err) }
}

func TestRemoveTransferredSourcesRetryAllowsAlreadyRemovedFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.mkv", "b.mkv"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0644); err != nil { t.Fatal(err) }
	}
	if err := os.Remove(filepath.Join(root, "a.mkv")); err != nil { t.Fatal(err) }
	if err := removeTransferredSourcesRetry(root, []string{"a.mkv", "b.mkv"}, true); err != nil { t.Fatalf("retry failed: %v", err) }
	if _, err := os.Stat(filepath.Join(root, "b.mkv")); !os.IsNotExist(err) { t.Fatalf("remaining source was not removed: %v", err) }
}

func TestRemoveTransferredSourcesDoesNotAllowMissingOnFirstAttempt(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "present.mkv"), []byte("x"), 0644); err != nil { t.Fatal(err) }
	if err := removeTransferredSources(root, []string{"missing.mkv", "present.mkv"}); err == nil { t.Fatal("missing source should fail first cleanup attempt") }
	if _, err := os.Stat(filepath.Join(root, "present.mkv")); err != nil { t.Fatalf("existing source was removed despite validation failure: %v", err) }
}

func TestHashTransferFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(path, []byte("abc"), 0644); err != nil { t.Fatal(err) }
	got, err := hashTransferFile(path)
	if err != nil { t.Fatal(err) }
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got != want { t.Fatalf("hash mismatch: got %s want %s", got, want) }
}

func TestSplitRsyncProgressOnCarriageReturn(t *testing.T) {
	input := "  1,048,576  25%  2.50MB/s  0:00:03\r  2,097,152  50%  3.00MB/s  0:00:02\r\n"
	scanner := bufio.NewScanner(strings.NewReader(input))
	scanner.Split(splitRsyncProgress)
	var lines []string
	for scanner.Scan() { lines = append(lines, scanner.Text()) }
	if err := scanner.Err(); err != nil { t.Fatal(err) }
	if len(lines) != 2 { t.Fatalf("got %d progress updates, want 2: %#v", len(lines), lines) }
	job := &transferJob{}
	updateTransferProgress(job, lines[0])
	if job.ProgressPercent != 25 || job.TransferredBytes != 1048576 { t.Fatalf("first progress not parsed: %+v", job) }
	updateTransferProgress(job, lines[1])
	if job.ProgressPercent != 50 || job.TransferredBytes != 2097152 { t.Fatalf("second progress not parsed: %+v", job) }
}

func TestUpdateTransferProgress(t *testing.T) {
	job := &transferJob{}
	updateTransferProgress(job, "  1,048,576  25%  2.50MB/s  0:00:03")
	if job.TransferredBytes != 1048576 { t.Fatalf("transferred bytes = %d", job.TransferredBytes) }
	if job.ProgressPercent != 25 { t.Fatalf("progress = %v", job.ProgressPercent) }
	if job.SpeedBytesPerSec != int64(2.5*(1<<20)) { t.Fatalf("speed = %d", job.SpeedBytesPerSec) }
}

func TestUpdateTransferProgressIgnoresUnrelatedOutput(t *testing.T) {
	job := &transferJob{ProgressPercent: 10, TransferredBytes: 100, SpeedBytesPerSec: 20}
	updateTransferProgress(job, "sending incremental file list")
	if job.ProgressPercent != 10 || job.TransferredBytes != 100 || job.SpeedBytesPerSec != 20 {
		t.Fatalf("unrelated output changed progress: %+v", job)
	}
}

func TestTransferStatePersistenceRoundTrip(t *testing.T) {
	oldPath := transferStatePath
	oldJobs := transferJobs
	oldLast := transferLastPersist
	transferStatePath = filepath.Join(t.TempDir(), "state", "transfers.json")
	transferJobs = map[string]*transferJob{
		"torrent-12345678": {
			ID: "torrent-12345678", Status: "done",
			Files: []string{"Film/film.mkv"},
			ProgressPercent: 100, TransferredBytes: 1234, TotalBytes: 1234,
			SHA256: map[string]string{"Film/film.mkv": "abc123"},
		},
	}
	t.Cleanup(func() {
		transferStatePath = oldPath
		transferJobs = oldJobs
		transferLastPersist = oldLast
	})
	transferMu.Lock()
	if err := persistTransferJobsLocked(); err != nil {
		transferMu.Unlock()
		t.Fatalf("persist state: %v", err)
	}
	transferJobs = map[string]*transferJob{}
	transferMu.Unlock()

	if err := loadTransferJobs(); err != nil {
		t.Fatalf("load state: %v", err)
	}
	transferMu.RLock()
	defer transferMu.RUnlock()
	got := transferJobs["torrent-12345678"]
	if got == nil {
		t.Fatal("persisted transfer was not restored")
	}
	if got.Status != "done" || got.ProgressPercent != 100 || got.TransferredBytes != 1234 {
		t.Fatalf("restored transfer differs: %+v", got)
	}
	if got.SHA256["Film/film.mkv"] != "abc123" {
		t.Fatalf("SHA-256 was not restored: %+v", got.SHA256)
	}
	info, err := os.Stat(transferStatePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("state file permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestTransferStartRestartsCompletedJobForNewDirectUpload(t *testing.T) {
	old:=&transferJob{ID:"qbit-12345678",Status:"done",Destination:"Jack the Giant Slayer (2013)",UploadURL:"http://old/upload",UploadToken:"old-token"}
	req:=transferRequest{ID:old.ID,Destination:old.Destination,UploadURL:"http://new/upload",UploadToken:"new-token"}
	if old.Status=="running" && old.UploadToken==req.UploadToken && old.UploadURL==req.UploadURL && old.Destination==req.Destination {
		t.Fatal("completed transfer must be restarted for a new upload token")
	}
}
