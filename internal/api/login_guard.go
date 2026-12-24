package api

// Ochrona logowania do panelu przed zgadywaniem haseł.
//
//   - Adres IP: po N nieudanych próbach (hasło lub kod 2FA) w oknie czasu adres jest
//     blokowany. Kolejne blokady w ciągu 7 dni rosną: pierwsza (domyślnie 15 min), potem
//     co najmniej godzina, potem doba. IPv6 liczy się całą siecią /64 — jeden komputer ma
//     do dyspozycji miliardy adresów z tej puli.
//   - Konto: atak z wielu adresów naraz (botnet, po kilka prób z każdego) omija limit na IP.
//     Gdy na jedno konto przyjdzie za dużo błędów ze wszystkich adresów, konto zostaje
//     zablokowane — ale tylko dla adresów, z których nikt nigdy się na nie poprawnie nie
//     zalogował. Administrator z domu wchodzi dalej.
//   - Próba jest liczona jako nieudana, zanim PAM sprawdzi hasło; poprawne hasło zwalnia ją
//     z powrotem. Dzięki temu równoległe żądania nie przemkną przed zapisaniem błędu.
//   - Biała lista (sieć domowa, VPN) nigdy nie jest blokowana.
//   - Opcjonalnie blokada trafia też do zapory: własna tabela nftables „nimbus_guard” z
//     zestawami adresów. Nimbus nie dotyka żadnych innych reguł. Adresów z białej listy,
//     pętli zwrotnej i tych, z których ktoś się już poprawnie logował, nie wpisuje do
//     zapory (blokada panelu dla nich nadal działa) — pomyłka w haśle nie odetnie SSH.

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type LoginGuardConfig struct {
	MaxFails        int      `json:"max_fails"`         // nieudane próby z jednego adresu…
	WindowMin       int      `json:"window_min"`        // …w tym oknie (minuty)
	BanMin          int      `json:"ban_min"`           // pierwsza blokada; druga ≥ 1 h, trzecia i dalsze 24 h
	AccountMaxFails int      `json:"account_max_fails"` // błędy na jedno konto ze wszystkich adresów w ciągu godziny
	AccountLockMin  int      `json:"account_lock_min"`  // blokada konta dla nieznanych adresów
	Allowlist       []string `json:"allowlist"`         // adresy i sieci (CIDR), których nigdy nie blokujemy
	Firewall        bool     `json:"firewall"`          // blokuj też w nftables
	NotifyNewIP     bool     `json:"notify_new_ip"`     // powiadom o logowaniu z nowego adresu
}

func lgDefaultConfig() LoginGuardConfig {
	return LoginGuardConfig{MaxFails: 5, WindowMin: 15, BanMin: 15, AccountMaxFails: 20, AccountLockMin: 30, Allowlist: []string{}, NotifyNewIP: true}
}

