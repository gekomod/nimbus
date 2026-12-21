package api

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type trafFake struct {
	now   time.Time
	boot  string
	ctr   map[string][2]uint64
	notes []string
}

func trafSetup(t *testing.T) *trafFake {
	t.Helper()
	f := &trafFake{now: time.Date(2026, 12, 1, 0, 0, 30, 0, time.Local), boot: "boot-1", ctr: map[string][2]uint64{"eth0": {1000, 1000}, "docker0": {5, 5}, "veth12": {7, 7}}}
	oldFile, oldNow, oldRead, oldBoot, oldPhys, oldNotify := trafFile, trafNow, trafRead, trafBootID, trafPhysical, trafNotify
	trafFile = filepath.Join(t.TempDir(), "traffic.json")
	trafNow = func() time.Time { return f.now }
	trafRead = func() map[string][2]uint64 {
		m := map[string][2]uint64{}
		for k, v := range f.ctr {
			m[k] = v
		}
		return m
	}
	trafBootID = func() string { return f.boot }
	trafPhysical = func(n string) bool { return n == "eth0" || n == "eth1" }
	trafNotify = func(title, msg string) { f.notes = append(f.notes, title+" | "+msg) }
	trafData, trafSaved = nil, time.Time{}
	t.Cleanup(func() {
		trafFile, trafNow, trafRead, trafBootID, trafPhysical, trafNotify = oldFile, oldNow, oldRead, oldBoot, oldPhys, oldNotify
		trafData = nil
	})
	return f
}

// minute: przesuwa zegar o minutę i dodaje ruch do eth0.
func (f *trafFake) minute(rx, tx uint64) {
	f.now = f.now.Add(time.Minute)
	c := f.ctr["eth0"]
	f.ctr["eth0"] = [2]uint64{c[0] + rx, c[1] + tx}
	trafficTick()
}

func trafGet(t *testing.T, q string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{}).handleTraffic(rec, httptest.NewRequest("GET", "/api/traffic?"+q, nil))
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestTrafficCountingAndTotals(t *testing.T) {
	f := trafSetup(t)
	trafficTick() // punkt odniesienia — bez ruchu
	f.minute(600, 60)
	f.minute(1200, 120)
	trafMu.Lock()
	h := trafData.Hours["eth0"]
	_, virt := trafData.Hours["docker0"]
	trafMu.Unlock()
	if len(h) != 1 || h[0].Rx != 1800 || h[0].Tx != 180 || h[0].PeakR != 20 || virt {
		t.Fatalf("godziny: %+v wirtualne=%v", h, virt)
	}

	// restart panelu bez restartu systemu: ruch z przerwy też policzony
	trafData = nil
	f.now = f.now.Add(10 * time.Minute)
	f.ctr["eth0"] = [2]uint64{f.ctr["eth0"][0] + 5000, f.ctr["eth0"][1]}
	trafficTick()
	// restart systemu: liczniki od zera, liczymy od nowa
	f.boot = "boot-2"
	f.now = f.now.Add(time.Minute)
	f.ctr["eth0"] = [2]uint64{300, 30}
	trafficTick()
	trafMu.Lock()
	day := trafData.Days["eth0"][0]
	trafMu.Unlock()
	if day.Rx != 1800+5000+300 || day.Tx != 180+30 {
		t.Fatalf("doba: %+v", day)
	}

	// kolejny dzień i godziny
	f.now = time.Date(2026, 12, 2, 9, 0, 30, 0, time.Local)
	trafficTick()
	f.minute(6000, 600)
	g := trafGet(t, "range=24h")
	tot := g["totals"].(map[string]any)
	if tot["today"].(map[string]any)["rx"].(float64) != 6000 || tot["yesterday"].(map[string]any)["rx"].(float64) != 7100 || tot["period"].(map[string]any)["rx"].(float64) != 13100 {
		t.Fatalf("sumy: %v", tot)
	}
	b := g["buckets"].([]any)
	if len(b) != 24 || b[23].(map[string]any)["rx"].(float64) != 6000 {
		t.Fatalf("24h: %v", b[23])
	}
	if d := trafGet(t, "range=7d")["buckets"].([]any); len(d) != 7 || d[5].(map[string]any)["tx"].(float64) != 210 {
		t.Fatalf("7d: %v", d)
	}
	if m := trafGet(t, "range=12m")["buckets"].([]any); len(m) != 12 || m[11].(map[string]any)["rx"].(float64) != 13100 {
		t.Fatalf("12m: %v", m)
	}
	if ifs := g["ifaces"].([]any); len(ifs) != 1 || ifs[0].(map[string]any)["name"] != "eth0" {
		t.Fatalf("karty: %v", ifs)
	}
	if hrs := g["hours"].([]any); len(hrs) != 24 || hrs[9].(map[string]any)["rx"].(float64) != 6000 {
		t.Fatalf("godziny doby: %v", hrs[9])
	}
}

func TestTrafficSpikeAndMonthLimit(t *testing.T) {
	f := trafSetup(t)
	trafficTick()
	// 4 doby spokojnego ruchu: 100 MB wysłane na godzinę
	for i := 0; i < 4*24; i++ {
		f.now = f.now.Add(time.Hour)
		c := f.ctr["eth0"]
		f.ctr["eth0"] = [2]uint64{c[0] + 200<<20, c[1] + 100<<20}
		trafficTick()
	}
	if len(f.notes) != 0 {
		t.Fatalf("fałszywy alarm: %v", f.notes)
	}
	// nagle 20 GB w godzinę (w ciągu godziny po minutach), potem zamknięcie godziny
	for i := 0; i < 59; i++ {
		f.minute(0, 20*gib/59)
	}
	f.now = f.now.Add(2 * time.Minute)
	trafficTick()
	if len(f.notes) != 1 || !strings.HasPrefix(f.notes[0], "Nietypowo dużo wysłanych danych | W ostatniej godzinie serwer wysłał 20 GB") {
		t.Fatalf("skok: %v", f.notes)
	}
	// kolejna duża godzina w ciągu 6 godzin — bez powtórki
	for i := 0; i < 60; i++ {
		f.minute(0, 20*gib/60)
	}
	f.now = f.now.Add(time.Minute)
	trafficTick()
	if len(f.notes) != 1 {
		t.Fatalf("powtórka: %v", f.notes)
	}

	// limit miesięczny: 60 GB, okres od 1. dnia
	rec := httptest.NewRecorder()
	(&Server{}).handleTraffic(rec, httptest.NewRequest("POST", "/api/traffic/settings", strings.NewReader(`{"spike_alerts":true,"month_limit_gb":60,"month_start":1}`)))
	if rec.Code != 200 {
		t.Fatalf("ustawienia %d", rec.Code)
	}
	f.minute(1, 1) // ~61 GB zużyte → od razu 100% (jedno powiadomienie, nie dwa)
	if len(f.notes) != 2 || !strings.HasPrefix(f.notes[1], "Przekroczono miesięczny limit danych") {
		t.Fatalf("limit: %v", f.notes)
	}
	f.minute(1, 1)
	if len(f.notes) != 2 {
		t.Fatalf("limit powtórzony: %v", f.notes)
	}
	rec = httptest.NewRecorder()
	(&Server{}).handleTraffic(rec, httptest.NewRequest("POST", "/api/traffic/settings", strings.NewReader(`{"month_limit_gb":10,"month_start":31}`)))
	if rec.Code != 400 {
		t.Fatal("dzień 31")
	}
	if p := trafPeriodStart(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC), 10); p.Format("2006-01-02") != "2026-11-10" {
		t.Fatalf("okres: %v", p)
	}
}
