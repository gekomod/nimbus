package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

type encFakeDS struct {
	name, mp, enc, root, keyloc string
	mounted, loaded             bool
	busy                        bool
	pass                        string
}

type encWorld struct {
	ds      []*encFakeDS
	cmds    []string
	inputs  []string
	chattr  []string
	history []string
}

func (w *encWorld) find(n string) *encFakeDS {
	for _, d := range w.ds {
		if d.name == n {
			return d
		}
	}
	return nil
}

func encTestWorld(t *testing.T) *encWorld {
	t.Helper()
	w := &encWorld{ds: []*encFakeDS{
		{name: "tank", mp: "/tank", enc: "off", root: "-", mounted: true},
		{name: "tank/dane", mp: "/tank/dane", enc: "off", root: "-", mounted: true},
		{name: "tank/sejf", mp: "/tank/sejf", enc: "aes-256-gcm", root: "tank/sejf", keyloc: "prompt", pass: "tajnehaslo1"},
		{name: "tank/sejf/umowy", mp: "/tank/sejf/umowy", enc: "aes-256-gcm", root: "tank/sejf", keyloc: "none", pass: "tajnehaslo1"},
		{name: "usb", mp: "/usb", enc: "off", root: "-", mounted: true},
	}}
	oR, oI, oH, oC, oHist := encRun, encRunInput, encHave, encChattr, encHistory
	t.Cleanup(func() { encRun, encRunInput, encHave, encChattr, encHistory = oR, oI, oH, oC, oHist })
	encHave = func() bool { return true }
	encChattr = func(p string, on bool) { w.chattr = append(w.chattr, fmt.Sprint(p, " ", on)) }
	encHistory = func(rule, sev, msg, ch string, ok bool) { w.history = append(w.history, msg) }
	encRun = func(name string, args ...string) (string, error) {
		cmd := name + " " + strings.Join(args, " ")
		w.cmds = append(w.cmds, cmd)
		if name == "zpool" {
			return "tank\tactive\nusb\tdisabled\n", nil
		}
		switch args[0] {
		case "list":
			var b strings.Builder
			for _, d := range w.ds {
				ks := "-"
				if d.enc != "off" {
					ks = map[bool]string{true: "available", false: "unavailable"}[d.loaded]
				}
				kf := "none"
				if d.enc != "off" {
					kf = "passphrase"
				}
				fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t1000\t5000\n", d.name, d.mp, map[bool]string{true: "yes", false: "no"}[d.mounted], d.enc, ks, d.root, kf, d.keyloc)
			}
			return b.String(), nil
		case "get":
			d := w.find(args[len(args)-1])
			if args[len(args)-2] == "mountpoint" && d != nil {
				return d.mp, nil
			}
			return "on", nil
		case "mount":
			d := w.find(args[1])
			if !d.loaded {
				return "encryption key not loaded", errors.New("exit 1")
			}
			d.mounted = true
		case "unmount":
			d := w.find(args[len(args)-1])
			if d.busy && args[1] != "-f" {
				return "cannot unmount '" + d.mp + "': pool or dataset is busy", errors.New("exit 1")
			}
			d.mounted = false
		case "unload-key":
			for _, d := range w.ds {
				if strings.HasPrefix(d.name+"/", args[len(args)-1]+"/") {
					d.loaded = false
				}
			}
		}
		return "", nil
	}
	encRunInput = func(input, name string, args ...string) (string, error) {
		w.cmds = append(w.cmds, name+" "+strings.Join(args, " "))
		w.inputs = append(w.inputs, input)
		target := w.find(args[len(args)-1])
		switch args[0] {
		case "load-key":
			if input != target.pass {
				return "Key load error: Incorrect key provided for '" + target.name + "'.", errors.New("exit 255")
			}
			for _, d := range w.ds {
				if d.root == target.name {
					d.loaded = true
				}
			}
		case "create":
			full := args[len(args)-1]
			w.ds = append(w.ds, &encFakeDS{name: full, mp: "/" + full, enc: "aes-256-gcm", root: full, keyloc: "prompt", mounted: true, loaded: true, pass: input})
		case "change-key":
			target.pass = input
		}
		return "", nil
	}
	return w
}

