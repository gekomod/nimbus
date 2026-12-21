package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Ruch sieciowy z historią: co minutę liczniki fizycznych kart sieciowych (/proc/net/dev),
// sumy godzinowe z 31 dni i dzienne z ponad roku. Wirtualne interfejsy (Docker, mosty,
// VPN, maszyny wirtualne) pomijamy — ten sam ruch liczyłby się podwójnie.
// Alarmy: nagły skok wysyłania (np. wyciek danych, niezaplanowana kopia) i miesięczny limit.

type trafHour struct {
	T     int64  `json:"t"` // początek godziny (unix)
	Rx    uint64 `json:"rx"`
	Tx    uint64 `json:"tx"`
	PeakR uint64 `json:"pr"` // najwyższa minuta, bajty/s
	PeakT uint64 `json:"pt"`
}

type trafDay struct {
	D  string `json:"d"` // 2026-12-21 (czas serwera)
	Rx uint64 `json:"rx"`
	Tx uint64 `json:"tx"`
}

type trafSettings struct {
	SpikeAlerts bool    `json:"spike_alerts"`
	MonthLimit  float64 `json:"month_limit_gb"` // 0 = bez limitu
	MonthStart  int     `json:"month_start"`    // dzień rozpoczęcia okresu rozliczeniowego 1–28
}

type trafStore struct {
	BootID   string                `json:"boot_id"`
	Counters map[string][2]uint64  `json:"counters"` // ostatnie odczyty liczników
	Hours    map[string][]trafHour `json:"hours"`
	Days     map[string][]trafDay  `json:"days"`
	Settings trafSettings          `json:"settings"`
	Since    int64                 `json:"since"`
	// stan alarmów
	LastSpike  time.Time `json:"last_spike"`
	LimitLevel int       `json:"limit_level"` // 0, 80, 100 — w bieżącym okresie
	LimitFor   string    `json:"limit_for"`   // początek okresu, którego dotyczy LimitLevel
}

var (
	trafFile   = "/var/lib/nimbus/traffic.json"
	trafNow    = time.Now
	trafRead   = readIfaceStats
	trafBootID = func() string {
		b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
		return strings.TrimSpace(string(b))
	}
	trafPhysical = func(name string) bool {
		for _, p := range []string{"veth", "docker", "br-", "virbr", "vnet", "tap", "tun", "wg", "zt", "tailscale", "lo"} {
			if strings.HasPrefix(name, p) {
				return false
			}
		}
		_, err := os.Stat(filepath.Join("/sys/class/net", name, "device"))
		return err == nil
	}
	trafNotify = func(title, msg string) { dataProtectNotify(title, msg, "warn") }
	trafMu     sync.Mutex
	trafData   *trafStore
	trafSaved  time.Time
	trafRate   = map[string][2]uint64{} // ostatnia minuta, bajty/s
)

const (
	trafKeepHours = 31 * 24
	trafKeepDays  = 400
	gib           = 1 << 30
)

func trafLoad() *trafStore {
	if trafData != nil {
		return trafData
	}
	st := &trafStore{Settings: trafSettings{SpikeAlerts: true, MonthStart: 1}}
	if b, err := os.ReadFile(trafFile); err == nil {
		json.Unmarshal(b, st)
	}
	if st.Counters == nil {
		st.Counters = map[string][2]uint64{}
	}
	if st.Hours == nil {
		st.Hours = map[string][]trafHour{}
	}
	if st.Days == nil {
		st.Days = map[string][]trafDay{}
	}
	if st.Settings.MonthStart < 1 || st.Settings.MonthStart > 28 {
		st.Settings.MonthStart = 1
	}
	trafData = st
	return st
}

func trafSave(st *trafStore) {
	writeJSONFile(trafFile, st, 0o600)
	trafSaved = trafNow()
}

func trafHourOf(t time.Time) int64 { return t.Truncate(time.Hour).Unix() }

// trafPeriodStart: początek okresu rozliczeniowego, w którym leży t.
func trafPeriodStart(t time.Time, day int) time.Time {
	s := time.Date(t.Year(), t.Month(), day, 0, 0, 0, 0, t.Location())
	if t.Before(s) {
		s = s.AddDate(0, -1, 0)
	}
	return s
}

// trafSum: suma dni [from, to) ze wszystkich kart.
func trafSum(st *trafStore, iface string, from, to time.Time) (rx, tx uint64) {
	a, b := from.Format("2006-01-02"), to.Format("2006-01-02")
	for name, days := range st.Days {
		if iface != "" && iface != name {
			continue
		}
		for _, d := range days {
			if d.D >= a && d.D < b {
				rx += d.Rx
				tx += d.Tx
			}
		}
	}
	return
}

func trafGB(b float64) string {
	switch {
	case b >= 1000*gib:
		return fmt.Sprintf("%.1f TB", b/(1024*gib))
	case b >= 10*gib:
		return fmt.Sprintf("%.0f GB", b/gib)
	case b >= gib/10:
		return fmt.Sprintf("%.1f GB", b/gib)
	default:
		return fmt.Sprintf("%.0f MB", b/(1<<20))
	}
}

