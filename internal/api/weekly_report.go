package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nimbus/internal/sys"
)

// Tygodniowy raport o stanie serwera: pule i dyski (SMART), miejsce, kopie
// zapasowe, auto-migawki, kontenery, aktualizacje, system. Na górze lista spraw
// wymagających uwagi. Wysyłany wszystkimi włączonymi kanałami powiadomień.

type WeeklyReportConfig struct {
	Enabled    bool   `json:"enabled"`
	Weekday    int    `json:"weekday"` // 0 = poniedziałek
	Time       string `json:"time"`
	OnlyIssues bool   `json:"only_issues"`
}

type smartCounters struct {
	Realloc int64 `json:"realloc"`
	Pending int64 `json:"pending"`
	Uncorr  int64 `json:"uncorr"`
	Media   int64 `json:"media"`
}

type weeklyReportState struct {
	LastScheduled time.Time                `json:"last_scheduled"`
	LastSent      time.Time                `json:"last_sent"`
	LastResult    string                   `json:"last_result"`
	Smart         map[string]smartCounters `json:"smart"` // numer seryjny → liczniki z poprzedniego raportu
}

type reportItem struct {
	Level string `json:"level"` // ok | info | warn | crit | sleep
	Text  string `json:"text"`
}

type reportSection struct {
	Title string       `json:"title"`
	Icon  string       `json:"icon"`
	Items []reportItem `json:"items"`
}

type healthReport struct {
	Host      string                   `json:"host"`
	From      time.Time                `json:"from"`
	To        time.Time                `json:"to"`
	Sections  []reportSection          `json:"sections"`
	Issues    []reportItem             `json:"issues"`
	smartNext map[string]smartCounters // liczniki do zapisania po wysłaniu
}

var (
	reportConfigFile = "/etc/nas-panel/weekly-report.json"
	reportStateFile  = "/var/lib/nimbus/weekly-report-state.json"
	reportRebootFile = "/var/run/reboot-required"
	reportRun        = runCmd
	reportNow        = time.Now
	reportHave       = isInstalled
	reportMounts     = func() []sys.MountPoint { return cachedMounts() }
	reportSystem     = func() (time.Duration, float64, float64, float64) { // uptime, load1, RAM %, CPU °C
		mem := sys.Memory()
		ram := 0.0
		if mem.TotalKB > 0 {
			ram = float64(mem.TotalKB-mem.AvailableKB) / float64(mem.TotalKB) * 100
		}
		return sys.Uptime(), sys.LoadAvg()[0], ram, sys.CPUTemp()
	}
	reportSend = func(title, text string) (int, int) {
		ok, fail := 0, 0
		for _, ch := range loadNotifConfig().Channels {
			if !ch.Enabled {
				continue
			}
			msg := text
			switch ch.Type {
			case "telegram": // parse_mode HTML
				msg = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(msg)
			case "discord": // limit 2000 znaków
				if r := []rune(msg); len(r) > 1900 {
					msg = string(r[:1900]) + "\n… (raport skrócony — całość w panelu)"
				}
			}
			ch.Name = title
			if sent, _ := sendNotifChannel(ch, msg); sent {
				ok++
			} else {
				fail++
			}
		}
		return ok, fail
	}
	reportMu      sync.Mutex
	reportRunning bool
	reportScrubRe = regexp.MustCompile(`with (\d+) errors`)
	reportScrubOn = regexp.MustCompile(`on \w{3} (\w{3})\s+(\d{1,2}) [\d:]+ (\d{4})`)
	reportExitRe  = regexp.MustCompile(`^Exited \((\d+)\)`)
)

