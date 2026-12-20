package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rwFake struct {
	dir   string
	cmds  []string
	notes []string
}

func rwSetup(t *testing.T) *rwFake {
	t.Helper()
	f := &rwFake{dir: t.TempDir()}
	oldCfg, oldState, oldRun, oldShares, oldNotify := rwConfigFile, rwStateFile, rwRun, rwShares, dataProtectNotify
	rwConfigFile, rwStateFile = filepath.Join(f.dir, "rw.json"), filepath.Join(f.dir, "rw-state.json")
	for _, d := range []string{"dane", "media", "archiwum"} {
		os.MkdirAll(filepath.Join(f.dir, d), 0o755)
		os.WriteFile(filepath.Join(f.dir, d, "faktura.pdf"), []byte("x"), 0o644)
	}
	rwShares = func() []map[string]any {
		return []map[string]any{
			{"name": "dane", "path": filepath.Join(f.dir, "dane")},
			{"name": "media", "path": filepath.Join(f.dir, "media")},
			{"name": "archiwum", "path": filepath.Join(f.dir, "archiwum"), "read_only": true},
			{"name": "homes", "path": "%H"},
		}
	}
	rwRun = func(name string, args ...string) (string, error) {
		c := name + " " + strings.Join(args, " ")
		f.cmds = append(f.cmds, c)
		switch c {
		case "zpool list -H -o name":
			return "tank\n", nil
		case "smbstatus -L":
			return "Pid  User(ID)  DenyMode  Access  R/W  Oplock  SharePath  Name  Time\n" +
				"4242  1000  DENY_NONE  0x12019f  RDWR  LEASE(RWH)  " + filepath.Join(f.dir, "dane") + "  faktura.pdf  Mon Dec 21\n", nil
		case "smbstatus -b":
			return "PID  Username  Group  Machine  Protocol\n4242  jan  jan  192.168.1.23  SMB3_11\n777  ola  ola  192.168.1.40  SMB3_11\n", nil
		}
		return "", nil
	}
	dataProtectNotify = func(title, msg, sev string) { f.notes = append(f.notes, sev+": "+title+" | "+msg) }
	t.Cleanup(func() {
		rwConfigFile, rwStateFile, rwRun, rwShares, dataProtectNotify = oldCfg, oldState, oldRun, oldShares, oldNotify
	})
	return f
}

