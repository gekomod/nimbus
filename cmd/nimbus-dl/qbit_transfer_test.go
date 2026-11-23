package main

import (
	"crypto/sha256"
	"encoding/hex"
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
func TestQbitSourceRelativeDoesNotRequireNimbusMount(t *testing.T) {
	root:=filepath.Join(string(filepath.Separator),"root","Downloads")
	content:=filepath.Join(root,"Film.mkv")
	got,err:=qbitSourceRelative(root,content,"Film.mkv")
	if err!=nil {t.Fatal(err)}
	if got!="Film.mkv" {t.Fatalf("got %q",got)}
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

func TestCopyVerifiedFileCreatesMovieDirectoryAndVerifiesHash(t *testing.T) {
	root:=t.TempDir()
	src:=filepath.Join(root,"staging","Film.mkv")
	dst:=filepath.Join(root,"library","dysk1","Film (2026)","Film.mkv")
	if err:=os.MkdirAll(filepath.Dir(src),0755); err!=nil { t.Fatal(err) }
	payload:=[]byte("verified movie payload")
	if err:=os.WriteFile(src,payload,0644); err!=nil { t.Fatal(err) }
	sum:=sha256.Sum256(payload)
	want:=hex.EncodeToString(sum[:])
	if err:=copyVerifiedFile(src,dst,want); err!=nil { t.Fatal(err) }
	got,err:=hashLocalFile(dst); if err!=nil { t.Fatal(err) }
	if got!=want { t.Fatalf("destination hash %s != %s",got,want) }
	if err:=copyVerifiedFile(src,dst,want); err!=nil { t.Fatalf("idempotent copy failed: %v",err) }
}
func TestCopyVerifiedFileRefusesDifferentExistingFile(t *testing.T) {
	root:=t.TempDir()
	src:=filepath.Join(root,"source.mkv")
	dst:=filepath.Join(root,"movie","Film.mkv")
	if err:=os.MkdirAll(filepath.Dir(dst),0755); err!=nil { t.Fatal(err) }
	if err:=os.WriteFile(src,[]byte("new"),0644); err!=nil { t.Fatal(err) }
	if err:=os.WriteFile(dst,[]byte("different"),0644); err!=nil { t.Fatal(err) }
	sum:=sha256.Sum256([]byte("new"))
	if err:=copyVerifiedFile(src,dst,hex.EncodeToString(sum[:])); err==nil { t.Fatal("expected existing different file to be preserved") }
}

func TestFinalizeUploadedMovieFileIsReadableByRadarr(t *testing.T) {
	path:=filepath.Join(t.TempDir(),"movie.mkv")
	f,err:=os.CreateTemp(filepath.Dir(path),".upload-*.part")
	if err!=nil { t.Fatal(err) }
	if _,err=f.Write([]byte("movie")); err!=nil { t.Fatal(err) }
	if err=finalizeUploadedMovieFile(f); err!=nil { t.Fatal(err) }
	info,err:=os.Stat(f.Name())
	if err!=nil { t.Fatal(err) }
	if got:=info.Mode().Perm(); got!=0644 { t.Fatalf("upload permissions = %04o, want 0644",got) }
}