func readWeeklyReportConfig() WeeklyReportConfig {
	c := WeeklyReportConfig{Enabled: true, Weekday: 0, Time: "08:00"}
	if b, err := os.ReadFile(reportConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func readWeeklyReportState() weeklyReportState {
	var s weeklyReportState
	if b, err := os.ReadFile(reportStateFile); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Smart == nil {
		s.Smart = map[string]smartCounters{}
	}
	return s
}

func plNum(f float64, prec int) string {
	return strings.Replace(strconv.FormatFloat(f, 'f', prec, 64), ".", ",", 1)
}

func plBytes(b float64) string {
	u := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for b >= 1000 && i < len(u)-1 {
		b /= 1000
		i++
	}
	if i == 0 || b >= 10 {
		return plNum(b, 0) + " " + u[i]
	}
	return plNum(b, 1) + " " + u[i]
}

func plAgo(d time.Duration) string {
	switch h := d.Hours(); {
	case h < 1:
		return "przed chwilą"
	case h < 48:
		return fmt.Sprintf("%d godz. temu", int(h))
	default:
		return fmt.Sprintf("%d dni temu", int(h/24))
	}
}

func plDuration(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case days >= 2:
		return fmt.Sprintf("%d dni", days)
	case d.Hours() >= 1:
		return fmt.Sprintf("%d godz.", int(d.Hours()))
	default:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
}

func (r *healthReport) add(sec *reportSection, level, text string) {
	sec.Items = append(sec.Items, reportItem{level, text})
	if level == "warn" || level == "crit" {
		r.Issues = append(r.Issues, reportItem{level, text})
	}
}

// ── Pule, dyski, miejsce ─────────────────────────────────────────────────────

func (r *healthReport) storage(prev map[string]smartCounters) reportSection {
	sec := reportSection{Title: "Dyski i pule", Icon: "💽"}
	now := reportNow()
	if reportHave("zpool") {
		out, _ := reportRun("zpool", "list", "-H", "-p", "-o", "name,size,alloc,health")
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(l, "\t")
			if len(f) < 4 {
				continue
			}
			size, _ := strconv.ParseFloat(f[1], 64)
			alloc, _ := strconv.ParseFloat(f[2], 64)
			pct := 0.0
			if size > 0 {
				pct = alloc / size * 100
			}
			level, notes := "ok", []string{}
			if f[3] != "ONLINE" {
				level = "crit"
				notes = append(notes, "STAN "+f[3]+" — sprawdź dyski puli")
			}
			switch {
			case pct >= 90:
				level = "crit"
				notes = append(notes, "prawie pełna")
			case pct >= 80 && level == "ok":
				level = "warn"
				notes = append(notes, "zajętość powyżej 80% — ZFS zwalnia przy zapełnieniu")
			}
			if fc, ok := histForecastFor("zfs:" + f[0]); ok && fc.DaysLeft != nil && !fc.Uncertain {
				notes = append(notes, "przy obecnym tempie zapełni się za "+plTimeLeft(*fc.DaysLeft))
				if *fc.DaysLeft < 60 && level == "ok" {
					level = "warn"
				}
			}
			st, _ := reportRun("zpool", "status", f[0])
			scan := parseZpoolScan(st)
			scrub := "scrub: " + scan
			if m := reportScrubRe.FindStringSubmatch(scan); m != nil {
				if n, _ := strconv.Atoi(m[1]); n > 0 {
					level = "crit"
					notes = append(notes, fmt.Sprintf("ostatni scrub znalazł %d błędów", n))
				}
				scrub = "scrub bez błędów"
				if d := reportScrubOn.FindStringSubmatch(scan); d != nil {
					if t, err := time.ParseInLocation("Jan 2 2006", d[1]+" "+d[2]+" "+d[3], now.Location()); err == nil {
						scrub = "scrub " + t.Format("02.01") + " bez błędów"
						if now.Sub(t) > 40*24*time.Hour {
							if level == "ok" {
								level = "warn"
							}
							notes = append(notes, "ostatni scrub ponad 40 dni temu")
						}
					}
				}
			} else if strings.Contains(scan, "in progress") {
				scrub = "scrub w toku"
			} else if scan == "nigdy nie sprawdzano" {
				scrub = "scrub nigdy nie był uruchomiony"
			}
			text := fmt.Sprintf("Pula %s: %s, zajęte %s%% (%s z %s), %s", f[0], f[3], plNum(pct, 0), plBytes(alloc), plBytes(size), scrub)
			if len(notes) > 0 {
				text += " — " + strings.Join(notes, "; ")
			}
			r.add(&sec, level, text)
		}
		if out, err := reportRun("zfs", "list", "-H", "-t", "filesystem", "-o", "name,encryptionroot,keystatus"); err == nil {
			for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
				if f := strings.Split(l, "\t"); len(f) == 3 && f[0] == f[1] && f[2] == "unavailable" {
					r.add(&sec, "warn", "Szyfrowany folder "+f[0]+" jest zablokowany — dane niedostępne, dopóki go nie odblokujesz")
				}
			}
		}
	}
	skip := map[string]bool{"zfs": true, "tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true, "iso9660": true, "nfs": true, "nfs4": true, "cifs": true, "fuse.sshfs": true}
	for _, m := range reportMounts() {
		if skip[m.FS] || m.TotalB == 0 || strings.HasPrefix(m.MountAt, "/boot") || strings.HasPrefix(m.MountAt, "/snap") || strings.HasPrefix(m.MountAt, "/var/lib/docker") {
			continue
		}
		pct := float64(m.UsedB) / float64(m.TotalB) * 100
		if pct < 80 && m.MountAt != "/" {
			continue
		}
		level := "ok"
		if pct >= 90 {
			level = "crit"
		} else if pct >= 80 {
			level = "warn"
		}
		r.add(&sec, level, fmt.Sprintf("%s: zajęte %s%%, wolne %s", m.MountAt, plNum(pct, 0), plBytes(float64(m.FreeB))))
	}
	if !reportHave("smartctl") {
		r.add(&sec, "info", "SMART: brak smartctl — doinstaluj moduł „smartmontools”")
		return sec
	}
	out, err := reportRun("lsblk", "-J", "-d", "-b", "-o", "NAME,TYPE,MODEL,SERIAL,SIZE")
	if err != nil {
		return sec
	}
	var lb struct {
		Blockdevices []struct {
			Name, Type, Model, Serial string
		} `json:"blockdevices"`
	}
	_ = json.Unmarshal([]byte(out), &lb)
	for _, d := range lb.Blockdevices {
		if d.Type != "disk" || strings.HasPrefix(d.Name, "zram") || strings.HasPrefix(d.Name, "loop") {
			continue
		}
		label := d.Name
		if m := strings.TrimSpace(d.Model); m != "" {
			label += " (" + m + ")"
		}
		sout, _ := reportRun("smartctl", "-n", "standby", "-H", "-A", "-j", "/dev/"+d.Name)
		if strings.Contains(strings.ToLower(sout), "standby mode") {
			sec.Items = append(sec.Items, reportItem{"sleep", "Dysk " + label + ": uśpiony — nie budzę go do odczytu SMART"})
			if c, ok := prev[d.Serial]; ok && d.Serial != "" {
				r.smartNext[d.Serial] = c
			}
			continue
		}
		var sm struct {
			SmartStatus *struct {
				Passed bool `json:"passed"`
			} `json:"smart_status"`
			Temperature struct {
				Current int `json:"current"`
			} `json:"temperature"`
			Ata struct {
				Table []struct {
					ID  int `json:"id"`
					Raw struct {
						Value int64 `json:"value"`
					} `json:"raw"`
				} `json:"table"`
			} `json:"ata_smart_attributes"`
			Nvme *struct {
				CriticalWarning int   `json:"critical_warning"`
				PercentageUsed  int   `json:"percentage_used"`
				MediaErrors     int64 `json:"media_errors"`
			} `json:"nvme_smart_health_information_log"`
		}
		if json.Unmarshal([]byte(sout), &sm) != nil || (sm.SmartStatus == nil && sm.Nvme == nil) {
			sec.Items = append(sec.Items, reportItem{"info", "Dysk " + label + ": SMART niedostępny"})
			continue
		}
		var c smartCounters
		for _, a := range sm.Ata.Table {
			switch a.ID {
			case 5:
				c.Realloc = a.Raw.Value
			case 197:
				c.Pending = a.Raw.Value
			case 198:
				c.Uncorr = a.Raw.Value
			}
		}
		level, notes := "ok", []string{}
		if sm.SmartStatus != nil && !sm.SmartStatus.Passed {
			level = "crit"
			notes = append(notes, "SMART: AWARIA — wymień dysk i sprawdź kopię danych")
		}
		if sm.Nvme != nil {
			c.Media = sm.Nvme.MediaErrors
			if sm.Nvme.CriticalWarning != 0 {
				level = "crit"
				notes = append(notes, fmt.Sprintf("ostrzeżenie krytyczne NVMe (%d)", sm.Nvme.CriticalWarning))
			}
			if sm.Nvme.PercentageUsed >= 90 {
				if level == "ok" {
					level = "warn"
				}
				notes = append(notes, fmt.Sprintf("zużycie %d%%", sm.Nvme.PercentageUsed))
			}
		}
		p, hasPrev := prev[d.Serial]
		counter := func(v, old int64, what string) {
			if v <= 0 {
				return
			}
			s := fmt.Sprintf("%s: %d", what, v)
			if hasPrev && v > old {
				s += fmt.Sprintf(" (+%d od poprzedniego raportu)", v-old)
			}
			if level == "ok" {
				level = "warn"
			}
			if hasPrev && v > old && v-old >= 10 {
				level = "crit"
			}
			notes = append(notes, s)
		}
		counter(c.Realloc, p.Realloc, "realokowane sektory")
		counter(c.Pending, p.Pending, "sektory oczekujące")
		counter(c.Uncorr, p.Uncorr, "błędy nienaprawialne")
		counter(c.Media, p.Media, "błędy nośnika")
		if t := sm.Temperature.Current; t >= 55 {
			if level == "ok" {
				level = "warn"
			}
			notes = append(notes, fmt.Sprintf("gorący: %d°C", t))
		}
		text := "Dysk " + label + ": "
		if len(notes) == 0 {
			text += "SMART OK"
		} else {
			text += strings.Join(notes, ", ")
		}
		if t := sm.Temperature.Current; t > 0 && t < 55 {
			text += fmt.Sprintf(", %d°C", t)
		}
		if d.Serial != "" {
			r.smartNext[d.Serial] = c
		}
		r.add(&sec, level, text)
	}
	return sec
}

// ── Ochrona danych ───────────────────────────────────────────────────────────

func (r *healthReport) protection() reportSection {
	sec := reportSection{Title: "Kopie zapasowe i migawki", Icon: "🗄️"}
	now := reportNow()
	states, tstates := readBackupStates(), readRestoreTestStates()
	for _, j := range readBackupJobs() {
		if !j.Enabled {
			continue
		}
		st := states[j.ID]
		name := "Kopia „" + j.Name + "”"
		limit := 26 * time.Hour
		if j.Schedule == "weekly" {
			limit = 8 * 24 * time.Hour
		}
		switch {
		case st.Status == "running":
			r.add(&sec, "info", name+": właśnie trwa")
		case st.Status == "error":
			msg := lastLines(st.Message, 1)
			if len([]rune(msg)) > 140 {
				msg = string([]rune(msg)[:140]) + "…"
			}
			last := "nigdy"
			if !st.LastOK.IsZero() {
				last = plAgo(now.Sub(st.LastOK))
			}
			r.add(&sec, "crit", name+": ostatnia próba nieudana ("+msg+"), ostatnia udana: "+last)
		case st.LastOK.IsZero() && j.Schedule != "manual":
			r.add(&sec, "warn", name+": jeszcze ani razu się nie udała")
		case j.Schedule != "manual" && now.Sub(st.LastOK) > limit:
			r.add(&sec, "warn", name+": ostatnia udana "+plAgo(now.Sub(st.LastOK))+" — harmonogram się nie wykonuje?")
		case !st.LastOK.IsZero():
			r.add(&sec, "ok", name+": OK, ostatnia "+st.LastOK.In(now.Location()).Format("02.01 15:04"))
		}
		// test odtwarzania (tylko gdy kopia kiedykolwiek się udała — inaczej nie ma czego testować)
		if period := restoreTestPeriod(j); period > 0 && !st.LastOK.IsZero() {
			t := tstates[j.ID]
			tname := "Test odtwarzania „" + j.Name + "”"
			switch {
			case t.Status == "error":
				r.add(&sec, "crit", tname+": "+t.Message)
			case t.Status == "warn" && now.Sub(t.Finished) < 2*period:
				r.add(&sec, "warn", tname+": "+t.Message)
			case !t.LastOK.IsZero() && now.Sub(t.LastOK) <= period+2*24*time.Hour:
				r.add(&sec, "ok", tname+": "+t.Message)
			case now.Sub(st.LastOK) > 2*24*time.Hour && now.Sub(t.Started) > period+2*24*time.Hour:
				last := "jeszcze ani razu"
				if !t.LastOK.IsZero() {
					last = "ostatni udany " + plAgo(now.Sub(t.LastOK))
				}
				r.add(&sec, "warn", tname+": "+last+" — panel testuje w nocy między 4:00 a 6:00, gdy serwer jest włączony")
			}
		}
	}
	rstates := readReplStates()
	for _, j := range readReplJobs() {
		if !j.Enabled {
			continue
		}
		st := rstates[j.ID]
		name := "Replikacja „" + j.Name + "”"
		limit := 26 * time.Hour
		switch j.Schedule {
		case "hourly":
			limit = 3 * time.Hour
		case "weekly":
			limit = 8 * 24 * time.Hour
		}
		switch {
		case st.Status == "running":
			r.add(&sec, "info", name+": właśnie trwa")
		case st.Status == "error":
			r.add(&sec, "crit", name+": ostatnia próba nieudana ("+lastLines(st.Message, 1)+")")
		case st.LastOK.IsZero() && j.Schedule != "manual":
			r.add(&sec, "warn", name+": jeszcze ani razu się nie udała")
		case j.Schedule != "manual" && now.Sub(st.LastOK) > limit:
			r.add(&sec, "warn", name+": ostatnia udana "+plAgo(now.Sub(st.LastOK)))
		case !st.LastOK.IsZero():
			r.add(&sec, "ok", name+": OK, ostatnia "+st.LastOK.In(now.Location()).Format("02.01 15:04"))
		}
	}
	var pols []ZFSAutoPolicy
	for _, p := range readZFSAutoPolicies() {
		if p.Enabled {
			pols = append(pols, p)
		}
	}
	zfsAutoMu.Lock()
	errs := 0
	for _, p := range pols {
		if e := zfsAutoState[p.Dataset].LastError; e != "" {
			errs++
			r.add(&sec, "warn", "Auto-migawki "+p.Dataset+": "+lastLines(e, 1))
		}
	}
	zfsAutoMu.Unlock()
	if len(pols) > 0 && errs == 0 {
		r.add(&sec, "ok", fmt.Sprintf("Auto-migawki: %d %s, bez błędów", len(pols), plural(len(pols), "zbiór", "zbiory", "zbiorów")))
	}
	if len(sec.Items) == 0 {
		r.add(&sec, "warn", "Brak kopii zapasowych i automatycznych migawek — dane nie są chronione przed usunięciem ani awarią")
	}
	return sec
}

func plural(n int, one, few, many string) string {
	switch {
	case n == 1:
		return one
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return few
	default:
		return many
	}
}

// ── Kontenery, aktualizacje, system ──────────────────────────────────────────

func (r *healthReport) system() reportSection {
	sec := reportSection{Title: "System", Icon: "🖥️"}
	if reportHave("docker") {
		out, err := reportRun("docker", "ps", "-a", "--format", "{{.Names}}\t{{.State}}\t{{.Status}}")
		if err == nil {
			running, stopped := 0, 0
			for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
				f := strings.Split(l, "\t")
				if len(f) < 3 {
					continue
				}
				switch {
				case f[1] == "restarting":
					r.add(&sec, "crit", "Kontener "+f[0]+": ciągle się restartuje")
				case f[1] == "running" && strings.Contains(f[2], "unhealthy"):
					running++
					r.add(&sec, "warn", "Kontener "+f[0]+": działa, ale nie przechodzi kontroli zdrowia")
				case f[1] == "running":
					running++
				default:
					stopped++
					if m := reportExitRe.FindStringSubmatch(f[2]); m != nil && m[1] != "0" && m[1] != "137" && m[1] != "143" {
						r.add(&sec, "warn", "Kontener "+f[0]+": zatrzymał się z błędem (kod "+m[1]+")")
					}
				}
			}
			if running+stopped > 0 {
				txt := fmt.Sprintf("Kontenery: %d %s", running, plural(running, "działa", "działają", "działa"))
				if stopped > 0 {
					txt += fmt.Sprintf(", %d %s", stopped, plural(stopped, "zatrzymany", "zatrzymane", "zatrzymanych"))
				}
				sec.Items = append(sec.Items, reportItem{"ok", txt})
			}
		}
	}
	if reportHave("apt") {
		out, _ := reportRun("apt", "list", "--upgradable")
		total, security := 0, 0
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "[upgradable") {
				total++
				if strings.Contains(l, "-security") {
					security++
				}
			}
		}
		switch {
		case security > 0:
			r.add(&sec, "warn", fmt.Sprintf("Aktualizacje: %d dostępnych, w tym %d bezpieczeństwa", total, security))
		case total > 0:
			sec.Items = append(sec.Items, reportItem{"info", fmt.Sprintf("Aktualizacje: %d dostępnych", total)})
		default:
			sec.Items = append(sec.Items, reportItem{"ok", "Aktualizacje: system aktualny"})
		}
	}
	if _, err := os.Stat(reportRebootFile); err == nil {
		r.add(&sec, "warn", "Po aktualizacjach wymagany jest restart serwera")
	}
	up, load, ram, temp := reportSystem()
	txt := "Działa od " + plDuration(up) + fmt.Sprintf(", RAM %s%%, obciążenie %s", plNum(ram, 0), plNum(load, 2))
	if temp > 0 {
		txt += fmt.Sprintf(", CPU %s°C", plNum(math.Round(temp), 0))
	}
	level := "ok"
	if temp >= 85 {
		level = "warn"
		txt += " — procesor bardzo gorący"
	}
	r.add(&sec, level, txt)
	if up < 7*24*time.Hour {
		sec.Items = append(sec.Items, reportItem{"info", "Serwer był uruchamiany ponownie w tym tygodniu"})
	}
	// alerty z tego tygodnia (bez samych raportów)
	since := reportNow().Add(-7 * 24 * time.Hour)
	alerts := 0
	for _, h := range loadNotifConfig().History {
		t, err := time.Parse(time.RFC3339, h.T)
		if err == nil && t.After(since) && (h.Sev == "warn" || h.Sev == "crit") && !strings.HasPrefix(h.Rule, "Raport tygodniowy") {
			alerts++
		}
	}
	if alerts > 0 {
		sec.Items = append(sec.Items, reportItem{"info", fmt.Sprintf("W tym tygodniu panel wysłał %d %s (historia: Powiadomienia)", alerts, plural(alerts, "alert", "alerty", "alertów"))})
	}
	return sec
}

