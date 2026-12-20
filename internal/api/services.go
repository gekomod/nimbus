package api

import (
	"net/http"
)

// ── Load Balancer ─────────────────────────────────────────────────────────────

func (s *Server) handleLBStatus(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"nginx": serviceActive("nginx"), "haproxy": serviceActive("haproxy")})
}
func (s *Server) handleLBConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]string{"config": readFileStr("/etc/nginx/nginx.conf")})
	case http.MethodPost:
		// Wcześniej błędne JSON zapisywało pusty nginx.conf, a błąd zapisu był ignorowany.
		// Ta sama ścieżka co /webserver/config: walidacja, nginx -t na kopii, zapis z obsługą błędu.
		s.handleWebserverConfigSave(w, r)
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
func (s *Server) handleLBTest(w http.ResponseWriter, r *http.Request) {
	out, err := runCmd("nginx", "-t")
	jsonOK(w, map[string]any{"ok": err == nil, "output": out})
}
func (s *Server) handleLBApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("nginx", "-s", "reload")
	if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"status": "ok", "output": out})
}
