package api

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Dziennik zdarzeń panelu: kto, kiedy, skąd i co zmienił.
// Zapisywane są logowania oraz każde żądanie zmieniające (POST/PUT/PATCH/DELETE)
// zalogowanego użytkownika. Odczyty (GET) nie są zapisywane. Z treści żądania
// trafiają tylko wybrane, bezpieczne pola — nigdy hasła ani klucze.

type AuditEntry struct {
	Time     time.Time `json:"time"`
	User     string    `json:"user"`
	IP       string    `json:"ip"`
	Category string    `json:"category"`
	Action   string    `json:"action"`
	Object   string    `json:"object,omitempty"`
	Method   string    `json:"method,omitempty"`
	Path     string    `json:"path,omitempty"`
	OK       bool      `json:"ok"`
	Status   int       `json:"status,omitempty"`
	Error    string    `json:"error,omitempty"`
}

var (
	auditFile    = "/var/lib/nimbus/audit.jsonl"
	auditMaxSize = int64(4 << 20) // potem rotacja do .1 (razem ok. 8 MB, kilkadziesiąt tysięcy wpisów)
	auditNow     = time.Now
	auditMu      sync.Mutex
)

func auditWrite(e AuditEntry) {
	if e.Time.IsZero() {
		e.Time = auditNow()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	os.MkdirAll(filepath.Dir(auditFile), 0o750)
	if st, err := os.Stat(auditFile); err == nil && st.Size() > auditMaxSize {
		os.Rename(auditFile, auditFile+".1")
	}
	f, err := os.OpenFile(auditFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}

// Ścieżki, które mimo POST niczego nie zmieniają (podgląd, wyszukiwanie, skanowanie).
var auditSkip = []string{
	"/api/webmail/", "/api/files/list", "/api/files/preview", "/api/files/download", "/api/filesystems/",
	"/api/nfs/scan-", "/api/nfs/discover-", "/api/nfs/benchmark", "/api/nfs-server/test",
	"/api/packages/search", "/api/packages/show", "/api/routers/probe", "/api/proxy/preview",
	"/api/replication/test", "/api/config-backup/inspect", "/api/mail/dns-diag",
	"/api/storage/check-device", "/api/storage/disk-size", "/api/storage/device-layout", "/api/storage/fstab-check",
	"/api/storage/debug-devices", "/api/storage/smart-debug", "/api/kvm/vnc-proxy", "/api/kvm/novnc-diag",
	"/api/weekly-report/preview", "/api/media/proxy", "/api/media/discover", "/api/diagnostics/",
	"/api/ups/voltage-export", "/api/audit",
}

var auditKeep = []string{"/api/diagnostics/service-control"}

func auditSkipped(path string) bool {
	for _, p := range auditKeep {
		if strings.HasPrefix(path, p) {
			return false
		}
	}
	for _, p := range auditSkip {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

var auditAreas = map[string]string{
	"antivirus": "Antywirus", "clamav": "Antywirus", "backup": "Kopie zapasowe", "bays": "Kieszenie dysków",
	"config-backup": "Konfiguracja", "diagnostics": "Diagnostyka", "docker": "Kontenery", "encryption": "Szyfrowane foldery",
	"fans": "Sprzęt", "hardware": "Sprzęt", "ipmi": "Sprzęt", "temps": "Sprzęt", "files": "Pliki", "filesystems": "Pliki",
	"iscsi": "iSCSI", "kvm": "Wirtualizacja", "mail": "Poczta", "webmail": "Poczta", "maintenance": "Konserwacja dysków",
	"pool-disks": "Konserwacja dysków", "media": "Multimedia", "modules": "Moduły", "optional-apps": "Moduły",
	"network": "Sieć", "nfs": "NFS", "nfs-server": "NFS", "notifications": "Powiadomienia", "packages": "Pakiety",
	"power-saving": "Oszczędzanie energii", "proxy": "Proxy i certyfikaty", "quotas": "Limity miejsca",
	"remote-access": "Dostęp zdalny", "replication": "Replikacja ZFS", "routers": "Routery", "security": "Bezpieczeństwo",
	"services": "Usługi", "settings": "Ustawienia panelu", "share-links": "Linki do udostępniania", "startup": "Autostart",
	"storage": "Dyski i pule", "mounts": "Dyski i pule", "zfs": "ZFS", "sync": "Synchronizacja", "system": "System",
	"system-restart": "System", "system-shutdown": "System", "totp": "Logowanie", "ups": "UPS", "vpn": "VPN",
	"weekly-report": "Raport tygodniowy", "self-update": "Aktualizacja panelu", "panel-users": "Konta ograniczone", "space": "Co zajmuje miejsce", "monitor": "Monitor dostępności", "wol": "Wake-on-LAN", "dupes": "Duplikaty plików", "push": "Powiadomienia na telefon", "quick-actions": "Szybkie akcje", "ransomware": "Ochrona przed ransomware", "net-devices": "Urządzenia w sieci", "connections": "Połączenia", "traffic": "Ruch sieciowy", "logs": "Logi", "system-logs": "Logi", "servers": "Serwery", "quota": "Limity miejsca",
}

var auditPaths = map[string]string{
	"/api/system-restart": "Restart serwera", "/api/system-shutdown": "Wyłączenie serwera",
	"/api/system/update": "Aktualizacja systemu", "/api/system/schedule-shutdown": "Zaplanowanie wyłączenia",
	"/api/system/cancel-shutdown": "Anulowanie wyłączenia", "/api/system/users": "Użytkownicy systemu",
	"/api/system/groups": "Grupy systemu", "/api/storage/exec-command": "Polecenie systemowe",
	"/api/docker/exec": "Polecenie w kontenerze", "/api/files/upload": "Wysłanie pliku",
	"/api/config-backup/apply": "Wczytanie konfiguracji", "/api/config-backup/undo": "Cofnięcie wczytanej konfiguracji",
	"/api/config-backup/export": "Eksport konfiguracji", "/api/pool-disks/replace": "Wymiana dysku w puli",
	"/api/totp/setup": "Włączenie logowania dwuetapowego", "/api/totp/disable": "Wyłączenie logowania dwuetapowego",
	"/api/weekly-report/send": "Wysłanie raportu", "/api/notifications/fire": "Powiadomienie testowe",
	"/api/bays/locate": "Mruganie diodą dysku", "/api/bays/locate/stop": "Zatrzymanie mrugania diodą", "/api/bays/map": "Mapa kieszeni",
	"/api/space/scan": "Skan zajętości", "/api/files/search/rebuild": "Odświeżenie indeksu wyszukiwarki", "/api/space/cancel": "Przerwanie skanu zajętości",
	"/api/space/trash": "Przeniesienie do kosza", "/api/dupes/trash": "Duplikaty do kosza", "/api/quick-actions/run": "Szybka akcja", "/api/quick-actions/pin": "Zmiana kafelków szybkich akcji", "/api/ransomware/config": "Ustawienia ochrony przed ransomware", "/api/ransomware/unlock": "Odblokowanie po alarmie ransomware", "/api/ransomware/test": "Próbny alarm ransomware", "/api/push/subscribe": "Włączenie powiadomień na urządzeniu", "/api/push/unsubscribe": "Wyłączenie powiadomień na urządzeniu", "/api/dupes/scan": "Wyszukiwanie duplikatów", "/api/space/empty-trash": "Opróżnienie kosza", "/api/space/settings": "Zmiana ustawień skanu",
}

var auditVerbs = map[string]string{
	"install": "Instalacja", "delete": "Usunięcie", "remove": "Usunięcie", "create": "Utworzenie", "toggle": "Włączenie / wyłączenie",
	"update": "Aktualizacja", "mkdir": "Nowy folder", "rename": "Zmiana nazwy", "move": "Przeniesienie", "chmod": "Zmiana uprawnień",
	"mount": "Montowanie", "umount": "Odmontowanie", "unmount": "Odmontowanie", "format": "Formatowanie", "scan": "Skanowanie",
	"run": "Uruchomienie", "cancel": "Przerwanie", "restart": "Restart", "action": "Akcja", "command": "Polecenie",
	"lock": "Zablokowanie", "unlock": "Odblokowanie", "change": "Zmiana hasła", "replace": "Wymiana", "apply": "Zastosowanie",
	"undo": "Cofnięcie", "export": "Eksport", "send": "Wysłanie", "config": "Zmiana konfiguracji", "settings": "Zmiana ustawień",
	"service": "Sterowanie usługą", "service-control": "Sterowanie usługą", "autoremove": "Usunięcie zbędnych pakietów",
	"quarantine": "Kwarantanna", "realtime": "Ochrona w czasie rzeczywistym", "rules": "Reguły", "channels": "Kanały",
	"jobs": "Zadania", "sshkey": "Klucz SSH", "test": "Test", "freshclam": "Aktualizacja sygnatur", "snapshots": "Migawki",
	"scrub": "Scrub", "check": "Sprawdzenie", "wake": "Budzenie", "restore-test": "Test odtwarzania kopii", "restore-test-cancel": "Przerwanie testu odtwarzania", "auto": "Automatyzacja", "firewall": "Zapora", "dhcp": "DHCP", "dns": "DNS", "peers": "Klienci",
	"exports": "Eksporty", "routes": "Trasy", "certificates": "Certyfikaty", "simulate": "Symulacja", "isos": "Obrazy ISO",
	"iso-download": "Pobranie ISO", "template-deploy": "Wdrożenie szablonu", "compose": "Compose", "compose-file": "Plik compose",
	"networks": "Sieci", "workspace": "Projekt", "accounts": "Konta", "aliases": "Aliasy", "domains": "Domeny", "queue": "Kolejka",
	"repositories": "Repozytoria", "mark-manual": "Oznaczenie pakietu", "schedule-update": "Harmonogram aktualizacji",
	"cron-ddns": "DDNS", "panel-domain": "Domena panelu", "edit-fstab": "Edycja fstab", "save-fstab": "Zapis fstab",
	"create-raid": "Utworzenie RAID", "rescan": "Ponowne wykrycie dysków", "lvm": "LVM", "raid": "RAID", "smart": "Test SMART",
	"all-off": "Wyłączenie diod", "control": "Sterowanie", "ftp-sftp": "FTP / SFTP", "wireguard": "WireGuard", "openvpn": "OpenVPN",
	"ipsec": "IPsec", "slaves": "Klienci UPS", "selftests": "Autotest UPS", "libraries": "Biblioteki", "sync": "Synchronizacja",
	"profiles": "Profile", "vms": "Maszyny wirtualne", "dedup": "Porządkowanie", "models": "Modele", "role": "Rola",
	"deploy": "Wdrożenie", "start": "Uruchomienie", "stop": "Zatrzymanie", "pull": "Pobranie obrazu", "pause": "Wstrzymanie",
	"kill": "Wymuszone zatrzymanie", "up": "Uruchomienie", "down": "Zatrzymanie", "reboot": "Restart", "shutdown": "Wyłączenie",
}

var auditMethodVerb = map[string]string{"POST": "Zmiana", "PUT": "Zmiana", "PATCH": "Zmiana", "DELETE": "Usunięcie"}

// pola żądania, które pokazujemy w dzienniku (kolejność = priorytet)
var auditFields = []string{"name", "username", "user", "dataset", "pool", "share", "path", "paths", "src", "source", "dst",
	"destination", "target", "container", "service", "vm", "host", "domain", "package", "packages", "id", "title", "device",
	"disk", "old", "new", "action", "command", "cmd", "mode", "enabled", "email", "address", "ip", "port"}

func auditSecretKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range []string{"pass", "secret", "token", "key", "pin", "otp", "private", "cred", "cookie", "session", "code"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

func auditValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "tak"
		}
		return "nie"
	case []any:
		var parts []string
		for i, e := range x {
			if i == 3 {
				parts = append(parts, fmt.Sprintf("… (+%d)", len(x)-3))
				break
			}
			if s := auditValue(e); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func auditTrim(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// auditObject: krótki opis tego, czego dotyczy żądanie (z JSON-a i parametrów adresu).
func auditObject(body []byte, r *http.Request, rest string) string {
	var parts []string
	seen := map[string]bool{}
	add := func(k, v string) {
		v = strings.TrimSpace(v)
		if v == "" || seen[k] || auditSecretKey(k) || len(parts) >= 4 {
			return
		}
		seen[k] = true
		parts = append(parts, k+": "+auditTrim(v, 120))
	}
	var m map[string]any
	if len(body) > 0 && json.Unmarshal(body, &m) == nil {
		for _, k := range auditFields {
			if v, ok := m[k]; ok {
				add(k, auditValue(v))
			}
		}
	}
	q := r.URL.Query()
	for _, k := range auditFields {
		if v := q.Get(k); v != "" {
			add(k, v)
		}
	}
	if rest != "" && len(parts) == 0 {
		parts = append(parts, auditTrim(rest, 120))
	}
	return strings.Join(parts, " · ")
}

func auditDescribe(method, path string) (category, action, rest string) {
	p := strings.TrimSuffix(path, "/")
	segs := strings.Split(strings.TrimPrefix(p, "/api/"), "/")
	area := segs[0]
	category = auditAreas[area]
	if category == "" {
		category = area
	}
	if a, ok := auditPaths[p]; ok {
		return category, a, ""
	}
	// /api/<obszar>/<id>/<czynność> albo /api/<obszar>/<czynność>
	last := ""
	for i := len(segs) - 1; i >= 1; i-- {
		if _, ok := auditVerbs[segs[i]]; ok {
			last = segs[i]
			rest = strings.Join(append(append([]string{}, segs[1:i]...), segs[i+1:]...), "/")
			break
		}
	}
	if last == "" && len(segs) > 1 {
		rest = strings.Join(segs[1:], "/")
	}
	if last != "" {
		action = auditVerbs[last]
		if method == http.MethodDelete && action != "Usunięcie" {
			action = "Usunięcie: " + strings.ToLower(action)
		}
	} else {
		action = auditMethodVerb[method]
		if action == "" {
			action = method
		}
	}
	return category, action, rest
}

type auditRecorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (a *auditRecorder) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
	a.ResponseWriter.WriteHeader(code)
}

func (a *auditRecorder) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	if a.buf.Len() < 2048 {
		a.buf.Write(b[:min(len(b), 2048-a.buf.Len())])
	}
	return a.ResponseWriter.Write(b)
}

func (a *auditRecorder) Flush() {
	if f, ok := a.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (a *auditRecorder) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// auditWrap opakowuje handler zalogowanego użytkownika.
func auditWrap(user string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || auditSkipped(r.URL.Path) ||
			strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			next(w, r)
			return
		}
		var body []byte
		if strings.Contains(r.Header.Get("Content-Type"), "json") && r.Body != nil {
			body, _ = io.ReadAll(io.LimitReader(r.Body, 64<<10))
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		}
		rec := &auditRecorder{ResponseWriter: w}
		next(rec, r)
		cat, act, rest := auditDescribe(r.Method, r.URL.Path)
		e := AuditEntry{User: user, IP: requestIP(r), Category: cat, Action: act, Object: auditObject(body, r, rest),
			Method: r.Method, Path: r.URL.Path, Status: rec.status}
		if e.Status == 0 {
			e.Status = http.StatusOK
		}
		e.OK = e.Status < 400
		var resp struct {
			Error  string `json:"error"`
			Status string `json:"status"`
		}
		if json.Unmarshal(rec.buf.Bytes(), &resp) == nil && resp.Error != "" && (!e.OK || resp.Status == "error") {
			e.OK, e.Error = false, auditTrim(resp.Error, 300)
		} else if !e.OK {
			e.Error = auditTrim(rec.buf.String(), 300)
		}
		auditWrite(e)
	}
}

func auditLogin(r *http.Request, user, action string, ok bool, errMsg string) {
	auditWrite(AuditEntry{User: auditTrim(user, 64), IP: requestIP(r), Category: "Logowanie", Action: action, OK: ok, Error: errMsg})
}

// auditLoginGuard: wpisy o blokadach nałożonych po nieudanej próbie.
func auditLoginGuard(r *http.Request, user, ip string, res loginGuardResult) {
	if res.Banned {
		auditLogin(r, user, "Zablokowano logowanie z adresu "+lgKey(ip), false, "za dużo nieudanych prób — blokada na "+lgFmtDur(res.BanFor))
	}
	if res.AccountLocked {
		auditLogin(r, user, "Zablokowano konto dla nowych adresów", false, "za dużo nieudanych prób z różnych adresów")
	}
}

func auditRead() []AuditEntry {
	var all []AuditEntry
	auditMu.Lock()
	defer auditMu.Unlock()
	for _, p := range []string{auditFile + ".1", auditFile} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var e AuditEntry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				all = append(all, e)
			}
		}
		f.Close()
	}
	return all
}