// availability: monitor dostępności — kto jest teraz niedostępny, dostępność z 7 dni.
func (r *healthReport) availability() (reportSection, bool) {
	sec := reportSection{Title: "Dostępność usług", Icon: "📡"}
	now := reportNow()
	checks := readMonChecks()
	monMu.Lock()
	defer monMu.Unlock()
	states := monLoad()
	for _, c := range checks {
		st := states[c.ID]
		if !c.Enabled || st == nil {
			continue
		}
		up := monUptimeFor(st, now.Add(-7*24*time.Hour))
		if st.Status == "down" {
			r.add(&sec, "crit", fmt.Sprintf("%s: nie odpowiada od %s (%s)", c.Name, plAgo(now.Sub(st.Since)), st.LastErr))
			continue
		}
		if up.Pct == nil {
			continue
		}
		breaks := 0
		var longest time.Duration
		for _, in := range st.Incidents {
			end := now
			if in.End != nil {
				end = *in.End
			}
			if end.After(now.Add(-7 * 24 * time.Hour)) {
				breaks++
				if d := end.Sub(in.Start); d > longest {
					longest = d
				}
			}
		}
		pct := strings.Replace(strconv.FormatFloat(*up.Pct, 'f', 2, 64), ".", ",", 1)
		switch {
		case breaks > 0:
			r.add(&sec, "warn", fmt.Sprintf("%s: dostępność %s%%, %d %s, najdłuższa %s", c.Name, pct, breaks, plural(breaks, "przerwa", "przerwy", "przerw"), plDuration(longest)))
		case c.Type == "http" && st.CertDays != nil && *st.CertDays <= 14:
			r.add(&sec, "warn", fmt.Sprintf("%s: certyfikat HTTPS wygasa za %d dni", c.Name, *st.CertDays))
		default:
			r.add(&sec, "ok", fmt.Sprintf("%s: dostępność %s%%", c.Name, pct))
		}
	}
	return sec, len(sec.Items) > 0
}

