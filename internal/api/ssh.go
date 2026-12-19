package api

import (
    "encoding/json"
    "net/http"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "fmt"
)

// handleSSHStatus - GET /services/ssh/status
func (s *Server) handleSSHStatus(w http.ResponseWriter, r *http.Request) {
    active := serviceActive(sshUnit())
    
    // Pobierz port SSH
    port := "22"
    out, _ := runCmd("grep", "-Po", "^Port\\s+\\K\\d+", "/etc/ssh/sshd_config")
    if out = strings.TrimSpace(out); out != "" {
        port = out
    }
    
    // Sprawdź konfigurację
    passAuth := sshConfigBool("PasswordAuthentication", "yes")
    rootLogin := sshConfigBool("PermitRootLogin", "prohibit-password")
    sftpEnabled := sshConfigBool("Subsystem", "sftp") // wcześniej odwrócone
    x11Forward := sshConfigBool("X11Forwarding", "yes")
    // Konfiguracja efektywna (uwzględnia sshd_config.d/*.conf) ma pierwszeństwo.
    if eff := sshEffectiveConfig(); len(eff) > 0 {
        if v := eff["port"]; v != "" { port = v }
        passAuth = eff["passwordauthentication"] == "yes"
        rootLogin = eff["permitrootlogin"] != "" && eff["permitrootlogin"] != "no"
        x11Forward = eff["x11forwarding"] == "yes"
        sftpEnabled = strings.HasPrefix(eff["subsystem"], "sftp")
    }
    
    jsonOK(w, map[string]any{
        "active":         active,
        "port":           port,
        "password_auth":  passAuth,
        "root_login":     rootLogin,
        "sftp_enabled":   sftpEnabled,
        "x11_forwarding": x11Forward,
    })
}

// handleSSHToggle - POST /services/ssh/toggle
func (s *Server) handleSSHToggle(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    var req struct {
        Enable bool `json:"enable"`
    }
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        jsonErr(w, "invalid request", http.StatusBadRequest)
        return
    }
    
    action := "disable"
    if req.Enable { action = "enable" }
    if out, err := runCmd("systemctl", action, "--now", sshUnit()); err != nil {
        jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError)
        return
    }
    
    jsonOK(w, map[string]string{"status": "ok"})
}