func auditFilter(all []AuditEntry, q map[string]string, now time.Time) []AuditEntry {
	text := strings.ToLower(strings.TrimSpace(q["q"]))
	days, _ := strconv.Atoi(q["days"])
	var res []AuditEntry
	for i := len(all) - 1; i >= 0; i-- { // od najnowszych
		e := all[i]
		if days > 0 && now.Sub(e.Time) > time.Duration(days)*24*time.Hour {
			continue
		}
		if c := q["category"]; c != "" && e.Category != c {
			continue
		}
		if u := q["user"]; u != "" && e.User != u {
			continue
		}
		if q["result"] == "error" && e.OK || q["result"] == "ok" && !e.OK {
			continue
		}
		if text != "" && !strings.Contains(strings.ToLower(strings.Join([]string{e.User, e.IP, e.Category, e.Action, e.Object, e.Path, e.Error}, " ")), text) {
			continue
		}
		res = append(res, e)
	}
	return res
}

// GET /api/audit?q=&category=&user=&result=ok|error&days=&offset=&limit=  ·  GET /api/audit/export (CSV)
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	qv := r.URL.Query()
	q := map[string]string{}
	for _, k := range []string{"q", "category", "user", "result", "days"} {
		q[k] = qv.Get(k)
	}
	all := auditRead()
	list := auditFilter(all, q, auditNow())
	if strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/export") {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="nimbus-dziennik-%s.csv"`, auditNow().Format("2006-01-02")))
		w.Write([]byte("\xef\xbb\xbf")) // BOM — Excel poprawnie pokaże polskie znaki
		cw := csv.NewWriter(w)
		cw.Comma = ';'
		cw.Write([]string{"Czas", "Użytkownik", "Adres IP", "Obszar", "Czynność", "Czego dotyczy", "Wynik", "Błąd", "Żądanie"})
		for _, e := range list {
			res := "OK"
			if !e.OK {
				res = "błąd"
			}
			req := strings.TrimSpace(e.Method + " " + e.Path)
			cw.Write([]string{e.Time.Local().Format("2006-01-02 15:04:05"), e.User, e.IP, e.Category, e.Action, e.Object, res, e.Error, req})
		}
		cw.Flush()
		return
	}
	offset, _ := strconv.Atoi(qv.Get("offset"))
	limit, _ := strconv.Atoi(qv.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	total := len(list)
	page := []AuditEntry{}
	if offset < total {
		page = list[offset:min(total, offset+limit)]
	}
	cats, users := map[string]bool{}, map[string]bool{}
	for _, e := range all {
		cats[e.Category] = true
		if e.User != "" {
			users[e.User] = true
		}
	}
	keys := func(m map[string]bool) []string {
		r := []string{}
		for k := range m {
			r = append(r, k)
		}
		sort.Strings(r)
		return r
	}
	var oldest time.Time
	if len(all) > 0 {
		oldest = all[0].Time
	}
	jsonOK(w, map[string]any{"entries": page, "total": total, "categories": keys(cats), "users": keys(users), "oldest": oldest})
}