func buildHealthReport(prev map[string]smartCounters) *healthReport {
	now := reportNow()
	host, _ := os.Hostname()
	r := &healthReport{Host: host, From: now.AddDate(0, 0, -7), To: now, smartNext: map[string]smartCounters{}}
	r.Sections = []reportSection{r.storage(prev), r.protection(), r.system()}
	if sec, ok := r.availability(); ok {
		r.Sections = append(r.Sections, sec)
	}
	sort.SliceStable(r.Issues, func(i, j int) bool { return r.Issues[i].Level == "crit" && r.Issues[j].Level != "crit" })
	return r
}

var reportIcons = map[string]string{"ok": "✅", "info": "ℹ️", "warn": "⚠️", "crit": "🔴", "sleep": "💤"}

func (r *healthReport) Title() string {
	return "Raport tygodniowy — " + r.Host
}

func (r *healthReport) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "📊 %s\n%s – %s\n\n", r.Title(), r.From.Format("02.01"), r.To.Format("02.01.2006"))
	if len(r.Issues) == 0 {
		b.WriteString("✅ Wszystko w porządku — nic nie wymaga uwagi.\n")
	} else {
		fmt.Fprintf(&b, "⚠️ Wymaga uwagi (%d):\n", len(r.Issues))
		for _, i := range r.Issues {
			fmt.Fprintf(&b, "%s %s\n", reportIcons[i.Level], i.Text)
		}
	}
	for _, s := range r.Sections {
		if len(s.Items) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s %s\n", s.Icon, s.Title)
		for _, i := range s.Items {
			fmt.Fprintf(&b, "%s %s\n", reportIcons[i.Level], i.Text)
		}
	}
	return b.String()
}

