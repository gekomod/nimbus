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
	Enabled     bool   `json:"enabled"`
	Package     string `json:"package"`
	Service     string `json:"service,omitempty"`
	Health      string `json:"health"`
	Summary     string `json:"summary"`
	Details     string `json:"details,omitempty"`
}

var securityPackages = map[string]string{
	"fail2ban": "fail2ban",
	"iptables": "iptables",
	"nftables": "nftables",
	"ufw":      "ufw",
}

func securityCommand(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil && text == "" {
		return ""
	}
	if len(text) > 12000 {
		text = text[:12000] + "\n…"
	}
	return text
}

func securityInstalled(binary string) bool {
	_, err := exec.LookPath(binary)
	return err == nil
}

func securityActive(service string) bool {
	if !securityInstalled("systemctl") { return false }
	return strings.TrimSpace(securityCommand("systemctl", "is-active", service)) == "active"
}

func securityEnabled(service string) bool {
	if !securityInstalled("systemctl") { return false }
	return strings.TrimSpace(securityCommand("systemctl", "is-enabled", service)) == "enabled"
}

func securityComponentDetails(id string) (string, string, string) {
	switch id {
	case "fail2ban":
		status := securityCommand("fail2ban-client", "status")
		jails := strings.TrimSpace(securityCommand("fail2ban-client", "status"))
		if status == "" || strings.Contains(strings.ToLower(status), "failed") || strings.Contains(strings.ToLower(status), "connection refused") {
			return "error", "Nie można odczytać statusu Fail2ban. Sprawdź usługę i logi.", status
		}
		// Status globalny zawiera listę jaili; dopytaj każdy jail, aby pokazać realne blokady.
		for _, line := range strings.Split(status, "\n") {
			if strings.Contains(line, "Jail list:") {
				list := strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
				for _, jail := range strings.Split(list, ",") {
					jail = strings.TrimSpace(jail)
					if jail != "" {
						jails += "\n\n--- Jail: " + jail + " ---\n" + securityCommand("fail2ban-client", "status", jail)
					}
				}
			}
		}
		if !securityActive("fail2ban") {
			return "inactive", "Fail2ban jest zainstalowany, ale usługa nie działa — nie blokuje obecnie prób logowania.", jails
		}
		if !strings.Contains(status, "Jail list:") || strings.Contains(status, "Jail list:\t") && strings.HasSuffix(strings.TrimSpace(status), "Jail list:") {
			return "warning", "Usługa działa, ale nie wykryto aktywnych jaili. Sama usługa nie oznacza ochrony logowań.", jails
		}
		return "ok", "Usługa odpowiada. Szczegóły jaili pokazują liczbę prób i adresy zablokowane; sprawdź, czy chroniony jest właściwy dostęp (np. SSH).", jails
	case "iptables":
		v4 := securityCommand("iptables", "-L", "-n", "-v", "--line-numbers")
		v6 := securityCommand("ip6tables", "-L", "-n", "-v", "--line-numbers")
		details := "=== IPv4: iptables -L -n -v ===\n" + v4 + "\n\n=== IPv6: ip6tables -L -n -v ===\n" + v6
		if strings.TrimSpace(v4) == "" { return "warning", "Narzędzie jest dostępne, ale nie udało się odczytać reguł IPv4.", details }
		if strings.Contains(v4, "Chain INPUT (policy ACCEPT)") && strings.Contains(v4, "Chain FORWARD (policy ACCEPT)") && !strings.Contains(v4, "DROP") && !strings.Contains(v4, "REJECT") {
			return "warning", "Domyślna polityka może zezwalać na ruch. Zweryfikuj reguły IPv4/IPv6; obecność iptables nie oznacza aktywnej ochrony.", details
		}
		return "inspect", "Odczytano reguły. Sprawdź politykę INPUT/FORWARD, liczniki pakietów oraz reguły IPv6. Nie oceniaj ochrony wyłącznie po instalacji.", details
	case "nftables":
		rules := securityCommand("nft", "list", "ruleset")
		if strings.TrimSpace(rules) == "" || strings.Contains(rules, "Operation not permitted") {
			return "warning", "Nie odczytano reguł nftables. Możliwy brak uprawnień lub pusty ruleset.", rules
		}
		if !strings.Contains(rules, " hook input ") && !strings.Contains(rules, "hook input") {
			return "warning", "Ruleset istnieje, ale nie znaleziono łańcucha z hookiem input. To nie potwierdza filtrowania ruchu przychodzącego.", rules
		}
		if strings.Contains(rules, "policy accept") && !strings.Contains(rules, " drop") && !strings.Contains(rules, " reject") {
			return "warning", "Znaleziono reguły, ale nie wykryto DROP/REJECT ani polityki blokującej. Sprawdź pełny ruleset i liczniki.", rules
		}
		return "inspect", "Odczytano ruleset. Sprawdź łańcuchy input/forward, polityki, reguły drop/reject i liczniki. Nie zmieniono reguł.", rules
	case "ufw":
		details := securityCommand("ufw", "status", "verbose")
		if strings.Contains(strings.ToLower(details), "inactive") {
			return "warning", "UFW jest zainstalowany, ale nieaktywny — nie filtruje ruchu.", details
		}
		if strings.Contains(strings.ToLower(details), "status: active") {
			return "ok", "UFW zgłasza aktywny stan. Zweryfikuj reguły IPv4/IPv6 oraz czy dozwolone są potrzebne porty administracyjne.", details
		}
		return "warning", "Nie udało się potwierdzić aktywnego stanu UFW.", details
	}
	return "unknown", "Brak kontroli dla tego komponentu.", ""
}

