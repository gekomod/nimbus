package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type securityComponent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Installed   bool   `json:"installed"`
	Active      bool   `json:"active"`
	Package     string `json:"package"`
	Service     string `json:"service,omitempty"`
	Details     string `json:"details,omitempty"`
}

var securityPackages = map[string]string{
	"fail2ban": "fail2ban",
	"iptables": "iptables",
	"nftables": "nftables",
	"ufw":      "ufw",
	"crowdsec": "crowdsec",
}

func securityCommand(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	text := strings.TrimSpace(string(out))
	if len(text) > 5000 {
		text = text[:5000] + "\n…"
	}
	return text
}

func securityInstalled(binary string) bool {
	_, err := exec.LookPath(binary)
	return err == nil
}

func securityActive(service string) bool {
	if !securityInstalled("systemctl") {
		return false
	}
	return strings.TrimSpace(securityCommand("systemctl", "is-active", service)) == "active"
}

func (s *Server) handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	components := []securityComponent{
		{ID: "fail2ban", Name: "Fail2ban", Description: "Blokowanie adresów IP po powtarzających się nieudanych logowaniach.", Package: "fail2ban", Service: "fail2ban"},
		{ID: "iptables", Name: "iptables", Description: "Narzędzia do reguł zapory IPv4/IPv6.", Package: "iptables"},
		{ID: "nftables", Name: "nftables", Description: "Nowoczesny mechanizm filtrowania pakietów Linux.", Package: "nftables", Service: "nftables"},
		{ID: "ufw", Name: "UFW", Description: "Prosty interfejs do zarządzania zaporą.", Package: "ufw", Service: "ufw"},
		{ID: "crowdsec", Name: "CrowdSec", Description: "Opcjonalna analiza zdarzeń i współdzielona reputacja IP.", Package: "crowdsec", Service: "crowdsec"},
	}
	for i := range components {
		binary := components[i].Package
		switch components[i].ID {
		case "fail2ban":
			binary = "fail2ban-client"
		case "nftables":
			binary = "nft"
		case "crowdsec":
			binary = "cscli"
		}
		components[i].Installed = securityInstalled(binary)
		if components[i].Service != "" {
			components[i].Active = securityActive(components[i].Service)
		}
		if components[i].ID == "iptables" && components[i].Installed {
			components[i].Details = securityCommand("iptables", "-S")
		}
		if components[i].ID == "nftables" && components[i].Installed {
			components[i].Details = securityCommand("nft", "list", "ruleset")
		}
		if components[i].ID == "ufw" && components[i].Installed {
			components[i].Details = securityCommand("ufw", "status", "verbose")
		}
		if components[i].ID == "fail2ban" && components[i].Installed {
			components[i].Details = securityCommand("fail2ban-client", "status")
		}
	}
	distro := "unknown"
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "ID=") {
				distro = strings.Trim(strings.TrimPrefix(line, "ID="), "\"")
				break
			}
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"components": components,
		"os": distro,
		"package_manager": map[string]bool{"apt": securityInstalled("apt-get")},
		"platform": runtime.GOOS,
	})
}

func (s *Server) handleSecurityInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if runtime.GOOS != "linux" || !securityInstalled("apt-get") {
		http.Error(w, "Automatyczna instalacja jest obecnie obsługiwana tylko w systemach Debian/Ubuntu z APT.", http.StatusNotImplemented)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "Nieprawidłowe żądanie JSON.", http.StatusBadRequest)
		return
	}
	pkg, ok := securityPackages[req.ID]
	if !ok {
		http.Error(w, "Nieznany pakiet.", http.StatusBadRequest)
		return
	}
	binary := pkg
	switch req.ID {
	case "fail2ban":
		binary = "fail2ban-client"
	case "nftables":
		binary = "nft"
	case "crowdsec":
		binary = "cscli"
	}
	if securityInstalled(binary) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "already_installed": true, "message": pkg + " jest już zainstalowany."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "apt-get", "install", "-y", "--no-install-recommends", pkg)
	out, err := cmd.CombinedOutput()
	result := strings.TrimSpace(string(out))
	if len(result) > 12000 {
		result = result[len(result)-12000:]
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": false, "message": "Instalacja pakietu " + pkg + " nie powiodła się.", "output": result})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "message": "Zainstalowano pakiet " + pkg + ". Usługa/zapora nie została automatycznie włączona ani prze-konfigurowana.", "output": result})
}
