package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"net"
	"net/http"
	"regexp"
	"net/url"
	"nimbus/internal/sys"
	"strings"
	"sync"
	"strconv"
	"time"
)

func (s *Server) handleDockerHealth(w http.ResponseWriter, r *http.Request) {
	_, err := runCmd("docker", "info")
	jsonOK(w, map[string]any{"ok": err == nil})
}

func (s *Server) handleDockerStatus(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"active": serviceActive("docker"), "installed": isInstalled("docker")})
}

func (s *Server) handleDockerStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if out, err := runCmd("systemctl", "start", "docker"); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleDockerStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if out, err := runCmd("systemctl", "stop", "docker"); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleDockerRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if out, err := runCmd("systemctl", "restart", "docker"); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleDockerInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	// TODO: instalacja w tle bez raportowania błędu (fire-and-forget) — stan sprawdza status Dockera.
	go runCmd("bash", "-c", "curl -fsSL https://get.docker.com | sh")
	jsonOK(w, map[string]string{"status": "ok", "message": "Installing Docker..."})
}

func (s *Server) handleDockerCleanup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("docker", "system", "prune", "-f")
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}

func (s *Server) handleDockerConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]string{"config": readFileStr("/etc/docker/daemon.json")})
	case http.MethodPost:
		var req struct{ Config string `json:"config"` }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		// Nieprawidłowy JSON w daemon.json uniemożliwia start dockerd po restarcie.
		if strings.TrimSpace(req.Config) != "" && !json.Valid([]byte(req.Config)) { jsonErr(w, "daemon.json: nieprawidłowy JSON", http.StatusBadRequest); return }
		if err := os.MkdirAll("/etc/docker", 0755); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		if err := writeFile("/etc/docker/daemon.json", req.Config); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status": "ok", "restart_required": true, "message": "Zapisano. Zmiany zaczną działać po restarcie Dockera."})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDockerContainers(w http.ResponseWriter, r *http.Request) {
	conts, err := sys.DockerContainers()
	if err != nil { jsonErr(w, err.Error(), http.StatusServiceUnavailable); return }
	applyDockerStats(conts)
	jsonOK(w, map[string]any{"containers": conts})
}

func (s *Server) handleDockerContainerCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct {
		Image, Name, Network, Restart string
		Ports, Volumes, Env           []string
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Image == "" {
		jsonErr(w, "image required", http.StatusBadRequest); return
	}
	args := []string{"run", "-d"}
	if req.Name != "" { args = append(args, "--name", req.Name) }
	if req.Restart != "" { args = append(args, "--restart", req.Restart) }
	if req.Network != "" { args = append(args, "--network", req.Network) }
	for _, p := range req.Ports   { args = append(args, "-p", p) }
	for _, v := range req.Volumes { args = append(args, "-v", v) }
	for _, e := range req.Env    { args = append(args, "-e", e) }
	args = append(args, req.Image)
	out, err := runCmd("docker", args...)
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok", "id": strings.TrimSpace(out)})
}

func (s *Server) handleDockerContainerLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { jsonErr(w, "method not allowed", 405); return }
	id := pathSuffix(r, "/services/docker/container/logs/")
	if !validDockerID(id) { jsonErr(w, "invalid container id", 400); return }
	tail := r.URL.Query().Get("tail")
	if tail == "" { tail = "500" }
	n, err := strconv.Atoi(tail)
	if err != nil || n < 1 || n > 5000 { jsonErr(w, "tail must be between 1 and 5000", 400); return }
	out, err := runCmd("docker", "logs", "--tail", tail, "--timestamps", id)
	if err != nil { jsonErr(w, dockerCommandError(out, err), 500); return }
	jsonOK(w, map[string]any{"logs": strings.Split(out, "\n"), "id": id})
}

func (s *Server) handleDockerContainerStatus(w http.ResponseWriter, r *http.Request) {
	name := pathSuffix(r, "/services/docker/container/status/")
	out, _ := runCmd("docker", "inspect", "--format", "{{.State.Status}}", name)
	jsonOK(w, map[string]string{"name": name, "status": strings.TrimSpace(out)})
}

func (s *Server) handleDockerContainerAction(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(pathSuffix(r, "/services/docker/container/"), "/", 2)
	id, action := parts[0], ""
	if len(parts) == 2 { action = parts[1] }
	if !validDockerID(id) { jsonErr(w, "invalid container id", 400); return }
	var args []string
	switch action {
	case "start", "stop", "kill", "pause", "unpause", "restart":
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", 405); return }
		args = []string{action, id}
	case "config":
		if r.Method == http.MethodPut { s.updateDockerResources(w, r, id); return }
		if r.Method != http.MethodGet { jsonErr(w, "method not allowed", 405); return }
		args = []string{"inspect", id}
	case "connect-network":
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", 405); return }
		var req struct { Network string `json:"network"` }
		if json.NewDecoder(r.Body).Decode(&req) != nil || !validDockerID(req.Network) { jsonErr(w, "invalid network", 400); return }
		args = []string{"network", "connect", req.Network, id}
	case "mount-volume":
		jsonErr(w, "Zmiana montowań wymaga odtworzenia kontenera. Zmień konfigurację Compose.", 409); return
	case "":
		switch r.Method {
		case http.MethodGet: args = []string{"inspect", id}
		case http.MethodDelete:
			args = []string{"rm"}
			if r.URL.Query().Get("force") == "true" { args = append(args, "-f") }
			args = append(args, id)
		default: jsonErr(w, "method not allowed", 405); return
		}
	default: jsonErr(w, "unknown container action", 404); return
	}
	out, err := runCmd("docker", args...)
	if err != nil { jsonErr(w, dockerCommandError(out, err), 500); return }
	if args[0] == "inspect" { jsonOK(w, json.RawMessage(safeJSON(out))); return }
	jsonOK(w, map[string]string{"status":"ok", "output":out})
}