func (s *Server) handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { http.Error(w, "Method not allowed", http.StatusMethodNotAllowed); return }
	components := []securityComponent{
		{ID: "fail2ban", Name: "Fail2ban", Description: "Wykrywa powtarzające się nieudane logowania i może czasowo blokować adresy IP.", Package: "fail2ban", Service: "fail2ban"},
		{ID: "iptables", Name: "iptables", Description: "Reguły filtrowania pakietów IPv4; osobno sprawdzana jest zapora IPv6.", Package: "iptables"},
		{ID: "nftables", Name: "nftables", Description: "Linuxowa zapora pakietowa. Sprawdzamy ruleset i łańcuchy wejściowe.", Package: "nftables", Service: "nftables"},
		{ID: "ufw", Name: "UFW", Description: "Interfejs do reguł zapory; status aktywny nie zastępuje audytu konkretnych portów.", Package: "ufw", Service: "ufw"},
	}
	for i := range components {
		binary := components[i].Package
		switch components[i].ID { case "fail2ban": binary = "fail2ban-client"; case "nftables": binary = "nft" }
		components[i].Installed = securityInstalled(binary)
		if components[i].Service != "" {
			components[i].Active = securityActive(components[i].Service)
			components[i].Enabled = securityEnabled(components[i].Service)
		}
		if !components[i].Installed {
			components[i].Health = "missing"
			components[i].Summary = "Brak programu. Zainstaluj pakiet, aby uruchomić diagnostykę."
			continue
		}
		components[i].Health, components[i].Summary, components[i].Details = securityComponentDetails(components[i].ID)
		if components[i].ID == "fail2ban" && components[i].Service != "" && !components[i].Active && components[i].Health != "missing" {
			components[i].Health = "inactive"
		}
	}
	distro := "unknown"
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(b), "\n") { if strings.HasPrefix(line, "ID=") { distro = strings.Trim(strings.TrimPrefix(line, "ID="), "\""); break } }
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"components": components, "os": distro,
		"package_manager": map[string]bool{"apt": securityInstalled("apt-get")},
		"platform": runtime.GOOS,
		"checked_at": time.Now().Format(time.RFC3339),
		"note": "Diagnostyka odczytuje konfigurację systemu. Nie wykonuje testowego ataku ani nie gwarantuje ochrony bez weryfikacji logów i dostępu sieciowego.",
	})
}

func (s *Server) handleSecurityInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { http.Error(w, "Method not allowed", http.StatusMethodNotAllowed); return }
	if runtime.GOOS != "linux" || !securityInstalled("apt-get") { http.Error(w, "Automatyczna instalacja jest obsługiwana tylko w systemach Debian/Ubuntu z APT.", http.StatusNotImplemented); return }
	var req struct { ID string `json:"id"` }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil { http.Error(w, "Nieprawidłowe żądanie JSON.", http.StatusBadRequest); return }
	pkg, ok := securityPackages[req.ID]
	if !ok { http.Error(w, "Nieznany pakiet.", http.StatusBadRequest); return }
	binary := pkg
	switch req.ID { case "fail2ban": binary = "fail2ban-client"; case "nftables": binary = "nft" }
	if securityInstalled(binary) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "already_installed": true, "message": pkg + " jest już zainstalowany."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute); defer cancel()
	cmd := exec.CommandContext(ctx, "apt-get", "install", "-y", "--no-install-recommends", pkg)
	out, err := cmd.CombinedOutput()
	result := strings.TrimSpace(string(out)); if len(result) > 12000 { result = result[len(result)-12000:] }
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil { w.WriteHeader(http.StatusInternalServerError); _ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": false, "message": "Instalacja pakietu " + pkg + " nie powiodła się.", "output": result}); return }
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "message": "Zainstalowano pakiet " + pkg + ". Sprawdź stan usługi i konfigurację przed uznaniem ochrony za aktywną.", "output": result})
}

// Actions are intentionally limited to service management. Firewall rules are never flushed or rewritten here.
func (s *Server) handleSecurityAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { http.Error(w, "Method not allowed", http.StatusMethodNotAllowed); return }
	if !securityInstalled("systemctl") { http.Error(w, "systemctl jest niedostępny.", http.StatusNotImplemented); return }
	var req struct { ID string `json:"id"`; Action string `json:"action"` }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil { http.Error(w, "Nieprawidłowe żądanie JSON.", http.StatusBadRequest); return }
	services := map[string]string{"fail2ban":"fail2ban", "nftables":"nftables", "ufw":"ufw"}
	service, ok := services[req.ID]
	if !ok { http.Error(w, "Dla tego narzędzia nie ma obsługiwanej usługi systemd.", http.StatusBadRequest); return }
	allowed := map[string]bool{"start":true, "stop":true, "restart":true, "enable":true, "disable":true}
	if !allowed[req.Action] { http.Error(w, "Niedozwolona akcja.", http.StatusBadRequest); return }
	if (req.ID == "nftables" || req.ID == "ufw") && (req.Action == "start" || req.Action == "restart" || req.Action == "enable") {
		// A firewall start/restart can sever the current remote session; require manual shell configuration instead.
		http.Error(w, "Ze względów bezpieczeństwa włączanie lub restart zapory wykonaj z konsoli po sprawdzeniu reguł i dostępu SSH/panelu. Nimbus nie uruchomi jej automatycznie.", http.StatusConflict)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second); defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", req.Action, service).CombinedOutput()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil { w.WriteHeader(http.StatusInternalServerError); _ = json.NewEncoder(w).Encode(map[string]interface{}{"ok":false, "message":"Nie udało się wykonać "+req.Action+" dla "+service+".", "output":strings.TrimSpace(string(out))}); return }
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok":true, "message":"Wykonano "+req.Action+" dla "+service+".", "output":strings.TrimSpace(string(out))})
}