func rwCall(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{}).handleRansomware(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func rwEnable(t *testing.T) {
	t.Helper()
	if code, _ := rwCall(t, "POST", "/api/ransomware/config", `{"enabled":true,"stop_smb":true,"snapshot":true}`); code != 200 {
		t.Fatalf("config %d", code)
	}
}

func TestRansomwareCanariesPlacedAndRemoved(t *testing.T) {
	f := rwSetup(t)
	_, g := rwCall(t, "GET", "/api/ransomware", "")
	if c := g["config"].(map[string]any); c["enabled"] != false || c["stop_smb"] != true {
		t.Fatalf("domyślne: %v", c)
	}
	rwEnable(t)
	for _, n := range rwNames {
		fi, err := os.Stat(filepath.Join(f.dir, "dane", n))
		if err != nil || fi.Size() < 40<<10 {
			t.Fatalf("brak pułapki %s: %v", n, err)
		}
		if _, err := os.Stat(filepath.Join(f.dir, "archiwum", n)); err == nil {
			t.Fatal("pułapka w udziale tylko do odczytu")
		}
	}
	_, g = rwCall(t, "GET", "/api/ransomware", "")
	st := map[string]string{}
	for _, s := range g["shares"].([]any) {
		m := s.(map[string]any)
		st[m["name"].(string)] = m["status"].(string)
	}
	if st["dane"] != "ok" || st["archiwum"] != "readonly" || len(st) != 3 {
		t.Fatalf("udziały: %v", st)
	}
	// pominięcie udziału i wyłączenie usuwa nasze pliki
	rwCall(t, "POST", "/api/ransomware/config", `{"enabled":true,"stop_smb":true,"snapshot":true,"skip":["media"]}`)
	if _, err := os.Stat(filepath.Join(f.dir, "media", rwNames[0])); err == nil {
		t.Fatal("pułapka w pominiętym udziale")
	}
	rwCall(t, "POST", "/api/ransomware/config", `{"enabled":false}`)
	if _, err := os.Stat(filepath.Join(f.dir, "dane", rwNames[0])); err == nil {
		t.Fatal("pułapka po wyłączeniu")
	}
	rwCheck() // wyłączone — nic się nie dzieje
	if len(f.notes) != 0 {
		t.Fatal(f.notes)
	}
}

func TestRansomwareDetection(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		attack     func(p string)
	}{
		{"szyfrowanie", "zmieniono zawartość", func(p string) {
			b, _ := os.ReadFile(p)
			for i := range b {
				b[i] ^= 0x5A
			}
			os.WriteFile(p, b, 0o666)
		}},
		{"zmiana nazwy", "zmieniono nazwę na „.nimbus-straznik.docx.locked”", func(p string) { os.Rename(p, p+".locked") }},
		{"usunięcie", "plik usunięto", func(p string) { os.Remove(p) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := rwSetup(t)
			rwEnable(t)
			rwCheck()
			if len(f.notes) != 0 {
				t.Fatalf("fałszywy alarm: %v", f.notes)
			}
			tc.attack(filepath.Join(f.dir, "dane", ".nimbus-straznik.docx"))
			rwCheck()
			if len(f.notes) != 1 || !strings.HasPrefix(f.notes[0], "crit: Możliwy atak ransomware!") {
				t.Fatalf("powiadomienia: %v", f.notes)
			}
			if !strings.Contains(f.notes[0], tc.want) || !strings.Contains(f.notes[0], "jan z 192.168.1.23") || strings.Contains(f.notes[0], "ola") {
				t.Errorf("treść: %s", f.notes[0])
			}
			cmds := strings.Join(f.cmds, "|")
			if !strings.Contains(cmds, "zfs snapshot -r tank@ransomware-") || !strings.Contains(cmds, "systemctl stop smbd") {
				t.Fatalf("reakcja: %s", cmds)
			}
			// alarm jednorazowy, aż do odblokowania
			rwCheck()
			ransomwareTickNoLoop(t)
			if len(f.notes) != 1 {
				t.Fatalf("powtórzony alarm: %v", f.notes)
			}
			_, g := rwCall(t, "GET", "/api/ransomware", "")
			if a := g["alarm"].(map[string]any); a["share"] != "dane" || a["stopped_smb"] != true {
				t.Fatalf("alarm: %v", a)
			}
			f.cmds = nil
			if code, _ := rwCall(t, "POST", "/api/ransomware/unlock", ""); code != 200 {
				t.Fatalf("unlock %d", code)
			}
			if strings.Join(f.cmds, "|") != "systemctl start smbd" {
				t.Fatalf("po odblokowaniu: %v", f.cmds)
			}
			rwCheck()
			if len(f.notes) != 1 {
				t.Fatalf("alarm po odblokowaniu (nowe pułapki): %v", f.notes)
			}
			if code, _ := rwCall(t, "POST", "/api/ransomware/unlock", ""); code != 409 {
				t.Fatal("drugie odblokowanie")
			}
		})
	}
}

// ransomwareTick bez uruchamiania pętli w tle (rwLoopOnce zużyte).
func ransomwareTickNoLoop(t *testing.T) {
	rwLoopOnce.Do(func() {})
	ransomwareTick()
}

func TestRansomwareNoFalseAlarms(t *testing.T) {
	f := rwSetup(t)
	rwEnable(t)
	p := filepath.Join(f.dir, "dane", ".nimbus-straznik.jpg")
	// tylko „dotknięty” (antywirus, indeksowanie) — treść ta sama
	later := time.Now().Add(time.Minute)
	os.Chtimes(p, later, later)
	rwCheck()
	// udział zniknął (pula niezaimportowana) — to nie atak
	os.RemoveAll(filepath.Join(f.dir, "media"))
	rwCheck()
	if len(f.notes) != 0 {
		t.Fatalf("fałszywy alarm: %v", f.notes)
	}
	// atak bez migawek i bez zatrzymywania SMB — samo powiadomienie
	rwCall(t, "POST", "/api/ransomware/config", `{"enabled":true}`)
	f.cmds = nil
	os.WriteFile(p, []byte("zaszyfrowane"), 0o666)
	rwCheck()
	if len(f.notes) != 1 || strings.Contains(strings.Join(f.cmds, "|"), "systemctl") || strings.Contains(strings.Join(f.cmds, "|"), "zfs") {
		t.Fatalf("%v %v", f.notes, f.cmds)
	}
	if code, _ := rwCall(t, "POST", "/api/ransomware/unlock", ""); code != 200 || strings.Contains(strings.Join(f.cmds, "|"), "systemctl start") {
		t.Fatalf("unlock bez SMB: %d %v", code, f.cmds)
	}
}
