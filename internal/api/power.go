package api

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// powerRun — wywoływane po wysłaniu odpowiedzi (serwer zaraz się wyłącza), więc błąd można tylko zalogować
func powerRun(args ...string) {
	if out, err := runCmd("systemctl", args...); err != nil {
		log.Printf("power: systemctl %s: %s", strings.Join(args, " "), dockerCommandError(out, err))
	}
}

func (s *Server) handlePowerAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { Action string `json:"action"` }
	if json.NewDecoder(r.Body).Decode(&req) != nil { jsonErr(w,"nieprawidłowe dane",400);return }
	switch req.Action { case "poweroff", "shutdown", "reboot", "restart", "suspend", "hibernate": default: jsonErr(w,"nieznana akcja zasilania",400);return }
	jsonOK(w, map[string]string{"status": "ok"})
	go func() {
		time.Sleep(500 * time.Millisecond)
		switch req.Action {
		case "poweroff", "shutdown":
			cfg := getStartupConfig()
			if cfg.NotifyShutdown {
				sendStartupNotif("🔴 Serwer NAS — wyłączanie", "Serwer Nimbus zostaje teraz wyłączony.")
				time.Sleep(2 * time.Second)
			}
			saveStartupState()
			powerRun("poweroff")
		case "reboot", "restart":
			cfg := getStartupConfig()
			if cfg.NotifyShutdown {
				sendStartupNotif("🔄 Serwer NAS — restart", "Serwer Nimbus jest restartowany. Za chwilę wróci online.")
				time.Sleep(2 * time.Second)
			}
			saveStartupState()
			powerRun("reboot")
		case "suspend":   powerRun("suspend")
		case "hibernate": powerRun("hibernate")
		}
	}()
}

func (s *Server) handlePowerHistory(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("last", "-x", "shutdown", "reboot")
	jsonOK(w, map[string]any{"history": strings.Split(out, "\n")})
}

func (s *Server) handlePowerSchedules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:  jsonOK(w, map[string]any{"schedules": []any{}})
	// Stub — wcześniej zwracał "ok" choć niczego nie zapisywał
	case http.MethodPost: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePowerScheduleItem(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:    jsonOK(w, map[string]any{})
	case http.MethodPut, http.MethodDelete: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// ── Energy ───────────────────────────────────────────────────────────────────

func (s *Server) handleEnergyStatus(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"status": "ok", "source": "ac"})
}

func (s *Server) handleEnergyHistory(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"history": []any{}})
}

func (s *Server) handleEnergyDevices(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"devices": []any{}})
}

func (s *Server) handleEnergyRate(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:  jsonOK(w, map[string]any{"rate": 0.0, "currency": "USD"})
	case http.MethodPost: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// ── UPS ──────────────────────────────────────────────────────────────────────

func (s *Server) handleUPSStatus(w http.ResponseWriter, r *http.Request) {
	upsStatusHandler(w, r)
}

func (s *Server) handleUPSDetails(w http.ResponseWriter, r *http.Request) {
	upsInfoHandler(w, r)
}

func (s *Server) handleUPSConfig(w http.ResponseWriter, r *http.Request) {
	upsConfigHandler(w, r)
}

// handleUPSConfigNUT — alias /ups/config/nut dla /api/ups/nut-config. Wcześniej POST
// niczego nie zapisywał (trzy pola miały ten sam tag JSON), a zwracał "ok".
func (s *Server) handleUPSConfigNUT(w http.ResponseWriter, r *http.Request) {
	s.handleUPSNutConfig(w, r)
}

func (s *Server) handleUPSEvents(w http.ResponseWriter, r *http.Request) {
	upsEventsHandler(w, r)
}

func (s *Server) handleUPSLogs(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("journalctl", "-u", "nut-server", "-n", "100", "--no-pager")
	jsonOK(w, map[string]any{"logs": strings.Split(out, "\n")})
}

func (s *Server) handleUPSServiceRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if out, err := runCmd("systemctl", "restart", "nut-server", "nut-monitor"); err != nil {
		jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return
	}
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleUPSTest(w http.ResponseWriter, r *http.Request) {
	upsCommandHandler(w, r)
}

// ── Wake-on-LAN ──────────────────────────────────────────────────────────────

func (s *Server) handleWoLConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:  jsonOK(w, map[string]any{})
	case http.MethodPost: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleWoLDevices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:  jsonOK(w, map[string]any{"devices": []any{}})
	case http.MethodPost: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleWoLDeviceItem(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:    jsonOK(w, map[string]any{})
	case http.MethodPut, http.MethodDelete: jsonErr(w, "funkcja nie jest jeszcze zaimplementowana", http.StatusNotImplemented)
	default: jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleWoLWake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { MAC, IP, Interface string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	if req.MAC == "" { jsonErr(w, "mac required", http.StatusBadRequest); return }
	if _, err := net.ParseMAC(req.MAC); err != nil { jsonErr(w, "nieprawidłowy adres MAC", http.StatusBadRequest); return }
	if req.IP != "" && net.ParseIP(req.IP) == nil { jsonErr(w, "nieprawidłowy adres IP", http.StatusBadRequest); return }
	args := []string{req.MAC}
	if req.IP != "" { args = append([]string{"-i", req.IP}, args...) }
	out, err := runCmd("wakeonlan", args...)
	if err != nil {
		// Fallback do etherwake
		out, err = runCmd("etherwake", req.MAC)
	}
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]any{"ok": true, "output": out})
}
