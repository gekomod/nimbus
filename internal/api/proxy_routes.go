package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// ProxyRoute opisuje jedną trasę reverse proxy.
type ProxyRoute struct {
	ID      string `json:"id"`
	Domain  string `json:"domain"`
	Target  string `json:"target"`
	SSL     bool   `json:"ssl"`
	HTTPS   bool   `json:"https"`
	WSProxy bool   `json:"ws_proxy"`
	Active  bool   `json:"active"`
	Comment string `json:"comment"`
	TLSMode string `json:"tls_mode,omitempty"`
	CertFile string `json:"cert_file,omitempty"`
	KeyFile string `json:"key_file,omitempty"`
	UpstreamTLSInsecure bool `json:"upstream_tls_insecure,omitempty"`
	UpstreamCAFile string `json:"upstream_ca_file,omitempty"`
}

const (
	proxyRoutesFile = "/etc/nas-panel/proxy-routes.json"
	acmeCacheDir    = "/var/lib/nimbus/acme"
)

var (
	proxyRoutes   []ProxyRoute
	proxyRoutesMu sync.RWMutex
	proxyCache    = map[string]*httputil.ReverseProxy{}
	proxyCacheMu  sync.RWMutex

	acmeManager *autocert.Manager
	acmeStatesMu sync.RWMutex
	acmeStates = map[string]map[string]any{}
	acmeStartOnce sync.Once
)

