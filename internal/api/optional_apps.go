package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
)

type optionalApp struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Package     string   `json:"package"`
	Installed   bool     `json:"installed"`
	Available   bool     `json:"available"`
	InstallHint string   `json:"install_hint"`
}

var optionalInstallMu sync.Mutex

var optionalApps = []optionalApp{
	{ID:"zfs", Name:"ZFS", Description:"Pule, datasety i migawki ZFS", Category:"Magazyn", Package:"zfsutils-linux"},
	{ID:"docker", Name:"Docker", Description:"Kontenery i obrazy aplikacji", Category:"Aplikacje", Package:"docker.io"},
	{ID:"kvm", Name:"KVM / libvirt", Description:"Maszyny wirtualne i konsola", Category:"Wirtualizacja", Package:"libvirt-daemon-system"},
	{ID:"nut", Name:"NUT (UPS)", Description:"Monitorowanie zasilacza awaryjnego", Category:"Zasilanie", Package:"nut"},
	{ID:"clamav", Name:"ClamAV", Description:"Antywirus i skanowanie plików", Category:"Bezpieczeństwo", Package:"clamav-daemon"},
	{ID:"nfs", Name:"NFS Server", Description:"Udziały plików dla systemów Unix/Linux", Category:"Magazyn", Package:"nfs-kernel-server"},
	{ID:"samba", Name:"Samba / SMB", Description:"Udziały sieciowe dla Windows i macOS", Category:"Magazyn", Package:"samba"},
	{ID:"postfix", Name:"Postfix (SMTP)", Description:"Wysyłanie poczty i powiadomień", Category:"Poczta", Package:"postfix"},
	{ID:"dovecot", Name:"Dovecot (IMAP)", Description:"Dostęp do skrzynek pocztowych przez IMAP", Category:"Poczta", Package:"dovecot-core"},
	{ID:"wireguard", Name:"WireGuard", Description:"Lekki VPN do bezpiecznego dostępu", Category:"Sieć", Package:"wireguard-tools"},
	{ID:"ufw", Name:"UFW Firewall", Description:"Proste reguły zapory sieciowej", Category:"Bezpieczeństwo", Package:"ufw"},
	{ID:"novnc", Name:"noVNC", Description:"Konsola przeglądarkowa dla maszyn KVM", Category:"Wirtualizacja", Package:"novnc"},
	{ID:"ffmpeg", Name:"FFmpeg", Description:"Konwersja i obsługa strumieni wideo", Category:"Multimedia", Package:"ffmpeg"},
	{ID:"wget", Name:"wget", Description:"Pobieranie plików przez HTTP/HTTPS", Category:"Pobieranie", Package:"wget"},
	{ID:"aria2", Name:"aria2", Description:"Pobieranie wielowątkowe i torrenty", Category:"Pobieranie", Package:"aria2"},
	{ID:"yt-dlp", Name:"yt-dlp", Description:"Pobieranie multimediów z obsługiwanych serwisów", Category:"Pobieranie", Package:"yt-dlp"},
}

var optionalAppChecks = map[string][]string{
	"zfs":{"zpool","zfs"}, "docker":{"docker"}, "kvm":{"virsh"}, "nut":{"upsd","upsc"},
	"clamav":{"clamdscan"}, "nfs":{"exportfs"}, "samba":{"smbd"}, "postfix":{"postfix"},
	"dovecot":{"dovecot"}, "wireguard":{"wg"}, "ufw":{"ufw"}, "novnc":{"novnc_proxy"},
	"ffmpeg":{"ffmpeg"}, "wget":{"wget"}, "aria2":{"aria2c"}, "yt-dlp":{"yt-dlp"},
}

func optionalAppInstalled(id string) bool {
	for _, bin := range optionalAppChecks[id] {
		if _, err := exec.LookPath(bin); err == nil { return true }
	}
	return false
}

func (s *Server) handleOptionalApps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	result := make([]optionalApp, 0, len(optionalApps))
	for _, app := range optionalApps {
		app.Installed = optionalAppInstalled(app.ID)
		app.Available = true
		if app.ID == "yt-dlp" { app.InstallHint = "pip3 install yt-dlp" } else { app.InstallHint = "apt install " + app.Package }
		result = append(result, app)
	}
	jsonOK(w, map[string]any{"apps": result})
}

// POST /api/optional-apps/install streams logs for a fixed allow-list only.
func (s *Server) handleOptionalAppInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { ID string `json:"id"` }
	if json.NewDecoder(r.Body).Decode(&req) != nil { jsonErr(w, "Nieprawidłowe żądanie", http.StatusBadRequest); return }
	var app *optionalApp
	for i := range optionalApps { if optionalApps[i].ID == req.ID { app = &optionalApps[i]; break } }
	if app == nil { jsonErr(w, "Nieznana aplikacja z katalogu", http.StatusBadRequest); return }
	if optionalAppInstalled(app.ID) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "[INFO] Komponent jest już dostępny.")
		fmt.Fprintln(w, "[OK] Nie trzeba nic instalować.")
		return
	}
	if !optionalInstallMu.TryLock() {
		jsonErr(w, "Trwa już instalacja komponentu. Poczekaj na jej zakończenie.", http.StatusConflict)
		return
	}
	defer optionalInstallMu.Unlock()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, canFlush := w.(http.Flusher)
	writeLine := func(format string, args ...any) { fmt.Fprintf(w, format+"\n", args...); if canFlush { flusher.Flush() } }
	writeLine("[INFO] Przygotowanie instalacji: %s", app.Name)
	var cmd *exec.Cmd
	if app.ID == "yt-dlp" {
		pip, err := exec.LookPath("pip3")
		if err != nil { writeLine("[ERROR] Nie znaleziono pip3. Zainstaluj python3-pip i spróbuj ponownie."); return }
		cmd = exec.Command(pip, "install", "--break-system-packages", "yt-dlp")
	} else {
		cmd = exec.Command("apt-get", "install", "-y", "--no-install-recommends", app.Package)
		cmd.Env = append(cmd.Environ(), "DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil { writeLine("[ERROR] %v", err); return }
	cmd.Stderr = cmd.Stdout
	if err = cmd.Start(); err != nil { writeLine("[ERROR] Nie udało się uruchomić instalatora: %v", err); return }
	buf := make([]byte, 4096)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			for _, line := range strings.Split(strings.TrimRight(string(buf[:n]), "\n"), "\n") { if line != "" { writeLine("%s", line) } }
		}
		if readErr != nil { break }
	}
	if err = cmd.Wait(); err != nil { writeLine("[ERROR] Instalacja nie powiodła się: %v", err); return }
	if !optionalAppInstalled(app.ID) { writeLine("[WARN] Polecenie instalatora zakończyło się poprawnie, ale komponent nie został wykryty w PATH."); return }
	writeLine("[OK] %s został zainstalowany i wykryty.", app.Name)
}
