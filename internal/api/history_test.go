package api

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nimbus/internal/sys"
)

func histTestWorld(t *testing.T) (*time.Time, *[]string) {
	t.Helper()
	o1, o2, o3, o4, o5, o6 := histFile, histNow, histRun, histSSACLI, histMounts, histCPUTemp
	t.Cleanup(func() {
		histFile, histNow, histRun, histSSACLI, histMounts, histCPUTemp = o1, o2, o3, o4, o5, o6
		histData, histCur, histAsync = nil, histAcc{}, true
	})
	histData, histCur, histAsync = nil, histAcc{}, false
	histFile = filepath.Join(t.TempDir(), "history.json")
	now := time.Date(2026, 12, 20, 10, 0, 30, 0, time.UTC)
	histNow = func() time.Time { return now }
	histCPUTemp = func() float64 { return 55 }
	histMounts = func() []sys.MountPoint {
		return []sys.MountPoint{
			{MountAt: "/", FS: "ext4", TotalB: 100 << 30, FreeB: 60 << 30},
			{MountAt: "/boot", FS: "ext4", TotalB: 2 << 30, FreeB: 1 << 30},
			{MountAt: "/run", FS: "tmpfs", TotalB: 4 << 30, FreeB: 4 << 30},
		}
	}
	histSSACLI = func() map[string]map[string]interface{} {
		return map[string]map[string]interface{}{"/dev/sdc": {"temp": 38.0, "serial": "HP0003", "model": "EG0600"}}
	}
	cmds := []string{}
	histRun = func(name string, args ...string) (string, error) {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		switch name {
		case "zpool":
			return "tank\t8000000000000\t2000000000000\n", nil
		case "lsblk":
			return `{"blockdevices":[{"name":"sda","type":"disk","serial":"WD0001","model":"WDC WD80"},{"name":"sdb","type":"disk","serial":"WD0002","model":"WDC WD80"},{"name":"sdc","type":"disk","serial":"","model":"LOGICAL VOLUME"},{"name":"zram0","type":"disk"}]}`, nil
		case "smartctl":
			if strings.HasSuffix(args[len(args)-1], "sdb") {
				return "Device is in STANDBY mode, exit(2)", nil
			}
			return `{"temperature":{"current":34}}`, nil
		}
		return "", nil
	}
	return &now, &cmds
}

func TestHistoryBucketsAndSampling(t *testing.T) {
	now, cmds := histTestWorld(t)
	for i, c := range []float64{10, 20, 30} {
		*now = time.Date(2026, 12, 20, 10, i, 30, 0, time.UTC)
		histAddMinute(c, 50, 1.5)
	}
	if len(histLoad().Points) != 0 {
		t.Fatal("przedział zamknięty za wcześnie")
	}
	*now = time.Date(2026, 12, 20, 10, 15, 10, 0, time.UTC)
	histAddMinute(90, 60, 2)
	pts := histLoad().Points
	if len(pts) != 1 {
		t.Fatalf("punkty: %d", len(pts))
	}
	p := pts[0]
	if p.T != time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC).Unix() || p.CPU != 20 || p.CPUMax != 30 || p.Mem != 50 || p.Load != 1.5 || p.CPUTemp != 55 {
		t.Fatalf("średnie: %+v", p)
	}
	if v := p.Vols["zfs:tank"]; v.Used != 2000000000000 || v.Size != 8000000000000 {
		t.Fatalf("pula: %+v", p.Vols)
	}
	if _, ok := p.Vols["mnt:/"]; !ok || len(p.Vols) != 2 {
		t.Fatalf("punkty montowania (bez /boot i tmpfs): %+v", p.Vols)
	}
	if p.Temps["WD0001"] != 34 || p.Temps["HP0003"] != 38 || len(p.Asleep) != 1 || p.Asleep[0] != "WD0002" {
		t.Fatalf("temperatury: %+v uśpione: %v", p.Temps, p.Asleep)
	}
	for _, c := range *cmds {
		if strings.HasPrefix(c, "smartctl") && !strings.Contains(c, "-n standby") {
			t.Fatal("smartctl bez -n standby budzi dyski: " + c)
		}
		if strings.Contains(c, "sdc") || strings.Contains(c, "zram") {
			t.Fatal("niepotrzebny odczyt: " + c)
		}
	}
	if d := histLoad().Disks["HP0003"]; d.Name != "sdc" || d.Model != "EG0600" {
		t.Fatalf("opis dysku HP: %+v", d)
	}
	// zapis na dysk i odczyt po restarcie
	histData = nil
	if len(histLoad().Points) != 1 || histLoad().Vols["zfs:tank"] != "pula tank" || histLoad().Vols["mnt:/"] != "dysk systemowy (/)" {
		t.Fatal("odczyt z pliku")
	}
}