var domainPattern = regexp.MustCompile(`^(?i)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func init() {
	loadProxyRoutes()
}

func initACME() {
	acmeStartOnce.Do(func() {
		_ = os.MkdirAll(acmeCacheDir, 0700)
		acmeActiveEmail = configuredACMEEmail()
		acmeManager = &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			Cache:      autocert.DirCache(acmeCacheDir),
			HostPolicy: acmeHostPolicy,
			Email:      configuredACMEEmail(),
		}
	})
}

func acmeHostPolicy(_ context.Context, host string) error {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if !domainPattern.MatchString(host) {
		return fmt.Errorf("nieprawidłowa domena ACME: %s", host)
	}
	if pd, ok := isPanelHost(host); ok && pd.TLSMode == "acme" {
		return nil
	}
	proxyRoutesMu.RLock()
	defer proxyRoutesMu.RUnlock()
	for _, route := range proxyRoutes {
		if strings.EqualFold(route.Domain, host) && route.Active && route.SSL {
			return nil
		}
	}
	return fmt.Errorf("domena %s nie ma aktywnej trasy SSL w Nimbusie", host)
}

func setACMEState(domain, status, message string, expiry time.Time) {
	acmeStatesMu.Lock()
	defer acmeStatesMu.Unlock()
	state := map[string]any{"domain": domain, "status": status, "updated_at": time.Now().UTC().Format(time.RFC3339)}
	if status == "pending" { state["started_at"] = time.Now().UTC().Format(time.RFC3339) }
	if message != "" { state["message"] = message }
	if !expiry.IsZero() { state["expires_at"] = expiry.UTC().Format(time.RFC3339) }
	acmeStates[strings.ToLower(domain)] = state
}

func startExistingACMECertificates() {
	initACME()
	proxyRoutesMu.RLock()
	domains := make([]string, 0)
	for _, route := range proxyRoutes { if route.Active && route.SSL && route.TLSMode != "custom" { domains = append(domains, route.Domain) } }
	proxyRoutesMu.RUnlock()
	if pd := currentPanelDomain(); pd.Domain != "" && pd.TLSMode == "acme" { domains = append(domains, pd.Domain) }
	for _, domain := range domains { requestACMECertificate(domain) }
}

func requestACMECertificate(domain string) {
	initACME()
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	setACMEState(domain, "pending", "Oczekiwanie na walidację HTTP-01 Let's Encrypt", time.Time{})
	go func() {
		cert, err := acmeManager.GetCertificate(&tls.ClientHelloInfo{ServerName: domain})
		if err != nil {
			setACMEState(domain, "error", err.Error(), time.Time{})
			return
		}
		expiry := time.Time{}
		if len(cert.Certificate) > 0 {
			if parsedCert, parseErr := x509.ParseCertificate(cert.Certificate[0]); parseErr == nil { expiry = parsedCert.NotAfter }
		}
		setACMEState(domain, "issued", "Certyfikat Let's Encrypt jest gotowy", expiry)
	}()
}

func loadProxyRoutes() {
	data, err := os.ReadFile(proxyRoutesFile)
	if err != nil { return }
	proxyRoutesMu.Lock()
	defer proxyRoutesMu.Unlock()
	_ = json.Unmarshal(data, &proxyRoutes)
	rebuildProxyCache()
}

func saveProxyRoutes() error {
	proxyRoutesMu.RLock()
	data, _ := json.MarshalIndent(proxyRoutes, "", "  ")
	proxyRoutesMu.RUnlock()
	if err := os.MkdirAll(filepath.Dir(proxyRoutesFile), 0755); err != nil { return err }
	tmp := proxyRoutesFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil { return err }
	if err := os.Rename(tmp, proxyRoutesFile); err != nil { _ = os.Remove(tmp); return err }
	proxyRoutesMu.RLock()
	rebuildProxyCache()
	proxyRoutesMu.RUnlock()
	return nil
}


func proxyTransportForRoute(route ProxyRoute) (*http.Transport, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, fmt.Errorf("nie można sklonować domyślnego transportu HTTP")
	}
	transport := base.Clone()
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(route.Target)), "https://") {
		return transport, nil
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if route.UpstreamTLSInsecure {
		tlsConfig.InsecureSkipVerify = true // #nosec G402 -- explicitly enabled per proxy route by an administrator
	} else if caFile := strings.TrimSpace(route.UpstreamCAFile); caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("nie można odczytać CA backendu %q: %w", caFile, err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("plik %q nie zawiera prawidłowego certyfikatu CA w formacie PEM", caFile)
		}
		tlsConfig.RootCAs = roots
	}
	transport.TLSClientConfig = tlsConfig
	return transport, nil
}

func validateProxyRouteTLS(route ProxyRoute) error {
	transport, err := proxyTransportForRoute(route)
	if transport != nil {
		transport.CloseIdleConnections()
	}
	return err
}

func rebuildProxyCache() {
	newCache := map[string]*httputil.ReverseProxy{}
	for _, r := range proxyRoutes {
		if !r.Active || r.Domain == "" || r.Target == "" { continue }
		target := r.Target
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			target = "http://" + target
		}
		u, err := url.Parse(target)
		if err != nil { continue }
		transport, transportErr := proxyTransportForRoute(r)
		if transportErr != nil {
			continue
		}
		rp := httputil.NewSingleHostReverseProxy(u)
		rp.Transport = transport
		targetURL := u
		origDomain := r.Domain

		rp.Director = func(req *http.Request) {
			req.URL.Scheme = targetURL.Scheme
			req.URL.Host = targetURL.Host
			if targetURL.Path != "" && targetURL.Path != "/" { req.URL.Path = targetURL.Path + req.URL.Path }
			req.Header.Set("X-Real-IP", clientIP(req.RemoteAddr))
			req.Header.Set("X-Forwarded-Host", origDomain)
			proto := "http"
			if req.TLS != nil { proto = "https" }
			req.Header.Set("X-Forwarded-Proto", proto)
			if prior := req.Header.Get("X-Forwarded-For"); prior == "" {
				req.Header.Set("X-Forwarded-For", clientIP(req.RemoteAddr))
			} else {
				req.Header.Set("X-Forwarded-For", prior+", "+clientIP(req.RemoteAddr))
			}
		}
		rp.ModifyResponse = func(resp *http.Response) error {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			if loc == "" {
				return nil
			}

			// Backend applications often return an absolute redirect to their
			// private address (for example https://192.168.x.x/login).
			// Rewrite the authority, regardless of the backend's redirect scheme.
			redirectURL, err := url.Parse(loc)
			if err != nil || !redirectURL.IsAbs() || redirectURL.Host == "" {
				return nil
			}

			targetHost := strings.Trim(targetURL.Hostname(), "[]")
			redirectHost := strings.Trim(redirectURL.Hostname(), "[]")
			if !strings.EqualFold(redirectHost, targetHost) {
				return nil
			}

			scheme := "http"
			if resp.Request != nil && strings.EqualFold(resp.Request.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "https"
			}
			redirectURL.Scheme = scheme
			redirectURL.Host = origDomain
			resp.Header.Set("Location", redirectURL.String())
			return nil
		}
		newCache[strings.ToLower(r.Domain)] = rp
	}
	proxyCacheMu.Lock()
	proxyCache = newCache
	proxyCacheMu.Unlock()
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil { return host }
	return remoteAddr
}

func proxyRouteForHost(host string) (ProxyRoute, bool) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h, _, err := net.SplitHostPort(host); err == nil { host = h }
	proxyRoutesMu.RLock()
	defer proxyRoutesMu.RUnlock()
	for _, route := range proxyRoutes {
		if strings.EqualFold(route.Domain, host) { return route, true }
	}
	return ProxyRoute{}, false
}

func (s *Server) proxyHTTPHandler() http.Handler {
	initACME()
	challengeHandler := acmeManager.HTTPHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := proxyRouteForHost(r.Host)
		if ok && route.Active && route.SSL && route.HTTPS {
			host := strings.TrimSuffix(r.Host, ":80")
			http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}
		if !ok && panelHTTPSRedirect(r.Host) {
			http.Redirect(w, r, "https://"+hostWithoutPort(r.Host)+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}
		s.ProxyHandler(panelSecurityHeaders(s.mux)).ServeHTTP(w, r)
	}))
	return challengeHandler
}

func (s *Server) acmeTLSConfig() *tls.Config {
	initACME()
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if route, ok := proxyRouteForHost(hello.ServerName); ok && route.SSL && route.TLSMode == "custom" {
				return loadCustomProxyCertificate(route)
			}
			if pd, ok := isPanelHost(hello.ServerName); ok && pd.TLSMode == "custom" {
				return loadPanelCustomCertificate(pd)
			}
			cert, err := acmeManager.GetCertificate(hello)
			if err != nil {
				setACMEState(hello.ServerName, "error", err.Error(), time.Time{})
				return nil, err
			}
			expiry := time.Time{}
			if len(cert.Certificate) > 0 {
				if parsed, err := x509.ParseCertificate(cert.Certificate[0]); err == nil { expiry = parsed.NotAfter }
			}
			setACMEState(hello.ServerName, "issued", "Certyfikat Let's Encrypt jest gotowy", expiry)
			return cert, nil
		},
		NextProtos: []string{"h2", "http/1.1", acme.ALPNProto},
	}
}

func (s *Server) ProxyHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if h, _, err := net.SplitHostPort(host); err == nil { host = h }
		proxyCacheMu.RLock()
		rp, found := proxyCache[host]
		proxyCacheMu.RUnlock()
		if found { rp.ServeHTTP(w, r); return }
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleProxyRoutes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		proxyRoutesMu.RLock()
		list := make([]ProxyRoute, len(proxyRoutes))
		copy(list, proxyRoutes)
		proxyRoutesMu.RUnlock()
		jsonOK(w, map[string]any{"routes": list})
	case http.MethodPost:
		var route ProxyRoute
		if err := json.NewDecoder(r.Body).Decode(&route); err != nil || strings.TrimSpace(route.Domain) == "" || strings.TrimSpace(route.Target) == "" {
			jsonErr(w, "domain i target są wymagane", http.StatusBadRequest); return
		}
		route.Domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(route.Domain), "."))
		if route.SSL && route.TLSMode == "custom" { if route.CertFile == "" || route.KeyFile == "" { jsonErr(w, "certyfikat i klucz prywatny są wymagane", http.StatusBadRequest); return }; if _, err := loadCustomProxyCertificate(route); err != nil { jsonErr(w, "Nieprawidłowy certyfikat: "+err.Error(), http.StatusBadRequest); return } }
		if !domainPattern.MatchString(route.Domain) {
			jsonErr(w, "Podaj poprawną publiczną domenę DNS", http.StatusBadRequest); return
		}
		if _, isPanel := isPanelHost(route.Domain); isPanel {
			jsonErr(w, "Domena "+route.Domain+" jest domeną panelu Nimbus (Ustawienia → Domena i SSL) — wybierz inną", http.StatusBadRequest); return
		}
		if err := validateProxyRouteTLS(route); err != nil {
			jsonErr(w, "Błąd konfiguracji TLS backendu: "+err.Error(), http.StatusBadRequest); return
		}
		if route.ID == "" { route.ID = fmt.Sprintf("%s_%s", strings.ReplaceAll(route.Domain, ".", "_"), strings.ReplaceAll(strings.ReplaceAll(route.Target, ":", "_"), ".", "_")) }
		route.Active = true
		proxyRoutesMu.Lock()
		for _, existing := range proxyRoutes { if strings.EqualFold(existing.Domain, route.Domain) { proxyRoutesMu.Unlock(); jsonErr(w, "Domena ma już skonfigurowaną trasę", http.StatusConflict); return } }
		proxyRoutes = append(proxyRoutes, route)
		proxyRoutesMu.Unlock()
		if err := saveProxyRoutes(); err != nil { jsonErr(w, "Nie udało się zapisać trasy: "+err.Error(), http.StatusInternalServerError); return }
		if route.SSL && route.TLSMode != "custom" { requestACMECertificate(route.Domain) }
		jsonOK(w, map[string]any{"status":"ok","id":route.ID,"certificate":"provisioning"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProxyRouteItem(w http.ResponseWriter, r *http.Request) {
	id := pathSuffix(r, "/api/proxy/routes/")
	proxyRoutesMu.Lock()
	idx := -1
	for i, rt := range proxyRoutes { if rt.ID == id { idx = i; break } }
	if idx < 0 { proxyRoutesMu.Unlock(); jsonErr(w, "not found", http.StatusNotFound); return }
	switch r.Method {
	case http.MethodPut:
		var updated ProxyRoute
		if err := json.NewDecoder(r.Body).Decode(&updated); err != nil { proxyRoutesMu.Unlock(); jsonErr(w, "invalid request body", http.StatusBadRequest); return }
		updated.ID = id
		updated.Domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(updated.Domain), "."))
		if updated.SSL && updated.TLSMode == "custom" { if updated.CertFile == "" || updated.KeyFile == "" { proxyRoutesMu.Unlock(); jsonErr(w, "certyfikat i klucz prywatny są wymagane", http.StatusBadRequest); return }; if _, err := loadCustomProxyCertificate(updated); err != nil { proxyRoutesMu.Unlock(); jsonErr(w, "Nieprawidłowy certyfikat: "+err.Error(), http.StatusBadRequest); return } }
		if !domainPattern.MatchString(updated.Domain) || strings.TrimSpace(updated.Target) == "" { proxyRoutesMu.Unlock(); jsonErr(w, "Podaj poprawną domenę i adres docelowy", http.StatusBadRequest); return }
		if err := validateProxyRouteTLS(updated); err != nil { proxyRoutesMu.Unlock(); jsonErr(w, "Błąd konfiguracji TLS backendu: "+err.Error(), http.StatusBadRequest); return }
		proxyRoutes[idx] = updated
		proxyRoutesMu.Unlock()
		if err := saveProxyRoutes(); err != nil { jsonErr(w, "Nie udało się zapisać trasy: "+err.Error(), http.StatusInternalServerError); return }
		if updated.Active && updated.SSL && updated.TLSMode != "custom" { requestACMECertificate(updated.Domain) }
		jsonOK(w, map[string]any{"status":"ok","certificate":func() string { if updated.SSL { return "provisioning" }; return "disabled" }()})
	case http.MethodDelete:
		proxyRoutes = append(proxyRoutes[:idx], proxyRoutes[idx+1:]...)
		proxyRoutesMu.Unlock()
		if err := saveProxyRoutes(); err != nil { jsonErr(w, "Nie udało się usunąć trasy: "+err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status":"ok"})
	default:
		proxyRoutesMu.Unlock()
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProxyStatus(w http.ResponseWriter, r *http.Request) {
	proxyCacheMu.RLock(); active := len(proxyCache); proxyCacheMu.RUnlock()
	proxyRoutesMu.RLock(); total := len(proxyRoutes); domains := make([]string, 0); customDomains := make([]string, 0)
	for _, route := range proxyRoutes { if route.Active && route.SSL { if route.TLSMode == "custom" { customDomains = append(customDomains, route.Domain) } else { domains = append(domains, route.Domain) } } }
	proxyRoutesMu.RUnlock()
	acmeStatesMu.RLock()
	states := make([]map[string]any, 0, len(domains)+len(customDomains))
	for _, domain := range domains {
		if state, ok := acmeStates[strings.ToLower(domain)]; ok { states = append(states, state) } else { states = append(states, map[string]any{"domain":domain,"status":"waiting","message":"Certyfikat zostanie pobrany przy pierwszym uruchomieniu/odświeżeniu usługi"}) }
	}
	acmeStatesMu.RUnlock()
	for _, domain := range customDomains { states = append(states, map[string]any{"domain":domain,"status":"issued","message":"Używany własny certyfikat z serwera"}) }
	jsonOK(w, map[string]any{
		"running": true,
		"engine": "Nimbus built-in (Go reverse proxy + Let's Encrypt ACME)",
		"active_routes": active,
		"total_routes": total,
		"acme": map[string]any{"enabled":true,"challenge":"HTTP-01","http_port":80,"https_port":443,"cache":acmeCacheDir,"email_configured":strings.TrimSpace(os.Getenv("NIMBUS_ACME_EMAIL"))!=""},
		"certificates": states,
	})
}

func (s *Server) handleProxyPreview(w http.ResponseWriter, r *http.Request) {
	proxyRoutesMu.RLock(); routes := make([]ProxyRoute, len(proxyRoutes)); copy(routes, proxyRoutes); proxyRoutesMu.RUnlock()
	var sb strings.Builder
	sb.WriteString("# Trasy reverse proxy — Nimbus built-in + Let's Encrypt ACME HTTP-01\n\n")
	for _, rt := range routes {
		status := "ACTIVE"; if !rt.Active { status = "DISABLED" }
		sb.WriteString(fmt.Sprintf("[%s] %s  →  %s\n", status, rt.Domain, rt.Target))
		if rt.Comment != "" { sb.WriteString(fmt.Sprintf("    # %s\n", rt.Comment)) }
		var opts []string
		if rt.SSL { opts = append(opts, "SSL/ACME Let's Encrypt") }
		if rt.HTTPS { opts = append(opts, "HTTP→HTTPS redirect") }
		if rt.WSProxy { opts = append(opts, "WebSocket") }
		if len(opts)>0 { sb.WriteString(fmt.Sprintf("    opcje: %s\n", strings.Join(opts,", "))) }
		sb.WriteString("\n")
	}
	jsonOK(w, map[string]any{"config":sb.String()})
}
