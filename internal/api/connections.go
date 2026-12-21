package api

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nimbus/internal/auth"
)

// „Kto jest teraz połączony”: sesje panelu (z adresem i przeglądarką), sesje SMB
// (kto, z jakiego komputera, które udziały, otwarte pliki), logowania SSH/konsola
// i klienci NFS. Rozłączyć można tylko to, co jest na bieżącej liście.

type connPanel struct {
	auth.SessionInfo
	IP      string    `json:"ip,omitempty"`
	Agent   string    `json:"agent,omitempty"`
	LastAct time.Time `json:"last_active,omitempty"`
	Current bool      `json:"current"`
}

type connSMBFile struct {
	Share string `json:"share"`
	Path  string `json:"path"`
	Write bool   `json:"write"`
}

type connSMB struct {
	PID      string        `json:"pid"`
	User     string        `json:"user"`
	IP       string        `json:"ip"`
	Host     string        `json:"host,omitempty"`
	Protocol string        `json:"protocol,omitempty"`
	Since    string        `json:"since,omitempty"`
	Shares   []string      `json:"shares"`
	Files    []connSMBFile `json:"files"`
}

type connShell struct {
	User  string `json:"user"`
	TTY   string `json:"tty"`
	Since string `json:"since"`
	From  string `json:"from,omitempty"`
}

type connNFS struct {
	IP   string `json:"ip"`
	Name string `json:"name,omitempty"`
}

type connAct struct {
	IP, Agent string
	Last      time.Time
}

var (
	connRun      = runCmd
	connSMBAvail = func() bool { return isInstalled("smbstatus") }
	connSessions = func(s *Server) []auth.SessionInfo { return s.auth.Sessions() }
	connLogout   = func(s *Server, id string) bool { return s.auth.LogoutID(id) }
	connNFSDir   = "/proc/fs/nfsd/clients"
	connActMu    sync.Mutex
	connActivity = map[string]connAct{}
	connTTYRE    = regexp.MustCompile(`^(pts/\d{1,4}|tty\d{1,3})$`)
	connPIDRE    = regexp.MustCompile(`^\d{1,9}$`)
)

// connTouch: zapamiętuje, skąd i kiedy sesja panelu ostatnio coś robiła.
func connTouch(token string, r *http.Request) {
	ip := clientIP(r.RemoteAddr)
	if p := net.ParseIP(ip); p != nil && p.IsLoopback() {
		if x := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); x != "" {
			ip = x
		} else if x := r.Header.Get("X-Real-IP"); x != "" {
			ip = x
		}
	}
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	id := auth.SessionID(token)
	connActMu.Lock()
	connActivity[id] = connAct{IP: ip, Agent: ua, Last: time.Now()}
	connActMu.Unlock()
}

// ── SMB ──────────────────────────────────────────────────────────────────────

func connIPOf(machine string) string {
	m := strings.Trim(machine, "()")
	m = strings.TrimPrefix(strings.TrimPrefix(m, "ipv4:"), "ipv6:")
	if h, _, err := net.SplitHostPort(m); err == nil {
		m = h
	}
	return strings.TrimPrefix(m, "::ffff:")
}