func encCall(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	rec := httptest.NewRecorder()
	(&Server{}).handleEncryption(rec, httptest.NewRequest(method, path, rd))
	var m map[string]any
	json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m
}

func TestEncryptionListAndUnlockLock(t *testing.T) {
	w := encTestWorld(t)
	code, m := encCall(t, "GET", "/api/encryption", nil)
	if code != 200 {
		t.Fatal(code, m)
	}
	folders := m["folders"].([]any)
	if len(folders) != 1 || folders[0].(map[string]any)["name"] != "tank/sejf" || folders[0].(map[string]any)["children"] != float64(1) || folders[0].(map[string]any)["keystatus"] != "unavailable" {
		t.Fatalf("foldery: %v", folders)
	}
	parents := fmt.Sprint(m["parents"])
	if !strings.Contains(parents, "tank/dane") || !strings.Contains(parents, "no_feature:true") || strings.Contains(parents, "sejf") {
		t.Fatalf("rodzice: %s", parents)
	}
	if code, m = encCall(t, "POST", "/api/encryption/unlock", map[string]any{"dataset": "tank/sejf", "passphrase": "zle-haslo"}); code != 403 || m["error"] != "nieprawidłowe hasło" {
		t.Fatalf("złe hasło: %d %v", code, m)
	}
	if code, m = encCall(t, "POST", "/api/encryption/unlock", map[string]any{"dataset": "tank/sejf", "passphrase": "tajnehaslo1"}); code != 200 || m["status"] != "ok" {
		t.Fatalf("odblokowanie: %d %v", code, m)
	}
	if !w.find("tank/sejf").mounted || !w.find("tank/sejf/umowy").mounted {
		t.Fatal("nie zamontowano drzewa")
	}
	if code, _ = encCall(t, "POST", "/api/encryption/unlock", map[string]any{"dataset": "tank/sejf/umowy", "passphrase": "x"}); code != 400 {
		t.Fatal("podfolder nie jest korzeniem szyfrowania")
	}
	w.find("tank/sejf/umowy").busy = true
	if _, m = encCall(t, "POST", "/api/encryption/lock", map[string]any{"dataset": "tank/sejf"}); m["status"] != "busy" || !strings.Contains(fmt.Sprint(m["error"]), "/tank/sejf/umowy jest w użyciu") {
		t.Fatalf("zajęty: %v", m)
	}
	if w.find("tank/sejf").loaded == false {
		t.Fatal("przy zajętym nie wolno zdejmować klucza")
	}
	if _, m = encCall(t, "POST", "/api/encryption/lock", map[string]any{"dataset": "tank/sejf", "force": true}); m["status"] != "ok" {
		t.Fatalf("wymuszone: %v", m)
	}
	s, u := w.find("tank/sejf"), w.find("tank/sejf/umowy")
	if s.mounted || u.mounted || s.loaded || u.loaded {
		t.Fatal("folder nadal dostępny po zablokowaniu")
	}
	// najpierw dziecko, potem rodzic
	cmds := strings.Join(w.cmds, "\n")
	if strings.Index(cmds, "zfs unmount -f tank/sejf/umowy") > strings.Index(cmds, "zfs unmount -f tank/sejf\n") {
		t.Fatal("kolejność odmontowania")
	}
	if len(w.chattr) != 1 || w.chattr[0] != "/tank/sejf true" {
		t.Fatalf("chattr: %v", w.chattr)
	}
}

