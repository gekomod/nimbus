package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nimbus/internal/auth"
)

const connJSONSample = `{
 "sessions": {
  "3046012345": {"session_id":"3046012345","server_id":{"pid":"4242","task_id":"0","vnn":"4294967295","unique_id":"1"},"uid":1000,"gid":1000,
   "username":"jan","groupname":"jan","remote_machine":"192.168.1.23","hostname":"ipv4:192.168.1.23:50123","session_dialect":"SMB3_11","encryption":{"cipher":"","degree":"none"},"signing":{"cipher":"AES-128-GMAC","degree":"partial"}},
  "1111": {"session_id":"1111","server_id":{"pid":"5151"},"username":"ola","groupname":"ola","remote_machine":"192.168.1.40","hostname":"ipv4:192.168.1.40:51000","session_dialect":"SMB3_11"}
 },
 "tcons": {
  "1": {"service":"dane","server_id":{"pid":"4242"},"tcon_id":"1","session_id":"3046012345","machine":"192.168.1.23","connected_at":"2026-12-21T09:12:00+01:00"},
  "2": {"service":"IPC$","server_id":{"pid":"4242"},"machine":"192.168.1.23","connected_at":"2026-12-21T09:11:59+01:00"},
  "3": {"service":"media","server_id":{"pid":"4242"},"machine":"192.168.1.23","connected_at":"2026-12-21T09:20:00+01:00"},
  "4": {"service":"media","server_id":{"pid":"5151"},"machine":"192.168.1.40","connected_at":"2026-12-21T10:00:00+01:00"}
 },
 "open_files": {
  "/tank/dane/Faktury/2026.xlsx": {"service_path":"/tank/dane","filename":"Faktury/2026.xlsx","fileid":{},"num_pending_deletes":0,
   "opens":{"4242/7":{"server_id":{"pid":"4242"},"uid":1000,"access_mask":{"READ_DATA":true,"WRITE_DATA":true,"text":"RW"},"opened_at":"2026-12-21T09:30:00+01:00"}}},
  "/tank/media/film.mkv": {"service_path":"/tank/media","filename":"film.mkv",
   "opens":{"5151/3":{"server_id":{"pid":"5151"},"access_mask":{"READ_DATA":true,"WRITE_DATA":false}}}}
 }
}`

func TestConnectionsSMBParsing(t *testing.T) {
	l, ok := connSMBJSON(connJSONSample)
	if !ok || len(l) != 2 {
		t.Fatalf("json: %v %+v", ok, l)
	}
	j := l[0]
	if j.User != "jan" || j.PID != "4242" || j.IP != "192.168.1.23" || j.Host != "" || j.Protocol != "SMB3_11" ||
		strings.Join(j.Shares, ",") != "dane,media" || j.Since != "2026-12-21T09:11:59+01:00" {
		t.Fatalf("jan: %+v", j)
	}
	if len(j.Files) != 1 || j.Files[0].Path != "Faktury/2026.xlsx" || j.Files[0].Share != "dane" || !j.Files[0].Write {
		t.Fatalf("pliki jana: %+v", j.Files)
	}
	if l[1].Files[0].Write {
		t.Fatal("film tylko do odczytu")
	}
	if _, ok := connSMBJSON("Samba version 4.15.13\nPID ..."); ok {
		t.Fatal("tekst to nie JSON")
	}

	// starsze Samby: tekst
	sess := `
Samba version 4.15.13-Ubuntu
PID     Username     Group        Machine                                   Protocol Version  Encryption           Signing
----------------------------------------------------------------------------------------------------------------------------------------
4242    jan          jan          192.168.1.23 (ipv4:192.168.1.23:50123)    SMB3_11           -                    partial(AES-128-CMAC)
777     ola          users        laptop-oli (ipv4:192.168.1.40:51000)      SMB2_10           -                    -
`
	shares := `
Service      pid     Machine       Connected at                     Encryption   Signing
---------------------------------------------------------------------------------------------
IPC$         4242    192.168.1.23  Mon Dec 21 09:11:59 AM 2026 CET  -            -
dane         4242    192.168.1.23  Mon Dec 21 09:12:00 AM 2026 CET  -            -
media        777     192.168.1.40  Mon Dec 21 10:00:00 AM 2026 CET  -            -
`
	locks := `
Locked files:
Pid          User(ID)   DenyMode   Access      R/W        Oplock           SharePath   Name   Time
--------------------------------------------------------------------------------------------------
4242         1000       DENY_NONE  0x12019f    RDWR       LEASE(RWH)       /tank/dane   Faktury/Raport roczny.docx   Mon Dec 21 09:30:00 2026
777          1001       DENY_NONE  0x120089    RDONLY     NONE             /tank/media   film.mkv   Mon Dec 21 10:01:00 2026
`
	l = connSMBText(sess, shares, locks)
	if len(l) != 2 {
		t.Fatalf("tekst: %+v", l)
	}
	j, o := l[0], l[1]
	if j.IP != "192.168.1.23" || j.Host != "" || strings.Join(j.Shares, ",") != "dane" || j.Since != "Mon Dec 21 09:11:59 AM 2026 CET" && j.Since != "Mon Dec 21 09:12:00 AM 2026 CET" {
		t.Fatalf("jan (tekst): %+v", j)
	}
	if len(j.Files) != 1 || j.Files[0].Path != "Faktury/Raport roczny.docx" || !j.Files[0].Write || j.Files[0].Share != "dane" {
		t.Fatalf("pliki (tekst): %+v", j.Files)
	}
	if o.User != "ola" || o.IP != "192.168.1.40" || o.Host != "laptop-oli" || o.Protocol != "SMB2_10" || o.Files[0].Write {
		t.Fatalf("ola (tekst): %+v", o)
	}
}

