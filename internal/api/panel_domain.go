package api

// Domena panelu Nimbus: pozwala wejść na panel przez https://nas.domena.pl.
// Korzysta z tego samego menedżera Let's Encrypt i tych samych katalogów
// certyfikatów co reverse proxy — nie jest jednak trasą proxy, bo panel jest
// serwowany bezpośrednio (ProxyHandler przekazuje nieznane hosty do s.mux).

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type PanelDomain struct {
	Domain     string `json:"domain"`
	ACMEEmail  string `json:"acme_email,omitempty"`
	TLSMode    string `json:"tls_mode"` // acme | custom | none
	CertFile   string `json:"cert_file,omitempty"`
	KeyFile    string `json:"key_file,omitempty"`
	ForceHTTPS bool   `json:"force_https"`
}

var (
	panelDomainFile = "/etc/nas-panel/panel-domain.json"
	panelDomainMu   sync.RWMutex
	panelDomain     PanelDomain
	// E-mail, z którym faktycznie wystartował menedżer ACME (autocert czyta go raz).
	acmeActiveEmail string
)

func init() { loadPanelDomain() }

func loadPanelDomain() {
	data, err := os.ReadFile(panelDomainFile)
	if err != nil { return }
	var pd PanelDomain
	if json.Unmarshal(data, &pd) != nil { return }
	setCurrentPanelDomain(pd)
}

func currentPanelDomain() PanelDomain {
	panelDomainMu.RLock()
	defer panelDomainMu.RUnlock()
	return panelDomain
}

func setCurrentPanelDomain(pd PanelDomain) {
	panelDomainMu.Lock()
	panelDomain = pd
	panelDomainMu.Unlock()
}

func normalizeDomainName(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
}

func hostWithoutPort(host string) string {
	host = strings.TrimSpace(host)
	if h, _, err := net.SplitHostPort(host); err == nil { host = h }
	return normalizeDomainName(host)
}

// validatePanelDomain normalizuje i sprawdza konfigurację przed zapisem.
func validatePanelDomain(pd PanelDomain, routes []ProxyRoute) (PanelDomain, error) {
	pd.Domain = normalizeDomainName(pd.Domain)
	pd.ACMEEmail = strings.TrimSpace(pd.ACMEEmail)
	pd.CertFile = strings.TrimSpace(pd.CertFile)
	pd.KeyFile = strings.TrimSpace(pd.KeyFile)
	if pd.Domain == "" {
		// Brak domeny = panel tylko po IP; e-mail zostaje na przyszłość.
		return PanelDomain{ACMEEmail: pd.ACMEEmail, TLSMode: "none"}, validACMEEmail(pd.ACMEEmail)
	}
	if !domainPattern.MatchString(pd.Domain) {
		return pd, fmt.Errorf("nieprawidłowa domena: %q (przykład: nas.twojadomena.pl)", pd.Domain)
	}
	for _, route := range routes {
		if normalizeDomainName(route.Domain) == pd.Domain {
			return pd, fmt.Errorf("domena %s jest już trasą w Reverse Proxy — usuń trasę albo wybierz inną domenę panelu", pd.Domain)
		}
	}
	if err := validACMEEmail(pd.ACMEEmail); err != nil { return pd, err }
	switch pd.TLSMode {
	case "", "acme":
		pd.TLSMode = "acme"
		pd.CertFile, pd.KeyFile = "", ""
	case "custom":
		if pd.CertFile == "" || pd.KeyFile == "" {
			return pd, errors.New("wybierz plik certyfikatu i klucza prywatnego")
		}
		if !pathWithinRoots(pd.CertFile, certificateRoots) || !pathWithinRoots(pd.KeyFile, privateKeyRoots) {
			return pd, fmt.Errorf("certyfikat i klucz muszą leżeć w dozwolonym katalogu: %s", strings.Join(certificateRoots, ", "))
		}
		if _, err := loadPanelCustomCertificate(pd); err != nil { return pd, err }
	case "none":
		pd.CertFile, pd.KeyFile = "", ""
		if pd.ForceHTTPS {
			return pd, errors.New("przekierowanie na HTTPS wymaga certyfikatu — wybierz Let's Encrypt albo własny plik")
		}
	default:
		return pd, fmt.Errorf("nieznany tryb certyfikatu: %q", pd.TLSMode)
	}
	return pd, nil
}

func validACMEEmail(email string) error {
	if email == "" { return nil }
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || strings.ContainsAny(email, " \r\n") {
		return fmt.Errorf("nieprawidłowy e-mail dla Let's Encrypt: %q", email)
	}
	return nil
}

// loadPanelCustomCertificate wczytuje własny certyfikat z opisowymi błędami po polsku.
func loadPanelCustomCertificate(pd PanelDomain) (*tls.Certificate, error) {
	cert, err := loadCustomProxyCertificate(ProxyRoute{Domain: pd.Domain, CertFile: pd.CertFile, KeyFile: pd.KeyFile})
	if err == nil { return cert, nil }
	var hostErr x509.HostnameError
	switch {
	case errors.Is(err, os.ErrPermission):
		return nil, fmt.Errorf("certyfikat i klucz muszą leżeć w dozwolonym katalogu: %s", strings.Join(certificateRoots, ", "))
	case errors.As(err, &hostErr):
		return nil, fmt.Errorf("certyfikat nie obejmuje domeny %s (%v)", pd.Domain, err)
	case errors.Is(err, os.ErrInvalid):
		return nil, errors.New("certyfikat wygasł albo jest pusty")
	default:
		return nil, fmt.Errorf("nie udało się wczytać certyfikatu: %v", err)
	}
}