// dockerImageRef: ID (krótkie/pełne, z prefiksem sha256:), nazwa repozytorium,
// repo:tag lub repo@digest. Nie może zaczynać się od "-" (wstrzyknięcie opcji).
var dockerImageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.\-/:@]{0,254}$`)

type dockerImage struct {
	ID         string `json:"id"`
	ShortID    string `json:"short_id"`
	Repo       string `json:"repo"`
	Tag        string `json:"tag"`
	Ref        string `json:"ref"`
	Size       string `json:"size"`
	Created    string `json:"created"`
	Used       bool   `json:"used"`
	Containers int    `json:"containers"`
}

// dockerImageUsage zwraca liczbę kontenerów (również zatrzymanych) na pełne ID obrazu.
func dockerImageUsage() map[string]int {
	used := map[string]int{}
	ids, err := runCmd("docker", "ps", "-a", "-q", "--no-trunc")
	if err != nil || strings.TrimSpace(ids) == "" { return used }
	args := append([]string{"inspect", "--format", "{{.Image}}"}, strings.Fields(ids)...)
	out, _ := runCmd("docker", args...)
	for _, l := range strings.Split(out, "\n") { if l = strings.TrimSpace(l); strings.HasPrefix(l, "sha256:") { used[l]++ } }
	return used
}

func (s *Server) handleDockerImages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("docker", "images", "--no-trunc", "--format", "{{json .}}")
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusServiceUnavailable); return }
	usage := dockerImageUsage()
	imgs := []dockerImage{}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l == "" { continue }
		var raw struct{ ID, Repository, Tag, Size, CreatedSince string }
		if json.Unmarshal([]byte(l), &raw) != nil { continue }
		short := strings.TrimPrefix(raw.ID, "sha256:")
		if len(short) > 12 { short = short[:12] }
		im := dockerImage{ID: raw.ID, ShortID: short, Repo: raw.Repository, Tag: raw.Tag, Size: raw.Size, Created: raw.CreatedSince}
		// Obraz z tagiem usuwamy po repo:tag (usuwa tylko ten tag, gdy obraz ma ich kilka);
		// obraz bez tagu (<none>) wyłącznie po ID.
		if raw.Repository != "" && raw.Repository != "<none>" && raw.Tag != "" && raw.Tag != "<none>" {
			im.Ref = raw.Repository + ":" + raw.Tag
		} else { im.Ref = raw.ID }
		im.Containers = usage[raw.ID]
		im.Used = im.Containers > 0
		imgs = append(imgs, im)
	}
	jsonOK(w, map[string]any{"images": imgs})
}

func (s *Server) handleDockerImagePull(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct {
		Image  string `json:"image"`
		Update *bool  `json:"update_containers"` // domyślnie true
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	req.Image = strings.TrimSpace(req.Image)
	if !dockerImageRef.MatchString(req.Image) { jsonErr(w, "nieprawidłowa nazwa obrazu", http.StatusBadRequest); return }
	out, err := runCmd("docker", "pull", req.Image)
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusBadGateway); return }
	// Kontenery z tego obrazu dalej działają na starej wersji — odtwórz je z nową.
	updates := []dockerContainerUpdate{}
	if req.Update == nil || *req.Update { updates = updateContainersForImage(req.Image) }
	jsonOK(w, map[string]any{"status": "ok", "output": out, "containers": updates})
}

func (s *Server) handleDockerImageRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct {
		Image string `json:"image"`
		Force bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	req.Image = strings.TrimSpace(req.Image)
	if !dockerImageRef.MatchString(req.Image) { jsonErr(w, "nieprawidłowy identyfikator obrazu", http.StatusBadRequest); return }
	args := []string{"rmi"}
	if req.Force { args = append(args, "-f") }
	args = append(args, req.Image)
	out, err := runCmd("docker", args...)
	if err != nil {
		msg := dockerCommandError(out, err)
		code := http.StatusInternalServerError
		if strings.Contains(msg, "conflict") || strings.Contains(msg, "being used") || strings.Contains(msg, "must be forced") { code = http.StatusConflict }
		if strings.Contains(msg, "No such image") { code = http.StatusNotFound }
		jsonErr(w, msg, code); return
	}
	jsonOK(w, map[string]string{"status": "ok", "output": out})
}

func (s *Server) handleDockerImageSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q"); if q == "" { jsonErr(w, "q required", http.StatusBadRequest); return }
	out, _ := runCmd("docker", "search", "--format", `{"name":"{{.Name}}","description":"{{.Description}}","stars":"{{.StarCount}}","official":"{{.IsOfficial}}"}`, q)
	var res []json.RawMessage
	for _, l := range strings.Split(out, "\n") { if l = strings.TrimSpace(l); l != "" { res = append(res, json.RawMessage(l)) } }
	jsonOK(w, map[string]any{"results": res})
}

func (s *Server) handleDockerImageInspect(w http.ResponseWriter, r *http.Request) {
	id := pathSuffix(r, "/services/docker/images/inspect/")
	if !dockerImageRef.MatchString(id) { jsonErr(w, "nieprawidłowy identyfikator obrazu", http.StatusBadRequest); return }
	out, _ := runCmd("docker", "image", "inspect", id)
	jsonOK(w, json.RawMessage(safeJSON(out)))
}

func (s *Server) handleDockerImageHistory(w http.ResponseWriter, r *http.Request) {
	id := pathSuffix(r, "/services/docker/images/history/")
	if !dockerImageRef.MatchString(id) { jsonErr(w, "nieprawidłowy identyfikator obrazu", http.StatusBadRequest); return }
	out, _ := runCmd("docker", "history", "--no-trunc", id)
	jsonOK(w, map[string]string{"raw": out})
}

func (s *Server) handleDockerImageCleanup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("docker", "image", "prune", "-f")
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}

func (s *Server) handleDockerNetworks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out, _ := runCmd("docker", "network", "ls", "--format", `{"id":"{{.ID}}","name":"{{.Name}}","driver":"{{.Driver}}","scope":"{{.Scope}}"}`)
		var nets []json.RawMessage
		for _, l := range strings.Split(out, "\n") { if l = strings.TrimSpace(l); l != "" { nets = append(nets, json.RawMessage(l)) } }
		jsonOK(w, map[string]any{"networks": nets})
	case http.MethodPost:
		var req struct { Name, Driver, Subnet string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		if !validDockerID(req.Name) || (req.Driver != "" && !validDockerID(req.Driver)) { jsonErr(w, "nieprawidłowa nazwa sieci lub sterownika", http.StatusBadRequest); return }
		if req.Subnet != "" { if _, _, err := net.ParseCIDR(req.Subnet); err != nil { jsonErr(w, "nieprawidłowa podsieć (CIDR)", http.StatusBadRequest); return } }
		args := []string{"network", "create"}
		if req.Driver != "" { args = append(args, "--driver", req.Driver) }
		if req.Subnet != "" { args = append(args, "--subnet", req.Subnet) }
		args = append(args, req.Name)
		if out, err := runCmd("docker", args...); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDockerNetworkPrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("docker", "network", "prune", "-f")
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}

func (s *Server) handleDockerNetworkItem(w http.ResponseWriter, r *http.Request) {
	suffix := pathSuffix(r, "/services/docker/networks/")
	parts  := strings.SplitN(suffix, "/", 2)
	id     := parts[0]; action := ""; if len(parts) > 1 { action = parts[1] }
	if !validDockerID(id) { jsonErr(w, "invalid network id", http.StatusBadRequest); return }
	switch {
	case action == "inspect":
		out, err := runCmd("docker", "network", "inspect", id)
		if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, json.RawMessage(safeJSON(out)))
	case action == "disconnect-all":
		// Bez powłoki: wcześniej id trafiało do "bash -c" (wstrzyknięcie poleceń, także przez GET).
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		names, err := runCmd("docker", "network", "inspect", "-f", "{{range .Containers}}{{.Name}} {{end}}", id)
		if err != nil { jsonErr(w, dockerCommandError(names, err), http.StatusInternalServerError); return }
		var failed []string
		for _, n := range strings.Fields(names) {
			if out, err := runCmd("docker", "network", "disconnect", id, n); err != nil { failed = append(failed, n+": "+dockerCommandError(out, err)) }
		}
		if len(failed) > 0 { jsonErr(w, strings.Join(failed, "; "), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	case action == "" && r.Method == http.MethodDelete:
		if out, err := runCmd("docker", "network", "rm", id); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "unknown network action", http.StatusNotFound)
	}
}

// dockerVolumeUsage zwraca liczbę kontenerów (również zatrzymanych) korzystających z wolumenu.
func dockerVolumeUsage() map[string]int {
	used := map[string]int{}
	out, err := runCmd("docker", "ps", "-a", "--no-trunc", "--format", "{{.Mounts}}")
	if err != nil { return used }
	for _, l := range strings.Split(out, "\n") {
		for _, m := range strings.Split(l, ",") { if m = strings.TrimSpace(m); m != "" { used[m]++ } }
	}
	return used
}

func (s *Server) handleDockerVolumes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out, err := runCmd("docker", "volume", "ls", "--format", "{{json .}}")
		if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusServiceUnavailable); return }
		usage := dockerVolumeUsage()
		vols := []map[string]any{}
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l == "" { continue }
			var v struct{ Name, Driver, Mountpoint string }
			if json.Unmarshal([]byte(l), &v) != nil { continue }
			vols = append(vols, map[string]any{"name": v.Name, "driver": v.Driver, "mountpoint": v.Mountpoint, "containers": usage[v.Name]})
		}
		jsonOK(w, map[string]any{"volumes": vols})
	case http.MethodPost:
		var req struct { Name, Driver string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		if (req.Name != "" && !validDockerID(req.Name)) || (req.Driver != "" && !validDockerID(req.Driver)) { jsonErr(w, "nieprawidłowa nazwa wolumenu lub sterownika", http.StatusBadRequest); return }
		args := []string{"volume", "create"}
		if req.Driver != "" { args = append(args, "--driver", req.Driver) }
		if req.Name != "" { args = append(args, req.Name) }
		if out, err := runCmd("docker", args...); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDockerVolumeStats(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"volumes": []any{}})
}

func (s *Server) handleDockerVolumePrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("docker", "volume", "prune", "-f")
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}

func dockerVolumeMountpoint(name string) (string, error) {
	mp, err := runCmd("docker", "volume", "inspect", "--format", "{{.Mountpoint}}", name)
	mp = strings.TrimSpace(mp)
	if err != nil { return "", errors.New(dockerCommandError(mp, err)) }
	if !filepath.IsAbs(mp) { return "", errors.New("nieprawidłowy punkt montowania wolumenu") }
	return mp, nil
}

func (s *Server) handleDockerVolumeItem(w http.ResponseWriter, r *http.Request) {
	suffix := pathSuffix(r, "/services/docker/volumes/")
	parts  := strings.SplitN(suffix, "/", 2)
	name   := parts[0]; action := ""; if len(parts) > 1 { action = parts[1] }
	if !validDockerID(name) { jsonErr(w, "nieprawidłowa nazwa wolumenu", http.StatusBadRequest); return }
	switch {
	case action == "inspect":
		out, err := runCmd("docker", "volume", "inspect", name)
		if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusNotFound); return }
		jsonOK(w, json.RawMessage(safeJSON(out)))
	case action == "browse":
		mp, err := dockerVolumeMountpoint(name)
		if err != nil { jsonErr(w, err.Error(), http.StatusNotFound); return }
		out, _ := runCmd("ls", "-la", "--", mp)
		jsonOK(w, map[string]any{"mountpoint": mp, "files": out})
	case action == "mounts":
		jsonOK(w, map[string]any{"mounts": []any{}})
	case action == "mkdir":
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		var req struct{ Path string `json:"path"` }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" { jsonErr(w, "path required", http.StatusBadRequest); return }
		mp, err := dockerVolumeMountpoint(name)
		if err != nil { jsonErr(w, err.Error(), http.StatusNotFound); return }
		// Katalog musi pozostać wewnątrz wolumenu (bez "../").
		target := filepath.Join(mp, filepath.Clean("/"+req.Path))
		if target != mp && !strings.HasPrefix(target, mp+string(os.PathSeparator)) { jsonErr(w, "ścieżka poza wolumenem", http.StatusBadRequest); return }
		if err := os.MkdirAll(target, 0755); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok", "path": target})
	case action == "delete" || (action == "" && r.Method == http.MethodDelete):
		if r.Method != http.MethodPost && r.Method != http.MethodDelete { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		if r.URL.Query().Get("force") == "true" {
			// Usuń wyłącznie ZATRZYMANE kontenery korzystające z wolumenu; działających nie ruszamy.
			running, _ := runCmd("docker", "ps", "--filter", "volume="+name, "--format", "{{.Names}}")
			if strings.TrimSpace(running) != "" {
				jsonErr(w, "Wolumen jest używany przez działające kontenery: "+strings.Join(strings.Fields(running), ", ")+". Zatrzymaj je najpierw.", http.StatusConflict); return
			}
			stopped, _ := runCmd("docker", "ps", "-a", "--filter", "volume="+name, "--format", "{{.ID}}")
			for _, cid := range strings.Fields(stopped) {
				if out, err := runCmd("docker", "rm", cid); err != nil { jsonErr(w, "Nie można usunąć kontenera "+cid+": "+dockerCommandError(out, err), http.StatusConflict); return }
			}
		}
		out, err := runCmd("docker", "volume", "rm", name)
		if err != nil {
			msg := dockerCommandError(out, err)
			if strings.Contains(msg, "volume is in use") {
				jsonErr(w, "Wolumin jest używany przez zatrzymany kontener. Użyj przycisku 'Wymuś usunięcie'.", http.StatusConflict)
			} else {
				jsonErr(w, msg, http.StatusConflict)
			}
			return
		}
		jsonOK(w, map[string]string{"status": "ok", "name": name})
	default:
		// m.in. "copy" — nie zaimplementowane; wcześniej zwracało fałszywe "ok".
		jsonErr(w, "operacja nieobsługiwana: "+action, http.StatusNotImplemented)
	}
}

func (s *Server) handleDockerCompose(w http.ResponseWriter, r *http.Request) {
	s.listDockerProjects(w, r)
}

// POST /services/docker/compose — utwórz nowy stos (zapisz plik + docker compose up -d)
func (s *Server) handleDockerComposeCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Content string `json:"content"`
		Deploy  bool   `json:"deploy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		jsonErr(w, "name required", http.StatusBadRequest)
		return
	}

	if req.Content == "" {
		req.Content = "services:\n  app:\n    image: nginx:alpine\n    restart: unless-stopped\n"
	}

	file, out, err := createComposeStack(req.Name, req.Content, req.Deploy)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if req.Deploy {
		jsonOK(w, map[string]any{"status": "ok", "file": file, "output": out})
		return
	}
	jsonOK(w, map[string]any{"status": "ok", "file": file, "name": sanitizeStackName(req.Name)})
}

