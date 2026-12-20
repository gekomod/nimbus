package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Monitor dostępności: panel co 1–60 minut sprawdza wskazane strony (HTTP/HTTPS), porty TCP
// i urządzenia (ping). Po N kolejnych błędach uznaje usługę za niedostępną i wysyła
// powiadomienie; po powrocie — drugie, z czasem przerwy. Z godzinowych podsumowań liczy
// dostępność z 24 h / 7 / 30 dni, pamięta przerwy, pilnuje ważności certyfikatów HTTPS.

type MonCheck struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`   // http | tcp | ping
	Target    string `json:"target"` // http: adres URL; tcp/ping: nazwa hosta albo IP
	Port      int    `json:"port,omitempty"`
	Interval  int    `json:"interval"`  // minuty: 1 | 5 | 15 | 60
	Threshold int    `json:"threshold"` // ile kolejnych błędów = awaria
	Keyword   string `json:"keyword,omitempty"`
	Insecure  bool   `json:"insecure,omitempty"` // nie sprawdzaj certyfikatu (domowe, samopodpisane)
	Enabled   bool   `json:"enabled"`
	Notify    bool   `json:"notify"`
}

type monHour struct {
	T    int64 `json:"t"` // początek godziny (unix)
	OK   int   `json:"ok"`
	Fail int   `json:"fail"`
	Ms   int64 `json:"ms"` // suma czasów odpowiedzi udanych prób
}

type monIncident struct {
	Start  time.Time  `json:"start"`
	End    *time.Time `json:"end,omitempty"`
	Reason string     `json:"reason"`
}

type MonState struct {
	Status     string        `json:"status"` // up | down | unknown
	Since      time.Time     `json:"since"`
	LastCheck  time.Time     `json:"last_check"`
	LastMs     int64         `json:"last_ms"`
	LastErr    string        `json:"last_err,omitempty"`
	Fails      int           `json:"fails"`
	FailSince  time.Time     `json:"fail_since,omitempty"`
	CertDays   *int          `json:"cert_days,omitempty"`
	CertWarned time.Time     `json:"cert_warned,omitempty"`
	Hours      []monHour     `json:"hours"`
	Incidents  []monIncident `json:"incidents"`
}

type monResult struct {
	OK       bool
	Ms       int64
	Err      string
	CertDays *int
}

var (
	monConfigFile = "/etc/nas-panel/monitor.json"
	monStateFile  = "/var/lib/nimbus/monitor-state.json"
	monNow        = time.Now
	monMu         sync.Mutex
	monInflight   = map[string]bool{}
	monStates     map[string]*MonState // w pamięci; zapis po każdej próbie
	monSlots      = make(chan struct{}, 8)
	monNotify     = func(title, msg, sev string) { dataProtectNotify(title, msg, sev) }
	monProbe      = monProbeReal
	monPingRun    = func(ctx context.Context, host string) (string, error) {
		out, err := exec.CommandContext(ctx, "ping", "-c", "1", "-W", "3", "-n", host).CombinedOutput()
		return string(out), err
	}

	monNameRE = regexp.MustCompile(`^[\p{L}0-9 _.()/:+&-]{1,60}$`)
	monHostRE = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9.-]{0,252}|\[?[0-9A-Fa-f:.]+\]?)$`) // bez „-” na początku (opcje ping)
	monPingMs = regexp.MustCompile(`time[=<]([0-9.]+) ?ms`)
)

const (
	monKeepHours     = 31 * 24
	monKeepIncidents = 50
	monMaxChecks     = 60
)

// ── Konfiguracja i stan ──────────────────────────────────────────────────────

func readMonChecks() []MonCheck {
	var c struct {
		Checks []MonCheck `json:"checks"`
	}
	if b, err := os.ReadFile(monConfigFile); err == nil {
		json.Unmarshal(b, &c)
	}
	if c.Checks == nil {
		c.Checks = []MonCheck{}
	}
	return c.Checks
}

func writeMonChecks(cs []MonCheck) error {
	return writeJSONFile(monConfigFile, map[string]any{"checks": cs}, 0o640)
}

