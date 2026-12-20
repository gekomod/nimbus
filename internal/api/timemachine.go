package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Time Machine przez SMB (vfs_fruit). Apple wycofało AFP — macOS od lat
// tworzy kopie Time Machine na udziałach SMB oznaczonych "fruit:time machine".
// Każdy użytkownik dostaje własny podkatalog (path = <baza>/%U), więc kopie
// różnych Maców nie mieszają się, a limit rozmiaru dotyczy jednego użytkownika.

type TimeMachineShare struct {
	Name    string   `json:"name"`
	Path    string   `json:"path"`     // katalog bazowy (bez /%U)
	MaxSize string   `json:"max_size"` // np. 500G; pusty = bez limitu
	Users   []string `json:"users"`
}

var (
	tmMaxSizeRE  = regexp.MustCompile(`^[1-9][0-9]{0,6}[KMGT]$`)
	tmLookupUser = user.Lookup
)

const tmUserSuffix = "/%U"

// smbSections dzieli smb.conf na sekcje: nazwa -> klucz (małe litery) -> wartość.
func smbSections(lines []string) map[string]map[string]string {
	out := map[string]map[string]string{}
	var cur map[string]string
	for _, line := range lines {
		if name, ok := smbSectionName(line); ok {
			cur = map[string]string{}
			out[name] = cur
			continue
		}
		t := strings.TrimSpace(line)
		if cur == nil || t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") { continue }
		if k, v, ok := strings.Cut(t, "="); ok {
			cur[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return out
}

func smbYes(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "yes" || v == "true" || v == "1"
}

func listTimeMachineShares() ([]TimeMachineShare, error) {
	lines, err := readSmbConfLines()
	if err != nil {
		if os.IsNotExist(err) { return []TimeMachineShare{}, nil }
		return nil, err
	}
	shares := []TimeMachineShare{}
	for name, kv := range smbSections(lines) {
		if strings.EqualFold(name, "global") || !smbYes(kv["fruit:time machine"]) { continue }
		users := strings.FieldsFunc(kv["valid users"], func(r rune) bool { return r == ' ' || r == ',' })
		if users == nil { users = []string{} }
		shares = append(shares, TimeMachineShare{
			Name:    name,
			Path:    strings.TrimSuffix(kv["path"], tmUserSuffix),
			MaxSize: kv["fruit:time machine max size"],
			Users:   users,
		})
	}
	sortTimeMachineShares(shares)
	return shares, nil
}

func sortTimeMachineShares(s []TimeMachineShare) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && strings.ToLower(s[j].Name) < strings.ToLower(s[j-1].Name); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func validateTimeMachineShare(sh TimeMachineShare) (TimeMachineShare, error) {
	sh.Name = strings.TrimSpace(sh.Name)
	sh.MaxSize = strings.ToUpper(strings.TrimSpace(sh.MaxSize))
	sh.Path = strings.TrimSpace(sh.Path)
	if !sambaShareName.MatchString(sh.Name) || strings.EqualFold(sh.Name, "global") || strings.EqualFold(sh.Name, "printers") || strings.EqualFold(sh.Name, "homes") {
		return sh, fmt.Errorf("nieprawidłowa nazwa udziału (litery, cyfry, _ . -)")
	}
	if !filepath.IsAbs(sh.Path) || !sambaSafeValue(sh.Path) || strings.Contains(sh.Path, "%") {
		return sh, fmt.Errorf("podaj bezwzględną ścieżkę katalogu, np. /mnt/tank/timemachine")
	}
	sh.Path = filepath.ToSlash(filepath.Clean(sh.Path))
	if sh.Path == "/" { return sh, fmt.Errorf("katalog główny / nie może być celem kopii") }
	if sh.MaxSize != "" && !tmMaxSizeRE.MatchString(sh.MaxSize) {
		return sh, fmt.Errorf("limit podaj jako liczbę z jednostką K, M, G lub T, np. 500G")
	}
	seen := map[string]bool{}
	users := []string{}
	for _, u := range sh.Users {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] { continue }
		if !validUsername(u) { return sh, fmt.Errorf("nieprawidłowa nazwa użytkownika: %s", u) }
		if _, err := tmLookupUser(u); err != nil { return sh, fmt.Errorf("użytkownik %s nie istnieje w systemie", u) }
		seen[u] = true
		users = append(users, u)
	}
	if len(users) == 0 { return sh, fmt.Errorf("wybierz co najmniej jednego użytkownika — Time Machine wymaga logowania") }
	sh.Users = users
	return sh, nil
}

// prepareTimeMachineDirs tworzy katalog bazowy i podkatalog każdego użytkownika,
// należący do niego i dostępny tylko dla niego.
func prepareTimeMachineDirs(sh TimeMachineShare) error {
	if err := os.MkdirAll(sh.Path, 0755); err != nil { return fmt.Errorf("nie można utworzyć katalogu: %v", err) }
	for _, name := range sh.Users {
		dir := filepath.Join(sh.Path, name)
		if err := os.MkdirAll(dir, 0700); err != nil { return fmt.Errorf("nie można utworzyć %s: %v", dir, err) }
		u, err := tmLookupUser(name)
		if err != nil { return err }
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		// Panel działa jako root; poza nim (testy) chown nie jest możliwy.
		if err := os.Chown(dir, uid, gid); err != nil && os.Getuid() == 0 {
			return fmt.Errorf("nie można ustawić właściciela %s: %v", dir, err)
		}
		os.Chmod(dir, 0700)
	}
	return nil
}

func timeMachineSectionLines(sh TimeMachineShare) []string {
	lines := []string{
		"",
		"[" + sh.Name + "]",
		"   comment = Time Machine (Nimbus)",
		"   path = " + sh.Path + tmUserSuffix,
		"   valid users = " + strings.Join(sh.Users, " "),
		"   browseable = yes",
		"   read only = no",
		"   guest ok = no",
		"   vfs objects = catia fruit streams_xattr",
		"   fruit:metadata = stream",
		"   fruit:time machine = yes",
	}
	if sh.MaxSize != "" { lines = append(lines, "   fruit:time machine max size = "+sh.MaxSize) }
	return append(lines,
		"   durable handles = yes",
		"   kernel oplocks = no",
		"   kernel share modes = no",
		"   posix locking = no",
	)
}

func saveTimeMachineShare(sh TimeMachineShare) error {
	lines, err := readSmbConfLines()
	if err != nil {
		if os.IsNotExist(err) { return fmt.Errorf("brak %s — zainstaluj Sambę", smbConfPath) }
		return err
	}
	if kv, ok := smbSections(lines)[sh.Name]; ok && !smbYes(kv["fruit:time machine"]) {
		return fmt.Errorf("udział %s już istnieje w Sambie i nie jest udziałem Time Machine", sh.Name)
	}
	if err := prepareTimeMachineDirs(sh); err != nil { return err }
	lines, _ = removeSmbSection(lines, sh.Name)
	if err := writeSmbConf(append(lines, timeMachineSectionLines(sh)...)); err != nil { return err }
	return reloadSmbd()
}

func deleteTimeMachineShare(name string) error {
	lines, err := readSmbConfLines()
	if err != nil { return err }
	if kv, ok := smbSections(lines)[name]; !ok || !smbYes(kv["fruit:time machine"]) {
		return os.ErrNotExist
	}
	lines, _ = removeSmbSection(lines, name)
	if err := writeSmbConf(lines); err != nil { return err }
	return reloadSmbd()
}

func reloadSmbd() error {
	if !serviceActive("smbd") { return nil }
	if out, err := runCmd("systemctl", "reload", "smbd"); err != nil {
		return fmt.Errorf("przeładowanie smbd nie powiodło się: %s", dockerCommandError(out, err))
	}
	return nil
}

// GET /services/timemachine/status
func (s *Server) handleTimeMachineStatus(w http.ResponseWriter, r *http.Request) {
	shares, _ := listTimeMachineShares()
	smb := serviceActive("smbd")
	jsonOK(w, map[string]any{"active": smb && len(shares) > 0, "samba_active": smb, "shares": len(shares)})
}

// GET/POST /services/timemachine
func (s *Server) handleTimeMachine(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		shares, err := listTimeMachineShares()
		if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		_, statErr := os.Stat(smbConfPath)
		jsonOK(w, map[string]any{
			"shares":          shares,
			"samba_installed": statErr == nil || isInstalled("smbd"),
			"samba_active":    serviceActive("smbd"),
			"avahi_installed": isInstalled("avahi-daemon"),
			"avahi_active":    serviceActive("avahi-daemon"),
		})
	case http.MethodPost:
		var sh TimeMachineShare
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&sh); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		sh, err := validateTimeMachineShare(sh)
		if err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		if err := saveTimeMachineShare(sh); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status": "ok", "share": sh})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// DELETE /services/timemachine/<nazwa> — usuwa udział; kopie na dysku zostają.
func (s *Server) handleTimeMachineItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	name := strings.TrimPrefix(r.URL.Path, "/services/timemachine/")
	if !sambaShareName.MatchString(name) { jsonErr(w, "nieprawidłowa nazwa", http.StatusBadRequest); return }
	if err := deleteTimeMachineShare(name); err != nil {
		if os.IsNotExist(err) { jsonErr(w, "nie ma takiego udziału Time Machine", http.StatusNotFound); return }
		jsonErr(w, err.Error(), http.StatusInternalServerError); return
	}
	jsonOK(w, map[string]string{"status": "ok"})
}