func TestHistoryMergeAndTrim(t *testing.T) {
	base := int64(1_800_000_000) / 7200 * 7200
	pts := []histPoint{}
	for i := 0; i < 8; i++ { // 2 h ciągłych danych
		pts = append(pts, histPoint{T: base + int64(i)*900, CPU: float64(i), CPUMax: float64(i * 10), Temps: map[string]float64{"A": float64(30 + i)}})
	}
	pts = append(pts, histPoint{T: base + 10*3600, CPU: 50, Asleep: []string{"A"}}) // po przerwie
	m := histMerge(pts, 8)
	if len(m) != 2 || m[0].CPU != 3.5 || m[0].CPUMax != 70 || m[0].Temps["A"] != 37 || m[1].T != base+10*3600 || len(m[1].Asleep) != 1 {
		t.Fatalf("łączenie: %+v", m)
	}
	// stare punkty są usuwane przy zamknięciu przedziału
	now, _ := histTestWorld(t)
	histLoad().Points = []histPoint{{T: now.Add(-40 * 24 * time.Hour).Unix()}, {T: now.Add(-2 * time.Hour).Unix()}}
	histClose(histAcc{bucket: histBucketOf(*now), n: 1, cpu: 5})
	if n := len(histLoad().Points); n != 2 {
		t.Fatalf("po przycięciu: %d", n)
	}
}

func TestHistoryForecast(t *testing.T) {
	const tb = uint64(1) << 40
	day := int64(86400)
	pts := []histPoint{}
	for d := int64(0); d <= 20; d++ { // +10 GiB/dobę na 1 TiB; płaski dysk obok
		pts = append(pts, histPoint{T: 1_800_000_000 + d*day, Vols: map[string]histVol{
			"zfs:tank": {Used: tb/2 + uint64(d)*(10<<30), Size: tb},
			"mnt:/":    {Used: 40 << 30, Size: 100 << 30},
		}})
	}
	f := histForecasts(pts, map[string]string{"zfs:tank": "pula tank"})
	if len(f) != 2 || f[0].Key != "zfs:tank" || f[0].Name != "pula tank" || f[1].Name != "mnt:/" {
		t.Fatalf("kolejność: %+v", f)
	}
	want := float64(tb-(tb/2+20*(10<<30))) / float64(10<<30)
	if f[0].DaysLeft == nil || math.Abs(*f[0].DaysLeft-want) > 0.5 || math.Abs(f[0].PerDay-float64(10<<30)) > 1e6 || f[0].Uncertain {
		t.Fatalf("prognoza: %+v (oczekiwano %.1f dni)", f[0], want)
	}
	if f[1].DaysLeft != nil {
		t.Fatal("płaski dysk nie ma prognozy")
	}
	if g := histForecasts(pts[:2], nil); !g[0].Uncertain {
		t.Fatal("1 dzień danych = niepewna")
	}
	for days, s := range map[float64]string{1: "mniej niż 2 dni", 12: "ok. 12 dni", 122: "ok. 4 mies.", 400: "ok. rok", 1000: "ok. 3 lat", 5000: "ponad 10 lat"} {
		if got := plTimeLeft(days); got != s {
			t.Fatalf("%v → %q, oczekiwano %q", days, got, s)
		}
	}
}

func TestHistoryHandler(t *testing.T) {
	now, _ := histTestWorld(t)
	st := histLoad()
	for i := 0; i < 30*96; i++ {
		st.Points = append(st.Points, histPoint{T: histBucketOf(*now) - int64(i)*900, CPU: 10})
	}
	for i, j := 0, len(st.Points)-1; i < j; i, j = i+1, j-1 {
		st.Points[i], st.Points[j] = st.Points[j], st.Points[i]
	}
	for days, maxPts := range map[string]int{"1": 97, "7": 169, "30": 361, "": 361} {
		rec := httptest.NewRecorder()
		(&Server{}).handleHistory(rec, httptest.NewRequest("GET", "/api/history?days="+days, nil))
		var m struct {
			Points []histPoint `json:"points"`
			Step   int         `json:"step"`
		}
		json.Unmarshal(rec.Body.Bytes(), &m)
		if len(m.Points) == 0 || len(m.Points) > maxPts {
			t.Fatalf("days=%s: %d punktów (krok %d)", days, len(m.Points), m.Step)
		}
	}
}