// trafAlerts: po zamknięciu godziny — skok wysyłania; co minutę — limit miesięczny.
func trafAlerts(st *trafStore, now time.Time, closedHour int64) {
	if st.Settings.SpikeAlerts && closedHour > 0 && now.Sub(st.LastSpike) > 6*time.Hour {
		var last uint64
		var prior []uint64
		hourTx := map[int64]uint64{}
		for _, hs := range st.Hours {
			for _, h := range hs {
				hourTx[h.T] += h.Tx
			}
		}
		last = hourTx[closedHour]
		cut := closedHour - 14*24*3600
		for t, v := range hourTx {
			if t >= cut && t < closedHour {
				prior = append(prior, v)
			}
		}
		if len(prior) >= 72 { // co najmniej 3 doby danych
			sort.Slice(prior, func(i, j int) bool { return prior[i] < prior[j] })
			p95 := prior[len(prior)*95/100]
			if last > 2*gib && last > 4*p95 {
				st.LastSpike = now
				trafNotify("Nietypowo dużo wysłanych danych",
					fmt.Sprintf("W ostatniej godzinie serwer wysłał %s — zwykle najwyżej %s na godzinę. Jeśli to nie kopia zapasowa ani udostępnianie, sprawdź Sieć → Ruch sieciowy i Bezpieczeństwo → Kto jest połączony.",
						trafGB(float64(last)), trafGB(float64(p95))))
			}
		}
	}
	if lim := st.Settings.MonthLimit; lim > 0 {
		ps := trafPeriodStart(now, st.Settings.MonthStart)
		key := ps.Format("2006-01-02")
		if st.LimitFor != key {
			st.LimitFor, st.LimitLevel = key, 0
		}
		rx, tx := trafSum(st, "", ps, now.AddDate(0, 0, 1))
		used := float64(rx+tx) / gib
		lv := 0
		if used >= lim {
			lv = 100
		} else if used >= lim*0.8 {
			lv = 80
		}
		if lv > st.LimitLevel {
			st.LimitLevel = lv
			title := "Zużyto 80% miesięcznego limitu danych"
			if lv == 100 {
				title = "Przekroczono miesięczny limit danych"
			}
			trafNotify(title, fmt.Sprintf("Od %s: %.1f GB z %.0f GB (pobrane %s, wysłane %s).", ps.Format("02.01"), used, lim, trafGB(float64(rx)), trafGB(float64(tx))))
		}
	}
}

// trafficTick — co minutę z harmonogramu.
func trafficTick() {
	cur := trafRead()
	if cur == nil {
		return
	}
	now := trafNow()
	boot := trafBootID()
	trafMu.Lock()
	defer trafMu.Unlock()
	st := trafLoad()
	if st.Since == 0 {
		st.Since = now.Unix()
	}
	sameBoot := boot != "" && boot == st.BootID
	hour := trafHourOf(now)
	day := now.Format("2006-01-02")
	var closed int64
	rates := map[string][2]uint64{}
	for name, c := range cur {
		if !trafPhysical(name) {
			continue
		}
		prev, ok := st.Counters[name]
		st.Counters[name] = c
		if !ok {
			continue // pierwszy odczyt — punkt odniesienia
		}
		var drx, dtx uint64
		switch {
		case c[0] >= prev[0] && c[1] >= prev[1] && sameBoot:
			drx, dtx = c[0]-prev[0], c[1]-prev[1]
		case !sameBoot:
			drx, dtx = c[0], c[1] // restart systemu: liczniki od zera
		default:
			continue // licznik się przekręcił/zresetował — pomijamy tę minutę
		}
		rates[name] = [2]uint64{drx / 60, dtx / 60}
		hs := st.Hours[name]
		if n := len(hs); n == 0 || hs[n-1].T != hour {
			if n > 0 && hs[n-1].T < hour {
				closed = hs[n-1].T
			}
			hs = append(hs, trafHour{T: hour})
		}
		h := &hs[len(hs)-1]
		h.Rx += drx
		h.Tx += dtx
		h.PeakR = max(h.PeakR, drx/60)
		h.PeakT = max(h.PeakT, dtx/60)
		if len(hs) > trafKeepHours {
			hs = hs[len(hs)-trafKeepHours:]
		}
		st.Hours[name] = hs
		ds := st.Days[name]
		if n := len(ds); n == 0 || ds[n-1].D != day {
			ds = append(ds, trafDay{D: day})
		}
		ds[len(ds)-1].Rx += drx
		ds[len(ds)-1].Tx += dtx
		if len(ds) > trafKeepDays {
			ds = ds[len(ds)-trafKeepDays:]
		}
		st.Days[name] = ds
	}
	trafRate = rates
	st.BootID = boot
	trafAlerts(st, now, closed)
	if closed > 0 || now.Sub(trafSaved) >= 10*time.Minute || !sameBoot {
		trafSave(st)
	}
}

