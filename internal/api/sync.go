package api

import (
	"crypto/rand"\n\t"encoding/hex"\n\t"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const syncConfigPath = "/etc/nas-panel/sync.json"

type syncProfile struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	LocalPath       string   `json:"local_path"`
	RemotePath      string   `json:"remote_path"`
	RemoteServerID  string   `json:"remote_server_id"`
	Mode            string   `json:"mode"`
	Enabled         bool     `json:"enabled"`
}

var (
	syncProfiles   = map[string]syncProfile{}
	syncProfilesMu sync.Mutex
)

func init() { loadSyncProfiles() }

func loadSyncProfiles() {
	data, err := os.ReadFile(syncConfigPath)
	if err != nil { return }
	var list []syncProfile
	if json.Unmarshal(data, &list) != nil { return }
	syncProfilesMu.Lock()
	defer syncProfilesMu.Unlock()
	for _, p := range list { syncProfiles[p.ID] = p }
}

func saveSyncProfiles() error {
	syncProfilesMu.Lock()
	list := make([]syncProfile, 0, len(syncProfiles))
	for _, p := range syncProfiles { list = append(list, p) }
	syncProfilesMu.Unlock()
	if err := os.MkdirAll("/etc/nas-panel", 0755); err != nil { return err }
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil { return err }
	return os.WriteFile(syncConfigPath, data, 0600)
}

type syncStatus struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Healthy   bool   `json:"healthy"`
	Version   string `json:"version,omitempty"`
	DeviceID  string `json:"device_id,omitempty"`
	Error     string `json:"error,omitempty"`
}

func commandOutput(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil { return "" }
	return strings.TrimSpace(string(out))
}

func localSyncStatus() syncStatus {
	var st syncStatus
	if _, err := exec.LookPath("syncthing"); err != nil {
		return st
	}
	st.Installed = true
	st.Version = commandOutput("syncthing", "--version")
	st.DeviceID = commandOutput("syncthing", "--device-id")
	st.Running = commandOutput("systemctl", "is-active", "syncthing") == "active"
	if st.Running {
		out, err := exec.Command("curl", "-fsS", "--max-time", "2", "http://127.0.0.1:8384/rest/noauth/health").CombinedOutput()
		st.Healthy = err == nil && strings.Contains(string(out), "OK")
	}
	return st
}

func remoteSyncStatus(srv remoteServer) syncStatus {
	var st syncStatus
	out, err := sshRun(srv, "if command -v syncthing >/dev/null 2>&1; then echo INSTALLED; syncthing --version 2>/dev/null | head -1; syncthing --device-id 2>/dev/null | head -1; if systemctl is-active --quiet syncthing 2>/dev/null; then echo RUNNING; if curl -fsS --max-time 2 http://127.0.0.1:8384/rest/noauth/health 2>/dev/null | grep -q OK; then echo HEALTHY; fi; fi; fi")
	if err != nil { st.Error = err.Error(); return st }
	lines := strings.Split(out, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		switch {
		case line == "INSTALLED": st.Installed = true
		case line == "RUNNING": st.Running = true
		case line == "HEALTHY": st.Healthy = true
		case strings.HasPrefix(line, "syncthing "): st.Version = line
		case strings.Count(line, "-") >= 6 && len(strings.ReplaceAll(line, "-", "")) >= 50: st.DeviceID = line
		}
	}
	return st
}

func (s *Server) handleLocalSync(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, localSyncStatus())
	case http.MethodPost:
		if r.URL.Query().Get("action") != "install" && r.URL.Query().Get("action") != "restart" {
			jsonErr(w, "unsupported action", http.StatusBadRequest); return
		}
		action := r.URL.Query().Get("action")
		var out string
		if action == "install" {
			out = commandOutput("sh", "-c", "if [ \"$(id -u)\" = 0 ]; then apt-get update && apt-get install -y syncthing; else sudo -n apt-get update && sudo -n apt-get install -y syncthing; fi && systemctl enable --now syncthing")
		} else {
			out = commandOutput("systemctl", "restart", "syncthing")
		}
		if out == "" && action == "install" && !localSyncStatus().Installed {
			jsonErr(w, "instalacja Syncthing nie powiodła się", http.StatusInternalServerError); return
		}
		jsonOK(w, map[string]any{"status":"ok","output":out,"sync":localSyncStatus()})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}


func shellQuote(v string) string {
    return "'" + strings.ReplaceAll(v, "'", "'\\''") + "'"
}

func safeSyncPath(p string) bool {
    p = strings.TrimSpace(p)
    if !strings.HasPrefix(p, "/") || strings.Contains(p, "\x00") { return false }
    clean := strings.TrimRight(p, "/")
    switch clean {
    case "", "/etc", "/boot", "/dev", "/proc", "/sys", "/run", "/usr", "/bin", "/sbin", "/lib", "/lib64":
        return false
    }
    return true
}

func localSyncthing(args ...string) (string, error) {
    out, err := exec.Command("syncthing", args...).CombinedOutput()
    msg := strings.TrimSpace(string(out))
    if err != nil { return msg, fmt.Errorf("syncthing: %w: %s", err, msg) }
    return msg, nil
}

func newSyncFolderID() string {
    buf := make([]byte, 10)
    if _, err := rand.Read(buf); err != nil { return fmt.Sprintf("nimbus-%d", time.Now().UnixNano()) }
    return "nimbus-" + hex.EncodeToString(buf)
}