func savePanelDomain(pd PanelDomain) error {
	data, err := json.MarshalIndent(pd, "", "  ")
	if err != nil { return err }
	if err := os.MkdirAll(filepath.Dir(panelDomainFile), 0755); err != nil { return err }
	tmp := panelDomainFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil { return err }
	if err := os.Rename(tmp, panelDomainFile); err != nil { _ = os.Remove(tmp); return err }
	return nil
}

// isPanelHost — czy żądanie/handshake dotyczy skonfigurowanej domeny panelu.
func isPanelHost(host string) (PanelDomain, bool) {
	pd := currentPanelDomain()
	return pd, pd.Domain != "" && hostWithoutPort(host) == pd.Domain
}

// panelCertificateReady — certyfikat panelu da się teraz podać przeglądarce.
func panelCertificateReady(pd PanelDomain) bool {
	switch pd.TLSMode {
	case "acme":
		acmeStatesMu.RLock()
		defer acmeStatesMu.RUnlock()
		st := acmeStates[pd.Domain]
		return st != nil && st["status"] == "issued"
	case "custom":
		_, err := loadCustomProxyCertificate(ProxyRoute{Domain: pd.Domain, CertFile: pd.CertFile, KeyFile: pd.KeyFile})
		return err == nil
	}
	return false
}

// panelHTTPSRedirect — przekierowanie tylko dla domeny panelu i tylko z gotowym
// certyfikatem; wejście po IP:port zostaje zawsze, żeby nie odciąć się od panelu.
func panelHTTPSRedirect(host string) bool {
	pd, ok := isPanelHost(host)
	return ok && pd.ForceHTTPS && panelCertificateReady(pd)
}

func configuredACMEEmail() string {
	if e := strings.TrimSpace(currentPanelDomain().ACMEEmail); e != "" { return e }
	return strings.TrimSpace(os.Getenv("NIMBUS_ACME_EMAIL"))
}

type panelDNSStatus struct {
	Resolved     []string `json:"resolved"`
	PublicIP     string   `json:"public_ip,omitempty"`
	LocalIPs     []string `json:"local_ips"`
	PointsHere   bool     `json:"points_here"`
	Error        string   `json:"error,omitempty"`
}

func panelDNSCheck(domain string) panelDNSStatus {
	st := panelDNSStatus{Resolved: []string{}, LocalIPs: []string{}}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
				st.LocalIPs = append(st.LocalIPs, ipn.IP.String())
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resolved, err := net.DefaultResolver.LookupHost(ctx, domain)
	if err != nil {
		st.Error = "domena nie rozwiązuje się w DNS: " + err.Error()
		return st
	}
	st.Resolved = resolved
	if ip, err := getPublicIP(); err == nil { st.PublicIP = strings.TrimSpace(ip) }
	for _, r := range resolved {
		if r == st.PublicIP { st.PointsHere = true }
		for _, l := range st.LocalIPs { if r == l { st.PointsHere = true } }
	}
	return st
}

func panelCertificateStatus(pd PanelDomain) map[string]any {
	out := map[string]any{"mode": pd.TLSMode}
	switch pd.TLSMode {
	case "acme":
		acmeStatesMu.RLock()
		st := acmeStates[pd.Domain]
		acmeStatesMu.RUnlock()
		if st == nil {
			out["status"] = "missing"
			out["message"] = "Certyfikat nie był jeszcze wystawiany — kliknij „Wystaw teraz”."
		} else {
			for k, v := range st { out[k] = v }
		}
	case "custom":
		cert, err := loadPanelCustomCertificate(pd)
		if err != nil {
			out["status"] = "error"
			out["message"] = err.Error()
		} else {
			out["status"] = "issued"
			out["message"] = "Własny certyfikat jest wczytany"
			out["expires_at"] = cert.Leaf.NotAfter.UTC().Format(time.RFC3339)
			out["issuer"] = cert.Leaf.Issuer.CommonName
		}
	default:
		out["status"] = "none"
	}
	return out
}

func (s *Server) handlePanelDomain(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		pd := currentPanelDomain()
		resp := map[string]any{
			"config":            pd,
			"certificate":       panelCertificateStatus(pd),
			"redirect_active":   pd.ForceHTTPS && panelCertificateReady(pd),
			"acme_email_active": acmeActiveEmail,
			"acme_email_env":    strings.TrimSpace(os.Getenv("NIMBUS_ACME_EMAIL")),
			"restart_required":  acmeManager != nil && configuredACMEEmail() != acmeActiveEmail,
		}
		if pd.Domain != "" { resp["dns"] = panelDNSCheck(pd.Domain) }
		jsonOK(w, resp)
	case http.MethodPost:
		var req PanelDomain
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		proxyRoutesMu.RLock()
		routes := append([]ProxyRoute(nil), proxyRoutes...)
		proxyRoutesMu.RUnlock()
		pd, err := validatePanelDomain(req, routes)
		if err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		if err := savePanelDomain(pd); err != nil {
			jsonErr(w, "nie udało się zapisać konfiguracji: "+err.Error(), http.StatusInternalServerError); return
		}
		setCurrentPanelDomain(pd)
		jsonOK(w, map[string]any{"status": "ok", "config": pd})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePanelDomainIssue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	pd := currentPanelDomain()
	if pd.Domain == "" || pd.TLSMode != "acme" {
		jsonErr(w, "najpierw zapisz domenę panelu w trybie Let's Encrypt", http.StatusBadRequest); return
	}
	requestACMECertificate(pd.Domain)
	jsonOK(w, map[string]any{"status": "pending", "domain": pd.Domain})
}
