package api

import (
	"encoding/json"
	"fmt"
	"net/http"\n\t"os"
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

func (s *Server) handleServerSync(w http.ResponseWriter, r *http.Request, srv remoteServer) {
	action := strings.TrimPrefix(pathSuffix(r, "/api/servers/"+srv.ID+"/"), "sync")
	action = strings.TrimPrefix(action, "/")
	if action == "" { action = "status" }

	switch action {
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