// sanitizeStackName oczyszcza nazwę stosu do bezpiecznych znaków — używane
// zarówno przy tworzeniu stosu od zera, jak i przy instalacji z szablonu.
func sanitizeStackName(name string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, name)
}

// createComposeStack zapisuje docker-compose.yml pod /opt/stacks/<name>/
// i opcjonalnie od razu go uruchamia ("docker compose up -d"). Wspólna
// logika dla "Nowy stos" (ręczny YAML) oraz instalacji z szablonu.
func createComposeStack(name, content string, deploy bool) (file string, output string, err error) {
	safeName := sanitizeStackName(name)
	if safeName == "" {
		return "", "", errors.New("invalid stack name")
	}

	if err := os.MkdirAll("/opt/stacks", 0755); err != nil {
		return "", "", errors.New("cannot create /opt/stacks: " + err.Error())
	}

	dir := "/opt/stacks/" + safeName
	file = dir + "/docker-compose.yml"

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", errors.New("cannot create stack dir " + dir + ": " + err.Error())
	}

	if err := writeFile(file, content); err != nil {
		return "", "", errors.New("cannot write file " + file + ": " + err.Error())
	}

	if deploy {
		out, runErr := runCmd("docker", "compose", "-f", file, "up", "-d")
		if runErr != nil {
			return file, out, errors.New(out)
		}
		return file, out, nil
	}
	return file, "", nil
}

