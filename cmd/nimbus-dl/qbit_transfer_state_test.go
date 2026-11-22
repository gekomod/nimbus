package main

import (
	"path/filepath"
	"testing"
)

func TestQbitTransferStatePersists(t *testing.T) {
	dir:=t.TempDir()
	old:=*flagStateDir
	*flagStateDir=dir
	defer func(){*flagStateDir=old}()
	qbitTransfer.mu.Lock()
	qbitTransfer.seen=map[string]qbitTransferRecord{}
	qbitTransfer.mu.Unlock()
	setQbitTransfer("qbit-0123456789ab","command-running","/staging/job",42,"")
	qbitTransfer.mu.Lock()
	r:=qbitTransfer.seen["qbit-0123456789ab"]
	r.Files=[]string{"Film/Film.mkv","Film/Film.pl.srt"}
	qbitTransfer.seen["qbit-0123456789ab"]=r
	saveQbitTransferStateLocked()
	qbitTransfer.mu.Unlock()
	qbitTransfer.mu.Lock()
	qbitTransfer.seen=map[string]qbitTransferRecord{}
	qbitTransfer.mu.Unlock()
	loadQbitTransferState()
	qbitTransfer.mu.Lock()
	got:=qbitTransfer.seen["qbit-0123456789ab"]
	qbitTransfer.mu.Unlock()
	if got.Status!="command-running" || got.CommandID!=42 || len(got.Files)!=2 {
		t.Fatalf("state not restored: %+v",got)
	}
	if _,err:=filepath.Abs(qbitTransferStatePath()); err!=nil {t.Fatal(err)}
}