func TestConnectionsListAndDisconnect(t *testing.T) {
	oldRun, oldAvail, oldList, oldOut, oldNFS := connRun, connSMBAvail, connSessions, connLogout, connNFSDir
	t.Cleanup(func() {
		connRun, connSMBAvail, connSessions, connLogout, connNFSDir = oldRun, oldAvail, oldList, oldOut, oldNFS
	})
	var cmds []string
	connSMBAvail = func() bool { return true }
	connRun = func(name string, args ...string) (string, error) {
		c := strings.TrimSpace(name + " " + strings.Join(args, " "))
		cmds = append(cmds, c)
		switch c {
		case "smbstatus --json":
			return connJSONSample, nil
		case "who":
			return "jan      pts/0        2026-12-21 10:00 (192.168.1.23)\nroot     tty1         2026-12-20 08:00\n", nil
		}
		return "", nil
	}
	nfs := t.TempDir()
	connNFSDir = nfs
	os.MkdirAll(filepath.Join(nfs, "12"), 0o755)
	os.WriteFile(filepath.Join(nfs, "12", "info"), []byte("clientid: 0x1\naddress: \"192.168.1.50:784\"\nname: \"Linux NFSv4.2 kodi\"\n"), 0o644)

	now := time.Now()
	sessions := []auth.SessionInfo{
		{ID: auth.SessionID("moj-token"), Username: "admin", Role: auth.RoleAdmin, Started: now.Add(-time.Hour)},
		{ID: auth.SessionID("telefon"), Username: "admin", Role: auth.RoleAdmin, Started: now.Add(-3 * time.Hour)},
	}
	connSessions = func(*Server) []auth.SessionInfo { return sessions }
	var loggedOut []string
	connLogout = func(_ *Server, id string) bool {
		loggedOut = append(loggedOut, id)
		return id == auth.SessionID("telefon")
	}

	// aktywność: telefon przez odwrotne proxy na tym samym serwerze
	r := httptest.NewRequest("GET", "/api/x", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	// pierwszy wpis podał klient (podrobiony), ostatni dopisało nasze proxy
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 192.168.1.57")
	r.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Safari/604.1")
	connTouch("telefon", r)

	call := func(method, path string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.AddCookie(&http.Cookie{Name: "nimbus_session", Value: "moj-token"})
		(&Server{auth: &auth.Manager{}}).handleConnections(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, g := call("GET", "/api/connections")
	if code != 200 {
		t.Fatalf("GET %d", code)
	}
	p := g["panel"].([]any)
	me, phone := p[0].(map[string]any), p[1].(map[string]any)
	if me["current"] != true || phone["current"] != false || phone["ip"] != "192.168.1.57" || !strings.Contains(phone["agent"].(string), "iPhone") {
		t.Fatalf("panel: %v", p)
	}
	if _, has := me["token"]; has {
		t.Fatal("token w odpowiedzi")
	}
	if len(g["smb"].([]any)) != 2 || len(g["shell"].([]any)) != 2 {
		t.Fatalf("smb/shell: %v %v", g["smb"], g["shell"])
	}
	if sh := g["shell"].([]any)[0].(map[string]any); sh["from"] != "192.168.1.23" || sh["tty"] != "pts/0" {
		t.Fatalf("ssh: %v", sh)
	}
	if n := g["nfs"].([]any); len(n) != 1 || n[0].(map[string]any)["ip"] != "192.168.1.50" {
		t.Fatalf("nfs: %v", n)
	}

	// własnej sesji nie wylogujemy stąd
	if code, _ := call("POST", "/api/connections/panel/"+auth.SessionID("moj-token")+"/logout"); code != 400 {
		t.Fatalf("własna sesja: %d", code)
	}
	if code, _ := call("POST", "/api/connections/panel/"+auth.SessionID("telefon")+"/logout"); code != 200 || len(loggedOut) != 1 {
		t.Fatalf("wylogowanie telefonu: %d %v", code, loggedOut)
	}

	cmds = nil
	if code, _ := call("POST", "/api/connections/smb/4242/disconnect"); code != 200 {
		t.Fatalf("rozłączenie SMB: %d", code)
	}
	if code, _ := call("POST", "/api/connections/shell/pts-0/disconnect"); code != 200 {
		t.Fatalf("rozłączenie SSH: %d", code)
	}
	// tylko to, co jest na liście — żadnych dowolnych procesów
	for _, bad := range []string{"/api/connections/smb/1/disconnect", "/api/connections/smb/-1/disconnect", "/api/connections/shell/pts-9/disconnect", "/api/connections/shell/..-x/disconnect", "/api/connections/smb/4242/kill"} {
		if code, _ := call("POST", bad); code != 404 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	killed := []string{}
	for _, c := range cmds {
		if strings.HasPrefix(c, "kill") || strings.HasPrefix(c, "pkill") {
			killed = append(killed, c)
		}
	}
	if strings.Join(killed, "|") != "kill 4242|pkill -HUP -t pts/0" {
		t.Fatalf("polecenia: %v", killed)
	}
}