// monLoad: stan w pamięci (wczytany raz z pliku). Wołać pod monMu.
func monLoad() map[string]*MonState {
	if monStates != nil {
		return monStates
	}
	monStates = map[string]*MonState{}
	if b, err := os.ReadFile(monStateFile); err == nil {
		json.Unmarshal(b, &monStates)
	}
	return monStates
}

func monSave() {
	b, _ := json.Marshal(monStates)
	os.MkdirAll(filepath.Dir(monStateFile), 0o750)
	writeFileAtomicMode(monStateFile, b, 0o640)
}

func validateMonCheck(c *MonCheck) error {
	c.Name, c.Target, c.Keyword = strings.TrimSpace(c.Name), strings.TrimSpace(c.Target), strings.TrimSpace(c.Keyword)
	if !monNameRE.MatchString(c.Name) {
		return errors.New("nazwa: do 60 znaków (litery, cyfry, spacje i . _ - ( ) / : + &)")
	}
	switch c.Type {
	case "http":
		u, err := url.Parse(c.Target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || !monHostRE.MatchString(u.Hostname()) {
			return errors.New("adres strony: pełny, np. http://192.168.1.10:8096 albo https://nextcloud.example.pl")
		}
		if len([]rune(c.Keyword)) > 100 {
			return errors.New("szukany tekst: do 100 znaków")
		}
		c.Port = 0
	case "tcp", "ping":
		c.Target = strings.Trim(c.Target, "[]")
		if !monHostRE.MatchString(c.Target) {
			return errors.New("adres: nazwa hosta albo IP, np. 192.168.1.1")
		}
		if c.Type == "tcp" && (c.Port < 1 || c.Port > 65535) {
			return errors.New("port: od 1 do 65535")
		}
		if c.Type == "ping" {
			c.Port = 0
		}
		c.Keyword, c.Insecure = "", false
	default:
		return errors.New("wybierz, co sprawdzać: stronę, port albo ping")
	}
	switch c.Interval {
	case 1, 5, 15, 60:
	default:
		return errors.New("sprawdzanie: co 1, 5, 15 albo 60 minut")
	}
	if c.Threshold < 1 || c.Threshold > 10 {
		return errors.New("alarm po: od 1 do 10 kolejnych błędach")
	}
	return nil
}

// ── Sprawdzanie ──────────────────────────────────────────────────────────────

func monProbeReal(ctx context.Context, c MonCheck) monResult {
	start := time.Now()
	ms := func() int64 { return time.Since(start).Milliseconds() }
	switch c.Type {
	case "http":
		tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: c.Insecure}, DisableKeepAlives: true, Proxy: nil}
		cl := &http.Client{Transport: tr, Timeout: 15 * time.Second}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Target, nil)
		if err != nil {
			return monResult{Err: err.Error()}
		}
		req.Header.Set("User-Agent", "Nimbus-monitor/1.0")
		resp, err := cl.Do(req)
		if err != nil {
			return monResult{Err: monShortErr(err)}
		}
		defer resp.Body.Close()
		r := monResult{Ms: ms()}
		if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
			d := int(time.Until(resp.TLS.PeerCertificates[0].NotAfter).Hours() / 24)
			r.CertDays = &d
		}
		if resp.StatusCode >= 400 {
			r.Err = fmt.Sprintf("odpowiedź HTTP %d", resp.StatusCode)
			return r
		}
		if c.Keyword != "" {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			if !strings.Contains(string(body), c.Keyword) {
				r.Err = "strona odpowiada, ale nie ma na niej tekstu „" + c.Keyword + "”"
				return r
			}
		}
		r.OK = true
		return r
	case "tcp":
		d := net.Dialer{Timeout: 8 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(c.Target, strconv.Itoa(c.Port)))
		if err != nil {
			return monResult{Err: monShortErr(err)}
		}
		conn.Close()
		return monResult{OK: true, Ms: ms()}
	case "ping":
		out, err := monPingRun(ctx, c.Target)
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return monResult{Err: "brak programu ping w systemie — użyj sprawdzania portu"}
			}
			if strings.Contains(out, "unknown host") || strings.Contains(out, "Name or service not known") {
				return monResult{Err: "nieznana nazwa hosta"}
			}
			return monResult{Err: "brak odpowiedzi na ping"}
		}
		r := monResult{OK: true, Ms: ms()}
		if m := monPingMs.FindStringSubmatch(out); m != nil {
			if f, err := strconv.ParseFloat(m[1], 64); err == nil {
				r.Ms = int64(f + 0.5)
			}
		}
		return r
	}
	return monResult{Err: "nieznany rodzaj"}
}

