package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Serwer rsync (rsync --daemon, usługa systemd "rsync"). Nimbus trzyma
// moduły w /etc/nas-panel/rsyncd.json i z nich generuje /etc/rsyncd.conf.
// Hasła użytkowników rsync są tylko w /etc/rsyncd.secrets (0600) — API
// nigdy ich nie zwraca.

type RsyncModule struct {
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Comment    string   `json:"comment"`
	ReadOnly   bool     `json:"read_only"`
	HostsAllow string   `json:"hosts_allow"`
	Users      []string `json:"users"`
}

type RsyncConfig struct {
	Port    int           `json:"port"`
	Modules []RsyncModule `json:"modules"`
}

var (
	rsyncConfigFile  = "/etc/nas-panel/rsyncd.json"
	rsyncConfPath    = "/etc/rsyncd.conf"
	rsyncSecretsPath = "/etc/rsyncd.secrets"
	rsyncMu          sync.Mutex

	rsyncModuleRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	rsyncUserRE   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)
	rsyncHostRE   = regexp.MustCompile(`^[0-9A-Za-z.:/*_-]+$`)
)

const rsyncManagedHeader = "# Zarządzane przez Nimbus — ręczne zmiany zostaną nadpisane"

func loadRsyncConfig() RsyncConfig {
	cfg := RsyncConfig{Port: 873, Modules: []RsyncModule{}}
	if b, err := os.ReadFile(rsyncConfigFile); err == nil {
		json.Unmarshal(b, &cfg)
	}
	if cfg.Port == 0 { cfg.Port = 873 }
	if cfg.Modules == nil { cfg.Modules = []RsyncModule{} }
	for i := range cfg.Modules {
		if cfg.Modules[i].Users == nil { cfg.Modules[i].Users = []string{} }
	}
	return cfg
}

// readRsyncSecrets zwraca użytkownik -> hasło.
func readRsyncSecrets() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(rsyncSecretsPath)
	if err != nil { return out }
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") { continue }
		if u, p, ok := strings.Cut(line, ":"); ok { out[u] = p }
	}
	return out
}

func writeRsyncSecrets(sec map[string]string) error {
	names := make([]string, 0, len(sec))
	for u := range sec { names = append(names, u) }
	sort.Strings(names)
	var b strings.Builder
	for _, u := range names { b.WriteString(u + ":" + sec[u] + "\n") }
	return writeFileAtomicMode(rsyncSecretsPath, []byte(b.String()), 0600)
}

func writeFileAtomicMode(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil { return err }
	tmp := path + ".nimbus-tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil { return err }
	os.Chmod(tmp, mode)
	if err := os.Rename(tmp, path); err != nil { os.Remove(tmp); return err }
	return nil
}

