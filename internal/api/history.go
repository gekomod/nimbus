package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nimbus/internal/sys"
)

// Historia z 30 dni: co 15 minut jeden punkt — średnie CPU/RAM/obciążenie z próbek
// minutowych, najwyższa temperatura procesora, zajętość pul i dysków danych,
// temperatury dysków. Uśpionych dysków nie budzimy (smartctl -n standby).
// Na tej podstawie prognoza: „przy obecnym tempie pula zapełni się za …”.

const (
	histBucket = 15 * time.Minute
	histKeep   = 31 * 24 * time.Hour
)

type histVol struct {
	Used uint64 `json:"u"`
	Size uint64 `json:"s"`
}

type histPoint struct {
	T       int64              `json:"t"`
	CPU     float64            `json:"cpu"`
	CPUMax  float64            `json:"cpu_max"`
	Mem     float64            `json:"mem"`
	Load    float64            `json:"load"`
	CPUTemp float64            `json:"cpu_temp,omitempty"`
	Vols    map[string]histVol `json:"vols,omitempty"`
	Temps   map[string]float64 `json:"temps,omitempty"`
	Asleep  []string           `json:"asleep,omitempty"`
}

type histDisk struct {
	Name  string `json:"name"`
	Model string `json:"model,omitempty"`
}

type histStore struct {
	Points []histPoint         `json:"points"`
	Disks  map[string]histDisk `json:"disks"` // numer seryjny → nazwa i model (ostatnio widziane)
	Vols   map[string]string   `json:"vols"`  // klucz → opis (pula ZFS / punkt montowania)
}

type histAcc struct {
	bucket                     int64
	n                          int
	cpu, cpuMax, mem, load, ct float64
}

var (
	histFile = "/var/lib/nimbus/history-30d.json"
	histMu   sync.Mutex
	histData *histStore
	histCur  histAcc

	histAsync   = true
	histNow     = time.Now
	histRun     = runCmd
	histSSACLI  = getCachedSSACLIDiskMap
	histMounts  = cachedMounts
	histCPUTemp = func() float64 {
		tempHistory.mu.Lock()
		defer tempHistory.mu.Unlock()
		if n := len(tempHistory.CPU); n > 0 {
			return tempHistory.CPU[n-1]
		}
		return 0
	}
)

func histLoad() *histStore {
	if histData != nil {
		return histData
	}
	st := &histStore{}
	if b, err := os.ReadFile(histFile); err == nil {
		_ = json.Unmarshal(b, st)
	}
	if st.Disks == nil {
		st.Disks = map[string]histDisk{}
	}
	if st.Vols == nil {
		st.Vols = map[string]string{}
	}
	histData = st
	return st
}

func histBucketOf(t time.Time) int64 {
	return t.Unix() / int64(histBucket.Seconds()) * int64(histBucket.Seconds())
}

// histAddMinute — wywoływane co minutę przez kolektor metryk. Gdy minie granica
// 15 minut, zamyka poprzedni przedział (z odczytem pul i temperatur dysków).
func histAddMinute(cpu, mem, load float64) {
	now := histNow()
	b := histBucketOf(now)
	ct := histCPUTemp()
	histMu.Lock()
	var closed *histAcc
	if histCur.n > 0 && histCur.bucket != b {
		c := histCur
		closed = &c
		histCur = histAcc{}
	}
	if histCur.n == 0 {
		histCur.bucket = b
	}
	histCur.n++
	histCur.cpu += cpu
	histCur.mem += mem
	histCur.load += load
	histCur.cpuMax = math.Max(histCur.cpuMax, cpu)
	histCur.ct = math.Max(histCur.ct, ct)
	histMu.Unlock()
	if closed != nil {
		if histAsync {
			go histClose(*closed) // odczyt SMART nie może blokować minutowego kolektora
		} else {
			histClose(*closed)
		}
	}
}

func histClose(a histAcc) {
	n := float64(a.n)
	p := histPoint{T: a.bucket, CPU: r1(a.cpu / n), CPUMax: r1(a.cpuMax), Mem: r1(a.mem / n), Load: math.Round(a.load/n*100) / 100, CPUTemp: r1(a.ct)}
	vols, volNames := histSampleVols()
	temps, asleep, disks := histSampleDisks()
	p.Vols, p.Temps, p.Asleep = vols, temps, asleep

	histMu.Lock()
	st := histLoad()
	st.Points = append(st.Points, p)
	cut := histNow().Add(-histKeep).Unix()
	i := 0
	for i < len(st.Points) && st.Points[i].T < cut {
		i++
	}
	st.Points = st.Points[i:]
	for k, v := range volNames {
		st.Vols[k] = v
	}
	for sn, d := range disks {
		st.Disks[sn] = d
	}
	b, err := json.Marshal(st)
	histMu.Unlock()
	if err == nil {
		_ = writeFileAtomicMode(histFile, b, 0o644)
	}
}

func r1(v float64) float64 { return math.Round(v*10) / 10 }

