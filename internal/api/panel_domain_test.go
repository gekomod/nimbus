package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withPanelDomainEnv izoluje globalny stan domeny panelu, tras proxy i katalogów certyfikatów.
func withPanelDomainEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldFile, oldCertRoots, oldKeyRoots := panelDomainFile, certificateRoots, privateKeyRoots
	panelDomainMu.Lock(); oldPD := panelDomain; panelDomain = PanelDomain{}; panelDomainMu.Unlock()
	proxyRoutesMu.Lock(); oldRoutes := proxyRoutes; proxyRoutes = nil; proxyRoutesMu.Unlock()
	acmeStatesMu.Lock(); oldStates := acmeStates; acmeStates = map[string]map[string]any{}; acmeStatesMu.Unlock()
	panelDomainFile = filepath.Join(dir, "panel-domain.json")
	certificateRoots = []string{filepath.Join(dir, "certs")}
	privateKeyRoots = []string{filepath.Join(dir, "certs")}
	_ = os.MkdirAll(filepath.Join(dir, "certs"), 0700)
	t.Cleanup(func() {
		panelDomainFile, certificateRoots, privateKeyRoots = oldFile, oldCertRoots, oldKeyRoots
		panelDomainMu.Lock(); panelDomain = oldPD; panelDomainMu.Unlock()
		proxyRoutesMu.Lock(); proxyRoutes = oldRoutes; proxyRoutesMu.Unlock()
		acmeStatesMu.Lock(); acmeStates = oldStates; acmeStatesMu.Unlock()
	})
	return dir
}

func writeTestCertificate(t *testing.T, dir, name, host string, notAfter time.Time) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil { t.Fatal(err) }
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil { t.Fatal(err) }
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil { t.Fatal(err) }
	certPath := filepath.Join(dir, name+".pem")
	keyPath := filepath.Join(dir, name+".key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil { t.Fatal(err) }
	return certPath, keyPath
}

func TestPanelDomainValidation(t *testing.T) {
	dir := withPanelDomainEnv(t)
	certs := filepath.Join(dir, "certs")
	goodCert, goodKey := writeTestCertificate(t, certs, "nas", "nas.example.com", time.Now().Add(30*24*time.Hour))
	otherCert, otherKey := writeTestCertificate(t, certs, "other", "other.example.com", time.Now().Add(30*24*time.Hour))
	expiredCert, expiredKey := writeTestCertificate(t, certs, "old", "nas.example.com", time.Now().Add(-time.Hour))
	outside := t.TempDir()
	outCert, outKey := writeTestCertificate(t, outside, "nas", "nas.example.com", time.Now().Add(30*24*time.Hour))
	routes := []ProxyRoute{{Domain: "jellyfin.example.com", Target: "http://127.0.0.1:8096"}}

	cases := []struct {
		name    string
		in      PanelDomain
		wantErr string
	}{
		{"zła domena", PanelDomain{Domain: "nas_example", TLSMode: "acme"}, "domena"},
		{"domena jest trasą proxy", PanelDomain{Domain: "Jellyfin.Example.com.", TLSMode: "acme"}, "Reverse Proxy"},
		{"nieznany tryb", PanelDomain{Domain: "nas.example.com", TLSMode: "magic"}, "tryb"},
		{"przekierowanie bez certyfikatu", PanelDomain{Domain: "nas.example.com", TLSMode: "none", ForceHTTPS: true}, "certyfikat"},
		{"zły e-mail", PanelDomain{Domain: "nas.example.com", TLSMode: "acme", ACMEEmail: "nie-mail"}, "e-mail"},
		{"własny poza katalogami", PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: outCert, KeyFile: outKey}, "katalog"},
		{"własny dla innej domeny", PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: otherCert, KeyFile: otherKey}, "nas.example.com"},
		{"własny wygasły", PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: expiredCert, KeyFile: expiredKey}, "wygas"},
		{"let's encrypt ok", PanelDomain{Domain: "NAS.example.com.", TLSMode: "acme", ACMEEmail: "admin@example.com", ForceHTTPS: true}, ""},
		{"własny ok", PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: goodCert, KeyFile: goodKey}, ""},
		{"pusta domena czyści", PanelDomain{Domain: "", TLSMode: "acme", ForceHTTPS: true}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validatePanelDomain(tc.in, routes)
			if tc.wantErr == "" {
				if err != nil { t.Fatalf("nieoczekiwany błąd: %v", err) }
				if tc.in.Domain != "" && got.Domain != "nas.example.com" { t.Fatalf("domena nie znormalizowana: %q", got.Domain) }
				if tc.in.Domain == "" && (got.TLSMode != "none" || got.ForceHTTPS) { t.Fatalf("pusta domena powinna wyłączyć TLS: %+v", got) }
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("oczekiwano błędu z %q, jest %v", tc.wantErr, err)
			}
		})
	}
}