// sendWeeklyReport buduje i wysyła raport; zapisuje stan (liczniki SMART do porównań).
func sendWeeklyReport(force bool) (sent, failed int, skipped bool, rep *healthReport) {
	st := readWeeklyReportState()
	rep = buildHealthReport(st.Smart)
	if !force && readWeeklyReportConfig().OnlyIssues && len(rep.Issues) == 0 {
		skipped = true
	} else {
		sent, failed = reportSend(rep.Title(), rep.Text())
		sev := "info"
		if len(rep.Issues) > 0 {
			sev = "warn"
		}
		notifAddHistory(rep.Title(), sev, fmt.Sprintf("%d spraw wymaga uwagi", len(rep.Issues)), "nimbus", sent > 0)
	}
	reportMu.Lock()
	defer reportMu.Unlock()
	st2 := readWeeklyReportState()
	st2.Smart = rep.smartNext
	st2.LastSent = reportNow()
	switch {
	case skipped:
		st2.LastResult = "nie wysłano — nic nie wymagało uwagi"
	case sent+failed == 0:
		st2.LastResult = "brak włączonych kanałów powiadomień"
	case failed > 0:
		st2.LastResult = fmt.Sprintf("wysłano %d, nie udało się %d", sent, failed)
	default:
		st2.LastResult = fmt.Sprintf("wysłano (%d %s)", sent, plural(sent, "kanał", "kanały", "kanałów"))
	}
	_ = writeJSONFile(reportStateFile, st2, 0o644)
	return
}