func jsStr(m map[string]any, k string) string {
	if v, ok := m[k]; ok {
		switch x := v.(type) {
		case string:
			return x
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
	}
	return ""
}

func jsPID(m map[string]any) string {
	if sid, ok := m["server_id"].(map[string]any); ok {
		return jsStr(sid, "pid")
	}
	return ""
}

// connSMBJSON: smbstatus --json (Samba 4.16+).
func connSMBJSON(out string) ([]connSMB, bool) {
	var d struct {
		Sessions  map[string]map[string]any `json:"sessions"`
		Tcons     map[string]map[string]any `json:"tcons"`
		OpenFiles map[string]map[string]any `json:"open_files"`
	}
	if json.Unmarshal([]byte(out), &d) != nil || d.Sessions == nil {
		return nil, false
	}
	by := map[string]*connSMB{}
	for _, s := range d.Sessions {
		pid := jsPID(s)
		if pid == "" {
			continue
		}
		c := &connSMB{PID: pid, User: jsStr(s, "username"), IP: connIPOf(jsStr(s, "remote_machine")), Host: jsStr(s, "hostname"), Protocol: jsStr(s, "session_dialect"), Shares: []string{}, Files: []connSMBFile{}}
		if c.Host == c.IP || strings.Contains(c.Host, ":") {
			c.Host = ""
		}
		by[pid] = c
	}
	for _, t := range d.Tcons {
		c := by[jsPID(t)]
		if c == nil {
			continue
		}
		if svc := jsStr(t, "service"); svc != "" && svc != "IPC$" && !slices.Contains(c.Shares, svc) {
			c.Shares = append(c.Shares, svc)
		}
		if at := jsStr(t, "connected_at"); at != "" && (c.Since == "" || at < c.Since) {
			c.Since = at
		}
	}
	for _, f := range d.OpenFiles {
		opens, _ := f["opens"].(map[string]any)
		for _, o := range opens {
			om, _ := o.(map[string]any)
			c := by[jsPID(om)]
			if c == nil {
				continue
			}
			write := false
			if am, ok := om["access_mask"].(map[string]any); ok {
				write = am["WRITE_DATA"] == true || am["APPEND_DATA"] == true
			}
			c.Files = append(c.Files, connSMBFile{Share: filepath.Base(jsStr(f, "service_path")), Path: jsStr(f, "filename"), Write: write})
		}
	}
	return connSMBSorted(by), true
}

// connSMBText: starsze wersje — zwykły tekst smbstatus -b / -S / -L.
func connSMBText(sess, shares, locks string) []connSMB {
	by := map[string]*connSMB{}
	for _, l := range strings.Split(sess, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 || !connPIDRE.MatchString(f[0]) {
			continue
		}
		c := &connSMB{PID: f[0], User: f[1], Shares: []string{}, Files: []connSMBFile{}}
		rest := f[3:]
		c.IP = connIPOf(rest[0])
		if len(rest) > 1 && strings.HasPrefix(rest[1], "(") {
			if ip := connIPOf(rest[1]); net.ParseIP(ip) != nil {
				if net.ParseIP(c.IP) == nil {
					c.Host = c.IP
				}
				c.IP = ip
			}
			rest = rest[2:]
		} else {
			rest = rest[1:]
		}
		for _, x := range rest {
			if strings.HasPrefix(x, "SMB") || x == "NT1" {
				c.Protocol = x
				break
			}
		}
		by[c.PID] = c
	}
	for _, l := range strings.Split(shares, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !connPIDRE.MatchString(f[1]) || f[0] == "IPC$" {
			continue
		}
		if c := by[f[1]]; c != nil {
			if !slices.Contains(c.Shares, f[0]) {
				c.Shares = append(c.Shares, f[0])
			}
			if c.Since == "" && len(f) > 3 {
				end := len(f)
				if end-3 > 3 {
					end -= 2 // Encryption, Signing
				}
				c.Since = strings.Join(f[3:end], " ")
			}
		}
	}
	// Pid User(ID) DenyMode Access R/W Oplock SharePath Name Time(5 słów)
	for _, l := range strings.Split(locks, "\n") {
		f := strings.Fields(l)
		if len(f) < 13 || !connPIDRE.MatchString(f[0]) {
			continue
		}
		c := by[f[0]]
		if c == nil {
			continue
		}
		name := strings.Join(f[7:len(f)-5], " ")
		c.Files = append(c.Files, connSMBFile{Share: filepath.Base(f[6]), Path: name, Write: strings.Contains(f[4], "WR")})
	}
	return connSMBSorted(by)
}

func connSMBSorted(by map[string]*connSMB) []connSMB {
	out := []connSMB{}
	for _, c := range by {
		sort.Strings(c.Shares)
		sort.Slice(c.Files, func(i, j int) bool { return c.Files[i].Path < c.Files[j].Path })
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].User != out[j].User {
			return out[i].User < out[j].User
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func connSMBList() ([]connSMB, bool) {
	if !connSMBAvail() {
		return []connSMB{}, false
	}
	if out, err := connRun("smbstatus", "--json"); err == nil {
		if l, ok := connSMBJSON(out); ok {
			return l, true
		}
	}
	sess, _ := connRun("smbstatus", "-b")
	shares, _ := connRun("smbstatus", "-S")
	locks, _ := connRun("smbstatus", "-L")
	return connSMBText(sess, shares, locks), true
}

// ── SSH / konsola, NFS ───────────────────────────────────────────────────────

// who: "jan      pts/0        2026-12-21 10:00 (192.168.1.23)"
func connShells() []connShell {
	out, err := connRun("who")
	if err != nil {
		return []connShell{}
	}
	res := []connShell{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		s := connShell{User: f[0], TTY: f[1], Since: f[2] + " " + f[3]}
		if len(f) > 4 && strings.HasPrefix(f[len(f)-1], "(") {
			s.From = strings.Trim(f[len(f)-1], "()")
		}
		res = append(res, s)
	}
	return res
}

func connNFSClients() []connNFS {
	res := []connNFS{}
	ents, err := os.ReadDir(connNFSDir)
	if err != nil {
		return res
	}
	seen := map[string]bool{}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(connNFSDir, e.Name(), "info"))
		if err != nil {
			continue
		}
		var c connNFS
		for _, l := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				continue
			}
			v = strings.Trim(strings.TrimSpace(v), `"`)
			switch strings.TrimSpace(k) {
			case "address":
				c.IP = connIPOf(v)
			case "name":
				c.Name = v
			}
		}
		if c.IP != "" && !seen[c.IP] {
			seen[c.IP] = true
			res = append(res, c)
		}
	}
	return res
}