// monShortErr: zrozumiały opis zamiast długiego błędu Go.
func monShortErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "connection refused") || strings.Contains(s, "actively refused"):
		return "połączenie odrzucone — usługa nie działa albo port jest zamknięty"
	case strings.Contains(s, "no such host"):
		return "nieznana nazwa hosta"
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline exceeded"):
		return "brak odpowiedzi (przekroczony czas)"
	case strings.Contains(s, "no route to host") || strings.Contains(s, "host is unreachable"):
		return "host nieosiągalny"
	case strings.Contains(s, "certificate"):
		return "nieprawidłowy certyfikat HTTPS (dla domowego, samopodpisanego zaznacz „nie sprawdzaj certyfikatu”)"
	}
	if i := strings.LastIndex(s, ": "); i >= 0 && i < len(s)-2 {
		return s[i+2:]
	}
	return s
}

// monApply zapisuje wynik próby i zwraca powiadomienie do wysłania (puste = brak).
func monApply(c MonCheck, st *MonState, r monResult, now time.Time) (title, msg, sev string) {
	st.LastCheck, st.LastMs, st.LastErr = now, r.Ms, r.Err
	if r.CertDays != nil {
		st.CertDays = r.CertDays
	}
	h := now.Truncate(time.Hour).Unix()
	if n := len(st.Hours); n == 0 || st.Hours[n-1].T != h {
		st.Hours = append(st.Hours, monHour{T: h})
		if len(st.Hours) > monKeepHours {
			st.Hours = st.Hours[len(st.Hours)-monKeepHours:]
		}
	}
	cur := &st.Hours[len(st.Hours)-1]
	if r.OK {
		cur.OK++
		cur.Ms += r.Ms
		prevDown := st.Status == "down"
		if st.Status != "up" {
			st.Status, st.Since = "up", now
		}
		st.Fails, st.FailSince = 0, time.Time{}
		if prevDown {
			if n := len(st.Incidents); n > 0 && st.Incidents[n-1].End == nil {
				end := now
				st.Incidents[n-1].End = &end
				title, msg, sev = "Znów działa: "+c.Name, fmt.Sprintf("%s odpowiada ponownie. Przerwa trwała %s.", monTargetText(c), plDuration(now.Sub(st.Incidents[n-1].Start))), "info"
			}
		}
		// certyfikat HTTPS: ostrzeżenie co tydzień, gdy zostało ≤ 14 dni
		if r.CertDays != nil && *r.CertDays <= 14 && now.Sub(st.CertWarned) > 7*24*time.Hour && title == "" {
			st.CertWarned = now
			title, sev = "Kończy się certyfikat: "+c.Name, "warn"
			msg = fmt.Sprintf("Certyfikat HTTPS %s wygasa za %d dni.", c.Target, *r.CertDays)
			if *r.CertDays < 0 {
				msg = fmt.Sprintf("Certyfikat HTTPS %s wygasł %d dni temu.", c.Target, -*r.CertDays)
			}
		}
		return
	}
	cur.Fail++
	if st.Fails == 0 {
		st.FailSince = now
	}
	st.Fails++
	if st.Status == "unknown" || st.Status == "" {
		st.Status, st.Since = "unknown", now
	}
	if st.Fails >= c.Threshold && st.Status != "down" {
		st.Status, st.Since = "down", st.FailSince
		st.Incidents = append(st.Incidents, monIncident{Start: st.FailSince, Reason: r.Err})
		if len(st.Incidents) > monKeepIncidents {
			st.Incidents = st.Incidents[len(st.Incidents)-monKeepIncidents:]
		}
		title, msg, sev = "Nie odpowiada: "+c.Name, monTargetText(c)+" — "+r.Err, "crit"
	}
	return
}

