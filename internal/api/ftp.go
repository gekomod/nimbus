// internal/api/ftp.go
package api

import (
    "encoding/json"
    "fmt"
    "io"
    "log"
    "net/http"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "strconv"
)

// handleFTPStatus - GET /api/services/ftp-sftp/status
func (s *Server) handleFTPStatus(w http.ResponseWriter, r *http.Request) {
    // Sprawdź różne serwery FTP
    active := serviceActive("vsftpd") || serviceActive("proftpd") || serviceActive("pure-ftpd")
    
    // Sprawdź która usługa jest zainstalowana
    installed := false
    serviceName := ""
    
    for _, svc := range []string{"vsftpd", "proftpd", "pure-ftpd"} {
        if _, err := exec.LookPath(svc); err == nil {
            installed = true
            serviceName = svc
            break
        }
    }
    
    // Pobierz konfigurację
    config := readFTPConfig(serviceName)
    
    jsonOK(w, map[string]any{
        "active":      active,
        "installed":   installed,
        "service":     serviceName,
        "ftps_enabled": config.ftps,
        "anon_ok":     config.anonOk,
        "passive_min": config.passMin,
        "passive_max": config.passMax,
        "port":        config.port,
    })
}

// handleFTPToggle - POST /api/services/ftp-sftp/toggle
func (s *Server) handleFTPToggle(w http.ResponseWriter, r *http.Request) {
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
    
    // Znajdź zainstalowaną usługę
    for _, svc := range []string{"vsftpd", "proftpd", "pure-ftpd"} {
        if _, err := exec.LookPath(svc); err == nil {
            action := "disable"
            if req.Enable { action = "enable" }
            if out, err := runCmd("systemctl", action, "--now", svc); err != nil {
                jsonErr(w, svc+": "+dockerCommandError(out, err), http.StatusInternalServerError)
                return
            }
            jsonOK(w, map[string]string{"status": "ok"})
            return
        }
    }
    
    jsonErr(w, "Brak zainstalowanego serwera FTP", http.StatusNotFound)
}

// handleFTPInstall - POST /api/services/ftp-sftp/install
func (s *Server) handleFTPInstall(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    var req struct {
        Service string `json:"service"` // vsftpd, proftpd
    }
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
        jsonErr(w, "invalid request", http.StatusBadRequest)
        return
    }
    
    if req.Service == "" {
        req.Service = "vsftpd"
    }
    switch req.Service {
    case "vsftpd", "proftpd", "pure-ftpd":
    default:
        jsonErr(w, "nieobsługiwany serwer FTP", http.StatusBadRequest)
        return
    }
    
    // Zainstaluj
    runCmd("apt-get", "update") // best-effort: instalacja może się udać ze starym indeksem
    if out, err := runCmd("apt-get", "install", "-y", req.Service); err != nil {
        jsonErr(w, "Instalacja "+req.Service+" nie powiodła się: "+dockerCommandError(out, err), http.StatusInternalServerError)
        return
    }
    
    // Podstawowa konfiguracja
    if err := setupBasicFTP(req.Service); err != nil {
        jsonErr(w, "Zainstalowano, ale konfiguracja nie powiodła się: "+err.Error(), http.StatusInternalServerError)
        return
    }
    
    jsonOK(w, map[string]string{"status": "ok", "service": req.Service})
}