func (s *Server) handleDockerComposeDeploy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct{ File string `json:"file"` }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.File) == "" { jsonErr(w, "file required", http.StatusBadRequest); return }
	out, err := runCmd("docker", "compose", "-f", req.File, "up", "-d")
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}

func (s *Server) handleDockerComposeAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

func (s *Server) handleDockerComposeItem(w http.ResponseWriter, r *http.Request) {
	suffix := pathSuffix(r, "/services/docker/compose/")

	// /services/docker/compose/create — POST tworzy nowy stos
	if suffix == "create" {
		s.handleDockerComposeCreate(w, r)
		return
	}

	// Dekoduj URL — pełna ścieżka może być zakodowana (%2F zamiast /)
	// Odkoduj ścieżkę — suffix może być:
	// 1. /opt/stacks/... (Go odkodował %2F → /)  → trzeba dodać /
	// 2. opt/stacks/...  (bez wiodącego /)        → trzeba dodać /
	// 3. zakodowany %2Fopt%2F...                  → QueryUnescape
	filename := suffix
	if decoded, err := url.QueryUnescape(suffix); err == nil {
		filename = decoded
	}
	// Upewnij się że ścieżka zaczyna od /
	if filename != "" && filename[0] != '/' {
		filename = "/" + filename
	}
	// Bezpieczeństwo — tylko pliki compose (nie dowolny *.yaml, np. /etc/netplan/*.yaml)
	filename = filepath.Clean(filename)
	if !isComposeFilePath(filename) {
		jsonErr(w, "nieprawidłowa ścieżka compose: "+filename, http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]string{"filename": filename, "content": readFileStr(filename)})
	case http.MethodPut:
		var req struct{ Content string `json:"content"` }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		if _, err := os.Stat(filename); err != nil { jsonErr(w, "plik compose nie istnieje: "+filename, http.StatusNotFound); return }
		if err := writeFile(filename, req.Content); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	case http.MethodDelete:
		// 1. docker compose down — zatrzymaj i usuń kontenery
		out, err := runCmd("docker", "compose", "-f", filename, "down", "--remove-orphans", "-v")
		if err != nil {
			// Spróbuj bez -v
			out, err = runCmd("docker", "compose", "-f", filename, "down", "--remove-orphans")
		}
		// Gdy plik istnieje, a "down" się nie udał — nie kasuj katalogu (kontenery dalej działają).
		if _, statErr := os.Stat(filename); err != nil && statErr == nil {
			jsonErr(w, "docker compose down nie powiódł się: "+dockerCommandError(out, err), http.StatusInternalServerError); return
		}
		// 2. Usuń katalog stosu — wyłącznie /opt/stacks/<nazwa>. Pliki compose wykryte
		// w /root, /home, /srv itp. zostają na miejscu (wcześniej RemoveAll mógł
		// skasować cały katalog domowy, a dla "/x.yml" nawet "/").
		dir := filepath.Clean(filepath.Dir(filename))
		removed := ""
		if filepath.Dir(dir) == "/opt/stacks" && filepath.Base(dir) != "." && filepath.Base(dir) != ".." {
			if rmErr := os.RemoveAll(dir); rmErr != nil { jsonErr(w, "nie udało się usunąć katalogu "+dir+": "+rmErr.Error(), http.StatusInternalServerError); return }
			removed = dir
		}
		jsonOK(w, map[string]any{"status": "ok", "output": out, "removed_dir": removed})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleDockerComposeFile — pobiera zawartość pliku compose po ścieżce
// GET /api/docker/compose-file?path=/opt/stacks/jellyfin/docker-compose.yml
// isComposeFilePath — bezwzględna ścieżka do pliku *.yml/*.yaml, którego nazwa zawiera
// "compose", poza katalogami systemowymi.
func isComposeFilePath(p string) bool {
	if !filepath.IsAbs(p) { return false }
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".yml" && ext != ".yaml" { return false }
	if !strings.Contains(strings.ToLower(filepath.Base(p)), "compose") { return false }
	for _, sysDir := range []string{"/etc/", "/proc/", "/sys/", "/boot/", "/dev/", "/usr/", "/bin/", "/sbin/", "/lib"} {
		if strings.HasPrefix(p, sysDir) { return false }
	}
	return true
}

func (s *Server) handleDockerComposeFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		jsonErr(w, "brak parametru path", http.StatusBadRequest)
		return
	}
	// Walidacja — tylko pliki compose
	path = filepath.Clean(path)
	if !isComposeFilePath(path) {
		jsonErr(w, "niedozwolony typ pliku", http.StatusForbidden)
		return
	}
	content, err := os.ReadFile(path)
	if err != nil { jsonErr(w, err.Error(), http.StatusNotFound); return }
	jsonOK(w, map[string]string{"content": string(content), "path": path})
}