// weeklyReportTick (co minutę): o ustawionej porze wysyła raport w tle.
func weeklyReportTick() {
	c := readWeeklyReportConfig()
	if !c.Enabled || !powerTimeRe.MatchString(c.Time) || c.Weekday < 0 || c.Weekday > 6 {
		return
	}
	now := reportNow()
	reportMu.Lock()
	st := readWeeklyReportState()
	due, slot := backupDue(BackupJob{Enabled: true, Schedule: "weekly", Time: c.Time, Weekday: c.Weekday}, BackupState{LastScheduled: st.LastScheduled}, now)
	if !due || reportRunning {
		reportMu.Unlock()
		return
	}
	st.LastScheduled = slot
	_ = writeJSONFile(reportStateFile, st, 0o644)
	if now.Sub(slot) > 6*time.Hour { // np. serwer był wyłączony — nie wysyłaj zaległego raportu w środku nocy
		reportMu.Unlock()
		return
	}
	reportRunning = true
	reportMu.Unlock()
	go func() {
		defer func() { reportMu.Lock(); reportRunning = false; reportMu.Unlock() }()
		sendWeeklyReport(false)
	}()
}

// GET/POST /api/weekly-report, GET /api/weekly-report/preview, POST /api/weekly-report/send
func (s *Server) handleWeeklyReport(w http.ResponseWriter, r *http.Request) {
	switch strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/weekly-report"), "/") {
	case "":
		switch r.Method {
		case http.MethodGet:
			st := readWeeklyReportState()
			channels := 0
			for _, ch := range loadNotifConfig().Channels {
				if ch.Enabled {
					channels++
				}
			}
			jsonOK(w, map[string]any{"config": readWeeklyReportConfig(), "last_sent": st.LastSent, "last_result": st.LastResult, "channels": channels})
		case http.MethodPost:
			var c WeeklyReportConfig
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&c) != nil {
				jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
				return
			}
			if !powerTimeRe.MatchString(c.Time) || c.Weekday < 0 || c.Weekday > 6 {
				jsonErr(w, "nieprawidłowy dzień lub godzina", http.StatusBadRequest)
				return
			}
			old := readWeeklyReportConfig()
			if err := writeJSONFile(reportConfigFile, c, 0o644); err != nil {
				jsonErr(w, err.Error(), http.StatusInternalServerError)
				return
			}
			// zmiana pory nie wysyła od razu raportu za „zaległą” porę z tego tygodnia
			if c.Enabled && (!old.Enabled || old.Time != c.Time || old.Weekday != c.Weekday) {
				reportMu.Lock()
				st := readWeeklyReportState()
				if _, slot := backupDue(BackupJob{Enabled: true, Schedule: "weekly", Time: c.Time, Weekday: c.Weekday}, BackupState{}, reportNow()); slot.After(st.LastScheduled) {
					st.LastScheduled = slot
					_ = writeJSONFile(reportStateFile, st, 0o644)
				}
				reportMu.Unlock()
			}
			jsonOK(w, map[string]string{"status": "ok"})
		default:
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	case "preview":
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rep := buildHealthReport(readWeeklyReportState().Smart)
		jsonOK(w, map[string]any{"text": rep.Text(), "issues": rep.Issues, "sections": rep.Sections, "title": rep.Title()})
	case "send":
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		reportMu.Lock()
		if reportRunning {
			reportMu.Unlock()
			jsonErr(w, "raport jest właśnie wysyłany", http.StatusConflict)
			return
		}
		reportRunning = true
		reportMu.Unlock()
		defer func() { reportMu.Lock(); reportRunning = false; reportMu.Unlock() }()
		sent, failed, _, _ := sendWeeklyReport(true)
		if sent+failed == 0 {
			jsonErr(w, "brak włączonych kanałów powiadomień — dodaj kanał w ekranie Powiadomienia", http.StatusBadRequest)
			return
		}
		jsonOK(w, map[string]any{"sent": sent, "failed": failed})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}
