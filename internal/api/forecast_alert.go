package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"
)

// Ostrzeżenia o zapełnieniu: prognoza (histForecasts) sprawdzana co godzinę. Powiadomienie
// raz przy przekroczeniu progu 30 dni i drugi raz przy 7 dniach — bez codziennego
// powtarzania. Gdy tempo spadnie (ponad 45 dni) albo ktoś zrobi miejsce, ostrzeżenie
// „rozbraja się” i może przyjść ponownie w przyszłości.

const (
	fcWarnDays  = 30
	fcCritDays  = 7
	fcResetDays = 45
)

type fcAlertState struct {
	LastRun time.Time      `json:"last_run"`
	Level   map[string]int `json:"level"` // klucz → 0 brak, 1 (≤30 dni), 2 (≤7 dni)
}

var (
	fcStateFile = "/var/lib/nimbus/forecast-alerts.json"
	fcNow       = time.Now
	fcMu        sync.Mutex
)

func fcCurrent() []histForecast {
	histMu.Lock()
	st := histLoad()
	pts := append([]histPoint(nil), st.Points...)
	names := map[string]string{}
	for k, v := range st.Vols {
		names[k] = v
	}
	histMu.Unlock()
	return histForecasts(pts, names)
}

func fcLevel(f histForecast) int {
	if f.Uncertain || f.DaysLeft == nil {
		return 0
	}
	switch d := *f.DaysLeft; {
	case d <= fcCritDays:
		return 2
	case d <= fcWarnDays:
		return 1
	case d <= fcResetDays:
		return -1 // strefa przejściowa: poziom bez zmian
	}
	return 0
}

func fcPerDay(b float64) string {
	const gb = 1 << 30
	if b >= 100*gb {
		return fmt.Sprintf("%.0f GB", b/gb)
	}
	if b >= gb {
		return fmt.Sprintf("%.1f GB", b/gb)
	}
	return fmt.Sprintf("%.0f MB", b/(1<<20))
}

// forecastTick — co minutę z harmonogramu, liczy raz na godzinę.
func forecastTick() {
	fcMu.Lock()
	defer fcMu.Unlock()
	var st fcAlertState
	if b, err := os.ReadFile(fcStateFile); err == nil {
		json.Unmarshal(b, &st)
	}
	now := fcNow()
	if now.Sub(st.LastRun) < time.Hour {
		return
	}
	st.LastRun = now
	if st.Level == nil {
		st.Level = map[string]int{}
	}
	seen := map[string]bool{}
	for _, f := range fcCurrent() {
		seen[f.Key] = true
		lv := fcLevel(f)
		if lv < 0 {
			continue
		}
		prev := st.Level[f.Key]
		if lv > prev {
			title := "Kończy się miejsce: " + f.Name
			sev := "warn"
			if lv == 2 {
				sev = "crit"
			}
			free := float64(f.Size - f.Used)
			msg := fmt.Sprintf("Przybywa ok. %s na dobę — przy tym tempie %s zapełni się za %s (wolne %s). Sprawdź, co zajmuje miejsce, albo dołóż dysk.",
				fcPerDay(f.PerDay), f.Name, plTimeLeft(*f.DaysLeft), fcPerDay(free))
			dataProtectNotify(title, msg, sev)
		}
		st.Level[f.Key] = lv
	}
	for k := range st.Level {
		if !seen[k] {
			delete(st.Level, k)
		}
	}
	writeJSONFile(fcStateFile, st, 0o600)
}

// GET /api/history/forecast — sama prognoza (lekka, dla pulpitu i ekranu dysków).
func (s *Server) handleForecast(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	jsonOK(w, map[string]any{"forecast": fcCurrent(), "warn_days": fcWarnDays})
}
