package api

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type proxyCertificateOption struct {
	Name string `json:"name"`
	CertFile string `json:"cert_file"`
	KeyFile string `json:"key_file"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Domains []string `json:"domains,omitempty"`
}

var certificateRoots = []string{"/etc/letsencrypt/live", "/etc/ssl/certs", "/usr/local/share/ca-certificates", "/var/lib/nimbus/certificates"}
var privateKeyRoots = []string{"/etc/letsencrypt/live", "/etc/ssl/private", "/etc/ssl/certs", "/var/lib/nimbus/certificates"}

func pathWithinRoots(path string, roots []string) bool {
	abs, err := filepath.Abs(filepath.Clean(path)); if err != nil { return false }
	for _, root := range roots {
		base, err := filepath.Abs(root); if err == nil && (abs == base || strings.HasPrefix(abs, base+string(os.PathSeparator))) { return true }
	}
	return false
}

func loadCustomProxyCertificate(route ProxyRoute) (*tls.Certificate, error) {
	if !pathWithinRoots(route.CertFile, certificateRoots) || !pathWithinRoots(route.KeyFile, privateKeyRoots) {
		return nil, os.ErrPermission
	}
	pair, err := tls.LoadX509KeyPair(route.CertFile, route.KeyFile); if err != nil { return nil, err }
	if len(pair.Certificate) == 0 { return nil, os.ErrInvalid }
	leaf, err := x509.ParseCertificate(pair.Certificate[0]); if err != nil { return nil, err }
	if err := leaf.VerifyHostname(route.Domain); err != nil { return nil, err }
	if time.Now().After(leaf.NotAfter) { return nil, os.ErrInvalid }
	pair.Leaf = leaf
	return &pair, nil
}

func (s *Server) handleProxyCertificates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	seen := map[string]bool{}
	options := make([]proxyCertificateOption, 0)
	add := func(certPath, keyPath, name string) {
		if seen[certPath+"|"+keyPath] || !pathWithinRoots(certPath, certificateRoots) || !pathWithinRoots(keyPath, privateKeyRoots) { return }
		pair, err := tls.LoadX509KeyPair(certPath, keyPath); if err != nil || len(pair.Certificate)==0 { return }
		leaf, err := x509.ParseCertificate(pair.Certificate[0]); if err != nil { return }
		seen[certPath+"|"+keyPath] = true
		options = append(options, proxyCertificateOption{Name:name, CertFile:certPath, KeyFile:keyPath, ExpiresAt:leaf.NotAfter.UTC().Format(time.RFC3339), Domains:leaf.DNSNames})
	}
	for _, root := range certificateRoots {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil { return nil }; if d.IsDir() { return nil }
			if strings.HasSuffix(path, ".pem") || strings.HasSuffix(path, ".crt") {
				dir := filepath.Dir(path); base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
				for _, keyName := range []string{"privkey.pem", base+".key", base+"-key.pem"} { key := filepath.Join(dir,keyName); if _,e:=os.Stat(key); e==nil { add(path,key,filepath.Base(dir)+" · "+base) } }
				for _, keyRoot := range privateKeyRoots { for _, keyName := range []string{base+".key",base+"-key.pem"} { key:=filepath.Join(keyRoot,keyName); if _,e:=os.Stat(key); e==nil { add(path,key,filepath.Base(dir)+" · "+base) } } }
			}
			return nil
		})
	}
	jsonOK(w, map[string]any{"certificates":options})
}