// handleSSHConfig - GET/POST /services/ssh/config
func (s *Server) handleSSHConfig(w http.ResponseWriter, r *http.Request) {
    switch r.Method {
    case http.MethodGet:
        config := readFileStr("/etc/ssh/sshd_config")
        jsonOK(w, map[string]string{"config": config})
        
    case http.MethodPost:
        var req struct {
            Port          string `json:"port"`
            PasswordAuth  *bool  `json:"password_auth"`
            RootLogin     *bool  `json:"root_login"`
            SFTPEnabled   *bool  `json:"sftp_enabled"`
            X11Forwarding *bool  `json:"x11_forwarding"`
        }
        if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
            jsonErr(w, "invalid request", http.StatusBadRequest)
            return
        }
        
        settings := map[string]string{}
        if req.Port != "" {
            n, err := strconv.Atoi(strings.TrimSpace(req.Port))
            if err != nil || n < 1 || n > 65535 {
                jsonErr(w, "port musi być liczbą 1–65535", http.StatusBadRequest)
                return
            }
            settings["Port"] = strconv.Itoa(n)
        }
        if req.PasswordAuth != nil {
            val := "no"
            if *req.PasswordAuth { val = "yes" }
            settings["PasswordAuthentication"] = val
        }
        if req.RootLogin != nil {
            val := "no"
            if *req.RootLogin { val = "prohibit-password" }
            settings["PermitRootLogin"] = val
        }
        if req.X11Forwarding != nil {
            val := "no"
            if *req.X11Forwarding { val = "yes" }
            settings["X11Forwarding"] = val
        }
        if err := sshApplySettings(settings); err != nil {
            jsonErr(w, err.Error(), http.StatusBadRequest)
            return
        }
        if out, err := runCmd("systemctl", "reload", sshUnit()); err != nil {
            jsonErr(w, "konfiguracja zapisana, ale przeładowanie SSH nie powiodło się: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
        jsonOK(w, map[string]string{"status": "ok"})
        
    default:
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

// handleSSHKeys - GET/POST /services/ssh/keys
func (s *Server) handleSSHKeys(w http.ResponseWriter, r *http.Request) {
    switch r.Method {
    case http.MethodGet:
        keys := getSSHAuthorizedKeys()
        jsonOK(w, map[string]any{"keys": keys})
        
    case http.MethodPost:
        var req struct {
            User string `json:"user"`
            Key  string `json:"key"`
        }
        if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
            jsonErr(w, "invalid request", http.StatusBadRequest)
            return
        }
        req.Key = strings.TrimSpace(req.Key)
        
        if req.User == "" || req.Key == "" {
            jsonErr(w, "user and key required", http.StatusBadRequest)
            return
        }
        if req.User != "root" && !validUsername(req.User) {
            jsonErr(w, "nieprawidłowa nazwa użytkownika", http.StatusBadRequest)
            return
        }
        if strings.ContainsAny(req.Key, "\r\n") || len(strings.Fields(req.Key)) < 2 || !strings.Contains(strings.Fields(req.Key)[0], "ssh-") && !strings.HasPrefix(req.Key, "ecdsa-") && !strings.HasPrefix(req.Key, "sk-") {
            jsonErr(w, "nieprawidłowy klucz publiczny (jedna linia, np. ssh-ed25519 AAAA… komentarz)", http.StatusBadRequest)
            return
        }
        
        userHome := "/home/" + req.User
        if req.User == "root" {
            userHome = "/root"
        }
        
        sshDir := userHome + "/.ssh"
        authFile := sshDir + "/authorized_keys"
        
        os.MkdirAll(sshDir, 0700)
        
        f, err := os.OpenFile(authFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
        if err != nil {
            jsonErr(w, err.Error(), http.StatusInternalServerError)
            return
        }
        defer f.Close()
        
        if _, err := f.WriteString(req.Key + "\n"); err != nil {
            jsonErr(w, err.Error(), http.StatusInternalServerError)
            return
        }
        
        if req.User != "root" {
            // sshd (StrictModes) odrzuca klucze, jeśli authorized_keys nie należy do użytkownika.
            if out, err := runCmd("chown", "-R", "--", req.User+":"+req.User, sshDir); err != nil {
                jsonErr(w, "Klucz dodany, ale chown nie powiódł się: "+dockerCommandError(out, err), http.StatusInternalServerError)
                return
            }
        }
        
        jsonOK(w, map[string]string{"status": "ok"})
        
    default:
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

// handleSSHKeyDelete - DELETE /services/ssh/keys/delete
func (s *Server) handleSSHKeyDelete(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodDelete {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    var req struct {
        User      string `json:"user"`
        Key       string `json:"key"`
        KeyPrefix string `json:"key_prefix"`
    }
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        jsonErr(w, "invalid request", http.StatusBadRequest)
        return
    }
    if req.User != "root" && !validUsername(req.User) {
        jsonErr(w, "nieprawidłowa nazwa użytkownika", http.StatusBadRequest)
        return
    }
    req.Key, req.KeyPrefix = strings.TrimSpace(req.Key), strings.TrimSpace(req.KeyPrefix)
    // Pusty prefiks usuwał WSZYSTKIE klucze (również roota), a 20-znakowy prefiks
    // jest wspólny dla wszystkich kluczy tego samego typu.
    if req.Key == "" && len(req.KeyPrefix) < 20 {
        jsonErr(w, "podaj pełny klucz do usunięcia", http.StatusBadRequest)
        return
    }
    
    userHome := "/home/" + req.User
    if req.User == "root" {
        userHome = "/root"
    }
    
    authFile := userHome + "/.ssh/authorized_keys"
    if _, err := os.Stat(authFile); os.IsNotExist(err) {
        jsonOK(w, map[string]string{"status": "ok"})
        return
    }
    
    data, err := os.ReadFile(authFile)
    if err != nil {
        jsonErr(w, err.Error(), http.StatusInternalServerError)
        return
    }
    
    lines := strings.Split(string(data), "\n")
    var filtered []string
    matches := 0
    for _, line := range lines {
        line = strings.TrimSpace(line)
        if line == "" {
            continue
        }
        match := (req.Key != "" && line == req.Key) || (req.Key == "" && strings.HasPrefix(line, req.KeyPrefix))
        if match {
            matches++
        } else {
            filtered = append(filtered, line)
        }
    }
    if matches == 0 {
        jsonErr(w, "nie znaleziono klucza", http.StatusNotFound)
        return
    }
    if req.Key == "" && matches > 1 {
        jsonErr(w, "prefiks pasuje do wielu kluczy — podaj pełny klucz", http.StatusConflict)
        return
    }
    
    if err := os.WriteFile(authFile, []byte(strings.Join(filtered, "\n")+"\n"), 0600); err != nil {
        jsonErr(w, err.Error(), http.StatusInternalServerError)
        return
    }
    
    jsonOK(w, map[string]string{"status": "ok"})
}

// handleSSHConnections - GET /services/ssh/connections
func (s *Server) handleSSHConnections(w http.ResponseWriter, r *http.Request) {
    var connections []map[string]any
    
    // Znajdź port SSH z konfiguracji
    sshPort := getSSHPort()
    
    // Szukaj połączeń na porcie SSH
    out, _ := runCmd("bash", "-c", fmt.Sprintf("ss -tnp | grep ':%s ' | grep -v LISTEN", sshPort))
    
    for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
        if line == "" {
            continue
        }
        
        fields := strings.Fields(line)
        if len(fields) < 5 {
            continue
        }
        
        // Parsuj linię formatu:
        // ESTAB  0  0  192.168.1.23:2428  192.168.1.54:41472  users:(("sshd-session",pid=2290444,fd=7))
        
        // Peer address (IP klienta) - 5 kolumna
        peerAddr := fields[4]
        clientIP := strings.Split(peerAddr, ":")[0]
        
        // Znajdź PID z users:((...))
        pid := ""
        for _, field := range fields {
            if strings.Contains(field, "pid=") {
                // Format: pid=2290444,fd=7))
                pidPart := strings.Split(field, "pid=")[1]
                pid = strings.Split(pidPart, ",")[0]
                break
            }
        }
        
        // Pobierz użytkownika
        user := "unknown"
        if pid != "" {
            out, _ := runCmd("ps", "-o", "user=", "-p", pid)
            user = strings.TrimSpace(out)
        }
        
        // Pobierz czas sesji
        since := "—"
        if pid != "" {
            out, _ := runCmd("ps", "-o", "etime=", "-p", pid)
            since = strings.TrimSpace(out)
        }
        
        // Dodaj tylko jeśli znaleziono IP i nie jest to localhost
        if clientIP != "" && clientIP != "127.0.0.1" && clientIP != "::1" {
            connections = append(connections, map[string]any{
                "user":  user,
                "ip":    clientIP,
                "pid":   pid,
                "since": since,
                "port":  sshPort,
            })
        }
    }
    
    jsonOK(w, map[string]any{"connections": connections})
}

func getSSHPort() string {
    // Domyślny port
    port := "22"
    
    // Sprawdź konfigurację SSH
    out, _ := runCmd("grep", "-Po", "^Port\\s+\\K\\d+", "/etc/ssh/sshd_config")
    if out = strings.TrimSpace(out); out != "" {
        port = out
        return port
    }
    
    // Fallback: sprawdź nasłuchujący port
    out, _ = runCmd("bash", "-c", "ss -tlnp | grep sshd | head -1 | awk '{print $4}' | rev | cut -d: -f1 | rev")
    if out = strings.TrimSpace(out); out != "" {
        port = out
    }
    
    return port
}

// Funkcje pomocnicze dla SSH

func sshConfigBool(key, defaultValue string) bool {
    data, err := os.ReadFile("/etc/ssh/sshd_config")
    if err != nil {
        return false
    }
    
    for _, line := range strings.Split(string(data), "\n") {
        line = strings.TrimSpace(line)
        if strings.HasPrefix(line, "#") {
            continue
        }
        if strings.HasPrefix(line, key+" ") || strings.HasPrefix(line, key+"\t") {
            parts := strings.Fields(line)
            if len(parts) >= 2 {
                val := parts[1]
                if key == "PasswordAuthentication" || key == "X11Forwarding" {
                    return val == "yes"
                }
                if key == "PermitRootLogin" {
                    return val != "no"
                }
                if key == "Subsystem" {
                    return strings.Contains(line, "sftp")
                }
                return val == defaultValue
            }
        }
    }
    
    return false
}

// sshUnit — na Debianie/Ubuntu usługa nazywa się "ssh", na RHEL/Arch "sshd".
func sshUnit() string {
    if _, err := os.Stat("/lib/systemd/system/ssh.service"); err == nil { return "ssh" }
    if _, err := os.Stat("/usr/lib/systemd/system/ssh.service"); err == nil { return "ssh" }
    return "sshd"
}

// sshEffectiveConfig zwraca konfigurację efektywną z "sshd -T" (klucze małymi literami).
func sshEffectiveConfig() map[string]string {
    cfg := map[string]string{}
    out, err := runCmd("sshd", "-T")
    if err != nil { return cfg }
    for _, l := range strings.Split(out, "\n") {
        if k, v, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
            if _, dup := cfg[k]; !dup { cfg[k] = v }
        }
    }
    return cfg
}

// sshApplySettings zapisuje ustawienia i weryfikuje je "sshd -t"; przy błędzie przywraca
// poprzedni plik, żeby nie odciąć dostępu po restarcie sshd. Gdy sshd_config ma
// "Include sshd_config.d/*.conf" (Ubuntu), obowiązuje PIERWSZA wartość — wtedy zapisujemy
// do sshd_config.d/00-nimbus.conf, który jest wczytywany przed innymi plikami.
func sshApplySettings(settings map[string]string) error {
    if len(settings) == 0 { return nil }
    const mainPath = "/etc/ssh/sshd_config"
    path := mainPath
    if main, err := os.ReadFile(mainPath); err == nil {
        for _, l := range strings.Split(string(main), "\n") {
            if t := strings.TrimSpace(l); strings.HasPrefix(t, "Include") && strings.Contains(t, "sshd_config.d") {
                path = "/etc/ssh/sshd_config.d/00-nimbus.conf"
                os.MkdirAll("/etc/ssh/sshd_config.d", 0755)
                break
            }
        }
    }
    old, readErr := os.ReadFile(path)
    lines := []string{}
    if readErr == nil { lines = strings.Split(strings.TrimRight(string(old), "\n"), "\n") }
    for key, value := range settings {
        found := false
        for i, line := range lines {
            t := strings.TrimSpace(line)
            if strings.HasPrefix(t, "#") { continue }
            if strings.HasPrefix(t, key+" ") || strings.HasPrefix(t, key+"\t") {
                lines[i] = key + " " + value
                found = true
                break
            }
        }
        if !found { lines = append(lines, key+" "+value) }
    }
    if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil { return err }
    if out, err := runCmd("sshd", "-t"); err != nil {
        if readErr == nil { os.WriteFile(path, old, 0644) } else { os.Remove(path) }
        return fmt.Errorf("sshd -t odrzucił konfigurację, przywrócono poprzednią: %s", dockerCommandError(out, err))
    }
    return nil
}

func getSSHAuthorizedKeys() []map[string]any {
    var keys []map[string]any
    
    homePatterns := []string{"/home/*", "/root"}
    
    for _, pattern := range homePatterns {
        dirs, _ := filepath.Glob(pattern)
        for _, dir := range dirs {
            authFile := dir + "/.ssh/authorized_keys"
            data, err := os.ReadFile(authFile)
            if err != nil {
                continue
            }
            
            user := filepath.Base(dir)
            
            for _, line := range strings.Split(string(data), "\n") {
                line = strings.TrimSpace(line)
                if line == "" || strings.HasPrefix(line, "#") {
                    continue
                }
                
                fields := strings.Fields(line)
                if len(fields) < 2 {
                    continue
                }
                
                keyType := fields[0]
                comment := ""
                if len(fields) >= 3 {
                    comment = fields[len(fields)-1]
                }
                
                keys = append(keys, map[string]any{
                    "user":        user,
                    "type":        keyType,
                    "fingerprint": comment,
                    "raw":         line,
                })
            }
        }
    }
    
    return keys
}

func getProcessUser(pid string) string {
    out, _ := runCmd("ps", "-o", "user=", "-p", pid)
    return strings.TrimSpace(out)
}