// GET  /api/traffic?range=24h|7d|30d|12m&iface=
// POST /api/traffic/settings {spike_alerts, month_limit_gb, month_start}
func (s *Server) handleTraffic(w http.ResponseWriter, r *http.Request) {
	if strings.TrimPrefix(r.URL.Path, "/api/traffic") == "/settings" {
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req trafSettings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		if req.MonthLimit < 0 || req.MonthLimit > 1e6 || req.MonthStart < 1 || req.MonthStart > 28 {
			jsonErr(w, "limit 0–1 000 000 GB, dzień okresu 1–28", http.StatusBadRequest)
			return
		}
		trafMu.Lock()
		st := trafLoad()
		if st.Settings.MonthLimit != req.MonthLimit || st.Settings.MonthStart != req.MonthStart {
			st.LimitLevel, st.LimitFor = 0, ""
		}
		st.Settings = req
		trafSave(st)
		trafMu.Unlock()
		jsonOK(w, map[string]string{"status": "ok"})
		return
	}
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rng, iface := r.URL.Query().Get("range"), r.URL.Query().Get("iface")
	now := trafNow()
	loc := now.Location()
	trafMu.Lock()
	defer trafMu.Unlock()
	st := trafLoad()

	ifaces := []map[string]any{}
	names := []string{}
	for n := range st.Days {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		rt := trafRate[n]
		ifaces = append(ifaces, map[string]any{"name": n, "rx_rate": rt[0], "tx_rate": rt[1]})
	}

	type bucket struct {
		T      int64  `json:"t"`
		Rx     uint64 `json:"rx"`
		Tx     uint64 `json:"tx"`
		PeakRx uint64 `json:"peak_rx,omitempty"`
		PeakTx uint64 `json:"peak_tx,omitempty"`
	}
	var buckets []bucket
	switch rng {
	case "7d", "30d", "12m":
		n := 7
		if rng == "30d" {
			n = 30
		}
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		if rng == "12m" {
			first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
			for i := 11; i >= 0; i-- {
				a := first.AddDate(0, -i, 0)
				rx, tx := trafSum(st, iface, a, a.AddDate(0, 1, 0))
				buckets = append(buckets, bucket{T: a.Unix(), Rx: rx, Tx: tx})
			}
		} else {
			for i := n - 1; i >= 0; i-- {
				a := today.AddDate(0, 0, -i)
				rx, tx := trafSum(st, iface, a, a.AddDate(0, 0, 1))
				buckets = append(buckets, bucket{T: a.Unix(), Rx: rx, Tx: tx})
			}
		}
	default:
		rng = "24h"
		end := trafHourOf(now)
		by := map[int64]*bucket{}
		for i := int64(23); i >= 0; i-- {
			t := end - i*3600
			buckets = append(buckets, bucket{T: t})
		}
		for i := range buckets {
			by[buckets[i].T] = &buckets[i]
		}
		for n, hs := range st.Hours {
			if iface != "" && iface != n {
				continue
			}
			for _, h := range hs {
				if b := by[h.T]; b != nil {
					b.Rx += h.Rx
					b.Tx += h.Tx
					b.PeakRx += h.PeakR // suma szczytów kart — górne oszacowanie
					b.PeakTx += h.PeakT
				}
			}
		}
	}

	// rozkład według godzin doby — średnia z 30 dni (tylko godziny z danymi)
	type hourAvg struct {
		H  int    `json:"h"`
		Rx uint64 `json:"rx"`
		Tx uint64 `json:"tx"`
	}
	sum := map[int][3]uint64{} // rx, tx, liczba godzin
	perHour := map[int64][2]uint64{}
	for n, hs := range st.Hours {
		if iface != "" && iface != n {
			continue
		}
		for _, h := range hs {
			v := perHour[h.T]
			perHour[h.T] = [2]uint64{v[0] + h.Rx, v[1] + h.Tx}
		}
	}
	for t, v := range perHour {
		hh := time.Unix(t, 0).In(loc).Hour()
		x := sum[hh]
		sum[hh] = [3]uint64{x[0] + v[0], x[1] + v[1], x[2] + 1}
	}
	hours := []hourAvg{}
	for h := 0; h < 24; h++ {
		x := sum[h]
		a := hourAvg{H: h}
		if x[2] > 0 {
			a.Rx, a.Tx = x[0]/x[2], x[1]/x[2]
		}
		hours = append(hours, a)
	}

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	ps := trafPeriodStart(now, st.Settings.MonthStart)
	tot := func(a, b time.Time) map[string]uint64 {
		rx, tx := trafSum(st, iface, a, b)
		return map[string]uint64{"rx": rx, "tx": tx}
	}
	jsonOK(w, map[string]any{
		"range": rng, "iface": iface, "ifaces": ifaces, "buckets": buckets, "hours": hours, "since": st.Since,
		"settings": st.Settings,
		"totals": map[string]any{
			"today":     tot(today, today.AddDate(0, 0, 1)),
			"yesterday": tot(today.AddDate(0, 0, -1), today),
			"period":    tot(ps, today.AddDate(0, 0, 1)),
			"prev":      tot(ps.AddDate(0, -1, 0), ps),
		},
		"period_start": ps.Format("2006-01-02"),
	})
}