func validateRsyncConfig(cfg RsyncConfig, secrets map[string]string) (RsyncConfig, error) {
	if cfg.Port < 1 || cfg.Port > 65535 { return cfg, fmt.Errorf("nieprawidłowy port") }
	seen := map[string]bool{}
	for i := range cfg.Modules {
		m := &cfg.Modules[i]
		m.Name = strings.TrimSpace(m.Name)
		m.Path = strings.TrimSpace(m.Path)
		m.Comment = strings.TrimSpace(m.Comment)
		m.HostsAllow = strings.Join(strings.Fields(strings.ReplaceAll(m.HostsAllow, ",", " ")), " ")
		if !rsyncModuleRE.MatchString(m.Name) || strings.EqualFold(m.Name, "global") {
			return cfg, fmt.Errorf("nieprawidłowa nazwa modułu %q (litery, cyfry, _ . -)", m.Name)
		}
		if seen[strings.ToLower(m.Name)] { return cfg, fmt.Errorf("moduł %s występuje dwa razy", m.Name) }
		seen[strings.ToLower(m.Name)] = true
		if !filepath.IsAbs(m.Path) || !sambaSafeValue(m.Path) {
			return cfg, fmt.Errorf("moduł %s: podaj bezwzględną ścieżkę katalogu", m.Name)
		}
		m.Path = filepath.ToSlash(filepath.Clean(m.Path))
		if m.Path == "/" { return cfg, fmt.Errorf("moduł %s: nie udostępniaj całego systemu (/)", m.Name) }
		if fi, err := os.Stat(m.Path); err != nil || !fi.IsDir() {
			return cfg, fmt.Errorf("moduł %s: katalog %s nie istnieje", m.Name, m.Path)
		}
		if !sambaSafeValue(m.Comment) { return cfg, fmt.Errorf("moduł %s: niedozwolone znaki w opisie", m.Name) }
		for _, h := range strings.Fields(m.HostsAllow) {
			if !rsyncHostRE.MatchString(h) { return cfg, fmt.Errorf("moduł %s: nieprawidłowy host %q", m.Name, h) }
		}
		users := []string{}
		useen := map[string]bool{}
		for _, u := range m.Users {
			u = strings.TrimSpace(u)
			if u == "" || useen[u] { continue }
			if _, ok := secrets[u]; !ok { return cfg, fmt.Errorf("moduł %s: użytkownik rsync %s nie ma hasła — dodaj go najpierw", m.Name, u) }
			useen[u] = true
			users = append(users, u)
		}
		m.Users = users
	}
	return cfg, nil
}

func renderRsyncdConf(cfg RsyncConfig) string {
	var b strings.Builder
	b.WriteString(rsyncManagedHeader + "\n")
	b.WriteString("pid file = /run/rsyncd.pid\n")
	b.WriteString("port = " + strconv.Itoa(cfg.Port) + "\n")
	b.WriteString("use chroot = yes\n")
	b.WriteString("max connections = 8\n")
	b.WriteString("log file = /var/log/rsyncd.log\n")
	b.WriteString("transfer logging = yes\n")
	for _, m := range cfg.Modules {
		b.WriteString("\n[" + m.Name + "]\n")
		b.WriteString("    path = " + m.Path + "\n")
		if m.Comment != "" { b.WriteString("    comment = " + m.Comment + "\n") }
		b.WriteString("    read only = " + boolToYesNo(m.ReadOnly) + "\n")
		// Pliki zapisywane są jako właściciel katalogu modułu, nie jako root.
		uid, gid, ok := fileOwner(m.Path)
		if !ok { uid, gid = 65534, 65534 }
		b.WriteString("    uid = " + strconv.Itoa(uid) + "\n")
		b.WriteString("    gid = " + strconv.Itoa(gid) + "\n")
		if m.HostsAllow != "" {
			b.WriteString("    hosts allow = " + m.HostsAllow + "\n")
			b.WriteString("    hosts deny = *\n")
		}
		if len(m.Users) > 0 {
			b.WriteString("    auth users = " + strings.Join(m.Users, ", ") + "\n")
			b.WriteString("    secrets file = " + rsyncSecretsPath + "\n")
			b.WriteString("    strict modes = yes\n")
		}
	}
	return b.String()
}