// histSampleVols: pule ZFS oraz zwykłe systemy plików z danymi (bez tymczasowych i /boot).
func histSampleVols() (map[string]histVol, map[string]string) {
	vols, names := map[string]histVol{}, map[string]string{}
	if out, err := histRun("zpool", "list", "-Hp", "-o", "name,size,alloc"); err == nil {
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Fields(l)
			if len(f) != 3 {
				continue
			}
			size, e1 := strconv.ParseUint(f[1], 10, 64)
			used, e2 := strconv.ParseUint(f[2], 10, 64)
			if e1 == nil && e2 == nil && size > 0 {
				vols["zfs:"+f[0]] = histVol{used, size}
				names["zfs:"+f[0]] = "pula " + f[0]
			}
		}
	}
	for _, m := range histMounts() {
		if !histDataFS(m) {
			continue
		}
		vols["mnt:"+m.MountAt] = histVol{m.TotalB - m.FreeB, m.TotalB}
		names["mnt:"+m.MountAt] = m.MountAt
		if m.MountAt == "/" {
			names["mnt:/"] = "dysk systemowy (/)"
		}
	}
	return vols, names
}

func histDataFS(m sys.MountPoint) bool {
	switch m.FS {
	case "ext4", "ext3", "xfs", "btrfs", "f2fs", "ntfs", "ntfs3", "exfat", "vfat":
	default:
		return false
	}
	if m.TotalB < 1<<30 || m.MountAt == "/boot" || strings.HasPrefix(m.MountAt, "/boot/") || strings.HasPrefix(m.MountAt, "/snap/") {
		return false
	}
	return true
}

// histSampleDisks: temperatury dysków po numerze seryjnym. HP Smart Array — z pamięci
// podręcznej ssacli; pozostałe — smartctl -n standby (uśpiony dysk zostaje uśpiony).
func histSampleDisks() (map[string]float64, []string, map[string]histDisk) {
	temps, disks := map[string]float64{}, map[string]histDisk{}
	asleep := []string{}
	out, err := histRun("lsblk", "-d", "-J", "-o", "NAME,TYPE,SERIAL,MODEL")
	if err != nil {
		return temps, asleep, disks
	}
	var lb struct {
		Blockdevices []struct {
			Name, Type, Serial, Model string
		} `json:"blockdevices"`
	}
	if json.Unmarshal([]byte(out), &lb) != nil {
		return temps, asleep, disks
	}
	hp := histSSACLI()
	for _, d := range lb.Blockdevices {
		if d.Type != "disk" || strings.HasPrefix(d.Name, "zram") || strings.HasPrefix(d.Name, "loop") {
			continue
		}
		key := strings.TrimSpace(d.Serial)
		if key == "" {
			key = d.Name
		}
		if pd, ok := hp["/dev/"+d.Name]; ok {
			if t, ok := pd["temp"].(float64); ok && t > 0 {
				sn, _ := pd["serial"].(string)
				if sn = strings.TrimSpace(sn); sn != "" {
					key = sn
				}
				model, _ := pd["model"].(string)
				temps[key] = t
				disks[key] = histDisk{Name: d.Name, Model: strings.TrimSpace(model)}
				continue
			}
		}
		sout, _ := histRun("smartctl", "-n", "standby", "-A", "-j", "/dev/"+d.Name)
		disks[key] = histDisk{Name: d.Name, Model: strings.TrimSpace(d.Model)}
		if strings.Contains(strings.ToLower(sout), "standby mode") {
			asleep = append(asleep, key)
			continue
		}
		var sm struct {
			Temperature struct {
				Current float64 `json:"current"`
			} `json:"temperature"`
		}
		if json.Unmarshal([]byte(sout), &sm) == nil && sm.Temperature.Current > 0 && sm.Temperature.Current < 120 {
			temps[key] = sm.Temperature.Current
		}
	}
	sort.Strings(asleep)
	return temps, asleep, disks
}

// histMerge łączy kolejne punkty po `per` — średnie z średnich, maksima z maksimów,
// zajętość i temperatury z ostatniego punktu (temperatury dysku: maksimum w przedziale).
func histMerge(pts []histPoint, per int) []histPoint {
	if per <= 1 {
		return pts
	}
	// grupy wyrównane do czasu (nie do indeksów) — przerwa w danych nie skleja odległych punktów
	span := int64(per) * int64(histBucket.Seconds())
	res := []histPoint{}
	for i := 0; i < len(pts); {
		end := i + 1
		for end < len(pts) && pts[end].T/span == pts[i].T/span {
			end++
		}
		g := pts[i:end]
		i = end
		m := histPoint{T: g[0].T / span * span, Vols: g[len(g)-1].Vols, Temps: map[string]float64{}}
		asleep := map[string]bool{}
		for _, p := range g {
			m.CPU += p.CPU
			m.Mem += p.Mem
			m.Load += p.Load
			m.CPUMax = math.Max(m.CPUMax, p.CPUMax)
			m.CPUTemp = math.Max(m.CPUTemp, p.CPUTemp)
			for k, v := range p.Temps {
				m.Temps[k] = math.Max(m.Temps[k], v)
			}
			for _, a := range p.Asleep {
				asleep[a] = true
			}
		}
		n := float64(len(g))
		m.CPU, m.Mem, m.Load = r1(m.CPU/n), r1(m.Mem/n), math.Round(m.Load/n*100)/100
		for a := range asleep {
			if _, ok := m.Temps[a]; !ok {
				m.Asleep = append(m.Asleep, a)
			}
		}
		sort.Strings(m.Asleep)
		res = append(res, m)
	}
	return res
}