func (s *Server) handleDockerComposeStream(w http.ResponseWriter, r *http.Request) {
	jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

// ── Docker stats background poller ───────────────────────────────────────────
// docker stats --no-stream blokuje ~1s — robimy to w tle, API zwraca z cache

var (
	_dockerStatsCache   []json.RawMessage
	_dockerStatsCacheMu sync.RWMutex
	_dockerStatsOnce    sync.Once
)

func startDockerStatsPoller() {
	_dockerStatsOnce.Do(func() {
		go func() {
			for {
				// Sprawdź czy Docker działa zanim odpytamy stats
				if _, err := runCmd("docker", "info"); err != nil {
					_dockerStatsCacheMu.Lock()
					_dockerStatsCache = nil
					_dockerStatsAt = time.Time{}
					_dockerStatsCacheMu.Unlock()
					time.Sleep(30 * time.Second)
					continue
				}
				out, err := runCmd("docker", "stats", "--no-stream", "--format",
					`{"id":"{{.ID}}","name":"{{.Name}}","cpu":"{{.CPUPerc}}","mem":"{{.MemUsage}}","net":"{{.NetIO}}","block":"{{.BlockIO}}"}`)
				if err == nil {
					var stats []json.RawMessage
					for _, l := range strings.Split(out, "\n") {
						if l = strings.TrimSpace(l); l != "" {
							stats = append(stats, json.RawMessage(l))
						}
					}
					_dockerStatsCacheMu.Lock()
					_dockerStatsCache = stats
					_dockerStatsAt = time.Now()
					_dockerStatsCacheMu.Unlock()
				}
				// 5s zamiast 2s — wystarczy dla live stats, mniej procesów
				time.Sleep(5 * time.Second)
			}
		}()
	})
}

func (s *Server) handleDockerStatsBatch(w http.ResponseWriter, r *http.Request) {
	startDockerStatsPoller()
	_dockerStatsCacheMu.RLock()
	stats := make([]json.RawMessage, len(_dockerStatsCache))
	copy(stats, _dockerStatsCache)
	_dockerStatsCacheMu.RUnlock()
	jsonOK(w, map[string]any{"stats": stats})
}

func (s *Server) handleDockerStatsContainer(w http.ResponseWriter, r *http.Request) {
	id := pathSuffix(r, "/services/docker/stats/container/")
	out, _ := runCmd("docker", "stats", "--no-stream", "--format", `{"id":"{{.ID}}","name":"{{.Name}}","cpu":"{{.CPUPerc}}","mem":"{{.MemUsage}}"}`, id)
	jsonOK(w, json.RawMessage(safeJSON(out)))
}

func (s *Server) handleDockerAutoUpdate(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:  jsonOK(w, map[string]any{"enabled": false})
	case http.MethodPost: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDockerAutoUpdateCheck(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"updates": []any{}})
}

func (s *Server) handleDockerRegistryList(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"registries": []any{}})
}

func (s *Server) handleDockerRegistryLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { Registry, Username, Password string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	if req.Username == "" || strings.HasPrefix(req.Username, "-") || strings.ContainsAny(req.Username, " \t\r\n") { jsonErr(w, "nieprawidłowa nazwa użytkownika", http.StatusBadRequest); return }
	if req.Registry != "" && !dockerImageRef.MatchString(req.Registry) { jsonErr(w, "nieprawidłowy adres rejestru", http.StatusBadRequest); return }
	args := []string{"login", "-u", req.Username, "--password-stdin"}
	if req.Registry != "" { args = append(args, req.Registry) }
	// Hasło przez stdin — bez powłoki (wcześniej "echo '<hasło>' | docker ..." pozwalało wstrzyknąć polecenia
	// i ujawniało hasło w liście procesów).
	out, err := runCmdInput(req.Password, "docker", args...)
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}

func (s *Server) handleDockerBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { Container, Path string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	if !validDockerID(req.Container) { jsonErr(w, "nieprawidłowy kontener", http.StatusBadRequest); return }
	dest := req.Path; if dest == "" { dest = "/var/backups/nimbus/" + req.Container + "-backup.tar" }
	dest = filepath.Clean(dest)
	if !filepath.IsAbs(dest) || !strings.HasSuffix(dest, ".tar") { jsonErr(w, "ścieżka musi być bezwzględna i kończyć się na .tar", http.StatusBadRequest); return }
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
	out, err := runCmd("docker", "export", "-o", dest, req.Container)
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "path": dest})
}

func (s *Server) handleDockerBackupList(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"backups": []any{}})
}

func (s *Server) handleDockerBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

func (s *Server) handleDockerBackupSchedule(w http.ResponseWriter, r *http.Request) {
	jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

func (s *Server) handleDockerBackupSchedules(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"schedules": []any{}})
}

func (s *Server) handleDockerBackupScheduleItem(w http.ResponseWriter, r *http.Request) {
	jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

func (s *Server) handleDockerBuilds(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"builds": []any{}})
}

func (s *Server) handleDockerBuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

func (s *Server) handleDockerBuildGitHub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
}

func (s *Server) handleDockerBuildItem(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{})
}

func (s *Server) handleServicesConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:  jsonOK(w, map[string]any{})
	case http.MethodPut:  jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// ─── Docker Inspect — GET /api/docker/inspect/:id ────────────────────────────

