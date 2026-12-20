package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/webdav"
)

// Wbudowany serwer WebDAV (golang.org/x/net/webdav) na osobnym porcie.
// Logowanie kontami systemowymi przez PAM; każdy udział ma listę
// dozwolonych użytkowników. Nowe pliki i katalogi dostają właściciela
// zalogowanego użytkownika. HTTPS używa certyfikatu domeny panelu.

type WebDAVShare struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	ReadOnly bool     `json:"read_only"`
	Users    []string `json:"users"`
}

type WebDAVConfig struct {
	Enabled bool          `json:"enabled"`
	Port    int           `json:"port"`
	TLS     bool          `json:"tls"`
	Shares  []WebDAVShare `json:"shares"`
}

var (
	webdavConfigFile = "/etc/nas-panel/webdav.json"
	webdavNameRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

	webdavMu      sync.Mutex
	webdavSrv     *http.Server
	webdavRunning WebDAVConfig
	webdavLastErr string

	// webdavCheckPassword ustawia serwer (PAM); w testach podmieniany.
	webdavCheckPassword = func(user, pass string) error { return errors.New("PAM niedostępny") }
	webdavLookupUser    = user.Lookup
	webdavListen        = net.Listen
)

const webdavDefaultPort = 8443

func loadWebDAVConfig() WebDAVConfig {
	cfg := WebDAVConfig{Port: webdavDefaultPort, TLS: true, Shares: []WebDAVShare{}}
	if b, err := os.ReadFile(webdavConfigFile); err == nil {
		json.Unmarshal(b, &cfg)
	}
	if cfg.Port == 0 { cfg.Port = webdavDefaultPort }
	if cfg.Shares == nil { cfg.Shares = []WebDAVShare{} }
	for i := range cfg.Shares {
		if cfg.Shares[i].Users == nil { cfg.Shares[i].Users = []string{} }
	}
	return cfg
}

func saveWebDAVConfig(cfg WebDAVConfig) error {
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return writeFileAtomicMode(webdavConfigFile, b, 0600)
}

func validateWebDAVConfig(cfg WebDAVConfig, panelPort int) (WebDAVConfig, error) {
	if cfg.Port < 1 || cfg.Port > 65535 { return cfg, fmt.Errorf("nieprawidłowy port") }
	if cfg.Port == 80 || cfg.Port == 443 || cfg.Port == panelPort {
		return cfg, fmt.Errorf("port %d jest zajęty przez panel lub Reverse Proxy — wybierz inny, np. 8443", cfg.Port)
	}
	if cfg.TLS && cfg.Enabled && !panelCertificateReady(currentPanelDomain()) {
		return cfg, fmt.Errorf("HTTPS wymaga domeny panelu z certyfikatem (Ustawienia → Domena i SSL) — ustaw ją albo wyłącz HTTPS")
	}
	seen := map[string]bool{}
	for i := range cfg.Shares {
		sh := &cfg.Shares[i]
		sh.Name = strings.TrimSpace(sh.Name)
		sh.Path = strings.TrimSpace(sh.Path)
		if !webdavNameRE.MatchString(sh.Name) { return cfg, fmt.Errorf("nieprawidłowa nazwa udziału %q (litery, cyfry, _ . -)", sh.Name) }
		if seen[strings.ToLower(sh.Name)] { return cfg, fmt.Errorf("udział %s występuje dwa razy", sh.Name) }
		seen[strings.ToLower(sh.Name)] = true
		if !filepath.IsAbs(sh.Path) { return cfg, fmt.Errorf("udział %s: podaj bezwzględną ścieżkę", sh.Name) }
		sh.Path = filepath.Clean(sh.Path)
		if sh.Path == string(filepath.Separator) { return cfg, fmt.Errorf("udział %s: nie udostępniaj całego systemu (/)", sh.Name) }
		if fi, err := os.Stat(sh.Path); err != nil || !fi.IsDir() { return cfg, fmt.Errorf("udział %s: katalog %s nie istnieje", sh.Name, sh.Path) }
		users := []string{}
		useen := map[string]bool{}
		for _, u := range sh.Users {
			u = strings.TrimSpace(u)
			if u == "" || useen[u] { continue }
			if !validUsername(u) { return cfg, fmt.Errorf("udział %s: nieprawidłowy użytkownik %s", sh.Name, u) }
			if _, err := webdavLookupUser(u); err != nil { return cfg, fmt.Errorf("udział %s: użytkownik %s nie istnieje w systemie", sh.Name, u) }
			useen[u] = true
			users = append(users, u)
		}
		if len(users) == 0 { return cfg, fmt.Errorf("udział %s: wybierz co najmniej jednego użytkownika", sh.Name) }
		sh.Users = users
	}
	return cfg, nil
}