// applyRsyncConfig zapisuje JSON i rsyncd.conf; istniejący, ręcznie pisany
// rsyncd.conf zachowuje jako kopię przy pierwszym zapisie.
func applyRsyncConfig(cfg RsyncConfig) error {
	if old, err := os.ReadFile(rsyncConfPath); err == nil && !strings.HasPrefix(string(old), rsyncManagedHeader) {
		bak := rsyncConfPath + ".nimbus-bak"
		if _, err := os.Stat(bak); os.IsNotExist(err) {
			if err := os.WriteFile(bak, old, 0644); err != nil { return fmt.Errorf("kopia %s: %v", bak, err) }
		}
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := writeFileAtomicMode(rsyncConfigFile, b, 0600); err != nil { return err }
	if err := writeFileAtomicMode(rsyncConfPath, []byte(renderRsyncdConf(cfg)), 0644); err != nil { return err }
	if serviceActive("rsync") {
		if out, err := runCmd("systemctl", "restart", "rsync"); err != nil {
			return fmt.Errorf("restart rsync: %s", dockerCommandError(out, err))
		}
	}
	return nil
}

func rsyncUserList(sec map[string]string) []string {
	names := []string{}
	for u := range sec { names = append(names, u) }
	sort.Strings(names)
	return names
}

// GET /services/rsync/status
func (s *Server) handleRsyncStatus(w http.ResponseWriter, r *http.Request) {
	cfg := loadRsyncConfig()
	jsonOK(w, map[string]any{
		"active":    serviceActive("rsync"),
		"enabled":   serviceEnabled("rsync"),
		"installed": isInstalled("rsync"),
		"port":      cfg.Port,
		"modules":   len(cfg.Modules),
	})
}

// POST /services/rsync/toggle {enable}
func (s *Server) handleRsyncToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct{ Enable bool `json:"enable"` }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
	}
	if req.Enable {
		if !isInstalled("rsync") { jsonErr(w, "rsync nie jest zainstalowany (apt install rsync)", http.StatusConflict); return }
		rsyncMu.Lock()
		// rsync.service startuje tylko, gdy istnieje /etc/rsyncd.conf.
		if _, err := os.Stat(rsyncConfPath); os.IsNotExist(err) {
			if err := writeFileAtomicMode(rsyncConfPath, []byte(renderRsyncdConf(loadRsyncConfig())), 0644); err != nil {
				rsyncMu.Unlock(); jsonErr(w, err.Error(), http.StatusInternalServerError); return
			}
		}
		rsyncMu.Unlock()
		if out, err := runCmd("systemctl", "enable", "--now", "rsync"); err != nil {
			jsonErr(w, "rsync: "+dockerCommandError(out, err), http.StatusInternalServerError); return
		}
	} else {
		if out, err := runCmd("systemctl", "disable", "--now", "rsync"); err != nil {
			jsonErr(w, "rsync: "+dockerCommandError(out, err), http.StatusInternalServerError); return
		}
	}
	jsonOK(w, map[string]string{"status": "ok"})
}

// GET/POST /services/rsync/config
func (s *Server) handleRsyncConfig(w http.ResponseWriter, r *http.Request) {
	rsyncMu.Lock()
	defer rsyncMu.Unlock()
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]any{"config": loadRsyncConfig(), "users": rsyncUserList(readRsyncSecrets())})
	case http.MethodPost:
		var cfg RsyncConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&cfg); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		if cfg.Modules == nil { cfg.Modules = []RsyncModule{} }
		cfg, err := validateRsyncConfig(cfg, readRsyncSecrets())
		if err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		if err := applyRsyncConfig(cfg); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status": "ok", "config": cfg})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// POST /services/rsync/users {user,password} — dodaje lub zmienia hasło.
// DELETE /services/rsync/users {user} — usuwa (o ile żaden moduł go nie używa).
func (s *Server) handleRsyncUsers(w http.ResponseWriter, r *http.Request) {
	rsyncMu.Lock()
	defer rsyncMu.Unlock()
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
	}
	req.User = strings.TrimSpace(req.User)
	if !rsyncUserRE.MatchString(req.User) { jsonErr(w, "nieprawidłowa nazwa użytkownika", http.StatusBadRequest); return }
	sec := readRsyncSecrets()
	if r.Method == http.MethodPost {
		if n := utf8.RuneCountInString(req.Password); n < 8 || n > 128 || !sambaSafeValue(req.Password) {
			jsonErr(w, "hasło musi mieć 8–128 znaków bez znaków sterujących", http.StatusBadRequest); return
		}
		sec[req.User] = req.Password
	} else {
		for _, m := range loadRsyncConfig().Modules {
			for _, u := range m.Users {
				if u == req.User { jsonErr(w, "użytkownik jest przypisany do modułu "+m.Name+" — najpierw go odepnij", http.StatusConflict); return }
			}
		}
		delete(sec, req.User)
	}
	if err := writeRsyncSecrets(sec); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "users": rsyncUserList(sec)})
}