func (s *Server) handleDockerInspect(w http.ResponseWriter, r *http.Request) {
	id := pathSuffix(r, "/api/docker/inspect/")
	if id == "" {
		jsonErr(w, "container id required", http.StatusBadRequest)
		return
	}

	out, err := runCmd("docker", "inspect", id)
	if err != nil {
		jsonErr(w, "docker inspect failed: "+out, http.StatusInternalServerError)
		return
	}

	// docker inspect zwraca tablicę — weź pierwszy element
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &raw); err != nil || len(raw) == 0 {
		jsonErr(w, "failed to parse docker inspect output", http.StatusInternalServerError)
		return
	}

	var full map[string]json.RawMessage
	json.Unmarshal(raw[0], &full)

	// Wyciągnij przydatne pola do struktury

	// State
	var state struct {
		Status  string `json:"Status"`
		Running bool   `json:"Running"`
		Paused  bool   `json:"Paused"`
		Pid     int    `json:"Pid"`
	}
	if v, ok := full["State"]; ok {
		json.Unmarshal(v, &state)
	}

	// Config
	var cfg struct {
		Image  string            `json:"Image"`
		Env    []string          `json:"Env"`
		Labels map[string]string `json:"Labels"`
		Cmd    []string          `json:"Cmd"`
		User   string            `json:"User"`
	}
	if v, ok := full["Config"]; ok {
		json.Unmarshal(v, &cfg)
	}

	// NetworkSettings — w tym sieci kontenera
	var netSettings struct {
		IPAddress   string                     `json:"IPAddress"`
		MacAddress  string                     `json:"MacAddress"`
		Gateway     string                     `json:"Gateway"`
		Networks    map[string]json.RawMessage `json:"Networks"`
	}
	if v, ok := full["NetworkSettings"]; ok {
		json.Unmarshal(v, &netSettings)
	}
	var networkNames []string
	for netName := range netSettings.Networks {
		networkNames = append(networkNames, netName)
	}

	// Mounts
	type Mount struct {
		Type        string `json:"Type"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		Mode        string `json:"Mode"`
		RW          bool   `json:"RW"`
	}
	var mounts []Mount
	if v, ok := full["Mounts"]; ok {
		json.Unmarshal(v, &mounts)
	}

	// HostConfig — Ports, RestartPolicy, Binds, NanoCpus
	var hostCfg struct {
		PortBindings  map[string]json.RawMessage `json:"PortBindings"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		Memory    int64    `json:"Memory"`
		NanoCpus  int64    `json:"NanoCpus"`
		CPUShares int64    `json:"CpuShares"`
		Binds     []string `json:"Binds"`
	}
	if v, ok := full["HostConfig"]; ok {
		json.Unmarshal(v, &hostCfg)
	}

	// Ports — zbierz jako czytelny string
	var ports []string
	for k, v := range hostCfg.PortBindings {
		var bindings []struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		}
		if json.Unmarshal(v, &bindings) == nil {
			for _, b := range bindings {
				if b.HostPort != "" {
					host := b.HostIP
					if host == "" || host == "0.0.0.0" {
						host = "*"
					}
					ports = append(ports, host+":"+b.HostPort+"->"+k)
				}
			}
		}
	}

	// ID i Name
	var contID, contName string
	if v, ok := full["Id"]; ok {
		json.Unmarshal(v, &contID)
	}
	if v, ok := full["Name"]; ok {
		json.Unmarshal(v, &contName)
		contName = strings.TrimPrefix(contName, "/")
	}

	// Created
	var created string
	if v, ok := full["Created"]; ok {
		json.Unmarshal(v, &created)
	}

	jsonOK(w, map[string]any{
		"id":             contID,
		"name":           contName,
		"image":          cfg.Image,
		"created":        created,
		"state":          state.Status,
		"running":        state.Running,
		"pid":            state.Pid,
		"env":            cfg.Env,
		"labels":         cfg.Labels,
		"cmd":            cfg.Cmd,
		"user":           cfg.User,
		"ports":          ports,
		"restart_policy": hostCfg.RestartPolicy.Name,
		"memory_limit":   hostCfg.Memory,
		"cpu_shares":     hostCfg.CPUShares,
		"mounts":         mounts,
		"binds":          hostCfg.Binds,
		"network_names":  networkNames,
		"nano_cpus":      hostCfg.NanoCpus,
		"network": map[string]any{
			"ip":      netSettings.IPAddress,
			"mac":     netSettings.MacAddress,
			"gateway": netSettings.Gateway,
		},
		"raw": raw[0],
	})
}

// ─── Docker Exec — POST /api/docker/exec/:id ─────────────────────────────────
// Uruchamia pojedyncze polecenie w kontenerze przez docker exec
// Body: {"cmd": "ls -la /etc"}
// Zwraca: {"output":"...","exit_code":0}