// ── Uwierzytelnianie ─────────────────────────────────────────────────────────

type webdavAuth struct {
	mu       sync.Mutex
	ok       map[[32]byte]time.Time // skrót user:hasło -> ważność
	failures map[string][]time.Time // IP -> nieudane próby
}

func newWebDAVAuth() *webdavAuth {
	return &webdavAuth{ok: map[[32]byte]time.Time{}, failures: map[string][]time.Time{}}
}

const (
	webdavAuthCacheTTL  = 5 * time.Minute
	webdavFailWindow    = 10 * time.Minute
	webdavMaxFailures   = 10
)

// check zwraca nil, gdy dane są poprawne; errTooMany, gdy IP jest blokowane.
var errWebDAVTooMany = errors.New("zbyt wiele nieudanych logowań")

func (a *webdavAuth) check(ip, userName, pass string) error {
	key := sha256.Sum256([]byte(userName + "\x00" + pass))
	now := time.Now()
	a.mu.Lock()
	recent := a.failures[ip][:0]
	for _, t := range a.failures[ip] {
		if now.Sub(t) < webdavFailWindow { recent = append(recent, t) }
	}
	a.failures[ip] = recent
	if len(recent) >= webdavMaxFailures { a.mu.Unlock(); return errWebDAVTooMany }
	for k, exp := range a.ok {
		if subtle.ConstantTimeCompare(k[:], key[:]) == 1 && now.Before(exp) { a.mu.Unlock(); return nil }
	}
	a.mu.Unlock()

	if err := webdavCheckPassword(userName, pass); err != nil {
		a.mu.Lock()
		a.failures[ip] = append(a.failures[ip], now)
		a.mu.Unlock()
		return err
	}
	a.mu.Lock()
	for k, exp := range a.ok {
		if now.After(exp) { delete(a.ok, k) }
	}
	a.ok[key] = now.Add(webdavAuthCacheTTL)
	a.mu.Unlock()
	return nil
}

// ── System plików z właścicielem i blokadą wyjścia poza udział ───────────────

type webdavOwnedFS struct {
	root     string
	uid, gid int
	chown    bool
}

func (f webdavOwnedFS) resolve(name string) (string, error) {
	if strings.ContainsRune(name, 0) { return "", os.ErrNotExist }
	p := filepath.Join(f.root, filepath.FromSlash(path.Clean("/"+name)))
	// Dowiązania symboliczne nie mogą prowadzić poza katalog udziału.
	check := p
	for {
		if real, err := filepath.EvalSymlinks(check); err == nil {
			rootReal, err := filepath.EvalSymlinks(f.root)
			if err != nil { return "", err }
			if real != rootReal && !strings.HasPrefix(real, rootReal+string(filepath.Separator)) {
				return "", os.ErrPermission
			}
			break
		}
		parent := filepath.Dir(check)
		if parent == check { break }
		check = parent
	}
	return p, nil
}

func (f webdavOwnedFS) own(p string) {
	if f.chown { os.Lchown(p, f.uid, f.gid) }
}

func (f webdavOwnedFS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	p, err := f.resolve(name)
	if err != nil { return err }
	if err := os.Mkdir(p, perm); err != nil { return err }
	f.own(p)
	return nil
}