func TestEncryptionCreateAndChange(t *testing.T) {
	w := encTestWorld(t)
	for name, body := range map[string]map[string]any{
		"krótkie hasło":    {"parent": "tank/dane", "name": "akta", "passphrase": "krotkie"},
		"zła nazwa":        {"parent": "tank/dane", "name": "moje akta", "passphrase": "dlugiehaslo"},
		"w zaszyfrowanym":  {"parent": "tank/sejf", "name": "akta", "passphrase": "dlugiehaslo"},
		"pula bez funkcji": {"parent": "usb", "name": "akta", "passphrase": "dlugiehaslo"},
		"nieznany rodzic":  {"parent": "nie/ma", "name": "akta", "passphrase": "dlugiehaslo"},
		"nowa linia":       {"parent": "tank/dane", "name": "akta", "passphrase": "dlugie\nhaslo"},
	} {
		if code, m := encCall(t, "POST", "/api/encryption/create", body); code < 400 {
			t.Errorf("%s: przeszło %v", name, m)
		}
	}
	if len(w.inputs) != 0 {
		t.Fatal("polecenie z hasłem przy błędnych danych")
	}
	code, m := encCall(t, "POST", "/api/encryption/create", map[string]any{"parent": "tank/dane", "name": "akta", "passphrase": "dlugiehaslo"})
	if code != 200 || m["dataset"] != "tank/dane/akta" {
		t.Fatalf("tworzenie: %d %v", code, m)
	}
	cmds := strings.Join(w.cmds, "\n")
	if !strings.Contains(cmds, "zfs create -o encryption=aes-256-gcm -o keyformat=passphrase -o keylocation=prompt tank/dane/akta") || strings.Contains(cmds, "dlugiehaslo") {
		t.Fatalf("polecenia: %s", cmds)
	}
	if w.inputs[0] != "dlugiehaslo" || len(w.chattr) != 1 || w.chattr[0] != "/tank/dane/akta true" || !w.find("tank/dane/akta").mounted {
		t.Fatalf("hasło przez stdin / zabezpieczenie katalogu: %v %v", w.inputs, w.chattr)
	}
	if code, _ = encCall(t, "POST", "/api/encryption/create", map[string]any{"parent": "tank/dane", "name": "akta", "passphrase": "dlugiehaslo"}); code != 409 {
		t.Fatal("duplikat")
	}
	if code, m = encCall(t, "POST", "/api/encryption/change", map[string]any{"dataset": "tank/sejf", "passphrase": "nowehaslo123"}); code != 400 || !strings.Contains(fmt.Sprint(m["error"]), "odblokuj") {
		t.Fatalf("zmiana na zablokowanym: %d %v", code, m)
	}
	if code, m = encCall(t, "POST", "/api/encryption/change", map[string]any{"dataset": "tank/dane/akta", "passphrase": "nowehaslo123"}); code != 200 || w.find("tank/dane/akta").pass != "nowehaslo123" {
		t.Fatalf("zmiana: %d %v", code, m)
	}
	if len(w.history) != 2 {
		t.Fatalf("historia: %v", w.history)
	}
}

func TestEncryptionBootReminder(t *testing.T) {
	encTestWorld(t)
	var notes []string
	oN, oS, oF := dataProtectNotify, encStartedAt, encNotified
	defer func() { dataProtectNotify, encStartedAt, encNotified = oN, oS, oF }()
	dataProtectNotify = func(title, msg, sev string) { notes = append(notes, sev+": "+title+" | "+msg) }
	encNotified = false
	encStartedAt = encStartedAt.Add(0)
	encStartedAt = oS.Add(1 << 62) // świeży start
	encryptionTick()
	if len(notes) != 0 {
		t.Fatal("za wcześnie")
	}
	encStartedAt = oS.Add(-1 << 40)
	encryptionTick()
	encryptionTick()
	if len(notes) != 1 || !strings.Contains(notes[0], "warn: Szyfrowane foldery czekają") || !strings.Contains(notes[0], "tank/sejf.") {
		t.Fatalf("przypomnienie: %v", notes)
	}
}

func TestReplicationEncryptedSendsRaw(t *testing.T) {
	w := replTestWorld(t)
	inner := replZFS
	replZFS = func(args ...string) (string, error) {
		if args[0] == "get" {
			return "aes-256-gcm", nil
		}
		return inner(args...)
	}
	if err := runReplication(context.Background(), replTestJob()); err != nil {
		t.Fatal(err)
	}
	if s := strings.Join(w.sends[0], " "); !strings.HasPrefix(s, "send -w tank/dane@") {
		t.Fatalf("zaszyfrowany powinien iść surowo: %s", s)
	}
}
