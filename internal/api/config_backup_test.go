package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cfgTestEnv(t *testing.T) (root string, calls *[]string, testparmFails *bool) {
	t.Helper()
	root = filepath.ToSlash(t.TempDir())
	oldRoot, oldUndo, oldRun, oldHave, oldAct, oldRestart := cfgRoot, cfgUndoFile, cfgRun, cfgHave, cfgServiceActive, cfgRestartPanel
	cfgRoot, cfgUndoFile = root, filepath.Join(root, "undo.tar.gz")
	var c []string
	fail := false
	cfgRun = func(name string, args ...string) (string, error) {
		c = append(c, name+" "+strings.Join(args, " "))
		switch name {
		case "crontab":
			if len(args) == 1 && args[0] == "-l" {
				return "no crontab for root", errors.New("exit 1")
			}
		case "testparm":
			if fail {
				return "Unknown parameter encountered", errors.New("exit 1")
			}
		}
		return "", nil
	}
	cfgHave = func(string) bool { return true }
	cfgServiceActive = func(s string) bool { return s == "smbd" }
	cfgRestartPanel = func() {}
	t.Cleanup(func() {
		cfgRoot, cfgUndoFile, cfgRun, cfgHave, cfgServiceActive, cfgRestartPanel = oldRoot, oldUndo, oldRun, oldHave, oldAct, oldRestart
		cfgStaged = nil
	})
	return root, &c, &fail
}