func (f webdavOwnedFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	p, err := f.resolve(name)
	if err != nil { return nil, err }
	_, statErr := os.Stat(p)
	fh, err := os.OpenFile(p, flag, perm)
	if err != nil { return nil, err }
	if flag&os.O_CREATE != 0 && os.IsNotExist(statErr) { f.own(p) }
	return fh, nil
}

func (f webdavOwnedFS) RemoveAll(ctx context.Context, name string) error {
	p, err := f.resolve(name)
	if err != nil { return err }
	if filepath.Clean(p) == filepath.Clean(f.root) { return os.ErrPermission }
	return os.RemoveAll(p)
}

func (f webdavOwnedFS) Rename(ctx context.Context, oldName, newName string) error {
	op, err := f.resolve(oldName)
	if err != nil { return err }
	np, err := f.resolve(newName)
	if err != nil { return err }
	if filepath.Clean(op) == filepath.Clean(f.root) { return os.ErrPermission }
	return os.Rename(op, np)
}

func (f webdavOwnedFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	p, err := f.resolve(name)
	if err != nil { return nil, err }
	return os.Stat(p)
}

// ── Handler ──────────────────────────────────────────────────────────────────

type webdavHandler struct {
	cfg   WebDAVConfig
	auth  *webdavAuth
	locks map[string]webdav.LockSystem
}

func newWebDAVHandler(cfg WebDAVConfig) *webdavHandler {
	h := &webdavHandler{cfg: cfg, auth: newWebDAVAuth(), locks: map[string]webdav.LockSystem{}}
	for _, sh := range cfg.Shares { h.locks[sh.Name] = webdav.NewMemLS() }
	return h
}

var webdavWriteMethods = map[string]bool{
	"PUT": true, "DELETE": true, "MKCOL": true, "COPY": true, "MOVE": true, "PROPPATCH": true,
}