func monTargetText(c MonCheck) string {
	switch c.Type {
	case "tcp":
		return net.JoinHostPort(c.Target, strconv.Itoa(c.Port))
	}
	return c.Target
}

// monRunOne: jedna próba w tle (albo od razu — „Sprawdź teraz”).
func monRunOne(c MonCheck) *MonState {
	monSlots <- struct{}{}
	defer func() { <-monSlots }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	r := monProbe(ctx, c)
	cancel()
	monMu.Lock()
	st := monLoad()[c.ID]
	if st == nil {
		st = &MonState{Status: "unknown", Since: monNow()}
		monLoad()[c.ID] = st
	}
	title, msg, sev := monApply(c, st, r, monNow())
	snap := monClone(st)
	monSave()
	delete(monInflight, c.ID)
	monMu.Unlock()
	if title != "" && c.Notify {
		monNotify(title, msg, sev)
	}
	return snap
}

// monClone: niezależna kopia (kolejna próba może zmieniać oryginał w trakcie wysyłania JSON).
func monClone(st *MonState) *MonState {
	c := *st
	c.Hours = append([]monHour(nil), st.Hours...)
	c.Incidents = make([]monIncident, len(st.Incidents))
	for i, x := range st.Incidents {
		c.Incidents[i] = x
		if x.End != nil {
			e := *x.End
			c.Incidents[i].End = &e
		}
	}
	if st.CertDays != nil {
		d := *st.CertDays
		c.CertDays = &d
	}
	return &c
}

// monitorTick (co minutę): uruchamia w tle próby, którym minął interwał.
func monitorTick() {
	now := monNow()
	checks := readMonChecks()
	monMu.Lock()
	states := monLoad()
	due := []MonCheck{}
	for _, c := range checks {
		if !c.Enabled || monInflight[c.ID] {
			continue
		}
		st := states[c.ID]
		if st != nil && now.Sub(st.LastCheck) < time.Duration(c.Interval)*time.Minute-10*time.Second {
			continue
		}
		monInflight[c.ID] = true
		due = append(due, c)
	}
	monMu.Unlock()
	for _, c := range due {
		go monRunOne(c)
	}
}

// ── Podsumowania ─────────────────────────────────────────────────────────────

type monUptime struct {
	Pct   *float64 `json:"pct"` // nil = brak danych
	AvgMs int64    `json:"avg_ms"`
}

func monUptimeFor(st *MonState, since time.Time) monUptime {
	var ok, fail int
	var ms int64
	for _, h := range st.Hours {
		if h.T+3600 <= since.Unix() {
			continue
		}
		ok += h.OK
		fail += h.Fail
		ms += h.Ms
	}
	u := monUptime{}
	if ok+fail > 0 {
		p := float64(ok) / float64(ok+fail) * 100
		u.Pct = &p
	}
	if ok > 0 {
		u.AvgMs = ms / int64(ok)
	}
	return u
}

// monGateway: domyślna brama (router) z /proc/net/route.
var monGateway = func() string {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(l)
		if len(f) > 2 && f[1] == "00000000" {
			if v, err := strconv.ParseUint(f[2], 16, 32); err == nil && v != 0 {
				return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)).String()
			}
		}
	}
	return ""
}

// ── HTTP ─────────────────────────────────────────────────────────────────────

