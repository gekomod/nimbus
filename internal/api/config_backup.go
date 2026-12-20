package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
)

// Eksport i import konfiguracji: jedno archiwum (tar.gz, opcjonalnie szyfrowane
// hasłem) z ustawieniami panelu i usług. Import pokazuje najpierw, co się zmieni,
// zapisuje kopię bieżących plików (do cofnięcia), sprawdza konfigurację usługi
// (testparm, sshd -t) — przy błędzie przywraca poprzednie pliki tej usługi.

type cfgCategory struct {
	ID       string
	Label    string
	Desc     string
	Paths    []string            // plik albo katalog (z „/” na końcu)
	Filter   func(p string) bool // dla katalogów; nil = wszystkie pliki
	Validate [][]string          // polecenia sprawdzające po zapisie
	Services []string            // restartowane, jeśli działają
	Panel    bool                // po imporcie panel uruchamia się ponownie
	Cron     bool                // crontab roota
}

const cfgCronPath = "crontab:root"
const cfgEncMagic = "NIMBUSCFG1\n"

var cfgPanelSkip = map[string]bool{
	"/etc/nas-panel/startup-state.json": true,
	"/etc/nimbus/network-pending.json":  true,
	"/etc/nimbus/media-history.json":    true,
}

var cfgComposeNames = map[string]bool{"docker-compose.yml": true, "docker-compose.yaml": true, "compose.yml": true, "compose.yaml": true, ".env": true}

var cfgCategories = []cfgCategory{
	{ID: "panel", Label: "Ustawienia panelu", Desc: "powiadomienia, kopie zapasowe, auto-migawki, moduły, DHCP, WebDAV, linki, serwery, wentylatory, UPS, energia i inne ustawienia panelu",
		Paths: []string{"/etc/nas-panel/", "/etc/nimbus/", "/var/lib/nimbus/ups_rules.json", "/var/lib/nimbus/ups_config.json", "/var/lib/nimbus/nfs_mounts.json",
			"/var/lib/nimbus/mail_domains.json", "/var/lib/nimbus/ilo4_ssh.json", "/var/lib/nimbus/fan_config.json", "/var/lib/nimbus/clamav_schedules.json", "/var/lib/nimbus/clamav_config.json"},
		Filter: func(p string) bool { return !cfgPanelSkip[p] && !strings.HasPrefix(p, "/etc/nimbus/vpn-") }, Panel: true},
	{ID: "certs", Label: "Certyfikaty SSL", Desc: "certyfikaty i konto Let's Encrypt", Paths: []string{"/var/lib/nimbus/certificates/", "/var/lib/nimbus/acme/"}, Panel: true},
	{ID: "samba", Label: "Samba / SMB", Desc: "udziały i ustawienia (smb.conf)", Paths: []string{"/etc/samba/smb.conf"}, Validate: [][]string{{"testparm", "-s"}}, Services: []string{"smbd"}},
	{ID: "nfs", Label: "NFS", Desc: "udziały NFS (exports) i ustawienia", Paths: []string{"/etc/exports", "/etc/nfs.conf", "/etc/idmapd.conf", "/etc/default/nfs-kernel-server"}, Services: []string{"nfs-server"}},
	{ID: "ssh", Label: "SSH / SFTP", Desc: "ustawienia serwera SSH", Paths: []string{"/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d/00-nimbus.conf"}, Validate: [][]string{{"sshd", "-t"}}, Services: []string{"ssh", "sshd"}},
	{ID: "ftp", Label: "FTP / FTPS", Desc: "vsftpd / ProFTPD i lista użytkowników FTP", Paths: []string{"/etc/vsftpd.conf", "/etc/vsftpd.userlist", "/etc/proftpd/proftpd.conf"}, Services: []string{"vsftpd", "proftpd"}},
	{ID: "rsync", Label: "Serwer rsync", Desc: "moduły i hasła rsync", Paths: []string{"/etc/rsyncd.conf", "/etc/rsyncd.secrets"}, Services: []string{"rsync"}},
	{ID: "dhcp", Label: "DHCP", Desc: "dnsmasq / Kea", Paths: []string{"/etc/dnsmasq.conf", "/etc/dnsmasq.d/nimbus-dhcp.conf", "/etc/kea/kea-dhcp4.conf"}, Services: []string{"dnsmasq", "kea-dhcp4-server"}},
	{ID: "iscsi", Label: "iSCSI", Desc: "dyski iSCSI (saveconfig.json)", Paths: []string{"/etc/rtslib-fb-target/saveconfig.json", "/etc/target/saveconfig.json"}, Services: []string{"rtslib-fb-targetctl", "target"}},
	{ID: "vpn", Label: "VPN · WireGuard", Desc: "interfejsy, klucze i klienci WireGuard", Paths: []string{"/etc/wireguard/", "/etc/nimbus/vpn-server.json", "/etc/nimbus/vpn-peers.json", "/etc/nimbus/vpn-client-confs/"}, Services: []string{"wg-quick@wg0"}},
	{ID: "ups", Label: "UPS (NUT)", Desc: "konfiguracja NUT", Paths: []string{"/etc/nut/"}, Services: []string{"nut-server", "nut-monitor"}},
	{ID: "clamav", Label: "Antywirus ClamAV", Desc: "clamd.conf i freshclam.conf", Paths: []string{"/etc/clamav/clamd.conf", "/etc/clamav/freshclam.conf"}, Services: []string{"clamav-daemon", "clamav-freshclam"}},
	{ID: "docker", Label: "Docker — stosy compose", Desc: "pliki compose i .env z /opt/stacks oraz daemon.json (bez danych kontenerów)",
		Paths: []string{"/etc/docker/daemon.json", "/opt/stacks/"},
		Filter: func(p string) bool {
			parts := strings.Split(strings.TrimPrefix(p, "/opt/stacks/"), "/")
			return len(parts) == 2 && parts[0] != "" && cfgComposeNames[parts[1]]
		}},
	{ID: "cron", Label: "Harmonogram zadań", Desc: "crontab roota", Paths: []string{"/etc/cron.d/nimbus-ddns"}, Cron: true},
}

