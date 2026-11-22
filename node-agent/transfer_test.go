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