// GET  /api/monitor                          sprawdzenia, stan, dostępność, propozycje
// POST /api/monitor                          zapis sprawdzenia (nowe albo zmiana)
// POST /api/monitor/<id>/check               sprawdź teraz
// POST /api/monitor/<id>/delete              usuń
func (s *Server) handleMonitor(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/monitor"), "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			monGet(w)
		case http.MethodPost:
			monSaveCheck(w, r)
		default:
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	var c MonCheck
	found := false
	checks := readMonChecks()
	for _, x := range checks {
		if x.ID == id {
			c, found = x, true
		}
	}
	if !found {
		jsonErr(w, "nie ma takiego sprawdzenia", http.StatusNotFound)
		return
	}
	switch action {
	case "check":
		monMu.Lock()
		busy := monInflight[id]
		monInflight[id] = true
		monMu.Unlock()
		if busy {
			jsonErr(w, "sprawdzanie już trwa", http.StatusConflict)
			return
		}
		jsonOK(w, map[string]any{"state": monRunOne(c)})
	case "delete":
		kept := []MonCheck{}
		for _, x := range checks {
			if x.ID != id {
				kept = append(kept, x)
			}
		}
		if err := writeMonChecks(kept); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		monMu.Lock()
		delete(monLoad(), id)
		monSave()
		monMu.Unlock()
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}

func monGet(w http.ResponseWriter) {
	now := monNow()
	checks := readMonChecks()
	type view struct {
		MonState
		Up24 monUptime `json:"up_24h"`
		Up7  monUptime `json:"up_7d"`
		Up30 monUptime `json:"up_30d"`
	}
	out := map[string]view{}
	monMu.Lock()
	for _, c := range checks {
		st := monLoad()[c.ID]
		if st == nil {
			continue
		}
		v := view{MonState: *monClone(st), Up24: monUptimeFor(st, now.Add(-24*time.Hour)), Up7: monUptimeFor(st, now.Add(-7*24*time.Hour)), Up30: monUptimeFor(st, now.Add(-30*24*time.Hour))}
		// do przeglądarki tylko ostatnie 48 godzin podsumowań (pasek) i 20 przerw
		if n := len(v.Hours); n > 48 {
			v.Hours = v.Hours[n-48:]
		}
		if n := len(v.Incidents); n > 20 {
			v.Incidents = v.Incidents[n-20:]
		}
		out[c.ID] = v
	}
	monMu.Unlock()
	sugg := []MonCheck{}
	if gw := monGateway(); gw != "" {
		sugg = append(sugg, MonCheck{Name: "Router (brama " + gw + ")", Type: "ping", Target: gw, Interval: 1, Threshold: 3, Enabled: true, Notify: true})
	}
	sugg = append(sugg, MonCheck{Name: "Internet", Type: "ping", Target: "1.1.1.1", Interval: 5, Threshold: 3, Enabled: true, Notify: true})
	jsonOK(w, map[string]any{"checks": checks, "states": out, "suggestions": sugg, "now": now})
}

func monSaveCheck(w http.ResponseWriter, r *http.Request) {
	var c MonCheck
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&c); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
		return
	}
	if err := validateMonCheck(&c); err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	checks := readMonChecks()
	idx := -1
	for i, x := range checks {
		if c.ID != "" && x.ID == c.ID {
			idx = i
		}
		if x.ID != c.ID && strings.EqualFold(x.Name, c.Name) {
			jsonErr(w, "sprawdzenie o nazwie „"+c.Name+"” już jest", http.StatusBadRequest)
			return
		}
	}
	if c.ID != "" && idx < 0 {
		jsonErr(w, "nie ma takiego sprawdzenia", http.StatusNotFound)
		return
	}
	if idx < 0 {
		if len(checks) >= monMaxChecks {
			jsonErr(w, fmt.Sprintf("najwyżej %d sprawdzeń", monMaxChecks), http.StatusBadRequest)
			return
		}
		b := make([]byte, 6)
		rand.Read(b)
		c.ID = hex.EncodeToString(b)
		checks = append(checks, c)
	} else {
		old := checks[idx]
		checks[idx] = c
		// zmiana celu = nowa historia (stare procenty dotyczyły czegoś innego)
		if old.Type != c.Type || old.Target != c.Target || old.Port != c.Port {
			monMu.Lock()
			delete(monLoad(), c.ID)
			monSave()
			monMu.Unlock()
		}
	}
	if err := writeMonChecks(checks); err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// pierwsza próba od razu, w tle — wynik po chwili na liście
	if c.Enabled {
		monMu.Lock()
		busy := monInflight[c.ID]
		monInflight[c.ID] = true
		monMu.Unlock()
		if !busy {
			go monRunOne(c)
		}
	}
	jsonOK(w, map[string]any{"status": "ok", "check": c})
}
