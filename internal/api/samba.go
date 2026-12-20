// internal/api/samba.go
package api

import (
    "encoding/json"
    "fmt"
    "net/http"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "slices"
    "strings"
    "strconv"
)

// handleSambaStatus - GET /services/samba/status
func (s *Server) handleSambaStatus(w http.ResponseWriter, r *http.Request) {
    active := serviceActive("smbd") || serviceActive("samba")
    
    // Pobierz workgroup - bezpośrednio z smb.conf
    workgroup := "WORKGROUP"
    out, _ := runCmd("bash", "-c", "grep -Po '^\\s*workgroup\\s*=\\s*\\K.*' /etc/samba/smb.conf | head -1")
    if out = strings.TrimSpace(out); out != "" {
        workgroup = out
    }
    
    // Pobierz netbios name
    netbios := ""
    out, _ = runCmd("bash", "-c", "grep -Po '^\\s*netbios name\\s*=\\s*\\K.*' /etc/samba/smb.conf | head -1")
    if out = strings.TrimSpace(out); out != "" {
        netbios = out
    }
    
    // Sprawdź guest ok
    guestOk := false
    out, _ = runCmd("bash", "-c", "grep -Po '^\\s*map to guest\\s*=\\s*\\K.*' /etc/samba/smb.conf | head -1")
    if out = strings.TrimSpace(out); out != "" && out != "never" && out != "bad user" {
        guestOk = true
    }
    
    jsonOK(w, map[string]any{
        "active":        active,
        "workgroup":     workgroup,
        "netbios_name":  netbios,
        "guest_ok":      guestOk,
    })
}

