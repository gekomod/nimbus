package main

import (
	"os"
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
