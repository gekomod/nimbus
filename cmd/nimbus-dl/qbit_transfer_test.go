package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQbitSourceRelative(t *testing.T) {
	root:=t.TempDir()
	dir:=filepath.Join(root,"Release")
	if err:=os.MkdirAll(dir,0755); err!=nil {t.Fatal(err)}
	file:=filepath.Join(dir,"Film.mkv")
	if err:=os.WriteFile(file,[]byte("movie"),0644); err!=nil {t.Fatal(err)}
	got,err:=qbitSourceRelative(root,dir,"Film.mkv")
	if err!=nil {t.Fatal(err)}
	if got!="Release/Film.mkv" {t.Fatalf("got %q",got)}
}
func TestQbitSourceRelativeRejectsTraversal(t *testing.T) {
	root:=t.TempDir()
	outside:=t.TempDir()
	file:=filepath.Join(outside,"escape.mkv")
	if err:=os.WriteFile(file,[]byte("x"),0644); err!=nil {t.Fatal(err)}
	if _,err:=qbitSourceRelative(root,root,"../escape.mkv"); err==nil {t.Fatal("expected traversal rejection")}
}
func TestQbitSourceRelativeRejectsSymlink(t *testing.T) {
	root:=t.TempDir()
	outside:=filepath.Join(t.TempDir(),"outside.mkv")
	if err:=os.WriteFile(outside,[]byte("x"),0644); err!=nil {t.Fatal(err)}
	link:=filepath.Join(root,"link.mkv")
	if err:=os.Symlink(outside,link); err!=nil {t.Skipf("symlink unavailable: %v",err)}
	if _,err:=qbitSourceRelative(root,root,"link.mkv"); err==nil {t.Fatal("expected symlink rejection")}
}

func TestFindRadarrImportedPathRequiresSourceInsideStaging(t *testing.T) {
	records := []struct {
		EventType string `json:"eventType"`
		Data map[string]string `json:"data"`
	}{
		{EventType:"movieFileImported", Data:map[string]string{"droppedPath":"/srv/staging-other/job/file.mkv","importedPath":"/movies/file.mkv"}},
		{EventType:"downloadFolderImported", Data:map[string]string{"droppedPath":"/srv/staging/job","importedPath":"/movies/Film (2026)/Film.mkv"}},
	}
	got,ok:=findRadarrImportedPath(records,"/srv/staging/job")
	if !ok || got!="/movies/Film (2026)/Film.mkv" {
		t.Fatalf("expected matching imported path, got %q, %v",got,ok)
	}
}

func TestFindRadarrImportedPathRejectsUnrelatedHistory(t *testing.T) {
	records := []struct {
		EventType string `json:"eventType"`
		Data map[string]string `json:"data"`
	}{
		{EventType:"downloadFolderImported", Data:map[string]string{"droppedPath":"/srv/staging/job-old","importedPath":"/movies/old.mkv"}},
	}
	if got,ok:=findRadarrImportedPath(records,"/srv/staging/job"); ok {
		t.Fatalf("unexpected import match: %q",got)
	}
}