type cfgFile struct {
	Cat    string `json:"cat"`
	Path   string `json:"path"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	Absent bool   `json:"absent,omitempty"` // przy cofaniu: plik nie istniał — usunąć
}

type cfgManifest struct {
	Format     string    `json:"format"`
	Version    int       `json:"version"`
	Created    time.Time `json:"created"`
	Hostname   string    `json:"hostname"`
	Categories []string  `json:"categories"`
	Files      []cfgFile `json:"files"`
}

type cfgResult struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Files   int    `json:"files"`
	Status  string `json:"status"` // ok | error
	Message string `json:"message,omitempty"`
}

var (
	cfgRoot           = "" // prefiks systemu plików (testy)
	cfgUndoFile       = "/var/lib/nimbus/config-undo.tar.gz"
	cfgRun            = runCmd
	cfgHave           = isInstalled
	cfgServiceActive  = serviceActive
	cfgRestartPanel   = func() { runCmd("systemctl", "restart", "nimbus") }
	cfgMu             sync.Mutex
	cfgStaged         *cfgStage
	cfgMaxFile        = int64(8 << 20)
	cfgMaxTotal       = int64(64 << 20)
	errCfgNeedPass    = errors.New("plik jest zaszyfrowany — podaj hasło")
	errCfgBadPassword = errors.New("nieprawidłowe hasło albo uszkodzony plik")
)

type cfgStage struct {
	ID   string
	M    *cfgManifest
	Data map[string][]byte
	At   time.Time
}

func cfgFS(p string) string { return filepath.FromSlash(cfgRoot + p) }

func cfgCat(id string) (cfgCategory, bool) {
	for _, c := range cfgCategories {
		if c.ID == id {
			return c, true
		}
	}
	return cfgCategory{}, false
}

func (c cfgCategory) allows(p string) bool {
	if p == cfgCronPath {
		return c.Cron
	}
	if !strings.HasPrefix(p, "/") || path.Clean(p) != p || strings.ContainsAny(p, "\x00\\") || strings.HasSuffix(p, ".nimbus-tmp") {
		return false
	}
	for _, s := range c.Paths {
		if strings.HasSuffix(s, "/") {
			if strings.HasPrefix(p, s) && (c.Filter == nil || c.Filter(p)) {
				return true
			}
		} else if p == s {
			return true
		}
	}
	return false
}

type cfgEntry struct {
	cfgFile
	data []byte
}

func cfgReadCron() ([]byte, bool) {
	out, err := cfgRun("crontab", "-l")
	if err != nil {
		return nil, false // brak crontaba
	}
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out), true
}

// cfgReadLocal: bieżąca zawartość pliku (albo crontaba).
func cfgReadLocal(p string) ([]byte, uint32, bool) {
	if p == cfgCronPath {
		b, ok := cfgReadCron()
		return b, 0o600, ok
	}
	fi, err := os.Lstat(cfgFS(p))
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > cfgMaxFile {
		return nil, 0, false
	}
	b, err := os.ReadFile(cfgFS(p))
	if err != nil {
		return nil, 0, false
	}
	return b, uint32(fi.Mode().Perm()), true
}

func cfgCollect(c cfgCategory) []cfgEntry {
	seen := map[string]bool{}
	var out []cfgEntry
	add := func(p string) {
		if seen[p] || !c.allows(p) {
			return
		}
		if b, mode, ok := cfgReadLocal(p); ok {
			seen[p] = true
			sum := sha256.Sum256(b)
			out = append(out, cfgEntry{cfgFile{Cat: c.ID, Path: p, Mode: mode, Size: int64(len(b)), SHA256: hex.EncodeToString(sum[:])}, b})
		}
	}
	for _, s := range c.Paths {
		if !strings.HasSuffix(s, "/") {
			add(s)
			continue
		}
		base := cfgFS(strings.TrimSuffix(s, "/"))
		_ = filepath.WalkDir(base, func(osp string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			rel, rerr := filepath.Rel(base, osp)
			if rerr != nil {
				return nil
			}
			add(s + filepath.ToSlash(rel))
			return nil
		})
	}
	if c.Cron {
		add(cfgCronPath)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func cfgArchiveName(p string) string {
	if p == cfgCronPath {
		return "cron/root"
	}
	return "files" + p
}

func cfgBuildArchive(m cfgManifest, entries []cfgEntry) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	m.Format, m.Version = "nimbus-config", 1
	m.Files = make([]cfgFile, 0, len(entries))
	for _, e := range entries {
		m.Files = append(m.Files, e.cfgFile)
	}
	mj, _ := json.MarshalIndent(m, "", "  ")
	put := func(name string, b []byte, mode int64) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(b)), ModTime: m.Created, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	if err := put("manifest.json", mj, 0o600); err != nil {
		return nil, err
	}
	var total int64
	for _, e := range entries {
		if e.Absent {
			continue
		}
		if total += e.Size; total > cfgMaxTotal {
			return nil, fmt.Errorf("konfiguracja przekracza %d MB", cfgMaxTotal>>20)
		}
		if err := put(cfgArchiveName(e.Path), e.data, int64(e.Mode)); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func cfgKey(pass string, salt []byte) []byte {
	k, _ := scrypt.Key([]byte(pass), salt, 1<<15, 8, 1, 32)
	return k
}

func cfgEncrypt(plain []byte, pass string) ([]byte, error) {
	salt, nonce := make([]byte, 16), make([]byte, 12)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(cfgKey(pass, salt))
	gcm, _ := cipher.NewGCM(block)
	out := append([]byte(cfgEncMagic), salt...)
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, plain, []byte(cfgEncMagic)), nil
}

func cfgDecrypt(raw []byte, pass string) ([]byte, error) {
	body := raw[len(cfgEncMagic):]
	if len(body) < 16+12+16 {
		return nil, errCfgBadPassword
	}
	block, _ := aes.NewCipher(cfgKey(pass, body[:16]))
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, body[16:28], body[28:], []byte(cfgEncMagic))
	if err != nil {
		return nil, errCfgBadPassword
	}
	return plain, nil
}

// cfgParseArchive sprawdza całe archiwum: każdy plik musi należeć do swojej
// kategorii (tylko znane ścieżki), zgadzać się z sumą SHA-256 i limitami.
func cfgParseArchive(raw []byte, pass string) (*cfgManifest, map[string][]byte, error) {
	if bytes.HasPrefix(raw, []byte(cfgEncMagic)) {
		if pass == "" {
			return nil, nil, errCfgNeedPass
		}
		var err error
		if raw, err = cfgDecrypt(raw, pass); err != nil {
			return nil, nil, err
		}
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, errors.New("to nie jest plik konfiguracji Nimbus")
	}
	tr := tar.NewReader(gz)
	entries := map[string][]byte{}
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, errors.New("uszkodzone archiwum")
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > cfgMaxFile {
			return nil, nil, fmt.Errorf("plik %s jest za duży", h.Name)
		}
		if total += h.Size; total > cfgMaxTotal {
			return nil, nil, errors.New("archiwum jest za duże")
		}
		b, err := io.ReadAll(io.LimitReader(tr, cfgMaxFile+1))
		if err != nil {
			return nil, nil, errors.New("uszkodzone archiwum")
		}
		entries[h.Name] = b
	}
	var m cfgManifest
	if err := json.Unmarshal(entries["manifest.json"], &m); err != nil || m.Format != "nimbus-config" {
		return nil, nil, errors.New("to nie jest plik konfiguracji Nimbus")
	}
	if m.Version != 1 {
		return nil, nil, errors.New("nieobsługiwana wersja pliku konfiguracji")
	}
	cats := map[string]bool{}
	for _, id := range m.Categories {
		if _, ok := cfgCat(id); !ok {
			return nil, nil, fmt.Errorf("nieznana kategoria %q", id)
		}
		cats[id] = true
	}
	data := map[string][]byte{}
	for _, f := range m.Files {
		c, ok := cfgCat(f.Cat)
		if !ok || !cats[f.Cat] || !c.allows(f.Path) {
			return nil, nil, fmt.Errorf("niedozwolona ścieżka w archiwum: %s", f.Path)
		}
		if _, dup := data[f.Path]; dup {
			return nil, nil, fmt.Errorf("powtórzona ścieżka: %s", f.Path)
		}
		if f.Absent {
			data[f.Path] = nil
			continue
		}
		b, ok := entries[cfgArchiveName(f.Path)]
		sum := sha256.Sum256(b)
		if !ok || int64(len(b)) != f.Size || hex.EncodeToString(sum[:]) != f.SHA256 {
			return nil, nil, fmt.Errorf("plik %s jest uszkodzony", f.Path)
		}
		data[f.Path] = b
	}
	return &m, data, nil
}

func cfgWriteLocal(p string, b []byte, mode uint32, absent bool) error {
	if p == cfgCronPath {
		if absent {
			cfgRun("crontab", "-r") // brak crontaba to nie błąd
			return nil
		}
		tmp, err := os.CreateTemp("", "nimbus-cron-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		tmp.Write(b)
		tmp.Close()
		if out, err := cfgRun("crontab", tmp.Name()); err != nil {
			return fmt.Errorf("crontab: %s", dockerCommandError(out, err))
		}
		return nil
	}
	osp := cfgFS(p)
	if absent {
		if err := os.Remove(osp); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	uid, gid, ok := fileOwner(osp)
	if !ok { // nowy plik: właściciel root, grupa katalogu (np. /etc/nut = root:nut)
		_, gid, ok = fileOwner(filepath.Dir(osp))
		uid = 0
	}
	if mode == 0 {
		mode = 0o644
	}
	if err := writeFileAtomicMode(osp, b, os.FileMode(mode)&0o777); err != nil {
		return err
	}
	if ok {
		_ = os.Lchown(osp, uid, gid)
	}
	return nil
}

type cfgSnapshot struct {
	f    cfgFile
	data []byte
}

func cfgSnapshotOf(files []cfgFile) []cfgSnapshot {
	var out []cfgSnapshot
	for _, f := range files {
		b, mode, ok := cfgReadLocal(f.Path)
		s := cfgFile{Cat: f.Cat, Path: f.Path, Mode: mode, Size: int64(len(b)), Absent: !ok}
		if ok {
			sum := sha256.Sum256(b)
			s.SHA256 = hex.EncodeToString(sum[:])
		}
		out = append(out, cfgSnapshot{s, b})
	}
	return out
}

// cfgApply zapisuje pliki wybranych kategorii. undo=true: najpierw kopia bieżących
// plików do cfgUndoFile. Zwraca wyniki per kategoria i czy panel trzeba zrestartować.
func cfgApply(m *cfgManifest, data map[string][]byte, cats []string, undo bool) ([]cfgResult, bool, error) {
	sel := map[string]bool{}
	for _, c := range cats {
		sel[c] = true
	}
	byCat := map[string][]cfgFile{}
	var all []cfgFile
	for _, f := range m.Files {
		if sel[f.Cat] {
			byCat[f.Cat] = append(byCat[f.Cat], f)
			all = append(all, f)
		}
	}
	before := cfgSnapshotOf(all)
	if undo {
		var es []cfgEntry
		for _, s := range before {
			es = append(es, cfgEntry{s.f, s.data})
		}
		host, _ := os.Hostname()
		arch, err := cfgBuildArchive(cfgManifest{Created: time.Now(), Hostname: host, Categories: cats}, es)
		if err != nil {
			return nil, false, fmt.Errorf("kopia bieżącej konfiguracji: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(cfgUndoFile), 0o755); err != nil {
			return nil, false, err
		}
		if err := writeFileAtomicMode(cfgUndoFile, arch, 0o600); err != nil {
			return nil, false, fmt.Errorf("kopia bieżącej konfiguracji: %v", err)
		}
	}
	prev := map[string]cfgSnapshot{}
	for _, s := range before {
		prev[s.f.Path] = s
	}
	restart := false
	var results []cfgResult
	for _, c := range cfgCategories {
		if !sel[c.ID] {
			continue
		}
		files := byCat[c.ID]
		r := cfgResult{ID: c.ID, Label: c.Label, Files: len(files), Status: "ok"}
		rollback := func() {
			for _, f := range files {
				s := prev[f.Path]
				_ = cfgWriteLocal(f.Path, s.data, s.f.Mode, s.f.Absent)
			}
		}
		var werr error
		for _, f := range files {
			if werr = cfgWriteLocal(f.Path, data[f.Path], f.Mode, f.Absent); werr != nil {
				werr = fmt.Errorf("%s: %v", f.Path, werr)
				break
			}
		}
		if werr == nil {
			for _, v := range c.Validate {
				if !cfgHave(v[0]) {
					continue
				}
				if out, err := cfgRun(v[0], v[1:]...); err != nil {
					werr = fmt.Errorf("%s odrzucił konfigurację: %s", v[0], lastLines(dockerCommandError(out, err), 3))
					break
				}
			}
		}
		if werr != nil {
			rollback()
			r.Status, r.Message = "error", werr.Error()+" — przywrócono poprzednie pliki"
			results = append(results, r)
			continue
		}
		var warn []string
		for _, s := range c.Services {
			if cfgServiceActive(s) {
				if out, err := cfgRun("systemctl", "restart", s); err != nil {
					warn = append(warn, s+": "+lastLines(dockerCommandError(out, err), 2))
				}
			}
		}
		if len(warn) > 0 {
			r.Message = "nie udało się uruchomić ponownie: " + strings.Join(warn, "; ")
		}
		restart = restart || (c.Panel && len(files) > 0)
		results = append(results, r)
	}
	return results, restart, nil
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, " ")
}

type cfgCatSummary struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Desc    string `json:"desc"`
	Files   int    `json:"files"`
	Size    int64  `json:"size,omitempty"`
	Changed int    `json:"changed"`
	New     int    `json:"new"`
	Removed int    `json:"removed"`
	Panel   bool   `json:"panel,omitempty"`
}

func cfgSummarize(m *cfgManifest, data map[string][]byte) []cfgCatSummary {
	sums := map[string]*cfgCatSummary{}
	var out []cfgCatSummary
	for _, c := range cfgCategories {
		for _, id := range m.Categories {
			if id == c.ID {
				out = append(out, cfgCatSummary{ID: c.ID, Label: c.Label, Desc: c.Desc, Panel: c.Panel})
			}
		}
	}
	for i := range out {
		sums[out[i].ID] = &out[i]
	}
	for _, f := range m.Files {
		s := sums[f.Cat]
		s.Files++
		cur, _, ok := cfgReadLocal(f.Path)
		switch {
		case f.Absent:
			if ok {
				s.Removed++
			}
		case !ok:
			s.New++
		case !bytes.Equal(cur, data[f.Path]):
			s.Changed++
		}
	}
	return out
}

func cfgUndoInfo() map[string]any {
	raw, err := os.ReadFile(cfgUndoFile)
	if err != nil {
		return nil
	}
	m, _, err := cfgParseArchive(raw, "")
	if err != nil {
		return nil
	}
	return map[string]any{"created": m.Created, "categories": m.Categories}
}

func cfgRespond(w http.ResponseWriter, results []cfgResult, restart bool) {
	if restart {
		go func() { time.Sleep(1500 * time.Millisecond); cfgRestartPanel() }()
	}
	jsonOK(w, map[string]any{"results": results, "panel_restart": restart})
}

// /api/config-backup[/export|/inspect|/apply|/undo]
func (s *Server) handleConfigBackup(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/config-backup"), "/")
	if action == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var cats []cfgCatSummary
		for _, c := range cfgCategories {
			es := cfgCollect(c)
			sum := cfgCatSummary{ID: c.ID, Label: c.Label, Desc: c.Desc, Files: len(es), Panel: c.Panel}
			for _, e := range es {
				sum.Size += e.Size
			}
			cats = append(cats, sum)
		}
		jsonOK(w, map[string]any{"categories": cats, "undo": cfgUndoInfo()})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch action {
	case "export":
		var req struct {
			Categories []string `json:"categories"`
			Password   string   `json:"password"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil || len(req.Categories) == 0 {
			jsonErr(w, "wybierz, co wyeksportować", http.StatusBadRequest)
			return
		}
		if req.Password != "" && len([]rune(req.Password)) < 8 {
			jsonErr(w, "hasło musi mieć co najmniej 8 znaków", http.StatusBadRequest)
			return
		}
		var entries []cfgEntry
		var cats []string
		for _, c := range cfgCategories {
			for _, id := range req.Categories {
				if id == c.ID {
					cats = append(cats, c.ID)
					entries = append(entries, cfgCollect(c)...)
				}
			}
		}
		if len(cats) != len(req.Categories) {
			jsonErr(w, "nieznana kategoria", http.StatusBadRequest)
			return
		}
		host, _ := os.Hostname()
		now := time.Now()
		arch, err := cfgBuildArchive(cfgManifest{Created: now, Hostname: host, Categories: cats}, entries)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		name := fmt.Sprintf("nimbus-konfiguracja-%s-%s.tar.gz", safeFileName(host), now.Format("2006-01-02"))
		if req.Password != "" {
			if arch, err = cfgEncrypt(arch, req.Password); err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			name += ".enc"
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(arch)
	case "inspect":
		r.Body = http.MaxBytesReader(w, r.Body, cfgMaxTotal+(16<<20))
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			jsonErr(w, "plik jest za duży albo uszkodzony", http.StatusBadRequest)
			return
		}
		defer r.MultipartForm.RemoveAll()
		f, _, err := r.FormFile("file")
		if err != nil {
			jsonErr(w, "wybierz plik", http.StatusBadRequest)
			return
		}
		raw, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			jsonErr(w, "nie udało się odczytać pliku", http.StatusBadRequest)
			return
		}
		m, data, err := cfgParseArchive(raw, r.FormValue("password"))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "need_password": errors.Is(err, errCfgNeedPass) || errors.Is(err, errCfgBadPassword)})
			return
		}
		idb := make([]byte, 8)
		rand.Read(idb)
		st := &cfgStage{ID: hex.EncodeToString(idb), M: m, Data: data, At: time.Now()}
		cfgMu.Lock()
		cfgStaged = st
		cfgMu.Unlock()
		jsonOK(w, map[string]any{"id": st.ID, "created": m.Created, "hostname": m.Hostname, "categories": cfgSummarize(m, data)})
	case "apply":
		var req struct {
			ID         string   `json:"id"`
			Categories []string `json:"categories"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil || len(req.Categories) == 0 {
			jsonErr(w, "wybierz, co zaimportować", http.StatusBadRequest)
			return
		}
		cfgMu.Lock()
		defer cfgMu.Unlock()
		st := cfgStaged
		if st == nil || st.ID != req.ID || time.Since(st.At) > time.Hour {
			jsonErr(w, "wczytaj plik ponownie", http.StatusConflict)
			return
		}
		for _, id := range req.Categories {
			ok := false
			for _, c := range st.M.Categories {
				ok = ok || c == id
			}
			if !ok {
				jsonErr(w, "tej kategorii nie ma w pliku: "+id, http.StatusBadRequest)
				return
			}
		}
		results, restart, err := cfgApply(st.M, st.Data, req.Categories, true)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		cfgStaged = nil
		cfgRespond(w, results, restart)
	case "undo":
		cfgMu.Lock()
		defer cfgMu.Unlock()
		raw, err := os.ReadFile(cfgUndoFile)
		if err != nil {
			jsonErr(w, "brak importu do cofnięcia", http.StatusNotFound)
			return
		}
		m, data, err := cfgParseArchive(raw, "")
		if err != nil {
			jsonErr(w, "kopia sprzed importu jest uszkodzona: "+err.Error(), http.StatusInternalServerError)
			return
		}
		results, restart, err := cfgApply(m, data, m.Categories, false)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		failed := false
		for _, r := range results {
			failed = failed || r.Status != "ok"
		}
		if !failed {
			os.Remove(cfgUndoFile)
		}
		cfgRespond(w, results, restart)
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}

func safeFileName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '-' || r == '_' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "nas"
	}
	return b.String()
}