func TestPanelDomainACMEHostPolicy(t *testing.T) {
	withPanelDomainEnv(t)
	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "acme"})
	if err := acmeHostPolicy(context.Background(), "NAS.example.com"); err != nil {
		t.Fatalf("domena panelu powinna być dozwolona: %v", err)
	}
	if err := acmeHostPolicy(context.Background(), "inna.example.com"); err == nil {
		t.Fatal("obca domena nie może dostać certyfikatu")
	}
	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "none"})
	if err := acmeHostPolicy(context.Background(), "nas.example.com"); err == nil {
		t.Fatal("tryb none nie może wystawiać certyfikatu")
	}
}

func TestPanelDomainCustomCertificateServed(t *testing.T) {
	dir := withPanelDomainEnv(t)
	cert, key := writeTestCertificate(t, filepath.Join(dir, "certs"), "nas", "nas.example.com", time.Now().Add(30*24*time.Hour))
	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: cert, KeyFile: key})
	s := &Server{}
	got, err := s.acmeTLSConfig().GetCertificate(&tls.ClientHelloInfo{ServerName: "nas.example.com"})
	if err != nil { t.Fatalf("panel powinien dostać własny certyfikat: %v", err) }
	if got.Leaf == nil || got.Leaf.DNSNames[0] != "nas.example.com" { t.Fatalf("zły certyfikat: %+v", got.Leaf) }
}

func TestPanelDomainHTTPSRedirect(t *testing.T) {
	dir := withPanelDomainEnv(t)
	cert, key := writeTestCertificate(t, filepath.Join(dir, "certs"), "nas", "nas.example.com", time.Now().Add(30*24*time.Hour))

	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "acme", ForceHTTPS: true})
	if panelHTTPSRedirect("nas.example.com") {
		t.Fatal("bez wystawionego certyfikatu nie wolno przekierowywać (odcięcie od panelu)")
	}
	setACMEState("nas.example.com", "issued", "ok", time.Now().Add(24*time.Hour))
	if !panelHTTPSRedirect("nas.example.com:80") { t.Fatal("po wystawieniu certyfikatu powinno przekierować") }
	if panelHTTPSRedirect("192.168.1.10") || panelHTTPSRedirect("192.168.1.10:80") {
		t.Fatal("wejście po IP musi zawsze działać")
	}

	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: cert, KeyFile: key, ForceHTTPS: true})
	if !panelHTTPSRedirect("nas.example.com") { t.Fatal("własny certyfikat jest gotowy — powinno przekierować") }
	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "custom", CertFile: cert, KeyFile: key, ForceHTTPS: false})
	if panelHTTPSRedirect("nas.example.com") { t.Fatal("przekierowanie wyłączone") }
}

func TestPanelDomainHandlerSavesOnlyValidConfig(t *testing.T) {
	withPanelDomainEnv(t)
	s := &Server{}
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/settings/panel-domain", strings.NewReader(body))
		rec := httptest.NewRecorder()
		s.handlePanelDomain(rec, req)
		return rec
	}
	if rec := post(`{"domain":"zła domena","tls_mode":"acme"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("oczekiwano 400, jest %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(panelDomainFile); err == nil { t.Fatal("błędna konfiguracja nie może trafić na dysk") }

	if rec := post(`{"domain":"nas.example.com","tls_mode":"none"}`); rec.Code != http.StatusOK {
		t.Fatalf("oczekiwano 200, jest %d: %s", rec.Code, rec.Body.String())
	}
	data, err := os.ReadFile(panelDomainFile)
	if err != nil { t.Fatalf("konfiguracja nie zapisana: %v", err) }
	var saved PanelDomain
	if err := json.Unmarshal(data, &saved); err != nil || saved.Domain != "nas.example.com" || saved.TLSMode != "none" {
		t.Fatalf("zły zapis: %s (%v)", data, err)
	}
	if got := currentPanelDomain(); got.Domain != "nas.example.com" { t.Fatalf("stan w pamięci nie odświeżony: %+v", got) }
}

func TestPanelDomainHTTPHandlerRedirectsOnlyPanelHost(t *testing.T) {
	withPanelDomainEnv(t)
	setCurrentPanelDomain(PanelDomain{Domain: "nas.example.com", TLSMode: "acme", ForceHTTPS: true})
	setACMEState("nas.example.com", "issued", "ok", time.Now().Add(24*time.Hour))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := (&Server{mux: mux}).proxyHTTPHandler()

	req := httptest.NewRequest(http.MethodGet, "http://nas.example.com/api/x?y=1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "https://nas.example.com/api/x?y=1" {
		t.Fatalf("oczekiwano 308 na https, jest %d %q", rec.Code, rec.Header().Get("Location"))
	}
	req = httptest.NewRequest(http.MethodGet, "http://192.168.1.10:8080/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot { t.Fatalf("wejście po IP powinno trafić do panelu, jest %d", rec.Code) }
}