// handleFTPConfig - GET/POST /api/services/ftp-sftp/config
func (s *Server) handleFTPConfig(w http.ResponseWriter, r *http.Request) {
    switch r.Method {
    case http.MethodGet:
        config := readFTPConfig("vsftpd")
        jsonOK(w, map[string]any{
            "ftps_enabled": config.ftps,
            "anon_ok":      config.anonOk,
            "passive_min":  config.passMin,
            "passive_max":  config.passMax,
            "port":         config.port,
        })
        
    case http.MethodPost:
        var req struct {
            FtpsEnabled *bool  `json:"ftps_enabled"`
            AnonOk      *bool  `json:"anon_ok"`
            PassiveMin  string `json:"passive_min"`
            PassiveMax  string `json:"passive_max"`
        }
        if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
            jsonErr(w, "invalid request", http.StatusBadRequest)
            return
        }
        for _, v := range []string{req.PassiveMin, req.PassiveMax} {
            if v == "" { continue }
            if n, err := strconv.Atoi(v); err != nil || n < 1024 || n > 65535 {
                jsonErr(w, "porty pasywne muszą być liczbami z zakresu 1024–65535", http.StatusBadRequest)
                return
            }
        }
        if req.PassiveMin != "" {
            ftpConfigSet("pasv_min_port", req.PassiveMin)
        }
        if req.PassiveMax != "" {
            ftpConfigSet("pasv_max_port", req.PassiveMax)
        }
        if req.FtpsEnabled != nil {
            if *req.FtpsEnabled {
                ftpConfigSet("ssl_enable", "YES")
                ftpConfigSet("require_ssl_reuse", "NO")
                ftpConfigSet("ssl_ciphers", "HIGH")
            } else {
                ftpConfigSet("ssl_enable", "NO")
            }
        }
        if req.AnonOk != nil {
            if *req.AnonOk {
                ftpConfigSet("anonymous_enable", "YES")
            } else {
                ftpConfigSet("anonymous_enable", "NO")
            }
        }
        
        if out, err := runCmd("systemctl", "restart", "vsftpd"); err != nil {
            jsonErr(w, "restart vsftpd nie powiódł się: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
        jsonOK(w, map[string]string{"status": "ok"})
        
    default:
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

// handleFTPUsers - GET /api/services/ftp-sftp/users
func (s *Server) handleFTPUsers(w http.ResponseWriter, r *http.Request) {
    // Pobierz użytkowników z /etc/vsftpd.userlist lub /etc/ftpusers
    var users []map[string]any
    
    // Sprawdź vsftpd userlist
    data, err := os.ReadFile("/etc/vsftpd.userlist")
    if err == nil {
        for _, line := range strings.Split(string(data), "\n") {
            line = strings.TrimSpace(line)
            if line != "" && !strings.HasPrefix(line, "#") {
                users = append(users, map[string]any{
                    "name": line,
                    "root": "/mnt/",
                    "perm": "upload,download",
                    "last": "nigdy",
                })
            }
        }
    }
    
    // Jeśli brak, zwróć użytkowników systemowych
    if len(users) == 0 {
        out, _ := runCmd("getent", "passwd")
        for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
            if line == "" {
                continue
            }
            fields := strings.Split(line, ":")
            if len(fields) >= 7 {
                uid, _ := strconv.Atoi(fields[2])
                if uid >= 1000 {
                    users = append(users, map[string]any{
                        "name": fields[0],
                        "root": "/mnt/",
                        "perm": "upload,download",
                        "last": "—",
                    })
                }
            }
        }
    }
    
    jsonOK(w, map[string]any{"users": users})
}

// handleFTPConnections - GET /api/services/ftp-sftp/connections
func (s *Server) handleFTPConnections(w http.ResponseWriter, r *http.Request) {
    var connections []map[string]any
    
    // Sprawdź połączenia na porcie 21
    out, _ := runCmd("bash", "-c", "ss -tnp | grep ':21\\|:20' | grep ESTAB")
    
    for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
        if line == "" {
            continue
        }
        
        fields := strings.Fields(line)
        if len(fields) >= 5 {
            // Znajdź IP klienta
            var ip string
            for _, f := range fields {
                if strings.Contains(f, ":") && !strings.HasPrefix(f, "*") && !strings.Contains(f, "pid=") {
                    ip = strings.Split(f, ":")[0]
                    break
                }
            }
            
            var pid string
            for _, f := range fields {
                if strings.HasPrefix(f, "pid=") {
                    pidPart := strings.Split(f, "=")[1]
                    pid = strings.Split(pidPart, ",")[0]
                }
            }
            
            user := "unknown"
            if pid != "" {
                userOut, _ := runCmd("ps", "-o", "user=", "-p", pid)
                user = strings.TrimSpace(userOut)
            }
            
            connections = append(connections, map[string]any{
                "user": user,
                "ip":   ip,
                "pid":  pid,
            })
        }
    }
    
    jsonOK(w, map[string]any{"connections": connections})
}

// handleFTPCreateUser - POST /api/services/ftp-sftp/create-user
func (s *Server) handleFTPCreateUser(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    var req struct {
        Name     string `json:"name"`
        Password string `json:"password"`
        Root     string `json:"root"`
        Upload   bool   `json:"upload"`
        Download bool   `json:"download"`
        Del      bool   `json:"del"`
    }
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        jsonErr(w, "invalid request", http.StatusBadRequest)
        return
    }
    
    if req.Name == "" || req.Password == "" {
        jsonErr(w, "username and password required", http.StatusBadRequest)
        return
    }
    if !validUsername(req.Name) {
        jsonErr(w, "nieprawidłowa nazwa użytkownika", http.StatusBadRequest)
        return
    }
    if strings.ContainsAny(req.Password, "\r\n:") {
        jsonErr(w, "hasło nie może zawierać znaków nowej linii ani dwukropka", http.StatusBadRequest)
        return
    }
    if req.Root == "" { req.Root = "/mnt/tank" }
    req.Root = filepath.Clean(req.Root)
    if !filepath.IsAbs(req.Root) {
        jsonErr(w, "katalog musi być ścieżką bezwzględną", http.StatusBadRequest)
        return
    }
    
    // Sprawdź czy użytkownik już istnieje
    out, _ := runCmd("id", req.Name)
    if strings.TrimSpace(out) != "" && !strings.Contains(out, "no such user") {
        // Użytkownik istnieje - dodaj tylko do FTP
    } else {
        // Utwórz użytkownika systemowego
        // Powłoka bez logowania, ale wpisana do /etc/shells — inaczej pam_shells w vsftpd
        // odrzuca login (wcześniej /bin/false blokował użytkowników FTP).
        shell := ftpNoLoginShell()
        if out, err := runCmd("useradd", "-m", "-d", req.Root, "-s", shell, "--", req.Name); err != nil {
            jsonErr(w, "useradd: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
        // Hasło przez stdin — wcześniej "echo 'user:hasło' | chpasswd" w bash pozwalało wstrzyknąć polecenia.
        if out, err := runCmdInput(req.Name+":"+req.Password+"\n", "chpasswd"); err != nil {
            jsonErr(w, "chpasswd: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
    }
    
    // Dodaj do listy użytkowników vsftpd
    f, err := os.OpenFile("/etc/vsftpd.userlist", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
    if err == nil {
        _, err = f.WriteString(req.Name + "\n")
        if cerr := f.Close(); err == nil { err = cerr }
    }
    if err != nil {
        jsonErr(w, "Nie udało się zapisać /etc/vsftpd.userlist: "+err.Error(), http.StatusInternalServerError)
        return
    }
    
    // Utwórz katalog domowy jeśli nie istnieje
    if _, err := os.Stat(req.Root); os.IsNotExist(err) {
        if err := os.MkdirAll(req.Root, 0755); err != nil {
            jsonErr(w, "Nie udało się utworzyć katalogu: "+err.Error(), http.StatusInternalServerError)
            return
        }
        if out, err := runCmd("chown", "--", req.Name+":"+req.Name, req.Root); err != nil {
            jsonErr(w, "chown: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
    }
    
    jsonOK(w, map[string]any{
        "status": "ok",
        "user": map[string]any{
            "name": req.Name,
            "root": req.Root,
            "perm": fmt.Sprintf("%s,%s,%s", 
                map[bool]string{true: "upload", false: ""}[req.Upload],
                map[bool]string{true: "download", false: ""}[req.Download],
                map[bool]string{true: "delete", false: ""}[req.Del],
            ),
            "last": "nigdy",
        },
    })
}

// handleFTPUserDelete - DELETE
func (s *Server) handleFTPUserItem(w http.ResponseWriter, r *http.Request) {
    username := strings.TrimPrefix(r.URL.Path, "/api/services/ftp-sftp/users/")
    if username == "" {
        jsonErr(w, "username required", http.StatusBadRequest)
        return
    }
    
    if r.Method == http.MethodDelete {
        // Usuń z userlist
        data, _ := os.ReadFile("/etc/vsftpd.userlist")
        var lines []string
        for _, line := range strings.Split(string(data), "\n") {
            if strings.TrimSpace(line) != username {
                lines = append(lines, line)
            }
        }
        if err := os.WriteFile("/etc/vsftpd.userlist", []byte(strings.Join(lines, "\n")), 0644); err != nil {
            jsonErr(w, "Nie udało się zapisać /etc/vsftpd.userlist: "+err.Error(), http.StatusInternalServerError)
            return
        }
        
        jsonOK(w, map[string]string{"status": "ok"})
    } else {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

// handleFTPShares - GET /api/services/ftp-sftp/shares
func (s *Server) handleFTPShares(w http.ResponseWriter, r *http.Request) {
    // FTP nie ma udziałów jak Samba - zwróć listę katalogów dostępnych dla FTP
    var shares []map[string]any
    
    // Sprawdź katalogi z konfiguracji vsftpd
    data, err := os.ReadFile("/etc/vsftpd.conf")
    if err == nil {
        for _, line := range strings.Split(string(data), "\n") {
            line = strings.TrimSpace(line)
            if strings.HasPrefix(line, "local_root=") {
                path := strings.TrimPrefix(line, "local_root=")
                shares = append(shares, map[string]any{
                    "name":       "ftp-root",
                    "path":       path,
                    "browseable": true,
                    "read_only":  false,
                })
            }
        }
    }
    
    // Domyślne udziały
    if len(shares) == 0 {
        shares = append(shares, map[string]any{
            "name":       "ftp",
            "path":       "/srv/ftp",
            "browseable": true,
            "read_only":  false,
        })
    }
    
    jsonOK(w, map[string]any{"shares": shares})
}

// handleFTPKillConn - POST
func (s *Server) handleFTPKillConn(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    var req struct {
        PID string `json:"pid"`
    }
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        jsonErr(w, "invalid request", http.StatusBadRequest)
        return
    }
    
    // Tylko procesy serwera FTP — wcześniej dowolny PID (np. 1) trafiał do kill.
    pid, err := strconv.Atoi(strings.TrimSpace(req.PID))
    if err != nil || pid <= 1 {
        jsonErr(w, "nieprawidłowy PID", http.StatusBadRequest)
        return
    }
    comm, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
    switch strings.TrimSpace(string(comm)) {
    case "vsftpd", "proftpd", "pure-ftpd":
    default:
        jsonErr(w, "PID nie należy do sesji FTP", http.StatusBadRequest)
        return
    }
    if out, err := runCmd("kill", "--", strconv.Itoa(pid)); err != nil {
        jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError)
        return
    }
    
    jsonOK(w, map[string]string{"status": "ok"})
}

// handleFTPRepairConfig - POST
func (s *Server) handleFTPRepairConfig(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    if err := setupBasicFTP("vsftpd"); err != nil {
        jsonErr(w, err.Error(), http.StatusInternalServerError)
        return
    }
    jsonOK(w, map[string]string{"status": "ok"})
}

// handleFTPTestConfig - POST
func (s *Server) handleFTPTestConfig(w http.ResponseWriter, r *http.Request) {
    out, err := runCmd("vsftpd", "-t")
    jsonOK(w, map[string]any{"output": out, "ok": err == nil})
}

// Funkcje pomocnicze

type ftpConfig struct {
    ftps    bool
    anonOk  bool
    passMin string
    passMax string
    port    string
}

func readFTPConfig(service string) ftpConfig {
    config := ftpConfig{
        ftps:    false,
        anonOk:  false,
        passMin: "40000",
        passMax: "40100",
        port:    "21",
    }
    
    var configFile string
    switch service {
    case "vsftpd":
        configFile = "/etc/vsftpd.conf"
    case "proftpd":
        configFile = "/etc/proftpd/proftpd.conf"
    default:
        return config
    }
    
    data, err := os.ReadFile(configFile)
    if err != nil {
        return config
    }
    
    for _, line := range strings.Split(string(data), "\n") {
        line = strings.TrimSpace(line)
        if line == "" || strings.HasPrefix(line, "#") {
            continue
        }
        
        parts := strings.SplitN(line, "=", 2)
        if len(parts) == 2 {
            key := strings.TrimSpace(parts[0])
            val := strings.TrimSpace(parts[1])
            
            switch key {
            case "ssl_enable":
                config.ftps = (val == "YES")
            case "anonymous_enable":
                config.anonOk = (val == "YES")
            case "pasv_min_port":
                config.passMin = val
            case "pasv_max_port":
                config.passMax = val
            case "listen_port":
                config.port = val
            }
        }
    }
    
    return config
}

// ftpConfigSet ustawia klucz w vsftpd.conf (zastępuje lub dopisuje — wcześniej sed
// pomijał brakujące klucze, a wartości trafiały do powłoki).
func ftpConfigSet(key, value string) error {
    const path = "/etc/vsftpd.conf"
    if strings.ContainsAny(key+value, "\r\n") { return fmt.Errorf("niedozwolone znaki") }
    data, err := os.ReadFile(path)
    if err != nil { return err }
    lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
    found := false
    for i, l := range lines {
        if strings.HasPrefix(strings.TrimSpace(l), key+"=") { lines[i] = key + "=" + value; found = true }
    }
    if !found { lines = append(lines, key+"="+value) }
    return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644)
}

func setupBasicFTP(service string) error {
    if service == "vsftpd" {
        config := `listen=YES
anonymous_enable=NO
local_enable=YES
write_enable=YES
local_umask=022
dirmessage_enable=YES
xferlog_enable=YES
connect_from_port_20=YES
xferlog_std_format=YES
chroot_local_user=YES
allow_writeable_chroot=YES
pasv_min_port=40000
pasv_max_port=40100
pasv_address=0.0.0.0
ssl_enable=YES
allow_anon_ssl=NO
force_local_data_ssl=YES
force_local_logins_ssl=YES
ssl_tlsv1=YES
ssl_sslv2=NO
ssl_sslv3=NO
require_ssl_reuse=NO
ssl_ciphers=HIGH
rsa_cert_file=/etc/ssl/certs/ssl-cert-snakeoil.pem
rsa_private_key_file=/etc/ssl/private/ssl-cert-snakeoil.key
seccomp_sandbox=NO
`
        if err := os.WriteFile("/etc/vsftpd.conf", []byte(config), 0644); err != nil { return err }
        if out, err := runCmd("systemctl", "enable", "vsftpd"); err != nil { return fmt.Errorf("systemctl enable vsftpd: %s", dockerCommandError(out, err)) }
        if out, err := runCmd("systemctl", "start", "vsftpd"); err != nil { return fmt.Errorf("systemctl start vsftpd: %s", dockerCommandError(out, err)) }
    }
    return nil
}

// ftpNoLoginShell zwraca nologin (blokuje SSH/konsolę) i dopisuje go do /etc/shells,
// żeby PAM vsftpd (pam_shells) przepuścił logowanie FTP.
func ftpNoLoginShell() string {
	shell := "/usr/sbin/nologin"
	if _, err := os.Stat(shell); err != nil {
		shell = "/sbin/nologin"
	}
	data, _ := os.ReadFile("/etc/shells")
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == shell {
			return shell
		}
	}
	f, err := os.OpenFile("/etc/shells", os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0644)
	if err != nil {
		log.Printf("ftp: nie można dopisać %s do /etc/shells: %v", shell, err)
		return shell
	}
	defer f.Close()
	prefix := ""
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		prefix = "\n"
	}
	f.WriteString(prefix + shell + "\n")
	return shell
}
