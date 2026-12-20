package api

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fcSeed: 10 dni punktów co 6 godz.; pula 1000 GB, przybywa perDay GB na dobę,
// na końcu zajęte usedEnd GB.
func fcSeed(now time.Time, usedEnd, perDay float64) {
	const gb = 1 << 30
	st := &histStore{Disks: map[string]histDisk{}, Vols: map[string]string{"zfs:tank": "pula tank", "mnt:/": "dysk systemowy (/)"}}
	for h := 240; h >= 0; h -= 6 {
		t := now.Add(-time.Duration(h) * time.Hour)
		used := usedEnd - perDay*float64(h)/24
		st.Points = append(st.Points, histPoint{T: t.Unix(), Vols: map[string]histVol{
			"zfs:tank": {Used: uint64(used * gb), Size: 1000 * gb},
			"mnt:/":    {Used: 20 * gb, Size: 100 * gb}, // stałe — bez prognozy
		}})
	}
	histMu.Lock()
	histData = st
	histMu.Unlock()
}

func TestForecastAlertsOncePerLevel(t *testing.T) {
	dir := t.TempDir()
	oldFile, oldNow, oldNotify, oldHist, oldData := fcStateFile, fcNow, dataProtectNotify, histFile, histData
	fcStateFile, histFile = filepath.Join(dir, "fc.json"), filepath.Join(dir, "hist.json")
	var notes []string
	dataProtectNotify = func(title, msg, sev string) { notes = append(notes, sev+": "+title+" | "+msg) }
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	fcNow = func() time.Time { return now }
	t.Cleanup(func() {
		fcStateFile, fcNow, dataProtectNotify, histFile = oldFile, oldNow, oldNotify, oldHist
		histMu.Lock()
		histData = oldData
		histMu.Unlock()
	})
	step := func(usedEnd, perDay float64) {
		now = now.Add(61 * time.Minute)
		fcSeed(now, usedEnd, perDay)
		forecastTick()
	}

	step(500, 5) // 100 dni — spokój
	if len(notes) != 0 {
		t.Fatalf("za wcześnie: %v", notes)
	}
	step(800, 10) // 20 dni — ostrzeżenie
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "warn: Kończy się miejsce: pula tank") || !strings.Contains(notes[0], "ok. 20 dni") || !strings.Contains(notes[0], "10.0 GB na dobę") {
		t.Fatalf("ostrzeżenie: %v", notes)
	}
	step(810, 10) // dalej ~19 dni — bez powtórki
	fcSeed(now, 990, 10)
	forecastTick() // ta sama chwila — mniej niż godzina od ostatniego, nic nie liczy
	if len(notes) != 1 {
		t.Fatalf("powtórka: %v", notes)
	}
	step(950, 10) // 5 dni — krytyczne
	if len(notes) != 2 || !strings.HasPrefix(notes[1], "crit: ") {
		t.Fatalf("krytyczne: %v", notes)
	}
	step(600, 10) // zrobiono miejsce: 40 dni — strefa przejściowa, nic
	step(960, 10) // znów 4 dni — poziom się nie zmienił, bez powtórki
	if len(notes) != 2 {
		t.Fatalf("w strefie przejściowej: %v", notes)
	}
	step(300, 5)  // 140 dni — rozbrojone
	step(850, 10) // 15 dni — ostrzeżenie może przyjść znowu
	if len(notes) != 3 || !strings.HasPrefix(notes[2], "warn: ") {
		t.Fatalf("po rozbrojeniu: %v", notes)
	}

	rec := httptest.NewRecorder()
	(&Server{}).handleForecast(rec, httptest.NewRequest("GET", "/api/history/forecast", nil))
	var out struct {
		Forecast []histForecast `json:"forecast"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Forecast) != 2 || out.Forecast[0].Key != "zfs:tank" || out.Forecast[0].DaysLeft == nil || out.Forecast[1].DaysLeft != nil {
		t.Fatalf("api: %s", rec.Body.String())
	}
}
