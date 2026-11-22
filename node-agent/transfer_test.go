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