type lgBan struct {
	Key      string    `json:"key"`             // adres IPv4 albo sieć IPv6 /64
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`           // zero = bez końca (ręczna blokada stała)
	Reason   string    `json:"reason"`
	User     string    `json:"user,omitempty"`  // ostatnio próbowany login
	Offenses int       `json:"offenses"`
	Manual   bool      `json:"manual,omitempty"`
}

func (b *lgBan) active(now time.Time) bool { return b.Until.IsZero() || now.Before(b.Until) }

type lgAttempt struct {
	Time   time.Time `json:"time"`
	IP     string    `json:"ip"`
	User   string    `json:"user"`
	Kind   string    `json:"kind"`   // hasło | 2FA
	Result string    `json:"result"` // błąd | odrzucona | blokada adresu | blokada konta
}

type lgState struct {
	Bans         map[string]*lgBan    `json:"bans"`
	AccountLocks map[string]time.Time `json:"account_locks"`
	Known        map[string][]string  `json:"known"` // konto → adresy z poprawnym logowaniem
	Recent       []lgAttempt          `json:"recent"`
}

const (
	lgOffenseMemory = 7 * 24 * time.Hour
	lgAccountWindow = time.Hour
	lgRecentMax     = 200
	lgKnownMax      = 20
	lgMapMax        = 10000
	lgNotifyPerHour = 6
	lgNftTable      = "nimbus_guard"
)

var (
	lgConfigFile = "/etc/nas-panel/login-guard.json"
	lgStateFile  = "/var/lib/nimbus/login-guard-state.json"
	lgNow        = time.Now
	lgNotify     = func(title, msg string) { dataProtectNotify(title, msg, "warn") }
	lgNftAvail   = func() bool { _, err := exec.LookPath("nft"); return err == nil && runtime.GOOS == "linux" }
	lgNftRun     = func(script string) error {
		cmd := exec.Command("nft", "-f", "-")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	lgMu       sync.Mutex
	lgLoaded   bool
	lgCfg      LoginGuardConfig
	lgSt       lgState
	lgFails    = map[string][]time.Time{} // klucz adresu → próby w oknie (w pamięci)
	lgAccFails = map[string][]time.Time{} // konto → próby w ostatniej godzinie
	lgNotes    []time.Time                // wysłane powiadomienia (limit na godzinę)
	lgDirty    bool
	lgFwErr    string
)

// ── Adres klienta ────────────────────────────────────────────────────────────

// requestIP: adres klienta. Nagłówkom pośrednika ufamy tylko, gdy połączenie przyszło
// z tej samej maszyny (np. nginx przed panelem). Bierzemy skrajnie prawy wpis
// X-Forwarded-For — dopisał go ostatni pośrednik; wcześniejsze klient może podrobić.
func requestIP(r *http.Request) string {
	ip := clientIP(r.RemoteAddr)
	if p := net.ParseIP(ip); p == nil || !p.IsLoopback() {
		return ip
	}
	if vals := r.Header.Values("X-Forwarded-For"); len(vals) > 0 {
		parts := strings.Split(vals[len(vals)-1], ",")
		if p := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); p != nil {
			return p.String()
		}
	}
	if p := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); p != nil {
		return p.String()
	}
	return ip
}

// requestHTTPS: czy przeglądarka rozmawia z panelem po HTTPS (bezpośrednio albo przez
// lokalny pośrednik), czyli czy ciasteczko sesji może mieć flagę Secure.
func requestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if p := net.ParseIP(clientIP(r.RemoteAddr)); p != nil && p.IsLoopback() {
		return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	}
	return false
}

// lgKey: IPv4 jako adres, IPv6 jako sieć /64.
func lgKey(ip string) string {
	p := net.ParseIP(strings.TrimSpace(ip))
	if p == nil {
		return strings.TrimSpace(ip)
	}
	if v4 := p.To4(); v4 != nil {
		return v4.String()
	}
	return (&net.IPNet{IP: p.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String()
}

func lgParseNets(list []string) []*net.IPNet {
	var nets []*net.IPNet
	for _, s := range list {
		s = strings.TrimSpace(s)
		if !strings.Contains(s, "/") {
			if p := net.ParseIP(s); p != nil {
				if p.To4() != nil {
					s += "/32"
				} else {
					s += "/128"
				}
			}
		}
		if _, n, err := net.ParseCIDR(s); err == nil {
			nets = append(nets, n)
		}
	}
	return nets
}

func lgAllowedLocked(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	for _, n := range lgParseNets(lgCfg.Allowlist) {
		if n.Contains(p) {
			return true
		}
	}
	return false
}

func lgKnownLocked(user, ip string) bool {
	for _, k := range lgSt.Known[user] {
		if k == ip {
			return true
		}
	}
	return false
}

func lgKnownAnyLocked(key string) bool {
	for _, ips := range lgSt.Known {
		for _, ip := range ips {
			if lgKey(ip) == key {
				return true
			}
		}
	}
	return false
}

// ── Konfiguracja i stan ──────────────────────────────────────────────────────

func lgLoadLocked() {
	if lgLoaded {
		return
	}
	lgLoaded = true
	lgCfg = lgDefaultConfig()
	if b, err := os.ReadFile(lgConfigFile); err == nil {
		json.Unmarshal(b, &lgCfg)
	}
	lgCfg = lgNormalize(lgCfg)
	lgSt = lgState{}
	if b, err := os.ReadFile(lgStateFile); err == nil {
		json.Unmarshal(b, &lgSt)
	}
	if lgSt.Bans == nil {
		lgSt.Bans = map[string]*lgBan{}
	}
	if lgSt.AccountLocks == nil {
		lgSt.AccountLocks = map[string]time.Time{}
	}
	if lgSt.Known == nil {
		lgSt.Known = map[string][]string{}
	}
}

func lgNormalize(c LoginGuardConfig) LoginGuardConfig {
	d := lgDefaultConfig()
	clamp := func(v, lo, hi, def int) int {
		if v == 0 {
			return def
		}
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	c.MaxFails = clamp(c.MaxFails, 3, 50, d.MaxFails)
	c.WindowMin = clamp(c.WindowMin, 1, 1440, d.WindowMin)
	c.BanMin = clamp(c.BanMin, 1, 1440, d.BanMin)
	c.AccountMaxFails = clamp(c.AccountMaxFails, 5, 1000, d.AccountMaxFails)
	c.AccountLockMin = clamp(c.AccountLockMin, 1, 1440, d.AccountLockMin)
	if c.Allowlist == nil {
		c.Allowlist = []string{}
	}
	return c
}

func lgSaveLocked() {
	lgPruneLocked(lgNow())
	if err := writeJSONFile(lgStateFile, lgSt, 0o600); err == nil {
		lgDirty = false
	}
}

func lgPruneLocked(now time.Time) {
	for k, b := range lgSt.Bans {
		if !b.active(now) && now.Sub(b.Until) > lgOffenseMemory {
			delete(lgSt.Bans, k)
		}
	}
	if len(lgSt.Bans) > lgMapMax { // masowy atak: zapominamy najpierw wygasłe
		for k, b := range lgSt.Bans {
			if !b.active(now) {
				delete(lgSt.Bans, k)
			}
		}
	}
	for u, t := range lgSt.AccountLocks {
		if !now.Before(t) {
			delete(lgSt.AccountLocks, u)
		}
	}
	if len(lgSt.Recent) > lgRecentMax {
		lgSt.Recent = append([]lgAttempt(nil), lgSt.Recent[len(lgSt.Recent)-lgRecentMax:]...)
	}
}

func lgWindow(list []time.Time, now time.Time, d time.Duration) []time.Time {
	kept := list[:0]
	for _, t := range list {
		if now.Sub(t) < d {
			kept = append(kept, t)
		}
	}
	return kept
}

func lgTrimMap(m map[string][]time.Time, now time.Time, d time.Duration) {
	if len(m) <= lgMapMax {
		return
	}
	for k, v := range m {
		if v = lgWindow(v, now, d); len(v) == 0 {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
}

func lgRecord(ip, user, kind, result string) {
	lgSt.Recent = append(lgSt.Recent, lgAttempt{Time: lgNow(), IP: ip, User: auditTrim(user, 64), Kind: kind, Result: result})
	if len(lgSt.Recent) > lgRecentMax*2 {
		lgSt.Recent = append([]lgAttempt(nil), lgSt.Recent[len(lgSt.Recent)-lgRecentMax:]...)
	}
	lgDirty = true
}

// lgNotifyLocked: powiadomienie z limitem — botnet nie zasypie skrzynki.
func lgNotifyLocked(title, msg string) {
	now := lgNow()
	lgNotes = lgWindow(lgNotes, now, time.Hour)
	if len(lgNotes) >= lgNotifyPerHour {
		return
	}
	lgNotes = append(lgNotes, now)
	go lgNotify(title, msg)
}

func lgFmtDur(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()+0.5))
	case d >= time.Hour:
		if m := int(d.Minutes()+0.5) % 60; m != 0 {
			return fmt.Sprintf("%d h %d min", int(d.Hours()), m)
		}
		return fmt.Sprintf("%d h", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%d min", int(d.Minutes()+0.5))
	}
	return "chwilę"
}

// ── Decyzje przy logowaniu ───────────────────────────────────────────────────

// loginGuardBegin: wywołać przed sprawdzeniem hasła albo kodu 2FA. Zwraca komunikat
// odmowy albo "". Gdy pozwala, od razu zapisuje próbę jako nieudaną (rezerwacja) —
// loginGuardRelease/loginGuardSuccess cofają ją po poprawnym haśle.
func loginGuardBegin(ip, user, kind string) string {
	lgMu.Lock()
	defer lgMu.Unlock()
	lgLoadLocked()
	now := lgNow()
	key := lgKey(ip)
	if lgAllowedLocked(ip) {
		return ""
	}
	if b := lgSt.Bans[key]; b != nil && b.active(now) {
		lgRecord(ip, user, kind, "odrzucona")
		if b.Until.IsZero() {
			return "Logowanie z tego adresu jest zablokowane przez administratora."
		}
		return "Zbyt wiele nieudanych prób logowania. Spróbuj ponownie za " + lgFmtDur(b.Until.Sub(now)) + "."
	}
	if t, ok := lgSt.AccountLocks[user]; ok && now.Before(t) && !lgKnownLocked(user, ip) {
		lgRecord(ip, user, kind, "odrzucona")
		return "To konto jest chwilowo zablokowane dla nowych adresów z powodu wielu nieudanych prób. Zaloguj się z sieci, z której zwykle się logujesz, albo spróbuj za " + lgFmtDur(t.Sub(now)) + "."
	}
	lgFails[key] = lgWindow(lgFails[key], now, time.Duration(lgCfg.WindowMin)*time.Minute)
	if len(lgFails[key]) >= lgCfg.MaxFails {
		// limit wyczerpany przez próby, które jeszcze trwają (równoległe żądania)
		return "Zbyt wiele prób logowania naraz. Spróbuj ponownie za chwilę."
	}
	lgFails[key] = append(lgFails[key], now)
	lgTrimMap(lgFails, now, time.Duration(lgCfg.WindowMin)*time.Minute)
	return ""
}

// loginGuardRelease: hasło było poprawne (czeka jeszcze 2FA albo konto nie ma dostępu
// do panelu) — cofa jedną rezerwację, nie zeruje wcześniejszych błędów.
func loginGuardRelease(ip string) {
	lgMu.Lock()
	defer lgMu.Unlock()
	key := lgKey(ip)
	if n := len(lgFails[key]); n > 0 {
		lgFails[key] = lgFails[key][:n-1]
	}
}

type loginGuardResult struct {
	Banned        bool
	BanFor        time.Duration
	AccountLocked bool
}

// loginGuardFail: hasło albo kod 2FA były złe. Rezerwacja zostaje jako błąd.
func loginGuardFail(ip, user, kind string) loginGuardResult {
	lgMu.Lock()
	defer lgMu.Unlock()
	lgLoadLocked()
	now := lgNow()
	key := lgKey(ip)
	var res loginGuardResult
	if lgAllowedLocked(ip) {
		lgRecord(ip, user, kind, "błąd")
		return res
	}
	result := "błąd"
	lgFails[key] = lgWindow(lgFails[key], now, time.Duration(lgCfg.WindowMin)*time.Minute)
	if len(lgFails[key]) >= lgCfg.MaxFails {
		offenses := 1
		if prev := lgSt.Bans[key]; prev != nil && now.Sub(prev.Since) < lgOffenseMemory {
			offenses = prev.Offenses + 1
		}
		dur := time.Duration(lgCfg.BanMin) * time.Minute
		if offenses == 2 && dur < time.Hour {
			dur = time.Hour
		} else if offenses >= 3 {
			dur = 24 * time.Hour
		}
		lgSt.Bans[key] = &lgBan{Key: key, Since: now, Until: now.Add(dur), Reason: "za dużo nieudanych prób logowania", User: auditTrim(user, 64), Offenses: offenses}
		delete(lgFails, key)
		res.Banned, res.BanFor, result = true, dur, "blokada adresu"
		lgNotifyLocked("Zablokowano logowanie do panelu",
			fmt.Sprintf("Za dużo nieudanych prób logowania z adresu %s (ostatnio jako „%s”). Blokada na %s (%d. w ciągu tygodnia).", key, auditTrim(user, 64), lgFmtDur(dur), offenses))
	}
	if user != "" {
		lgAccFails[user] = append(lgWindow(lgAccFails[user], now, lgAccountWindow), now)
		lgTrimMap(lgAccFails, now, lgAccountWindow)
		if t, locked := lgSt.AccountLocks[user]; (!locked || !now.Before(t)) && len(lgAccFails[user]) >= lgCfg.AccountMaxFails {
			lgSt.AccountLocks[user] = now.Add(time.Duration(lgCfg.AccountLockMin) * time.Minute)
			delete(lgAccFails, user)
			res.AccountLocked = true
			if result == "błąd" {
				result = "blokada konta"
			}
			lgNotifyLocked("Atak na konto „"+auditTrim(user, 64)+"”",
				fmt.Sprintf("W ciągu godziny przyszło %d nieudanych prób logowania na konto „%s” z różnych adresów. Na %d min logowanie na nie jest możliwe tylko z adresów, z których już się poprawnie logowano.", lgCfg.AccountMaxFails, auditTrim(user, 64), lgCfg.AccountLockMin))
		}
	}
	lgRecord(ip, user, kind, result)
	if res.Banned || res.AccountLocked {
		lgSaveLocked()
		if res.Banned {
			lgFirewallSyncLocked()
		}
	}
	return res
}

// loginGuardSuccess: pełne logowanie (z 2FA, jeśli włączone). Zeruje licznik adresu,
// zapamiętuje adres jako znany i — jeśli to nowy adres — wysyła powiadomienie.
func loginGuardSuccess(ip, user string) (newIP bool) {
	lgMu.Lock()
	defer lgMu.Unlock()
	lgLoadLocked()
	delete(lgFails, lgKey(ip))
	delete(lgAccFails, user)
	if lgKnownLocked(user, ip) {
		return false
	}
	prev := lgSt.Known[user]
	newIP = len(prev) > 0
	prev = append(prev, ip)
	if len(prev) > lgKnownMax {
		prev = prev[len(prev)-lgKnownMax:]
	}
	lgSt.Known[user] = prev
	if newIP && lgCfg.NotifyNewIP {
		lgNotifyLocked("Logowanie do panelu z nowego adresu",
			fmt.Sprintf("Konto „%s” zalogowało się z adresu %s, z którego wcześniej nie logowano się na to konto. Jeśli to nie Ty — zmień hasło i sprawdź System → Kto jest połączony.", auditTrim(user, 64), ip))
	}
	lgSaveLocked()
	return newIP
}

// ── Zapora (nftables) ────────────────────────────────────────────────────────

// lgFirewallScript: cała tabela odtwarzana atomowo jedną transakcją nft — nie zostają
// po niej stare wpisy, nie dublują się reguły, a inne tabele pozostają nietknięte.
func lgFirewallScriptLocked(now time.Time) string {
	var sb strings.Builder
	sb.WriteString("add table inet " + lgNftTable + "\ndelete table inet " + lgNftTable + "\n")
	if !lgCfg.Firewall {
		return sb.String()
	}
	var v4, v6 []string
	keys := make([]string, 0, len(lgSt.Bans))
	for k := range lgSt.Bans {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b := lgSt.Bans[k]
		if !b.active(now) || !lgFirewallEligibleLocked(k) {
			continue
		}
		el := k
		if !b.Until.IsZero() {
			sec := int(b.Until.Sub(now).Seconds())
			if sec < 1 {
				sec = 1
			}
			el += fmt.Sprintf(" timeout %ds", sec)
		}
		if strings.Contains(k, ":") {
			v6 = append(v6, el)
		} else {
			v4 = append(v4, el)
		}
	}
	sb.WriteString("table inet " + lgNftTable + " {\n")
	sb.WriteString("\tset banned4 {\n\t\ttype ipv4_addr\n\t\tflags interval, timeout\n")
	if len(v4) > 0 {
		sb.WriteString("\t\telements = { " + strings.Join(v4, ", ") + " }\n")
	}
	sb.WriteString("\t}\n\tset banned6 {\n\t\ttype ipv6_addr\n\t\tflags interval, timeout\n")
	if len(v6) > 0 {
		sb.WriteString("\t\telements = { " + strings.Join(v6, ", ") + " }\n")
	}
	sb.WriteString("\t}\n\tchain input {\n\t\ttype filter hook input priority -5; policy accept;\n")
	sb.WriteString("\t\tip saddr @banned4 drop\n\t\tip6 saddr @banned6 drop\n\t}\n}\n")
	return sb.String()
}

// lgFirewallEligibleLocked: czy blokadę danego klucza wolno wpisać do zapory.
func lgFirewallEligibleLocked(key string) bool {
	ip := key
	if i := strings.Index(ip, "/"); i >= 0 {
		ip = ip[:i]
	}
	p := net.ParseIP(ip)
	if p == nil || p.IsLoopback() || p.IsUnspecified() {
		return false
	}
	for _, n := range lgParseNets(lgCfg.Allowlist) {
		if n.Contains(p) {
			return false
		}
	}
	return !lgKnownAnyLocked(key)
}

func lgFirewallSyncLocked() {
	if !lgCfg.Firewall && lgFwErr == "" {
		return
	}
	if !lgNftAvail() {
		if lgCfg.Firewall {
			lgFwErr = "Brak programu nft — blokady działają tylko w panelu."
		}
		return
	}
	if err := lgNftRun(lgFirewallScriptLocked(lgNow())); err != nil {
		lgFwErr = "nftables: " + auditTrim(err.Error(), 300)
		return
	}
	lgFwErr = ""
}

// startLoginGuard: wczytuje stan, odtwarza blokady w zaporze po restarcie i co minutę
// zapisuje ostatnie próby.
func startLoginGuard() {
	lgMu.Lock()
	lgLoadLocked()
	if lgCfg.Firewall {
		lgFirewallSyncLocked()
	}
	lgMu.Unlock()
	go func() {
		for range time.Tick(time.Minute) {
			lgMu.Lock()
			if lgDirty {
				lgSaveLocked()
			}
			lgMu.Unlock()
		}
	}()
}

// ── API ──────────────────────────────────────────────────────────────────────

type lgBanView struct {
	lgBan
	Firewall bool `json:"firewall"`
}

type lgLockView struct {
	User  string    `json:"user"`
	Until time.Time `json:"until"`
}

func (s *Server) handleLoginGuard(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		lgMu.Lock()
		lgLoadLocked()
		now := lgNow()
		bans := []lgBanView{}
		for k, b := range lgSt.Bans {
			if b.active(now) {
				bans = append(bans, lgBanView{lgBan: *b, Firewall: lgCfg.Firewall && lgFwErr == "" && lgFirewallEligibleLocked(k)})
			}
		}
		sort.Slice(bans, func(i, j int) bool { return bans[i].Since.After(bans[j].Since) })
		locks := []lgLockView{}
		for u, t := range lgSt.AccountLocks {
			if now.Before(t) {
				locks = append(locks, lgLockView{u, t})
			}
		}
		sort.Slice(locks, func(i, j int) bool { return locks[i].User < locks[j].User })
		recent := []lgAttempt{}
		failed24 := 0
		for i := len(lgSt.Recent) - 1; i >= 0; i-- {
			a := lgSt.Recent[i]
			if a.Result != "odrzucona" && now.Sub(a.Time) < 24*time.Hour {
				failed24++
			}
			if len(recent) < 100 {
				recent = append(recent, a)
			}
		}
		cfg := lgCfg
		fwErr := lgFwErr
		lgMu.Unlock()
		jsonOK(w, map[string]any{
			"config": cfg, "bans": bans, "account_locks": locks, "recent": recent,
			"failed_24h": failed24, "your_ip": requestIP(r),
			"firewall": map[string]any{"available": lgNftAvail(), "error": fwErr, "table": "inet " + lgNftTable},
		})
	case http.MethodPost:
		var c LoginGuardConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&c); err != nil {
			jsonErr(w, "Nieprawidłowe dane.", http.StatusBadRequest)
			return
		}
		if len(c.Allowlist) > 100 {
			jsonErr(w, "Biała lista może mieć najwyżej 100 wpisów.", http.StatusBadRequest)
			return
		}
		clean := []string{}
		for _, a := range c.Allowlist {
			if a = strings.TrimSpace(a); a == "" {
				continue
			}
			if len(lgParseNets([]string{a})) == 0 {
				jsonErr(w, "Nieprawidłowy adres lub sieć na białej liście: "+auditTrim(a, 60), http.StatusBadRequest)
				return
			}
			clean = append(clean, a)
		}
		c.Allowlist = clean
		c = lgNormalize(c)
		if c.Firewall && !lgNftAvail() {
			jsonErr(w, "Brak programu nft (pakiet nftables). Zainstaluj go w sekcji poniżej albo wyłącz blokadę w zaporze.", http.StatusBadRequest)
			return
		}
		if err := writeJSONFile(lgConfigFile, c, 0o600); err != nil {
			jsonErr(w, "Nie udało się zapisać ustawień: "+err.Error(), http.StatusInternalServerError)
			return
		}
		lgMu.Lock()
		lgLoadLocked()
		wasFw := lgCfg.Firewall
		lgCfg = c
		if c.Firewall || wasFw {
			if !c.Firewall {
				lgFwErr = "" // wyłączenie: usuń tabelę
				if lgNftAvail() {
					if err := lgNftRun(lgFirewallScriptLocked(lgNow())); err != nil {
						lgFwErr = "nftables: " + auditTrim(err.Error(), 300)
					}
				}
			} else {
				lgFirewallSyncLocked()
			}
		}
		fwErr := lgFwErr
		lgMu.Unlock()
		if fwErr != "" {
			jsonOK(w, map[string]any{"ok": true, "warning": fwErr})
			return
		}
		jsonOK(w, map[string]any{"ok": true})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLoginGuardUnban(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Key  string `json:"key"`
		User string `json:"user"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || (req.Key == "" && req.User == "") {
		jsonErr(w, "Podaj adres albo konto do odblokowania.", http.StatusBadRequest)
		return
	}
	lgMu.Lock()
	defer lgMu.Unlock()
	lgLoadLocked()
	if req.User != "" {
		if _, ok := lgSt.AccountLocks[req.User]; !ok {
			jsonErr(w, "To konto nie jest zablokowane.", http.StatusNotFound)
			return
		}
		delete(lgSt.AccountLocks, req.User)
		delete(lgAccFails, req.User)
	}
	if req.Key != "" {
		b, ok := lgSt.Bans[req.Key]
		if !ok || !b.active(lgNow()) {
			jsonErr(w, "Ten adres nie jest zablokowany.", http.StatusNotFound)
			return
		}
		// Zostaje wpis wygasły „teraz” — licznik powtórek działa dalej, chyba że
		// blokada była ręczna (wtedy zapominamy ją całkiem).
		if b.Manual {
			delete(lgSt.Bans, req.Key)
		} else {
			b.Until = lgNow()
		}
		delete(lgFails, req.Key)
	}
	lgSaveLocked()
	lgFirewallSyncLocked()
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleLoginGuardBan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		IP      string `json:"ip"`
		Minutes int    `json:"minutes"` // 0 = bez końca
		Reason  string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		jsonErr(w, "Nieprawidłowe dane.", http.StatusBadRequest)
		return
	}
	p := net.ParseIP(strings.TrimSpace(req.IP))
	if p == nil {
		jsonErr(w, "Podaj poprawny adres IPv4 lub IPv6.", http.StatusBadRequest)
		return
	}
	if p.IsLoopback() || p.IsUnspecified() {
		jsonErr(w, "Nie można zablokować adresu lokalnego.", http.StatusBadRequest)
		return
	}
	if req.Minutes < 0 || req.Minutes > 525600 {
		jsonErr(w, "Czas blokady: od 1 minuty do roku albo 0 (bez końca).", http.StatusBadRequest)
		return
	}
	key := lgKey(p.String())
	if lgKey(requestIP(r)) == key {
		jsonErr(w, "To Twój obecny adres — blokada odcięłaby Cię od panelu.", http.StatusBadRequest)
		return
	}
	lgMu.Lock()
	defer lgMu.Unlock()
	lgLoadLocked()
	if lgAllowedLocked(p.String()) {
		jsonErr(w, "Adres jest na białej liście. Najpierw usuń go z listy.", http.StatusBadRequest)
		return
	}
	now := lgNow()
	b := &lgBan{Key: key, Since: now, Manual: true, Reason: strings.TrimSpace(auditTrim(req.Reason, 120))}
	if b.Reason == "" {
		b.Reason = "zablokowany ręcznie"
	}
	if req.Minutes > 0 {
		b.Until = now.Add(time.Duration(req.Minutes) * time.Minute)
	}
	if prev := lgSt.Bans[key]; prev != nil {
		b.Offenses = prev.Offenses
	}
	lgSt.Bans[key] = b
	lgSaveLocked()
	lgFirewallSyncLocked()
	jsonOK(w, map[string]any{"ok": true, "key": key, "warning": lgFwErr})
}

// ── Nagłówki bezpieczeństwa panelu ───────────────────────────────────────────

// panelSecurityHeaders: nagłówki dla wszystkiego, co serwuje panel (nie dla tras
// reverse proxy — te idą do aplikacji). Handler może je nadpisać (np. linki z DENY).
func panelSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func sessionCookie(r *http.Request, token string) *http.Cookie {
	return &http.Cookie{
		Name:     "nimbus_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   requestHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((24 * time.Hour).Seconds()),
	}
}