type histForecast struct {
	Key       string   `json:"key"`
	Name      string   `json:"name"`
	Used      uint64   `json:"used"`
	Size      uint64   `json:"size"`
	PerDay    float64  `json:"per_day"`   // bajty na dobę (ujemne = ubywa)
	DaysLeft  *float64 `json:"days_left"` // nil = nie zapełni się przy obecnym tempie
	SpanDays  float64  `json:"span_days"` // z ilu dni liczona prognoza
	Uncertain bool     `json:"uncertain"` // za mało danych (< 3 dni)
}

// histForecasts: prosta regresja liniowa zajętości z ostatnich 30 dni.
func histForecasts(pts []histPoint, names map[string]string) []histForecast {
	type xy struct{ x, y float64 }
	series := map[string][]xy{}
	last := map[string]histVol{}
	for _, p := range pts {
		for k, v := range p.Vols {
			series[k] = append(series[k], xy{float64(p.T) / 86400, float64(v.Used)})
			last[k] = v
		}
	}
	res := []histForecast{}
	for k, s := range series {
		f := histForecast{Key: k, Name: names[k], Used: last[k].Used, Size: last[k].Size}
		if f.Name == "" {
			f.Name = k
		}
		if len(s) >= 2 {
			f.SpanDays = s[len(s)-1].x - s[0].x
			var sx, sy, sxx, sxy float64
			for _, v := range s {
				sx += v.x
				sy += v.y
			}
			n := float64(len(s))
			mx, my := sx/n, sy/n
			for _, v := range s {
				sxx += (v.x - mx) * (v.x - mx)
				sxy += (v.x - mx) * (v.y - my)
			}
			if sxx > 0 {
				f.PerDay = sxy / sxx
			}
		}
		f.Uncertain = f.SpanDays < 3
		// rośnie o więcej niż 0,01% pojemności na dobę — inaczej to szum
		if f.PerDay > float64(f.Size)*0.0001 && f.Size > f.Used {
			d := float64(f.Size-f.Used) / f.PerDay
			f.DaysLeft = &d
		}
		res = append(res, f)
	}
	sort.Slice(res, func(a, b int) bool {
		if (res[a].Key[:3] == "zfs") != (res[b].Key[:3] == "zfs") {
			return res[a].Key[:3] == "zfs"
		}
		return res[a].Key < res[b].Key
	})
	return res
}

// plTimeLeft: „ok. 4 mies.”, „ok. 12 dni”, „ponad 10 lat”.
func plTimeLeft(days float64) string {
	switch {
	case days > 3650:
		return "ponad 10 lat"
	case days >= 730:
		return fmt.Sprintf("ok. %.0f lat", days/365)
	case days >= 365:
		return "ok. rok"
	case days >= 60:
		return fmt.Sprintf("ok. %.0f mies.", days/30.4)
	case days >= 2:
		return fmt.Sprintf("ok. %.0f dni", days)
	default:
		return "mniej niż 2 dni"
	}
}

// histForecastFor — prognoza dla jednej puli/punktu montowania (raport tygodniowy).
func histForecastFor(key string) (histForecast, bool) {
	histMu.Lock()
	st := histLoad()
	pts := append([]histPoint(nil), st.Points...)
	names := map[string]string{key: st.Vols[key]}
	histMu.Unlock()
	for _, f := range histForecasts(pts, names) {
		if f.Key == key {
			return f, true
		}
	}
	return histForecast{}, false
}

// /api/history?days=1|7|30
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	per := 0
	switch days {
	case 1:
		per = 1 // 15 min
	case 7:
		per = 4 // 1 h
	default:
		days, per = 30, 8 // 2 h
	}
	histMu.Lock()
	st := histLoad()
	cut := histNow().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	pts := []histPoint{}
	for _, p := range st.Points {
		if p.T >= cut {
			pts = append(pts, p)
		}
	}
	all := append([]histPoint(nil), st.Points...)
	disks := map[string]histDisk{}
	for k, v := range st.Disks {
		disks[k] = v
	}
	vols := map[string]string{}
	for k, v := range st.Vols {
		vols[k] = v
	}
	histMu.Unlock()
	first := int64(0)
	if len(all) > 0 {
		first = all[0].T
	}
	jsonOK(w, map[string]any{
		"days": days, "step": per * int(histBucket.Seconds()), "points": histMerge(pts, per),
		"disks": disks, "vols": vols, "forecast": histForecasts(all, vols), "since": first,
	})
}