// handleSambaToggle - POST /services/samba/toggle
func (s *Server) handleSambaToggle(w http.ResponseWriter, r *http.Request) {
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
    
    if req.Enable {
        if out, err := runCmd("systemctl", "enable", "--now", "smbd"); err != nil {
            jsonErr(w, "smbd: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
        runCmd("systemctl", "enable", "--now", "nmbd") // best-effort: nmbd bywa wyłączony celowo (brak NetBIOS)
    } else {
        if out, err := runCmd("systemctl", "disable", "--now", "smbd"); err != nil {
            jsonErr(w, "smbd: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
        runCmd("systemctl", "disable", "--now", "nmbd") // best-effort: nmbd może nie istnieć
    }
    
    jsonOK(w, map[string]string{"status": "ok"})
}

// handleSambaRestart - POST /services/samba/restart
func (s *Server) handleSambaRestart(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    if out, err := runCmd("systemctl", "restart", "smbd"); err != nil {
        jsonErr(w, "restart smbd: "+dockerCommandError(out, err), http.StatusInternalServerError)
        return
    }
    runCmd("systemctl", "restart", "nmbd") // best-effort: nmbd bywa wyłączony celowo (brak NetBIOS)
    
    jsonOK(w, map[string]string{"status": "ok"})
}

// handleSambaSettings - GET/POST /services/samba/settings
func (s *Server) handleSambaSettings(w http.ResponseWriter, r *http.Request) {
    switch r.Method {
    case http.MethodGet:
        config := readFileStr("/etc/samba/smb.conf")
        jsonOK(w, map[string]any{
            "config":    config,
            "workgroup": sambaGetConfig("workgroup"),
            "netbios":   sambaGetConfig("netbios name"),
            "guest_ok":  sambaConfigBool("map to guest", "never"),
        })
        
    case http.MethodPost:
        var req struct {
            Workgroup string `json:"workgroup"`
            Netbios   string `json:"netbios"`
            GuestOk   *bool  `json:"guest_ok"`
        }
        if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
            jsonErr(w, "invalid request", http.StatusBadRequest)
            return
        }
        name := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)
        if (req.Workgroup != "" && !name.MatchString(req.Workgroup)) || (req.Netbios != "" && !name.MatchString(req.Netbios)) {
            jsonErr(w, "Nazwa grupy roboczej / NetBIOS: litery, cyfry, _ . - (maks. 15 znaków)", http.StatusBadRequest)
            return
        }
        var err error
        if req.Workgroup != "" && err == nil {
            err = sambaSetConfig("workgroup", req.Workgroup)
        }
        if req.Netbios != "" && err == nil {
            err = sambaSetConfig("netbios name", req.Netbios)
        }
        if req.GuestOk != nil && err == nil {
            val := "never"
            if *req.GuestOk {
                val = "Bad User"
            }
            err = sambaSetConfig("map to guest", val)
        }
        if err != nil {
            jsonErr(w, err.Error(), http.StatusInternalServerError)
            return
        }
        if out, err := runCmd("systemctl", "reload", "smbd"); err != nil && serviceActive("smbd") {
            jsonErr(w, "Zapisano, ale przeładowanie smbd nie powiodło się: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
        jsonOK(w, map[string]string{"status": "ok"})
        
    default:
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

// handleSambaShares - GET /services/samba/shares
func (s *Server) handleSambaShares(w http.ResponseWriter, r *http.Request) {
    shares := getSambaShares()
    if shares == nil {
        shares = []map[string]any{}
    }
    jsonOK(w, map[string]any{"shares": shares})
}

// handleSambaShareItem - GET/POST/DELETE /services/samba/shares/{name}
func (s *Server) handleSambaShareItem(w http.ResponseWriter, r *http.Request) {
    shareName := strings.TrimPrefix(r.URL.Path, "/services/samba/shares/")
    if n, ok := strings.CutSuffix(shareName, "/recycle/empty"); ok {
        handleSambaRecycle(w, r, n, "empty")
        return
    }
    if n, ok := strings.CutSuffix(shareName, "/recycle"); ok {
        handleSambaRecycle(w, r, n, "")
        return
    }
    if n, ok := strings.CutSuffix(shareName, "/previous-versions"); ok {
        handleSambaPreviousVersions(w, r, n)
        return
    }
    if shareName == "" {
        jsonErr(w, "share name required", http.StatusBadRequest)
        return
    }
    
    switch r.Method {
    case http.MethodGet:
        shares := getSambaShares()
        for _, share := range shares {
            if share["name"] == shareName {
                jsonOK(w, share)
                return
            }
        }
        jsonErr(w, "share not found", http.StatusNotFound)
        
    case http.MethodPost, http.MethodPut:
        var req struct {
            Path       string `json:"path"`
            Comment    string `json:"comment"`
            Browseable bool   `json:"browseable"`
            ReadOnly   bool   `json:"read_only"`
            GuestOk    bool   `json:"guest_ok"`
            ValidUsers string `json:"valid_users"`
        }
        if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
            jsonErr(w, "invalid request", http.StatusBadRequest)
            return
        }
        
        if req.Path == "" {
            jsonErr(w, "path required", http.StatusBadRequest)
            return
        }
        
        // Dodaj/aktualizuj udział
        if err := addSambaShare(shareName, req.Path, req.Comment, req.Browseable, req.ReadOnly, req.GuestOk, req.ValidUsers); err != nil {
            jsonErr(w, err.Error(), http.StatusBadRequest)
            return
        }
        
        jsonOK(w, map[string]string{"status": "ok"})
        
    case http.MethodDelete:
        if err := deleteSambaShare(shareName); err != nil {
            if os.IsNotExist(err) { jsonErr(w, "share not found", http.StatusNotFound); return }
            jsonErr(w, err.Error(), http.StatusBadRequest)
            return
        }
        jsonOK(w, map[string]string{"status": "ok"})
        
    default:
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

// handleSambaUsers - GET /services/samba/users
func (s *Server) handleSambaUsers(w http.ResponseWriter, r *http.Request) {
    out, _ := runCmd("pdbedit", "-L")
    
    var users []map[string]any
    for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
        if line == "" {
            continue
        }
        
        fields := strings.Split(line, ":")
        if len(fields) >= 3 {
            users = append(users, map[string]any{
                "username":    fields[0],
                "uid":         fields[1],
                "full_name":   fields[2],
                "machine":     strings.Contains(line, "$"),
            })
        }
    }
    
    jsonOK(w, map[string]any{"users": users})
}

// handleSambaConnections - GET /services/samba/connections
func (s *Server) handleSambaConnections(w http.ResponseWriter, r *http.Request) {
    // smbstatus pokazuje aktywne połączenia
    out, _ := runCmd("smbstatus", "-b")
    
    var connections []map[string]any
    inConnections := false
    
    for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
        line = strings.TrimSpace(line)
        if line == "" {
            continue
        }
        
        if strings.Contains(line, "PID") && strings.Contains(line, "Client") {
            inConnections = true
            continue
        }
        
        if inConnections && !strings.HasPrefix(line, "-") {
            fields := strings.Fields(line)
            if len(fields) >= 5 {
                connections = append(connections, map[string]any{
                    "pid":    fields[0],
                    "client": fields[1],
                    "user":   fields[2],
                    "share":  fields[3],
                    "since":  fields[4],
                })
            }
        }
    }
    
    jsonOK(w, map[string]any{"connections": connections})
}

// Funkcje pomocnicze dla Samby

func sambaConfigBool(key, defaultValue string) bool {
    // Wcześniej testparm dostawał "2>/dev/null" jako dosłowny argument (bez powłoki),
    // więc wynik był zawsze błędny. Czytamy wartość bezpośrednio z [global].
    val := strings.ToLower(strings.TrimSpace(sambaGetConfig(key)))
    if val == "" { val = strings.ToLower(defaultValue) }
    return val != "" && val != "never" && val != "no" && val != "false"
}

func sambaGetConfig(key string) string {
    // Czytaj bezpośrednio z smb.conf
    data, err := os.ReadFile("/etc/samba/smb.conf")
    if err != nil {
        return ""
    }
    
    inGlobal := false
    for _, line := range strings.Split(string(data), "\n") {
        line = strings.TrimSpace(line)
        
        if line == "[global]" {
            inGlobal = true
            continue
        }
        if inGlobal && strings.HasPrefix(line, "[") {
            break
        }
        
        if inGlobal && strings.Contains(line, "=") {
            parts := strings.SplitN(line, "=", 2)
            if len(parts) == 2 && strings.TrimSpace(parts[0]) == key {
                return strings.TrimSpace(parts[1])
            }
        }
    }
    
    return ""
}

var smbConfPath = "/etc/samba/smb.conf"

var sambaShareName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.$ -]{0,79}$`)

// sambaSafeValue — wartość nie może zawierać znaków nowej linii ani sterujących,
// inaczej da się dopisać dowolną dyrektywę smb.conf (np. "root preexec").
func sambaSafeValue(v string) bool {
    for _, c := range v {
        if c < 0x20 || c == 0x7f { return false }
    }
    return true
}

// writeSmbConf zapisuje konfigurację atomowo i cofa zmianę, gdy testparm ją odrzuci.
func writeSmbConf(lines []string) error {
    old, _ := os.ReadFile(smbConfPath)
    data := strings.Join(lines, "\n")
    if !strings.HasSuffix(data, "\n") { data += "\n" }
    tmp := smbConfPath + ".nimbus-tmp"
    if err := os.WriteFile(tmp, []byte(data), 0644); err != nil { return err }
    if err := os.Rename(tmp, smbConfPath); err != nil { os.Remove(tmp); return err }
    if isInstalled("testparm") {
        if out, err := runCmd("testparm", "-s", smbConfPath); err != nil {
            if old != nil { os.WriteFile(smbConfPath, old, 0644) }
            return fmt.Errorf("testparm odrzucił konfigurację: %s", dockerCommandError(out, err))
        }
    }
    return nil
}

func readSmbConfLines() ([]string, error) {
    data, err := os.ReadFile(smbConfPath)
    if err != nil { return nil, err }
    return strings.Split(strings.TrimRight(string(data), "\n"), "\n"), nil
}

func smbSectionName(line string) (string, bool) {
    t := strings.TrimSpace(line)
    if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") { return strings.TrimSpace(t[1 : len(t)-1]), true }
    return "", false
}

func sambaSetConfig(key, value string) error {
    if !sambaSafeValue(key) || !sambaSafeValue(value) { return fmt.Errorf("niedozwolone znaki w wartości") }
    lines, err := readSmbConfLines()
    if err != nil { return err }
    inGlobal, globalAt, done := false, -1, false
    for i, line := range lines {
        if name, ok := smbSectionName(line); ok {
            inGlobal = strings.EqualFold(name, "global")
            if inGlobal { globalAt = i }
            continue
        }
        if inGlobal {
            t := strings.TrimSpace(line)
            if k, _, ok := strings.Cut(t, "="); ok && strings.EqualFold(strings.TrimSpace(k), key) {
                lines[i] = "   " + key + " = " + value
                done = true
                break
            }
        }
    }
    if !done {
        if globalAt < 0 {
            lines = append([]string{"[global]", "   " + key + " = " + value}, lines...)
        } else {
            lines = append(lines[:globalAt+1], append([]string{"   " + key + " = " + value}, lines[globalAt+1:]...)...)
        }
    }
    return writeSmbConf(lines)
}

// removeSmbSection usuwa sekcję [name] z listy linii; zwraca false, gdy jej nie ma.
func removeSmbSection(lines []string, name string) ([]string, bool) {
    out := make([]string, 0, len(lines))
    skipping, found := false, false
    for _, line := range lines {
        if sec, ok := smbSectionName(line); ok {
            skipping = strings.EqualFold(sec, name)
            if skipping { found = true; continue }
        }
        if !skipping { out = append(out, line) }
    }
    return out, found
}

func getSambaShares() []map[string]any {
    // Czytaj bezpośrednio smb.conf zamiast testparm
    data, err := os.ReadFile("/etc/samba/smb.conf")
    if err != nil {
        return nil
    }
    
    var shares []map[string]any
    var currentShare map[string]any
    inGlobal := false
    
    lines := strings.Split(string(data), "\n")
    
    for _, line := range lines {
        line = strings.TrimSpace(line)
        
        // Pomijaj puste linie i komentarze
        if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
            continue
        }
        
        // Nowa sekcja [nazwa]
        if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
            // Zapisz poprzedni udział
            if currentShare != nil && !inGlobal {
                shares = append(shares, currentShare)
            }
            
            name := line[1 : len(line)-1]
            inGlobal = (name == "global")
            
            if !inGlobal {
                currentShare = map[string]any{
                    "name":       name,
                    "path":       "/mnt/",
                    "browseable": true,
                    "read_only":  false,
                    "guest_ok":   false,
                    "valid_users": "",
                    "previous_versions": false,
                    "recycle": false,
                }
            } else {
                currentShare = nil
            }
            continue
        }
        
        // Parsuj parametry udziału
        if currentShare != nil && !inGlobal && strings.Contains(line, "=") {
            parts := strings.SplitN(line, "=", 2)
            if len(parts) == 2 {
                key := strings.TrimSpace(parts[0])
                val := strings.TrimSpace(parts[1])
                
                switch key {
                case "path":
                    currentShare["path"] = val
                case "vfs objects", "vfs object":
                    currentShare["previous_versions"] = vfsHasShadow(val)
                    currentShare["recycle"] = slices.Contains(strings.Fields(val), "recycle")
                case "valid users", "valid user":
                    currentShare["valid_users"] = val
                case "browseable", "browsable":
                    currentShare["browseable"] = val == "yes" || val == "true"
                case "read only":
                    currentShare["read_only"] = val == "yes" || val == "true"
                case "guest ok", "guest only":
                    currentShare["guest_ok"] = val == "yes" || val == "true"
                case "writable", "writeable":
                    if val == "yes" || val == "true" {
                        currentShare["read_only"] = false
                    }
                }
            }
        }
    }
    
    // Dodaj ostatni udział
    if currentShare != nil && !inGlobal {
        shares = append(shares, currentShare)
    }
    
    return shares
}

func addSambaShare(name, path, comment string, browseable, readOnly, guestOk bool, validUsers string) error {
    if !sambaShareName.MatchString(name) || strings.EqualFold(name, "global") || strings.EqualFold(name, "printers") {
        return fmt.Errorf("nieprawidłowa nazwa udziału")
    }
    if !filepath.IsAbs(path) || !sambaSafeValue(path) || !sambaSafeValue(comment) || !sambaSafeValue(validUsers) {
        return fmt.Errorf("niedozwolone znaki w ścieżce, opisie lub liście użytkowników")
    }
    path = filepath.Clean(path)
    if err := os.MkdirAll(path, 0755); err != nil { return err }

    lines, err := readSmbConfLines()
    if err != nil && !os.IsNotExist(err) { return err }
    // Aktualizacja zastępuje istniejącą sekcję zamiast dopisywać duplikat.
    keepPrev := sharePreviousVersions(name)
    keepRecycle := shareHasVFS(name, "recycle")
    lines, _ = removeSmbSection(lines, name)
    lines = append(lines,
        "",
        "["+name+"]",
        "   path = "+path,
        "   browseable = "+boolToYesNo(browseable),
        "   read only = "+boolToYesNo(readOnly),
        "   guest ok = "+boolToYesNo(guestOk),
        "   create mask = 0664",
        "   directory mask = 0775",
    )
    if validUsers != "" { lines = append(lines, "   valid users = "+validUsers) }
    if comment != "" { lines = append(lines, "   comment = "+comment) }
    if keepPrev {
        if l, err := setSectionPreviousVersions(lines, name, true); err == nil { lines = l }
    }
    if keepRecycle {
        if l, err := setSectionRecycle(lines, name, true); err == nil { lines = l }
    }
    if err := writeSmbConf(lines); err != nil { return err }
    if out, err := runCmd("systemctl", "reload", "smbd"); err != nil && serviceActive("smbd") {
        return fmt.Errorf("przeładowanie smbd nie powiodło się: %s", dockerCommandError(out, err))
    }
    return nil
}

func (s *Server) handleSambaUsersList(w http.ResponseWriter, r *http.Request) {
    // Pobierz użytkowników systemowych
    out, _ := runCmd("getent", "passwd")
    
    var users []map[string]any
    for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
        if line == "" {
            continue
        }
        fields := strings.Split(line, ":")
        if len(fields) >= 7 {
            uid, _ := strconv.Atoi(fields[2])
            if uid >= 1000 || uid == 0 {
                users = append(users, map[string]any{
                    "username": fields[0],
                    "uid":      uid,
                    "fullname": fields[4],
                })
            }
        }
    }
    
    // Pobierz grupy
    out, _ = runCmd("getent", "group")
    var groups []map[string]any
    for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
        if line == "" {
            continue
        }
        fields := strings.Split(line, ":")
        if len(fields) >= 4 {
            gid, _ := strconv.Atoi(fields[2])
            if gid >= 1000 || fields[0] == "users" || fields[0] == "sudo" {
                groups = append(groups, map[string]any{
                    "groupname": fields[0],
                    "gid":       gid,
                })
            }
        }
    }
    
    jsonOK(w, map[string]any{
        "users":   users,
        "groups":  groups,
        "presets": []string{"wszyscy", "@users", "@sudo"},
    })
}

func boolToYesNo(b bool) string {
    if b {
        return "yes"
    }
    return "no"
}

func deleteSambaShare(name string) error {
    if !sambaShareName.MatchString(name) || strings.EqualFold(name, "global") { return fmt.Errorf("nieprawidłowa nazwa udziału") }
    lines, err := readSmbConfLines()
    if err != nil { return err }
    lines, found := removeSmbSection(lines, name)
    if !found { return os.ErrNotExist }
    if err := writeSmbConf(lines); err != nil { return err }
    if out, err := runCmd("systemctl", "reload", "smbd"); err != nil && serviceActive("smbd") { return fmt.Errorf("przeładowanie smbd: %s", dockerCommandError(out, err)) }
    return nil
}

func (s *Server) handleSambaHomedirs(w http.ResponseWriter, r *http.Request) {
    // GET/POST dla ustawień katalogów domowych
    switch r.Method {
    case http.MethodGet:
        enabled := false
        if lines, err := readSmbConfLines(); err == nil {
            for _, l := range lines {
                if name, ok := smbSectionName(l); ok && strings.EqualFold(name, "homes") { enabled = true; break }
            }
        }
        jsonOK(w, map[string]any{"homedirs_enabled": enabled})
        
    case http.MethodPost:
        var req struct {
            Enabled bool `json:"enabled"`
        }
        if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
            jsonErr(w, "invalid request", http.StatusBadRequest)
            return
        }
        
        if req.Enabled {
            if out, err := runCmd("bash", "-c", "sed -i '/^\\[homes\\]/,/^\\[/{s/^\\s*;*\\s*browseable.*/browseable = no/; s/^\\s*;*\\s*read only.*/read only = no/}' /etc/samba/smb.conf"); err != nil {
                jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError)
                return
            }
        }
        
        jsonOK(w, map[string]string{"status": "ok"})
        
    default:
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
    }
}

func (s *Server) handleSambaInstall(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
        return
    }
    
    // Sprawdź czy samba jest zainstalowana
    if _, err := exec.LookPath("smbd"); err != nil {
        // Zainstaluj
        runCmd("apt-get", "update") // best-effort: instalacja może się udać ze starym indeksem
        if out, err := runCmd("apt-get", "install", "-y", "samba", "samba-common-bin"); err != nil {
            jsonErr(w, "Instalacja Samby nie powiodła się: "+dockerCommandError(out, err), http.StatusInternalServerError)
            return
        }
    }
    
    jsonOK(w, map[string]string{"status": "ok"})
}
