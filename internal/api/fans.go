package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HPE iLO 4 unlocked exposes the common OEM fan override commands through IPMI.
// We deliberately clamp manual duty to 20..100% to reduce the risk of overheating.
const (
	hpeFanMinPercent = 20
	hpeFanMaxPercent = 100
)

type fanControlRequest struct {
	Percent int `json:"percent"`
	Mode    string `json:"mode"`
}

func runHPEFanCommand(args ...string) (string, error) {
	if !ipmiBinaryPresent() {
		return "", fmt.Errorf("brak ipmitool; zainstaluj pakiet ipmitool")
	}
	return ipmiRun(args...)
}

func (s *Server) handleFanControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req fanControlRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonErr(w, "nieprawidłowy JSON", http.StatusBadRequest)
		return
	}
	if req.Percent < hpeFanMinPercent || req.Percent > hpeFanMaxPercent {
		jsonErr(w, fmt.Sprintf("dozwolony zakres ręczny to %d–%d%%", hpeFanMinPercent, hpeFanMaxPercent), http.StatusBadRequest)
		return
	}
	// First enable manual mode, then set all fan zones (channel 0xff).
	if _, err := runHPEFanCommand("raw", "0x30", "0x30", "0x01", "0x00"); err != nil {
		jsonErr(w, "iLO nie przyjęło trybu ręcznego: "+err.Error(), http.StatusBadGateway)
		return
	}
	hex := fmt.Sprintf("0x%02x", req.Percent)
	out, err := runHPEFanCommand("raw", "0x30", "0x30", "0x02", "0xff", hex)
	if err != nil {
		// Best effort restore automatic control if setting duty failed.
		_, _ = runHPEFanCommand("raw", "0x30", "0x30", "0x01", "0x01")
		jsonErr(w, "iLO nie przyjęło prędkości; przywrócono próbę sterowania automatycznego: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonOK(w, map[string]any{
		"ok": true, "mode": "manual", "percent": req.Percent,
		"output": strings.TrimSpace(out),
		"warning": "Monitoruj temperatury CPU, pamięci i kontrolera. W razie wątpliwości przywróć tryb Auto.",
	})
}

func (s *Server) handleFanAuto(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	out, err := runHPEFanCommand("raw", "0x30", "0x30", "0x01", "0x01")
	if err != nil {
		jsonErr(w, "nie udało się przywrócić automatycznego sterowania iLO: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonOK(w, map[string]any{"ok": true, "mode": "auto", "output": strings.TrimSpace(out)})
}

func (s *Server) handleFanAutoStatus(w http.ResponseWriter, r *http.Request) {
	out, err := runHPEFanCommand("raw", "0x30", "0x30", "0x01", "0x02")
	if err != nil {
		jsonOK(w, map[string]any{
			"ok": false, "supported": false,
			"message": "Nie można wiarygodnie odczytać trybu z tej wersji iLO; nie zmieniono ustawień.",
			"error": err.Error(),
		})
		return
	}
	jsonOK(w, map[string]any{"ok": true, "supported": true, "raw": strings.TrimSpace(out)})
}

func (s *Server) handleFanConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	jsonOK(w, map[string]any{
		"controller": "HPE iLO 4 (unlocked)",
		"manual_min_percent": hpeFanMinPercent,
		"manual_max_percent": hpeFanMaxPercent,
		"supports_manual_override": true,
		"auto_restore": true,
		"note": "Sterowanie zależy od wersji zmodyfikowanego firmware iLO. Nie ustawiaj zbyt niskich obrotów; kontroluj temperatury i alarmy.",
	})
}

func (s *Server) handleFanDebug(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	start := time.Now()
	sensorOut, sensorErr := runHPEFanCommand("sensor", "list")
	rawOut, rawErr := runHPEFanCommand("raw", "0x30", "0x30", "0x01", "0x02")
	_, whichErr := runHPEFanCommand("mc", "info")
	jsonOK(w, map[string]any{
		"ipmitool_available": ipmiBinaryPresent(),
		"bmc_reachable": whichErr == nil,
		"sensor_error": errStr(sensorErr),
		"sensor_output": sensorOut,
		"mode_query_error": errStr(rawErr),
		"mode_query_output": rawOut,
		"elapsed_ms": time.Since(start).Milliseconds(),
	})
}

// Prevent accidental acceptance of numeric strings in API requests from masking bad clients.
func parseFanPercent(value string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil { return 0, err }
	if v < hpeFanMinPercent || v > hpeFanMaxPercent {
		return 0, fmt.Errorf("wartość poza zakresem %d–%d%%", hpeFanMinPercent, hpeFanMaxPercent)
	}
	return v, nil
}