func cfgPut(t *testing.T, root, p, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(filepath.FromSlash(root+p)), 0o755)
	if err := os.WriteFile(filepath.FromSlash(root+p), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func cfgGet(root, p string) string {
	b, err := os.ReadFile(filepath.FromSlash(root + p))
	if err != nil {
		return "<brak>"
	}
	return string(b)
}

func TestConfigCollectSelectsOnlyConfig(t *testing.T) {
	root, _, _ := cfgTestEnv(t)
	cfgPut(t, root, "/opt/stacks/jellyfin/docker-compose.yml", "services: {}")
	cfgPut(t, root, "/opt/stacks/jellyfin/.env", "TZ=Europe/Warsaw")
	cfgPut(t, root, "/opt/stacks/jellyfin/config/library.db", "DANE")
	cfgPut(t, root, "/etc/nas-panel/notifications.json", "{}")
	cfgPut(t, root, "/etc/nas-panel/startup-state.json", "{}")
	cfgPut(t, root, "/etc/nimbus/vpn-peers.json", "[]")
	cfgPut(t, root, "/etc/nimbus/kvm.json", "{}")
	names := func(id string) string {
		c, _ := cfgCat(id)
		var l []string
		for _, e := range cfgCollect(c) {
			l = append(l, e.Path)
		}
		return strings.Join(l, ",")
	}
	if got := names("docker"); got != "/opt/stacks/jellyfin/.env,/opt/stacks/jellyfin/docker-compose.yml" {
		t.Errorf("docker: %s", got)
	}
	if got := names("panel"); got != "/etc/nas-panel/notifications.json,/etc/nimbus/kvm.json" {
		t.Errorf("panel: %s", got)
	}
	if got := names("vpn"); got != "/etc/nimbus/vpn-peers.json" {
		t.Errorf("vpn: %s", got)
	}
}

func TestConfigRoundTripUndoAndRollback(t *testing.T) {
	root, calls, testparmFails := cfgTestEnv(t)
	cfgPut(t, root, "/etc/samba/smb.conf", "[dane]\npath=/tank/dane\n")
	cfgPut(t, root, "/etc/nut/ups.conf", "[ups]\n")
	cfgPut(t, root, "/etc/nas-panel/power.json", `{"governor":"powersave"}`)

	var es []cfgEntry
	for _, id := range []string{"samba", "ups", "panel"} {
		c, _ := cfgCat(id)
		es = append(es, cfgCollect(c)...)
	}
	plain, err := cfgBuildArchive(cfgManifest{Created: time.Now(), Hostname: "nas", Categories: []string{"samba", "ups", "panel"}}, es)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := cfgEncrypt(plain, "tajne-haslo")
	if _, _, err := cfgParseArchive(enc, ""); !errors.Is(err, errCfgNeedPass) {
		t.Fatalf("bez hasła: %v", err)
	}
	if _, _, err := cfgParseArchive(enc, "zle-haslo"); !errors.Is(err, errCfgBadPassword) {
		t.Fatalf("złe hasło: %v", err)
	}
	m, data, err := cfgParseArchive(enc, "tajne-haslo")
	if err != nil || len(m.Files) != 3 {
		t.Fatalf("odczyt: %v %+v", err, m)
	}

	// „nowy serwer”: inne smb.conf, brak ups.conf, dodatkowy plik spoza archiwum
	cfgPut(t, root, "/etc/samba/smb.conf", "[stary]\n")
	os.Remove(filepath.FromSlash(root + "/etc/nut/ups.conf"))
	cfgPut(t, root, "/etc/nut/upsmon.conf", "zostaje\n")
	sum := cfgSummarize(m, data)
	if sum[0].ID != "panel" || sum[1].Changed != 1 || sum[2].New != 1 {
		t.Fatalf("podsumowanie: %+v", sum)
	}

	res, restart, err := cfgApply(m, data, []string{"samba", "ups"}, true)
	if err != nil || len(res) != 2 || res[0].Status != "ok" || res[1].Status != "ok" || restart {
		t.Fatalf("import: %v %+v restart=%v", err, res, restart)
	}
	if cfgGet(root, "/etc/samba/smb.conf") != "[dane]\npath=/tank/dane\n" || cfgGet(root, "/etc/nut/ups.conf") != "[ups]\n" || cfgGet(root, "/etc/nut/upsmon.conf") != "zostaje\n" {
		t.Fatal("pliki po imporcie")
	}
	if !strings.Contains(strings.Join(*calls, "|"), "systemctl restart smbd") {
		t.Fatalf("smbd nie zrestartowany: %v", *calls)
	}

	// cofnięcie: smb.conf wraca, ups.conf (nie istniał) znika
	raw, _ := os.ReadFile(cfgUndoFile)
	um, ud, err := cfgParseArchive(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cfgApply(um, ud, um.Categories, false); err != nil {
		t.Fatal(err)
	}
	if cfgGet(root, "/etc/samba/smb.conf") != "[stary]\n" || cfgGet(root, "/etc/nut/ups.conf") != "<brak>" {
		t.Fatalf("po cofnięciu: %q %q", cfgGet(root, "/etc/samba/smb.conf"), cfgGet(root, "/etc/nut/ups.conf"))
	}

	// testparm odrzuca → smb.conf przywrócony, reszta kategorii idzie dalej
	*testparmFails = true
	res, _, _ = cfgApply(m, data, []string{"samba", "panel"}, true)
	if res[0].ID != "panel" || res[0].Status != "ok" || res[1].Status != "error" || !strings.Contains(res[1].Message, "testparm") {
		t.Fatalf("walidacja: %+v", res)
	}
	if cfgGet(root, "/etc/samba/smb.conf") != "[stary]\n" {
		t.Fatal("smb.conf nie przywrócony po odrzuceniu")
	}
}

func cfgCraft(t *testing.T, m cfgManifest, files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	mj, _ := json.Marshal(m)
	tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mj)), Typeflag: tar.TypeReg})
	tw.Write(mj)
	for n, b := range files {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write([]byte(b))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestConfigImportRejectsForeignPaths(t *testing.T) {
	cfgTestEnv(t)
	body := "root::0:0:99999:7:::\n"
	for _, p := range []string{"/etc/shadow", "/etc/samba/../shadow", "/etc/samba/smb.conf/../../shadow", "/opt/stacks/x/data/db.sqlite", "/opt/stacks/../../etc/cron.d/x"} {
		m := cfgManifest{Format: "nimbus-config", Version: 1, Categories: []string{"samba", "docker"},
			Files: []cfgFile{{Cat: "samba", Path: p, Size: int64(len(body))}}}
		if strings.HasPrefix(p, "/opt") {
			m.Files[0].Cat = "docker"
		}
		if _, _, err := cfgParseArchive(cfgCraft(t, m, map[string]string{"files" + p: body}), ""); err == nil {
			t.Errorf("%s przeszło", p)
		}
	}
	// zła suma kontrolna
	m := cfgManifest{Format: "nimbus-config", Version: 1, Categories: []string{"samba"}, Files: []cfgFile{{Cat: "samba", Path: "/etc/samba/smb.conf", Size: 3, SHA256: "00"}}}
	if _, _, err := cfgParseArchive(cfgCraft(t, m, map[string]string{"files/etc/samba/smb.conf": "abc"}), ""); err == nil {
		t.Error("zła suma przeszła")
	}
	if _, _, err := cfgParseArchive([]byte("to nie archiwum"), ""); err == nil {
		t.Error("śmieci przeszły")
	}
}

func TestConfigBackupHandlers(t *testing.T) {
	root, _, _ := cfgTestEnv(t)
	cfgPut(t, root, "/etc/exports", "/tank 192.168.1.0/24(rw)\n")
	srv := &Server{}
	do := func(method, url string, body []byte, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, bytes.NewReader(body))
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		w := httptest.NewRecorder()
		srv.handleConfigBackup(w, r)
		return w
	}
	w := do("POST", "/api/config-backup/export", []byte(`{"categories":["nfs"],"password":"krotkie"}`), "application/json")
	if w.Code != 400 {
		t.Fatalf("krótkie hasło: %d", w.Code)
	}
	w = do("POST", "/api/config-backup/export", []byte(`{"categories":["nfs"]}`), "application/json")
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), ".tar.gz") {
		t.Fatalf("eksport: %d %s", w.Code, w.Body.String())
	}
	arch := w.Body.Bytes()
	cfgPut(t, root, "/etc/exports", "zmienione\n")

	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "k.tar.gz")
	fw.Write(arch)
	mw.Close()
	w = do("POST", "/api/config-backup/inspect", mp.Bytes(), mw.FormDataContentType())
	var ins struct {
		ID         string          `json:"id"`
		Categories []cfgCatSummary `json:"categories"`
	}
	json.Unmarshal(w.Body.Bytes(), &ins)
	if w.Code != 200 || len(ins.Categories) != 1 || ins.Categories[0].Changed != 1 {
		t.Fatalf("podgląd: %d %s", w.Code, w.Body.String())
	}
	if w = do("POST", "/api/config-backup/apply", []byte(`{"id":"zle","categories":["nfs"]}`), "application/json"); w.Code != 409 {
		t.Fatalf("złe id: %d", w.Code)
	}
	if w = do("POST", "/api/config-backup/apply", []byte(`{"id":"`+ins.ID+`","categories":["samba"]}`), "application/json"); w.Code != 400 {
		t.Fatalf("kategoria spoza pliku: %d", w.Code)
	}
	if w = do("POST", "/api/config-backup/apply", []byte(`{"id":"`+ins.ID+`","categories":["nfs"]}`), "application/json"); w.Code != 200 || cfgGet(root, "/etc/exports") != "/tank 192.168.1.0/24(rw)\n" {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	w = do("GET", "/api/config-backup", nil, "")
	if !strings.Contains(w.Body.String(), `"undo":{`) {
		t.Fatalf("brak informacji o cofnięciu: %s", w.Body.String())
	}
	if w = do("POST", "/api/config-backup/undo", nil, ""); w.Code != 200 || cfgGet(root, "/etc/exports") != "zmienione\n" {
		t.Fatalf("cofnięcie: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(cfgUndoFile); !os.IsNotExist(err) {
		t.Fatal("kopia do cofnięcia powinna zniknąć")
	}
}