func (s *Server) handleDockerExec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := pathSuffix(r, "/api/docker/exec/")
	if id == "" {
		jsonErr(w, "container id required", http.StatusBadRequest)
		return
	}
	var req struct {
		Cmd string `json:"cmd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Cmd == "" {
		jsonErr(w, "cmd required", http.StatusBadRequest)
		return
	}

	// Uruchom przez docker exec z /bin/sh -c żeby obsłużyć pipelines/redirects
	out, err := runCmd("docker", "exec", id, "/bin/sh", "-c", req.Cmd)
	exitCode := 0
	if err != nil {
		exitCode = 1
	}
	jsonOK(w, map[string]any{
		"output":    out,
		"exit_code": exitCode,
	})
}

// ═══════════════════════════════════════════════════════════════════════════
// Docker Templates — gotowe szablony aplikacji do zainstalowania jednym klikiem
// GET  /services/docker/templates          — lista dostępnych szablonów
// POST /services/docker/templates/install  — zapisuje docker-compose.yml
//      wygenerowany z szablonu (podstawiając zmienne) i wdraża go
// ═══════════════════════════════════════════════════════════════════════════

// TemplateVar — pojedyncze pole konfiguracyjne szablonu (np. port, ścieżka).
// Placeholder w polu Compose ma postać {{KLUCZ}} i jest podmieniany przy
// instalacji na wartość podaną przez użytkownika (albo Default, jeśli pusta).
type TemplateVar struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Default string `json:"default"`
}

// DockerTemplate — definicja gotowej aplikacji do zainstalowania.
type DockerTemplate struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Category    string        `json:"category"`
	Icon        string        `json:"icon"`
	Compose     string        `json:"compose"`
	Vars        []TemplateVar `json:"vars"`
}

// dockerTemplates — wbudowana biblioteka szablonów. Każdy wpis to kompletny
// docker-compose.yml z placeholderami {{...}} podmienianymi przy instalacji.
var dockerTemplates = []DockerTemplate{
	{
		ID: "portainer", Name: "Portainer", Category: "Zarządzanie", Icon: "settings",
		Description: "Graficzny panel do zarządzania Dockerem (kontenery, obrazy, sieci) przez przeglądarkę.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "9000"},
		},
		Compose: "services:\n" +
			"  portainer:\n" +
			"    image: portainer/portainer-ce:latest\n" +
			"    restart: unless-stopped\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:9000\"\n" +
			"    volumes:\n" +
			"      - /var/run/docker.sock:/var/run/docker.sock\n" +
			"      - portainer_data:/data\n" +
			"volumes:\n" +
			"  portainer_data:\n",
	},
	{
		ID: "jellyfin", Name: "Jellyfin", Category: "Multimedia", Icon: "play",
		Description: "Serwer multimediów (filmy, seriale, muzyka) ze streamingiem do dowolnego urządzenia.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "8096"},
			{Key: "MEDIA_PATH", Label: "Ścieżka do biblioteki mediów", Default: "/srv/media"},
			{Key: "TZ", Label: "Strefa czasowa", Default: "Europe/Warsaw"},
		},
		Compose: "services:\n" +
			"  jellyfin:\n" +
			"    image: jellyfin/jellyfin:latest\n" +
			"    restart: unless-stopped\n" +
			"    environment:\n" +
			"      - TZ={{TZ}}\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:8096\"\n" +
			"    volumes:\n" +
			"      - jellyfin_config:/config\n" +
			"      - jellyfin_cache:/cache\n" +
			"      - {{MEDIA_PATH}}:/media\n" +
			"volumes:\n" +
			"  jellyfin_config:\n" +
			"  jellyfin_cache:\n",
	},
	{
		ID: "nextcloud", Name: "Nextcloud", Category: "Pliki", Icon: "folder",
		Description: "Prywatna chmura plików — synchronizacja, kalendarz, kontakty (jak własny Dropbox).",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "8080"},
			{Key: "DATA_PATH", Label: "Ścieżka do danych", Default: "/srv/nextcloud"},
		},
		Compose: "services:\n" +
			"  nextcloud:\n" +
			"    image: nextcloud:latest\n" +
			"    restart: unless-stopped\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:80\"\n" +
			"    volumes:\n" +
			"      - {{DATA_PATH}}:/var/www/html\n",
	},
	{
		ID: "pihole", Name: "Pi-hole", Category: "Sieć", Icon: "shield",
		Description: "Blokowanie reklam i trackerów w całej sieci na poziomie DNS.",
		Vars: []TemplateVar{
			{Key: "WEB_PORT", Label: "Port panelu WWW", Default: "8081"},
			{Key: "PASSWORD", Label: "Hasło do panelu", Default: "changeme"},
			{Key: "TZ", Label: "Strefa czasowa", Default: "Europe/Warsaw"},
		},
		Compose: "services:\n" +
			"  pihole:\n" +
			"    image: pihole/pihole:latest\n" +
			"    restart: unless-stopped\n" +
			"    environment:\n" +
			"      - TZ={{TZ}}\n" +
			"      - WEBPASSWORD={{PASSWORD}}\n" +
			"    ports:\n" +
			"      - \"53:53/tcp\"\n" +
			"      - \"53:53/udp\"\n" +
			"      - \"{{WEB_PORT}}:80\"\n" +
			"    volumes:\n" +
			"      - pihole_etc:/etc/pihole\n" +
			"      - pihole_dnsmasq:/etc/dnsmasq.d\n" +
			"    cap_add:\n" +
			"      - NET_ADMIN\n" +
			"volumes:\n" +
			"  pihole_etc:\n" +
			"  pihole_dnsmasq:\n",
	},
	{
		ID: "vaultwarden", Name: "Vaultwarden", Category: "Bezpieczeństwo", Icon: "key",
		Description: "Lekki, samodzielnie hostowany serwer haseł kompatybilny z klientami Bitwarden.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "8082"},
		},
		Compose: "services:\n" +
			"  vaultwarden:\n" +
			"    image: vaultwarden/server:latest\n" +
			"    restart: unless-stopped\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:80\"\n" +
			"    volumes:\n" +
			"      - vaultwarden_data:/data\n" +
			"volumes:\n" +
			"  vaultwarden_data:\n",
	},
	{
		ID: "homeassistant", Name: "Home Assistant", Category: "Automatyka domowa", Icon: "settings",
		Description: "Centrum automatyki domowej — integracja czujników, urządzeń IoT i scenariuszy.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "8123"},
			{Key: "TZ", Label: "Strefa czasowa", Default: "Europe/Warsaw"},
		},
		Compose: "services:\n" +
			"  homeassistant:\n" +
			"    image: ghcr.io/home-assistant/home-assistant:stable\n" +
			"    restart: unless-stopped\n" +
			"    environment:\n" +
			"      - TZ={{TZ}}\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:8123\"\n" +
			"    volumes:\n" +
			"      - homeassistant_config:/config\n" +
			"volumes:\n" +
			"  homeassistant_config:\n",
	},
	{
		ID: "qbittorrent", Name: "qBittorrent", Category: "Multimedia", Icon: "download",
		Description: "Klient torrent z panelem WWW, przydatny do pobierania w tle na serwerze.",
		Vars: []TemplateVar{
			{Key: "WEB_PORT", Label: "Port panelu WWW", Default: "8083"},
			{Key: "TORRENT_PORT", Label: "Port ruchu torrent", Default: "6881"},
			{Key: "DOWNLOADS_PATH", Label: "Ścieżka pobierania", Default: "/srv/downloads"},
			{Key: "TZ", Label: "Strefa czasowa", Default: "Europe/Warsaw"},
		},
		Compose: "services:\n" +
			"  qbittorrent:\n" +
			"    image: lscr.io/linuxserver/qbittorrent:latest\n" +
			"    restart: unless-stopped\n" +
			"    environment:\n" +
			"      - TZ={{TZ}}\n" +
			"      - WEBUI_PORT={{WEB_PORT}}\n" +
			"    ports:\n" +
			"      - \"{{WEB_PORT}}:{{WEB_PORT}}\"\n" +
			"      - \"{{TORRENT_PORT}}:{{TORRENT_PORT}}\"\n" +
			"      - \"{{TORRENT_PORT}}:{{TORRENT_PORT}}/udp\"\n" +
			"    volumes:\n" +
			"      - qbittorrent_config:/config\n" +
			"      - {{DOWNLOADS_PATH}}:/downloads\n" +
			"volumes:\n" +
			"  qbittorrent_config:\n",
	},
	{
		ID: "uptimekuma", Name: "Uptime Kuma", Category: "Monitoring", Icon: "thermometer",
		Description: "Monitorowanie dostępności usług i stron z powiadomieniami przy awarii.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "3001"},
		},
		Compose: "services:\n" +
			"  uptime-kuma:\n" +
			"    image: louislam/uptime-kuma:latest\n" +
			"    restart: unless-stopped\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:3001\"\n" +
			"    volumes:\n" +
			"      - uptimekuma_data:/app/data\n" +
			"volumes:\n" +
			"  uptimekuma_data:\n",
	},
	{
		ID: "nginx-proxy-manager", Name: "Nginx Proxy Manager", Category: "Sieć", Icon: "globe",
		Description: "Reverse proxy z certyfikatami SSL (Let's Encrypt) zarządzany przez panel WWW.",
		Vars: []TemplateVar{
			{Key: "ADMIN_PORT", Label: "Port panelu admina", Default: "81"},
			{Key: "HTTP_PORT", Label: "Port HTTP", Default: "80"},
			{Key: "HTTPS_PORT", Label: "Port HTTPS", Default: "443"},
		},
		Compose: "services:\n" +
			"  npm:\n" +
			"    image: jc21/nginx-proxy-manager:latest\n" +
			"    restart: unless-stopped\n" +
			"    ports:\n" +
			"      - \"{{HTTP_PORT}}:80\"\n" +
			"      - \"{{HTTPS_PORT}}:443\"\n" +
			"      - \"{{ADMIN_PORT}}:81\"\n" +
			"    volumes:\n" +
			"      - npm_data:/data\n" +
			"      - npm_letsencrypt:/etc/letsencrypt\n" +
			"volumes:\n" +
			"  npm_data:\n" +
			"  npm_letsencrypt:\n",
	},
	{
		ID: "grafana", Name: "Grafana", Category: "Monitoring", Icon: "log",
		Description: "Dashboardy i wizualizacja metryk — najczęściej łączony z Prometheusem lub InfluxDB.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "3000"},
		},
		Compose: "services:\n" +
			"  grafana:\n" +
			"    image: grafana/grafana:latest\n" +
			"    restart: unless-stopped\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:3000\"\n" +
			"    volumes:\n" +
			"      - grafana_data:/var/lib/grafana\n" +
			"volumes:\n" +
			"  grafana_data:\n",
	},
	{
		ID: "watchtower", Name: "Watchtower", Category: "Zarządzanie", Icon: "refresh",
		Description: "Automatycznie aktualizuje obrazy uruchomionych kontenerów, gdy pojawi się nowa wersja.",
		Vars: []TemplateVar{
			{Key: "INTERVAL", Label: "Interwał sprawdzania (sekundy)", Default: "86400"},
		},
		Compose: "services:\n" +
			"  watchtower:\n" +
			"    image: containrrr/watchtower:latest\n" +
			"    restart: unless-stopped\n" +
			"    environment:\n" +
			"      - WATCHTOWER_POLL_INTERVAL={{INTERVAL}}\n" +
			"      - WATCHTOWER_CLEANUP=true\n" +
			"    volumes:\n" +
			"      - /var/run/docker.sock:/var/run/docker.sock\n",
	},
	{
		ID: "code-server", Name: "code-server", Category: "Deweloperskie", Icon: "terminal",
		Description: "VS Code działający w przeglądarce — kodowanie zdalnie z dowolnego urządzenia.",
		Vars: []TemplateVar{
			{Key: "PORT", Label: "Port WWW", Default: "8443"},
			{Key: "PASSWORD", Label: "Hasło logowania", Default: "changeme"},
			{Key: "PROJECTS_PATH", Label: "Ścieżka do projektów", Default: "/srv/projects"},
		},
		Compose: "services:\n" +
			"  code-server:\n" +
			"    image: lscr.io/linuxserver/code-server:latest\n" +
			"    restart: unless-stopped\n" +
			"    environment:\n" +
			"      - PASSWORD={{PASSWORD}}\n" +
			"    ports:\n" +
			"      - \"{{PORT}}:8443\"\n" +
			"    volumes:\n" +
			"      - codeserver_config:/config\n" +
			"      - {{PROJECTS_PATH}}:/config/workspace\n" +
			"volumes:\n" +
			"  codeserver_config:\n",
	},
}

// GET /services/docker/templates — lista dostępnych szablonów
func (s *Server) handleDockerTemplates(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"templates": dockerTemplates})
}

// POST /services/docker/templates/install
// Body: {"id":"jellyfin","name":"jellyfin","vars":{"PORT":"8096",...},"deploy":true}
func (s *Server) handleDockerTemplateInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID     string            `json:"id"`
		Name   string            `json:"name"`
		Vars   map[string]string `json:"vars"`
		Deploy *bool             `json:"deploy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		jsonErr(w, "id required", http.StatusBadRequest)
		return
	}

	var tpl *DockerTemplate
	for i := range dockerTemplates {
		if dockerTemplates[i].ID == req.ID {
			tpl = &dockerTemplates[i]
			break
		}
	}
	if tpl == nil {
		jsonErr(w, "nieznany szablon: "+req.ID, http.StatusNotFound)
		return
	}

	stackName := req.Name
	if stackName == "" {
		stackName = tpl.ID
	}

	// Podstaw zmienne — brakujące pola wypełnij domyślnymi wartościami szablonu
	content := tpl.Compose
	for _, v := range tpl.Vars {
		val := ""
		if req.Vars != nil {
			val = strings.TrimSpace(req.Vars[v.Key])
		}
		if val == "" {
			val = v.Default
		}
		content = strings.ReplaceAll(content, "{{"+v.Key+"}}", val)
	}

	deploy := true // domyślnie od razu uruchamiamy zainstalowaną aplikację
	if req.Deploy != nil {
		deploy = *req.Deploy
	}

	file, out, err := createComposeStack(stackName, content, deploy)
	if err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{
		"status": "ok",
		"name":   sanitizeStackName(stackName),
		"file":   file,
		"output": out,
	})
}