func (s *Server) pairSyncthing(w http.ResponseWriter, r *http.Request, srv remoteServer) {
    if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
    var req map[string]string
    if json.NewDecoder(r.Body).Decode(&req) != nil || !safeSyncPath(req["local_path"]) || !safeSyncPath(req["remote_path"]) {
        jsonErr(w, "prawidłowe ścieżki absolutne są wymagane", http.StatusBadRequest); return
    }
    if _, err := exec.LookPath("syncthing"); err != nil { jsonErr(w, "Syncthing nie jest zainstalowany na tym serwerze", http.StatusPreconditionFailed); return }
    remote := remoteSyncStatus(srv)
    if !remote.Installed || !remote.Running { jsonErr(w, "Syncthing na zdalnym serwerze nie jest gotowy", http.StatusPreconditionFailed); return }
    localID, err := localSyncthing("--device-id")
    if err != nil { jsonErr(w, err.Error(), http.StatusBadGateway); return }
    remoteID, err := sshRun(srv, "syncthing --device-id")
    if err != nil { jsonErr(w, err.Error(), http.StatusBadGateway); return }
    localID, remoteID = strings.TrimSpace(localID), strings.TrimSpace(remoteID)
    if localID == "" || remoteID == "" { jsonErr(w, "nie udało się pobrać Device ID", http.StatusBadGateway); return }
    folderID := newSyncFolderID()
    label := req["name"]
    if label == "" { label = srv.Name + " · " + req["local_path"] }
    localCmds := [][]string{
        {"cli","config","devices","add","--device-id",remoteID,"--name",srv.Name},
        {"cli","config","folders","add","--id",folderID,"--label",label,"--path",req["local_path"]},
        {"cli","config","folders",folderID,"devices","add","--device-id",remoteID},
    }
    for _, args := range localCmds {
        if _, err := localSyncthing(args...); err != nil && !strings.Contains(strings.ToLower(err.Error()), "already exists") { jsonErr(w, err.Error(), http.StatusBadGateway); return }
    }
    remoteCmds := []string{
        "mkdir -p -- " + shellQuote(req["remote_path"]),
        "syncthing cli config devices add --device-id " + shellQuote(localID) + " --name " + shellQuote("Nimbus · "+srv.Name),
        "syncthing cli config folders add --id " + shellQuote(folderID) + " --label " + shellQuote(label) + " --path " + shellQuote(req["remote_path"]),
        "syncthing cli config folders " + shellQuote(folderID) + " devices add --device-id " + shellQuote(localID),
    }
    for _, cmd := range remoteCmds {
        if _, err := sshRun(srv, cmd); err != nil && !strings.Contains(strings.ToLower(err.Error()), "already exists") { jsonErr(w, err.Error(), http.StatusBadGateway); return }
    }
    profile := syncProfile{ID:folderID, Name:label, LocalPath:req["local_path"], RemotePath:req["remote_path"], RemoteServerID:srv.ID, Mode:"sendreceive", Enabled:true}
    syncProfilesMu.Lock(); syncProfiles[profile.ID] = profile; syncProfilesMu.Unlock()
    if err := saveSyncProfiles(); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
    jsonOK(w, map[string]any{"status":"ok","profile":profile,"local_device_id":localID,"remote_device_id":remoteID})
}
func (s *Server) handleServerSync(w http.ResponseWriter, r *http.Request, srv remoteServer) {
	action := strings.TrimPrefix(pathSuffix(r, "/api/servers/"+srv.ID+"/"), "sync")
	action = strings.TrimPrefix(action, "/")
	if action == "" { action = "status" }

	switch action {
	case "pair":
		s.pairSyncthing(w, r, srv)
	case "status":
		if r.Method != http.MethodGet { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		jsonOK(w, remoteSyncStatus(srv))
	case "install":
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		out, err := sshRun(srv, "if [ \"$(id -u)\" = 0 ]; then apt-get update && apt-get install -y syncthing; else sudo -n apt-get update && sudo -n apt-get install -y syncthing; fi && systemctl enable --now syncthing")
		if err != nil { jsonErr(w, err.Error(), http.StatusBadGateway); return }
		jsonOK(w, map[string]any{"status":"ok","output":out,"sync":remoteSyncStatus(srv)})
	case "restart":
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		out, err := sshRun(srv, "systemctl restart syncthing")
		if err != nil { jsonErr(w, err.Error(), http.StatusBadGateway); return }
		jsonOK(w, map[string]any{"status":"ok","output":out,"sync":remoteSyncStatus(srv)})
	default:
		jsonErr(w, "unknown sync action", http.StatusNotFound)
	}
}

func (s *Server) handleSyncProfiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		syncProfilesMu.Lock()
		list := make([]syncProfile, 0, len(syncProfiles))
		for _, p := range syncProfiles { list = append(list, p) }
		syncProfilesMu.Unlock()
		jsonOK(w, map[string]any{"profiles":list})
	case http.MethodPost:
		var p syncProfile
		if json.NewDecoder(r.Body).Decode(&p) != nil || p.LocalPath == "" || p.RemotePath == "" || p.RemoteServerID == "" {
			jsonErr(w, "local_path, remote_path and remote_server_id are required", http.StatusBadRequest); return
		}
		if !strings.HasPrefix(p.LocalPath, "/") || !strings.HasPrefix(p.RemotePath, "/") {
			jsonErr(w, "paths must be absolute", http.StatusBadRequest); return
		}
		if p.ID == "" { p.ID = fmt.Sprintf("sync-%d", time.Now().UnixNano()) }
		if p.Name == "" { p.Name = p.LocalPath + " → " + p.RemotePath }
		if p.Mode == "" { p.Mode = "sendreceive" }
		p.Enabled = true
		syncProfilesMu.Lock(); syncProfiles[p.ID] = p; syncProfilesMu.Unlock()
		if err := saveSyncProfiles(); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, p)
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