func (h *webdavHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	shareName, _, _ := strings.Cut(trimmed, "/")
	var share *WebDAVShare
	for i := range h.cfg.Shares {
		if h.cfg.Shares[i].Name == shareName { share = &h.cfg.Shares[i]; break }
	}
	if share == nil {
		if trimmed == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprintln(w, "Nimbus WebDAV — połącz się z adresem udziału, np. /nazwa-udziału/")
			return
		}
		http.NotFound(w, r)
		return
	}

	userName, pass, ok := r.BasicAuth()
	allowed := false
	for _, u := range share.Users {
		if u == userName { allowed = true; break }
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !ok || !allowed {
		w.Header().Set("WWW-Authenticate", `Basic realm="Nimbus WebDAV `+share.Name+`", charset="UTF-8"`)
		http.Error(w, "Wymagane logowanie", http.StatusUnauthorized)
		return
	}
	if err := h.auth.check(ip, userName, pass); err != nil {
		if errors.Is(err, errWebDAVTooMany) {
			http.Error(w, "Zbyt wiele nieudanych logowań — spróbuj za kilka minut", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="Nimbus WebDAV `+share.Name+`", charset="UTF-8"`)
		http.Error(w, "Nieprawidłowe dane logowania", http.StatusUnauthorized)
		return
	}
	if share.ReadOnly && webdavWriteMethods[r.Method] {
		http.Error(w, "Udział tylko do odczytu", http.StatusForbidden)
		return
	}

	fs := webdavOwnedFS{root: share.Path}
	if u, err := webdavLookupUser(userName); err == nil {
		uid, e1 := strconv.Atoi(u.Uid)
		gid, e2 := strconv.Atoi(u.Gid)
		fs.uid, fs.gid, fs.chown = uid, gid, e1 == nil && e2 == nil
	}
	(&webdav.Handler{
		Prefix:     "/" + share.Name,
		FileSystem: fs,
		LockSystem: h.locks[share.Name],
		Logger: func(r *http.Request, err error) {
			if err != nil && !os.IsNotExist(err) { log.Printf("webdav %s %s %s: %v", userName, r.Method, r.URL.Path, err) }
		},
	}).ServeHTTP(w, r)
}

// webdavTLSConfig podaje certyfikat domeny panelu niezależnie od SNI
// (klient może łączyć się po adresie IP i zaakceptować ostrzeżenie).
func webdavTLSConfig() *tls.Config {
	initACME()
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			pd := currentPanelDomain()
			switch pd.TLSMode {
			case "custom":
				return loadPanelCustomCertificate(pd)
			case "acme":
				h := *hello
				h.ServerName = pd.Domain
				return acmeManager.GetCertificate(&h)
			}
			return nil, fmt.Errorf("brak certyfikatu domeny panelu")
		},
	}
}

// applyWebDAV zatrzymuje bieżący serwer i uruchamia nowy wg cfg.
func applyWebDAV(cfg WebDAVConfig) error {
	webdavMu.Lock()
	defer webdavMu.Unlock()
	if webdavSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		webdavSrv.Shutdown(ctx)
		cancel()
		webdavSrv = nil
	}
	webdavRunning = WebDAVConfig{}
	webdavLastErr = ""
	if !cfg.Enabled { return nil }

	ln, err := webdavListen("tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		webdavLastErr = err.Error()
		return fmt.Errorf("nie można otworzyć portu %d: %v", cfg.Port, err)
	}
	srv := &http.Server{
		Handler:           newWebDAVHandler(cfg),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	if cfg.TLS {
		srv.TLSConfig = webdavTLSConfig()
		ln = tls.NewListener(ln, srv.TLSConfig)
	}
	webdavSrv = srv
	webdavRunning = cfg
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("WebDAV: %v", err)
			webdavMu.Lock()
			if webdavSrv == srv { webdavLastErr = err.Error(); webdavSrv = nil; webdavRunning = WebDAVConfig{} }
			webdavMu.Unlock()
		}
	}()
	log.Printf("WebDAV nasłuchuje na :%d (TLS: %v, udziały: %d)", cfg.Port, cfg.TLS, len(cfg.Shares))
	return nil
}

func webdavStatus() (bool, string) {
	webdavMu.Lock()
	defer webdavMu.Unlock()
	return webdavSrv != nil, webdavLastErr
}

func (s *Server) startWebDAV() {
	webdavCheckPassword = s.auth.CheckPassword
	cfg := loadWebDAVConfig()
	if cfg.Enabled {
		if err := applyWebDAV(cfg); err != nil { log.Printf("WebDAV: %v", err) }
	}
}

// GET /services/webdav/status
func (s *Server) handleWebDAVStatus(w http.ResponseWriter, r *http.Request) {
	cfg := loadWebDAVConfig()
	active, lastErr := webdavStatus()
	jsonOK(w, map[string]any{
		"active": active, "enabled": cfg.Enabled, "installed": true,
		"port": cfg.Port, "tls": cfg.TLS, "shares": len(cfg.Shares),
		"error": lastErr, "domain": currentPanelDomain().Domain,
		"tls_ready": panelCertificateReady(currentPanelDomain()),
	})
}

// POST /services/webdav/toggle {enable}
func (s *Server) handleWebDAVToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct{ Enable bool `json:"enable"` }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
	}
	cfg := loadWebDAVConfig()
	cfg.Enabled = req.Enable
	s.saveAndApplyWebDAV(w, cfg)
}

// GET/POST /services/webdav/config
func (s *Server) handleWebDAVConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]any{"config": loadWebDAVConfig()})
	case http.MethodPost:
		var cfg WebDAVConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&cfg); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		if cfg.Shares == nil { cfg.Shares = []WebDAVShare{} }
		s.saveAndApplyWebDAV(w, cfg)
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) saveAndApplyWebDAV(w http.ResponseWriter, cfg WebDAVConfig) {
	cfg, err := validateWebDAVConfig(cfg, s.cfg.Port)
	if err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
	if err := applyWebDAV(cfg); err != nil {
		// Nie zapisuj konfiguracji, której nie da się uruchomić; przywróć poprzednią.
		prev := loadWebDAVConfig()
		if prev.Enabled { applyWebDAV(prev) }
		jsonErr(w, err.Error(), http.StatusConflict)
		return
	}
	if err := saveWebDAVConfig(cfg); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "config": cfg})
}