// ── API ──────────────────────────────────────────────────────────────────────

// GET  /api/connections
// POST /api/connections/panel/<id>/logout
// POST /api/connections/smb/<pid>/disconnect
// POST /api/connections/shell/<tty>/disconnect   (tty: pts-0)
func (s *Server) handleConnections(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/connections"), "/")
	myID := ""
	if c, err := r.Cookie("nimbus_session"); err == nil {
		myID = auth.SessionID(c.Value)
	}
	if rest == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		panel := []connPanel{}
		if s.auth != nil {
			list := connSessions(s)
			connActMu.Lock()
			for _, si := range list {
				a := connActivity[si.ID]
				panel = append(panel, connPanel{SessionInfo: si, IP: a.IP, Agent: a.Agent, LastAct: a.Last, Current: si.ID == myID})
			}
			connActMu.Unlock()
		}
		smb, smbOK := connSMBList()
		jsonOK(w, map[string]any{"panel": panel, "smb": smb, "smb_available": smbOK, "shell": connShells(), "nfs": connNFSClients()})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		jsonErr(w, "not found", http.StatusNotFound)
		return
	}
	kind, id, action := parts[0], parts[1], parts[2]
	switch {
	case kind == "panel" && action == "logout":
		if id == myID {
			jsonErr(w, "to Twoja sesja — użyj zwykłego wylogowania", http.StatusBadRequest)
			return
		}
		if s.auth == nil || !connLogout(s, id) {
			jsonErr(w, "ta sesja już wygasła", http.StatusNotFound)
			return
		}
		connActMu.Lock()
		delete(connActivity, id)
		connActMu.Unlock()
	case kind == "smb" && action == "disconnect":
		list, _ := connSMBList()
		found := false
		for _, c := range list {
			found = found || c.PID == id
		}
		if !found || !connPIDRE.MatchString(id) {
			jsonErr(w, "tego połączenia już nie ma", http.StatusNotFound)
			return
		}
		if out, err := connRun("kill", id); err != nil {
			jsonErr(w, "nie udało się rozłączyć: "+dockerCommandError(out, err), http.StatusConflict)
			return
		}
	case kind == "shell" && action == "disconnect":
		tty := strings.Replace(id, "-", "/", 1)
		found := false
		for _, c := range connShells() {
			found = found || c.TTY == tty
		}
		if !found || !connTTYRE.MatchString(tty) {
			jsonErr(w, "tej sesji już nie ma", http.StatusNotFound)
			return
		}
		if out, err := connRun("pkill", "-HUP", "-t", tty); err != nil {
			jsonErr(w, "nie udało się rozłączyć: "+dockerCommandError(out, err), http.StatusConflict)
			return
		}
	default:
		jsonErr(w, "not found", http.StatusNotFound)
		return
	}
	jsonOK(w, map[string]string{"status": "ok"})
}
