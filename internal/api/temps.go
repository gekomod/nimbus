package api

// temps.go — temperatury, odczyt BMC/iLO oraz kontrola wentylatorów.
 // Sterowanie iLO4 wymaga odblokowanego firmware i jawnej konfiguracji SSH.

import (
	"encoding/json"
	"context"
	"errors"
	"io"
	"os/exec"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ── Struktury ──────────────────────────────────────────────────────────────────

type SensorReading struct {
	Label string  `json:"label"`
	Temp  float64 `json:"temp"`
	Max   float64 `json:"max"`
	Crit  float64 `json:"crit"`
	Warn  float64 `json:"warn"`
	Unit  string  `json:"unit"`
}

type SensorGroup struct {
	Name    string          `json:"name"`
	Adapter string          `json:"adapter"`
	Sensors []SensorReading `json:"sensors"`
}

type FanInfo struct {
	Index    int    `json:"index"`     // indeks wentylatora (1-based)
	Name     string `json:"name"`
	Label    string `json:"label"`
	Loc      string `json:"loc"`
	RPM      int    `json:"rpm"`
	RPMAvailable bool `json:"rpm_available"` // true only when RPM telemetry is actually available
	PWM      int    `json:"pwm"`       // 0-255 (rzeczywiste)
	PWMPct   int    `json:"pwm_pct"`   // 0-100 %
	PWMMin   int    `json:"pwm_min"`   // min PWM (z pwmN_min)
	PWMMax   int    `json:"pwm_max"`   // max PWM (z pwmN_max, zwykle 255)
	RPMMax   int    `json:"rpm_max"`
	Mode     int    `json:"mode"`      // pwmN_enable: 0=off,1=manual,2=auto
	HwmonPath string `json:"hwmon_path"` // /sys/class/hwmon/hwmonX
	PWMFile  string `json:"pwm_file"`  // pełna ścieżka do pwmN
	I8kIdx   int    `json:"i8k_idx"`   // -1 jeśli brak
	ControlMethod string `json:"control_method,omitempty"`
	Controllable bool `json:"controllable"`
}

// ── Konfiguracja termostatu ───────────────────────────────────────────────────

type FanConfig struct {
	Preset    string `json:"preset"`     // silent|balanced|turbo
	ZeroRPM   bool   `json:"zero_rpm"`
	Hyst      int    `json:"hyst"`
	NightMode bool   `json:"night_mode"`
	NightFrom int    `json:"night_from"`
	NightTo   int    `json:"night_to"`
	AlertTach bool   `json:"alert_tach"`
	LogPWM    bool   `json:"log_pwm"`
}

var defaultFanConfig = FanConfig{
	Preset: "balanced", ZeroRPM: true, Hyst: 5,
	NightFrom: 22, NightTo: 6, AlertTach: true,
}

// Krzywa PWM dla presetu: temp → PWM 0-255
func presetPWM(temp float64, preset string, zeroRPM bool) int {
	type point struct{ t float64; p int }
	var curve []point
	switch preset {
	case "silent":
		curve = []point{{0,0},{40,0},{50,60},{60,100},{70,160},{80,210},{85,255}}
	case "turbo":
		curve = []point{{0,80},{35,80},{45,140},{55,190},{65,230},{70,255}}
	default: // balanced
		curve = []point{{0,0},{40,0},{50,80},{60,130},{70,190},{80,240},{85,255}}
	}
	if !zeroRPM && curve[0].p == 0 {
		curve[0].p = 40
		if len(curve) > 1 { curve[1].p = 40 }
	}
	// Interpolacja liniowa
	for i := 1; i < len(curve); i++ {
		if temp <= curve[i].t {
			prev, next := curve[i-1], curve[i]
			ratio := (temp - prev.t) / (next.t - prev.t)
			pwm := int(float64(prev.p) + ratio*float64(next.p-prev.p))
			if pwm < 0 { pwm = 0 }
			if pwm > 255 { pwm = 255 }
			return pwm
		}
	}
	return 255
}

// ── Wykrywanie hwmon ──────────────────────────────────────────────────────────

type hwmonFan struct {
	hwmonPath string
	pwmFile   string
	rpmFile   string
	pwmMin    int
	pwmMax    int
	label     string
	idx       int // numer pwmN
}

func discoverHwmonFans() []hwmonFan {
	var fans []hwmonFan

	hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, hw := range hwmons {
		// Sprawdź czy to Dell/lm75/coretemp z pwm
		nameBytes, _ := os.ReadFile(filepath.Join(hw, "name"))
		chipName := strings.TrimSpace(string(nameBytes))

		// Szukaj pwm1, pwm2, ...
		for idx := 1; idx <= 6; idx++ {
			pwmFile := filepath.Join(hw, fmt.Sprintf("pwm%d", idx))
			if _, err := os.Stat(pwmFile); err != nil {
				continue
			}
			// Sprawdź czy jest plik fan*_input (RPM)
			rpmFile := filepath.Join(hw, fmt.Sprintf("fan%d_input", idx))
			if _, err := os.Stat(rpmFile); err != nil {
				// Próbuj też bez numeru lub z innym
				rpmFile = ""
			}

			// Odczytaj min/max PWM
			pwmMin := 0
			if d, err := os.ReadFile(filepath.Join(hw, fmt.Sprintf("pwm%d_min", idx))); err == nil {
				pwmMin, _ = strconv.Atoi(strings.TrimSpace(string(d)))
			}
			pwmMax := 255
			if d, err := os.ReadFile(filepath.Join(hw, fmt.Sprintf("pwm%d_max", idx))); err == nil {
				if v, err := strconv.Atoi(strings.TrimSpace(string(d))); err == nil && v > 0 {
					pwmMax = v
				}
			}

			// Etykieta z fan*_label
			label := fmt.Sprintf("%s fan%d", chipName, idx)
			if d, err := os.ReadFile(filepath.Join(hw, fmt.Sprintf("fan%d_label", idx))); err == nil {
				label = strings.TrimSpace(string(d))
			}

			fans = append(fans, hwmonFan{
				hwmonPath: hw,
				pwmFile:   pwmFile,
				rpmFile:   rpmFile,
				pwmMin:    pwmMin,
				pwmMax:    pwmMax,
				label:     label,
				idx:       idx,
			})
		}
	}
	return fans
}

// readPWM odczytuje aktualną wartość PWM (0-255)
func readPWM(pwmFile string) int {
	d, err := os.ReadFile(pwmFile)
	if err != nil { return -1 }
	v, _ := strconv.Atoi(strings.TrimSpace(string(d)))
	return v
}

// readRPM odczytuje RPM z pliku fan*_input
func readRPM(rpmFile string) int {
	if rpmFile == "" { return 0 }
	d, err := os.ReadFile(rpmFile)
	if err != nil { return 0 }
	v, _ := strconv.Atoi(strings.TrimSpace(string(d)))
	return v
}

// readPWMMode odczytuje tryb: 0=off,1=manual,2=auto
func readPWMMode(pwmFile string) int {
	d, err := os.ReadFile(pwmFile + "_enable")
	if err != nil { return -1 }
	v, _ := strconv.Atoi(strings.TrimSpace(string(d)))
	return v
}

// setPWMManual — przełącza na manual i ustawia wartość
func setPWMManual(pwmFile string, val int) error {
	// Włącz tryb manual (1) — część sterowników nie ma pliku *_enable, wtedy pomiń
	if err := os.WriteFile(pwmFile+"_enable", []byte("1"), 0644); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s_enable: %v", pwmFile, err)
	}
	// Ustaw wartość
	return os.WriteFile(pwmFile, []byte(strconv.Itoa(val)), 0644)
}

// setPWMAuto — przywraca sterowanie automatyczne BIOS/EC
func setPWMAuto(pwmFile string) error {
	return os.WriteFile(pwmFile+"_enable", []byte("2"), 0644)
}

// buildFanList — pobiera listę wentylatorów z hwmon + RPM
func buildFanList() []FanInfo {
	hwFans := discoverHwmonFans()
	var fans []FanInfo

	for i, hf := range hwFans {
		pwm := readPWM(hf.pwmFile)
		rpm := readRPM(hf.rpmFile)
		mode := readPWMMode(hf.pwmFile)
		pwmPct := 0
		if hf.pwmMax > 0 && pwm >= 0 {
			pwmPct = int(float64(pwm) / float64(hf.pwmMax) * 100)
		}

		// Ładne etykiety dla Dell
		label := hf.label
		loc := ""
		switch {
		case strings.Contains(strings.ToLower(label), "cpu") || hf.idx == 1:
			label = "Wentylator CPU"
			loc = "Procesor"
		case strings.Contains(strings.ToLower(label), "case") || hf.idx == 2:
			label = "Wentylator obudowy"
			loc = "Obudowa"
		case strings.Contains(strings.ToLower(label), "gpu"):
			label = "Wentylator GPU"
			loc = "Karta graficzna"
		}

		fans = append(fans, FanInfo{
			Index:    i + 1,
			Name:     fmt.Sprintf("fan%d", hf.idx),
			Label:    label,
			Loc:      loc,
			RPM:      rpm,
			RPMAvailable: true,
			PWM:      pwm,
			PWMPct:   pwmPct,
			PWMMin:   hf.pwmMin,
			PWMMax:   hf.pwmMax,
			RPMMax:   4500,
			Mode:     mode,
			HwmonPath: hf.hwmonPath,
			PWMFile:  hf.pwmFile,
			I8kIdx:   -1,
			ControlMethod: "hwmon",
			Controllable: true,
		})
	}

	// Fallback: i8k jeśli brak hwmon fans
	if len(fans) == 0 && i8kInstalled() {
		f1s, f2s, f1r, f2r := i8kFanStatus()
		idx := 1
		// Dodaj tylko wentylatory które i8k wykrył (speed != -1)
		if f1s >= 0 {
			fans = append(fans, FanInfo{
				Index:1, Name:"fan0", Label:"Wentylator CPU", Loc:"Procesor",
				RPM:f1r, RPMAvailable:true, PWM:f1s*85, PWMPct:f1s*33, PWMMin:0, PWMMax:255, RPMMax:4500, Mode:1, I8kIdx:0, ControlMethod:"i8k", Controllable:true,
			})
			idx++
		}
		if f2s >= 0 {
			fans = append(fans, FanInfo{
				Index:idx, Name:"fan1", Label:"Wentylator MB", Loc:"Płyta główna",
				RPM:f2r, RPMAvailable:true, PWM:f2s*85, PWMPct:f2s*33, PWMMin:0, PWMMax:255, RPMMax:4500, Mode:1, I8kIdx:1, ControlMethod:"i8k", Controllable:true,
			})
		}
	}
	return fans
}

// ── i8k fallback ──────────────────────────────────────────────────────────────

func i8kInstalled() bool {
	_, err := runCmd("which", "i8kctl")
	return err == nil
}

func i8kFanStatus() (f1Speed, f2Speed, f1RPM, f2RPM int) {
	// Domyślnie -1 = nieznany/nieobsługiwany
	f1Speed, f2Speed = -1, -1

	if out, err := runCmd("i8kctl", "fan"); err == nil {
		f := strings.Fields(out)
		if len(f) >= 1 { f1Speed, _ = strconv.Atoi(f[0]) }
		if len(f) >= 2 { f2Speed, _ = strconv.Atoi(f[1]) }
	}
	if out, err := runCmd("i8kctl", "rpm"); err == nil {
		f := strings.Fields(out)
		if len(f) >= 1 { f1RPM, _ = strconv.Atoi(f[0]) }
		if len(f) >= 2 { f2RPM, _ = strconv.Atoi(f[1]) }
	}
	return
}

// ── Stan globalny ─────────────────────────────────────────────────────────────

var (
	fanAutoEnabled bool
	fanAutoStop    chan struct{}
	fanAutoMu      sync.Mutex
	fanCfg         FanConfig
	fanCfgMu       sync.RWMutex
	lastPWM        int = -1
	fanAutoRuntimeMu sync.RWMutex
	fanAutoLastTemp float64
	fanAutoLastPWM int = -1
	fanAutoLastAt time.Time
	fanAutoLastError string
)

const (
	fanAutoStatePath = "/var/lib/nimbus/fan_auto.state"
	fanCfgPath       = "/var/lib/nimbus/fan_config.json"
)

// saveFanAutoState — błąd zapisu oznacza tylko, że stan nie przetrwa restartu; logujemy zamiast przerywać
func saveFanAutoState(v bool) {
	os.MkdirAll("/var/lib/nimbus", 0755)
	s := "0"; if v { s = "1" }
	if err := os.WriteFile(fanAutoStatePath, []byte(s), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "fan: zapis %s: %v\n", fanAutoStatePath, err)
	}
}
func loadFanAutoState() bool {
	d, err := os.ReadFile(fanAutoStatePath)
	return err == nil && strings.TrimSpace(string(d)) == "1"
}
func saveFanConfig(cfg FanConfig) error {
	if err := os.MkdirAll("/var/lib/nimbus", 0755); err != nil { return err }
	d, err := json.Marshal(cfg)
	if err != nil { return err }
	return os.WriteFile(fanCfgPath, d, 0644)
}
func loadFanConfig() FanConfig {
	d, err := os.ReadFile(fanCfgPath)
	if err != nil { return defaultFanConfig }
	var cfg FanConfig
	if err := json.Unmarshal(d, &cfg); err != nil { return defaultFanConfig }
	if cfg.Preset == "" { cfg.Preset = "balanced" }
	if cfg.Hyst <= 0 { cfg.Hyst = 5 }
	return cfg
}

func isNightMode(cfg FanConfig) bool {
	if !cfg.NightMode { return false }
	h := time.Now().Hour()
	if cfg.NightFrom > cfg.NightTo { return h >= cfg.NightFrom || h < cfg.NightTo }
	return h >= cfg.NightFrom && h < cfg.NightTo
}

// setAllFansPWM — ustawia wszystkie hwmon PWM na wartość 0-255
func setAllFansPWM(pwmVal int) {
	hwFans := discoverHwmonFans()
	if len(hwFans) > 0 {
		for _, hf := range hwFans {
			// best-effort: pętla auto — pojedynczy niesterowalny kanał nie może zatrzymać pozostałych
			setPWMManual(hf.pwmFile, pwmVal)
		}
		return
	}
	// Fallback i8k — przelicz PWM 0-255 na poziom 0-3
	level := 0
	switch {
	case pwmVal >= 200: level = 3
	case pwmVal >= 130: level = 2
	case pwmVal >= 60:  level = 1
	}
	lvl := strconv.Itoa(level)
	f1s, f2s, _, _ := i8kFanStatus()
	// Steruj tylko wentylatorami które i8k wykrył (speed != -1)
	if f1s >= 0 { runCmd("i8kctl", "fan", "0", lvl) }
	if f2s >= 0 { runCmd("i8kctl", "fan", "1", lvl) }
}

func cpuTempNow() float64 {
	groups, _, err := parseSensorsOutput()
	if err != nil { return 0 }
	max := 0.0
	for _, g := range groups {
		if !regexp.MustCompile(`(?i)core|k10temp|coretemp|cpu`).MatchString(g.Name) { continue }
		for _, s := range g.Sensors {
			if s.Temp > max { max = s.Temp }
		}
	}
	return max
}

func startFanAutoLoop() {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		applyCurve := func() {
			fanCfgMu.RLock()
			cfg := fanCfg
			fanCfgMu.RUnlock()
			preset := cfg.Preset
			if isNightMode(cfg) { preset = "silent" }
			temp := cpuTempNow()
			fanAutoRuntimeMu.Lock()
			fanAutoLastTemp = temp
			fanAutoRuntimeMu.Unlock()
			if isHPServer() && ilo4FanControlConfigured() {
				// Brak wiarygodnej temperatury oznacza tryb awaryjny: pełne chłodzenie.
				percent := 100
				if temp > 0 { percent = ilo4PresetLimit(temp, preset) }
				pwm := int(float64(percent)*255.0/100.0 + 0.5)
				if pwm < 23 { pwm = 23 }
				if lastPWM < 0 || abs(pwm-lastPWM) >= 5 {
					if err := setILO4AllFans(pwm); err == nil {
						fanAutoRuntimeMu.Lock()
						fanAutoLastPWM, fanAutoLastAt, fanAutoLastError = pwm, time.Now(), ""
						fanAutoRuntimeMu.Unlock()
						if cfg.LogPWM { runCmd("logger","-t","nimbus-fan",fmt.Sprintf("iLO4 lock=%d PWM (CPU %.1f°C preset=%s)",pwm,temp,preset)) }
						lastPWM = pwm
					} else {
						fanAutoRuntimeMu.Lock()
						fanAutoLastError = err.Error()
						fanAutoRuntimeMu.Unlock()
						runCmd("logger","-t","nimbus-fan","iLO4 fan control error: "+err.Error()) // best-effort: wpis do sysloga
					}
				}
				pushPWMHistory(lastPWM)
				return
			}
			newPWM := presetPWM(temp, preset, cfg.ZeroRPM)
			if lastPWM < 0 || abs(newPWM-lastPWM) >= 10 {
				setAllFansPWM(newPWM)
				fanAutoRuntimeMu.Lock()
				fanAutoLastPWM, fanAutoLastAt, fanAutoLastError = newPWM, time.Now(), ""
				fanAutoRuntimeMu.Unlock()
				if cfg.LogPWM { runCmd("logger","-t","nimbus-fan",fmt.Sprintf("PWM=%d (%.1f°C preset=%s)",newPWM,temp,preset)) }
				lastPWM = newPWM
			}
			pushPWMHistory(lastPWM)
		}
		// Pierwsza próba natychmiast; pętla działa w usłudze Nimbus,
		// niezależnie od tego, czy ktokolwiek ma otwarty panel WWW.
		applyCurve()
		for {
			select {
			case <-fanAutoStop:
				return
			case <-ticker.C:
				applyCurve()
			}
		}
	}()
}
func abs(x int) int { if x < 0 { return -x }; return x }

// ── Historia temperatur ───────────────────────────────────────────────────────

var tempHistory struct {
	CPU []float64
	MB  []float64
	PWM []float64
	mu  sync.Mutex
}

// pushPWMHistory records the last confirmed/selected PWM value while Auto runs.
func pushPWMHistory(pwm int) {
	if pwm < 0 { return }
	tempHistory.mu.Lock()
	defer tempHistory.mu.Unlock()
	if len(tempHistory.PWM) >= 60 { tempHistory.PWM = tempHistory.PWM[1:] }
	tempHistory.PWM = append(tempHistory.PWM, float64(int(float64(pwm)*100.0/255.0+0.5)))
}

func init() {
	tempHistory.CPU = make([]float64, 0, 60)
	tempHistory.MB  = make([]float64, 0, 60)
	tempHistory.PWM = make([]float64, 0, 60)
	fanCfg      = loadFanConfig()
	fanAutoStop  = make(chan struct{})

	go func() {
		for {
			groups, _, err := parseSensorsOutput()
			if err == nil {
				cpuMax, mbMax := 0.0, 0.0
				for _, g := range groups {
					isCPU := regexp.MustCompile(`(?i)core|k10temp|coretemp`).MatchString(g.Name)
					for _, s := range g.Sensors {
						if isCPU && s.Temp > cpuMax { cpuMax = s.Temp }
						if !isCPU && s.Temp > mbMax  { mbMax = s.Temp }
					}
				}
				tempHistory.mu.Lock()
				push := func(h *[]float64, v float64) {
					if len(*h) >= 60 { *h = (*h)[1:] }
					*h = append(*h, v)
				}
				push(&tempHistory.CPU, cpuMax)
				push(&tempHistory.MB, mbMax)
				tempHistory.mu.Unlock()
			}
			time.Sleep(30 * time.Second)
		}
	}()

	if loadFanAutoState() && (!isHPServer() || ilo4FanControlConfigured()) {
		// Przywróć wybrany tryb pracy również na HPE, ale tylko gdy
		// konfiguracja iLO4 jest kompletna i sterowanie zostało jawnie włączone.
		fanAutoEnabled = true
		startFanAutoLoop()
	} else if isHPServer() && loadFanAutoState() {
		// Nie kasuj stanu przy starcie, jeśli iLO4 nie jest skonfigurowane:
		// użytkownik ma móc odzyskać tryb po uzupełnieniu konfiguracji.
		fanAutoEnabled = false
	}
}

// ── Parsowanie lm-sensors ─────────────────────────────────────────────────────

func parseSensorsOutput() ([]SensorGroup, []interface{}, error) {
	if _, err := runCmd("which", "sensors"); err != nil {
		return nil, nil, fmt.Errorf("lm-sensors not installed")
	}
	out, err := runCmd("sensors", "-j")
	if err != nil || out == "" {
		return parseSensorsText()
	}
	var raw map[string]map[string]interface{}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return parseSensorsText()
	}
	var groups []SensorGroup
	for chipName, chipData := range raw {
		adapter := ""
		var sensors []SensorReading
		for key, val := range chipData {
			if key == "Adapter" {
				if s, ok := val.(string); ok { adapter = s }
				continue
			}
			subMap, ok := val.(map[string]interface{})
			if !ok { continue }
			s := SensorReading{Label: key}
			for sk, sv := range subMap {
				f, ok := toFloat(sv)
				if !ok { continue }
				lk := strings.ToLower(sk)
				if strings.Contains(lk, "temp") && strings.Contains(lk, "input") { s.Temp = f; s.Unit = "°C" }
				if strings.Contains(lk, "temp") && strings.Contains(lk, "max")   { s.Max = f }
				if strings.Contains(lk, "temp") && strings.Contains(lk, "crit")  { s.Crit = f }
			}
			if s.Temp > 0 {
				if s.Warn == 0 { s.Warn = func() float64 { if s.Max > 0 { return s.Max*0.85 }; return 75 }() }
				if s.Crit == 0 { s.Crit = 100 }
				if s.Max  == 0 { s.Max = s.Crit }
				sensors = append(sensors, s)
			}
		}
		if len(sensors) > 0 {
			groups = append(groups, SensorGroup{Name: chipName, Adapter: adapter, Sensors: sensors})
		}
	}
	return groups, nil, nil
}

func parseSensorsText() ([]SensorGroup, []interface{}, error) {
	out, err := runCmd("sensors")
	if err != nil { return nil, nil, err }
	var groups []SensorGroup
	var cur *SensorGroup
	reTemp := regexp.MustCompile(`(?i)([\w\s\(\)]+):\s+\+?(-?\d+\.?\d*)°?C`)
	reMax  := regexp.MustCompile(`high\s*=\s*\+?(\d+\.?\d*)`)
	reCrit := regexp.MustCompile(`crit\s*=\s*\+?(\d+\.?\d*)`)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" { cur = nil; continue }
		if strings.HasPrefix(line, "Adapter:") {
			if cur != nil { cur.Adapter = strings.TrimPrefix(line, "Adapter: ") }
			continue
		}
		if !strings.Contains(line, ":") && !strings.HasPrefix(line, " ") {
			groups = append(groups, SensorGroup{Name: line})
			cur = &groups[len(groups)-1]
			continue
		}
		if cur == nil { continue }
		if m := reTemp.FindStringSubmatch(line); m != nil {
			temp, _ := strconv.ParseFloat(m[2], 64)
			if temp == 0 { continue }
			s := SensorReading{Label: strings.TrimSpace(m[1]), Temp: temp, Unit: "°C", Warn: 75, Crit: 100, Max: 100}
			if mm := reMax.FindStringSubmatch(line);  mm != nil { s.Max, _ = strconv.ParseFloat(mm[1], 64); s.Warn = s.Max * 0.85 }
			if mm := reCrit.FindStringSubmatch(line); mm != nil { s.Crit, _ = strconv.ParseFloat(mm[1], 64) }
			cur.Sensors = append(cur.Sensors, s)
		}
	}
	return groups, nil, nil
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64: return x, true
	case string:  f, e := strconv.ParseFloat(x, 64); return f, e == nil
	}
	return 0, false
}

// ── HP IPMI (BMC / iLO) — odczyt temperatur i wentylatorów ────────────────────
//
// Na serwerach HP ProLiant lm-sensors zwykle widzi tylko "coretemp"/"acpitz"
// (temperatury CPU) — czujniki płyty głównej i wentylatory chassis siedzą
// w kontrolerze BMC (iLO) i trzeba je odpytać przez IPMI ("ipmitool sensor list").
//
// Odczyt IPMI korzysta z tego samego cache i limitów co widok IPMI.
// Nie zidentyfikowano obsługiwanej metody zapisu PWM dla kontrolera HP.
// Polecenia OEM innych producentów nie są przenośnym interfejsem sterowania.
// Wentylatory BMC mają Mode=-1; handleFanControl obsługuje osobno hwmon/i8k.

func dmiSystemProductName() string {
	if d, err := os.ReadFile("/sys/class/dmi/id/product_name"); err == nil {
		s := strings.TrimSpace(string(d))
		if s != "" {
			return s
		}
	}
	out, _ := runCmd("dmidecode", "-s", "system-product-name")
	return strings.TrimSpace(out)
}

func dmiSysVendor() string {
	if d, err := os.ReadFile("/sys/class/dmi/id/sys_vendor"); err == nil {
		s := strings.TrimSpace(string(d))
		if s != "" {
			return s
		}
	}
	out, _ := runCmd("dmidecode", "-s", "system-manufacturer")
	return strings.TrimSpace(out)
}

func ipmitoolAvailable() bool {
	_, err := runCmd("which", "ipmitool")
	return err == nil
}

// parseIPMISensors odpytuje BMC przez "ipmitool sensor list" i rozdziela wynik na:
//   - tempGroup: temperatury jako SensorGroup, do wspólnej listy z lm-sensors
//   - fans: wentylatory (RPM lub %), oznaczone jako tylko-do-odczytu (Mode=-1)
func parseIPMISensors() (tempGroup *SensorGroup, fans []FanInfo, err error) {
	if !ipmiBinaryPresent() { return nil, nil, fmt.Errorf("ipmitool not installed") }
	live, stale, err := getIPMILive(false)
	if err != nil { return nil, nil, err }
	if stale { return nil, nil, fmt.Errorf("BMC: dostępny tylko nieaktualny odczyt") }
	group := &SensorGroup{Name:"IPMI (BMC)", Adapter:"ipmi"}
	for _, sensor := range live.Sensors {
		// Brak odczytu nie oznacza 0°C ani nie powinien usuwać wentylatora z listy.
		if sensor.Discrete { continue }
		if sensor.Unit == "°C" && !sensor.Unavailable {
			group.Sensors = append(group.Sensors, SensorReading{Label:sensor.Name, Temp:sensor.Val, Unit:"°C", Warn:sensor.Warn, Crit:sensor.Crit, Max:sensor.Max})
		}
		if sensor.Kind == "fan" {
			rpm, percent, pwm := 0, 0, -1
			if !sensor.Unavailable && sensor.Unit == "RPM" { rpm = int(sensor.Val) }
			if !sensor.Unavailable && sensor.Unit == "%" {
				percent = int(sensor.Val)
				pwm = percent * 255 / 100
			}
			index := len(fans)+1
			fanIndex := index
			if m := regexp.MustCompile(`(?i)(?:fan|block|cooling)[^0-9]*([0-9]+)`).FindStringSubmatch(sensor.Name); len(m) == 2 {
				if parsed, err := strconv.Atoi(m[1]); err == nil && parsed > 0 && parsed <= 32 { fanIndex = parsed }
			}
			fans = append(fans, FanInfo{Index:fanIndex, Name:fmt.Sprintf("ipmi_fan%d",fanIndex), Label:sensor.Name, Loc:"BMC / iLO", RPM:rpm, RPMAvailable:(!sensor.Unavailable && sensor.Unit == "RPM"), PWMPct:percent, PWM:pwm, PWMMin:0, PWMMax:255, Mode:-1, I8kIdx:-1, ControlMethod:"ipmi-readonly", Controllable:false})
		}
	}
	if len(group.Sensors)==0 { group=nil }
	return group, fans, nil
}

// detectHardwareVendor rozpoznaje producenta bez założeń o Dell.
func detectHardwareVendor() string {
	v := strings.ToLower(dmiSysVendor())
	p := strings.ToLower(dmiSystemProductName())
	switch {
	case strings.Contains(v, "hewlett") || strings.Contains(v, "hpe") || strings.Contains(v, "hp ") || strings.Contains(p, "proliant") || strings.Contains(p, "compaq"):
		return "HPE"
	case strings.Contains(v, "dell") || strings.Contains(p, "poweredge") || strings.Contains(p, "optiplex"):
		return "Dell"
	case strings.Contains(v, "lenovo") || strings.Contains(p, "thinksystem"):
		return "Lenovo"
	case strings.Contains(v, "supermicro"):
		return "Supermicro"
	case v != "":
		return strings.TrimSpace(dmiSysVendor())
	default:
		return "unknown"
	}
}

func isHPServer() bool { return detectHardwareVendor() == "HPE" }

// iLO4 fan control is opt-in. SSH uses the service account's known_hosts and
// key-based authentication; host-key verification remains enabled.
type ilo4SSHConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
}

const ilo4SSHConfigPath = "/var/lib/nimbus/ilo4_ssh.json"

var ilo4ConfigMu sync.RWMutex

func loadILO4SSHConfig() ilo4SSHConfig {
	var cfg ilo4SSHConfig
	if b, err := os.ReadFile(ilo4SSHConfigPath); err == nil { _ = json.Unmarshal(b, &cfg) }
	// Keep environment-based key authentication as a backwards-compatible fallback.
	if cfg.Host == "" { cfg.Host = strings.TrimSpace(os.Getenv("NIMBUS_ILO4_HOST")) }
	if cfg.User == "" { cfg.User = strings.TrimSpace(os.Getenv("NIMBUS_ILO4_USER")) }
	if os.Getenv("NIMBUS_ILO4_FAN_CONTROL") == "1" { cfg.Enabled = true }
	return cfg
}

func saveILO4SSHConfig(cfg ilo4SSHConfig) error {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.User) == "" { return fmt.Errorf("podaj adres iLO i użytkownika") }
	if strings.ContainsAny(cfg.Host, " \t\r\n/@") || strings.HasPrefix(cfg.Host, "-") || strings.ContainsAny(cfg.User, " \t\r\n/@") || strings.HasPrefix(cfg.User, "-") {
		return fmt.Errorf("nieprawidłowy host lub użytkownik iLO")
	}
	if err := os.MkdirAll("/var/lib/nimbus", 0700); err != nil { return err }
	b, err := json.Marshal(cfg); if err != nil { return err }
	tmp := ilo4SSHConfigPath + ".tmp"
	if err = os.WriteFile(tmp, b, 0600); err != nil { return err }
	if err = os.Chmod(tmp, 0600); err != nil { _ = os.Remove(tmp); return err }
	return os.Rename(tmp, ilo4SSHConfigPath)
}

func ilo4FanControlConfigured() bool {
	cfg := loadILO4SSHConfig()
	return cfg.Enabled && strings.TrimSpace(cfg.Host) != "" && strings.TrimSpace(cfg.User) != ""
}

func runILO4SSH(remote string) (string, error) {
	return runILO4SSHWithConfig(loadILO4SSHConfig(), remote, true)
}

// Test połączenia sprawdza zapisane dane SSH niezależnie od tego, czy sterowanie
// wentylatorami zostało już włączone. Samo sterowanie nadal wymaga Enabled=true.
func runILO4SSHWithConfig(cfg ilo4SSHConfig, remote string, requireEnabled bool) (string, error) {
	if (requireEnabled && !cfg.Enabled) || strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.User) == "" {
		return "", fmt.Errorf("brak zapisanej konfiguracji iLO4: zapisz adres i użytkownika; włącz sterowanie tylko jeśli chcesz sterować wentylatorami")
	}
	if _, err := exec.LookPath("ssh"); err != nil { return "", fmt.Errorf("brak klienta SSH") }
	args := []string{"-o","StrictHostKeyChecking=yes","-o","ConnectTimeout=4","-o","KexAlgorithms=+diffie-hellman-group14-sha1,diffie-hellman-group1-sha1","-o","HostKeyAlgorithms=+ssh-rsa","-o","NumberOfPasswordPrompts=1"}
	var cmd *exec.Cmd
	if cfg.Password != "" {
		sshpass, err := exec.LookPath("sshpass")
		if err != nil { return "", fmt.Errorf("dla logowania hasłem zainstaluj pakiet sshpass; alternatywnie skonfiguruj klucz SSH") }
		// sshpass options must come before the SSH command; pass SSH options
		// after "ssh" so they are not parsed as sshpass flags.
		sshArgs := []string{"ssh", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=4", "-o", "KexAlgorithms=+diffie-hellman-group14-sha1,diffie-hellman-group1-sha1", "-o", "HostKeyAlgorithms=+ssh-rsa", "-o", "NumberOfPasswordPrompts=1", cfg.User+"@"+cfg.Host, remote}
		cmd = exec.Command(sshpass, append([]string{"-e"}, sshArgs...)...)
		cmd.Env = append(os.Environ(), "SSHPASS="+cfg.Password, "LC_ALL=C")
	} else {
		args = append(args, "-o","BatchMode=yes", cfg.User+"@"+cfg.Host, remote)
		cmd = exec.Command("ssh", args...)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second); defer cancel()
	cmd = exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if cfg.Password != "" { cmd.Env = append(cmd.Env, "SSHPASS="+cfg.Password) }
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil { return strings.TrimSpace(string(out)), fmt.Errorf("przekroczono czas połączenia z iLO") }
	return strings.TrimSpace(string(out)), err
}

func (s *Server) handleILO4SSHConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := loadILO4SSHConfig()
		jsonOK(w, map[string]any{"enabled":cfg.Enabled,"host":cfg.Host,"user":cfg.User,"password_set":cfg.Password != ""})
	case http.MethodPost:
		var req ilo4SSHConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "nieprawidłowy JSON", 400); return }
		// Puste hasło przy aktualizacji oznacza zachowaj zapisane hasło.
		old := loadILO4SSHConfig()
		if req.Password == "" { req.Password = old.Password }
		if err := saveILO4SSHConfig(req); err != nil { jsonErr(w, err.Error(), 400); return }
		jsonOK(w, map[string]any{"ok":true,"password_set":req.Password != ""})
	default: jsonErr(w, "method not allowed", 405)
	}
}

func (s *Server) handleILO4SSHTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", 405); return }
	// Testuj połączenie na podstawie zapisanych danych nawet wtedy, gdy
	// przełącznik sterowania wentylatorami jest wyłączony.
	out, err := runILO4SSHWithConfig(loadILO4SSHConfig(), "help", false)
	if err != nil { jsonErr(w, "Test SSH iLO nie powiódł się: "+strings.TrimSpace(out)+" "+err.Error(), 502); return }
	jsonOK(w, map[string]any{"ok":true,"message":"Połączenie SSH z iLO działa.","output":out})
}

// iLO4 Unlock przyjmuje PWM 0–255. "max" tylko ogranicza maksimum;
// "lock" wymusza konkretną prędkość i jest potrzebny dla ręcznych profili.
func ilo4FanCommand(fan, pwm int) error {
	if !ilo4FanControlConfigured() { return fmt.Errorf("sterowanie iLO4 nie jest skonfigurowane — włącz je w konfiguracji SSH") }
	if fan < 0 || fan > 5 { return fmt.Errorf("nieprawidłowy numer wentylatora iLO (dozwolone 0–5)") }
	if pwm < 23 || pwm > 255 { return fmt.Errorf("zakres iLO4 to 23–255 PWM (około 9–100%%)") }
	remote := fmt.Sprintf("fan p %d lock %d", fan, pwm)
	out, err := runILO4SSH(remote)
	if err != nil { return fmt.Errorf("iLO4 odrzuciło polecenie fan p %d lock %d: %s", fan, pwm, strings.TrimSpace(out)) }
	lowerOut := strings.ToLower(out)
	for _, rejected := range []string{"unknown command", "invalid command", "not supported", "usage:", "error:"} {
		if strings.Contains(lowerOut, rejected) { return fmt.Errorf("iLO4 nie potwierdziło polecenia fan p %d lock %d: %s", fan, pwm, strings.TrimSpace(out)) }
	}
	return nil
}

func setILO4AllFans(pwm int) error {
	for fan := 0; fan < 6; fan++ {
		if err := ilo4FanCommand(fan, pwm); err != nil { return err }
	}
	return nil
}

func ilo4UnlockAllFans() error {
	for fan := 0; fan < 6; fan++ {
		out, err := runILO4SSH(fmt.Sprintf("fan p %d unlock", fan))
		if err != nil { return fmt.Errorf("iLO4 nie zwolniło blokady wentylatora %d: %s", fan, strings.TrimSpace(out)) }
		lowerOut := strings.ToLower(out)
		for _, rejected := range []string{"unknown command", "invalid command", "not supported", "usage:", "error:"} {
			if strings.Contains(lowerOut, rejected) { return fmt.Errorf("iLO4 nie potwierdziło odblokowania wentylatora %d: %s", fan, strings.TrimSpace(out)) }
		}
	}
	return nil
}

func ilo4PresetLimit(temp float64, preset string) int {
	type point struct { t float64; p int }
	var curve []point
	switch preset {
	case "silent":
		curve = []point{{0,10},{40,10},{50,20},{60,40},{70,70},{80,100}}
	case "turbo":
		curve = []point{{0,50},{35,50},{45,70},{55,90},{65,100}}
	default:
		curve = []point{{0,20},{35,20},{45,30},{55,50},{65,75},{75,100}}
	}
	for i:=1; i<len(curve); i++ {
		if temp <= curve[i].t {
			a,b:=curve[i-1],curve[i]
			return a.p + int((temp-a.t)/(b.t-a.t)*float64(b.p-a.p))
		}
	}
	return 100
}

func (s *Server) handleTemps(w http.ResponseWriter, r *http.Request) {
	_, sensorsErr := runCmd("which", "sensors")
	installed := sensorsErr == nil

	fans := buildFanList()
	groups, _, _ := parseSensorsOutput()

	// Każde żądanie /api/temps wykonuje próbę odczytu BMC/IPMI.
	// Zwracamy jawny status tej próby, żeby UI odróżniał brak konfiguracji,
	// trwający odczyt (żądanie w toku), błąd połączenia i poprawny odczyt bez RPM.
	hardwareVendor := detectHardwareVendor()
	isHP := hardwareVendor == "HPE"
	ipmiAvailable := false
	ipmiStatus := "not_applicable"
	ipmiStatusMessage := "Odczyt IPMI nie dotyczy wykrytego sprzętu."
	ipmiFans := []FanInfo{}
	if isHP {
		ipmiStatus = "checking"
		ipmiStatusMessage = "Odpytuję kontroler BMC/iLO przez ipmitool…"
		if !ipmiBinaryPresent() {
			ipmiStatus = "unavailable"
			ipmiStatusMessage = "Brak ipmitool — nie można pobrać telemetrii BMC/iLO."
		} else if ipmiGroup, ipmiFanList, ipmiErr := parseIPMISensors(); ipmiErr != nil {
			ipmiStatus = "error"
			ipmiStatusMessage = ipmiErr.Error()
		} else {
			ipmiAvailable = true
			if ipmiGroup != nil { groups = append(groups, *ipmiGroup) }
			ipmiFans = ipmiFanList
			if len(ipmiFanList) == 0 {
				ipmiStatus = "connected_no_fans"
				ipmiStatusMessage = "Odczyt BMC działa, ale odpowiedź nie zawiera rozpoznanych czujników wentylatorów."
			} else {
				ipmiStatus = "connected"
				ipmiStatusMessage = fmt.Sprintf("Odczyt BMC udany: wykryto %d czujników wentylatorów.", len(ipmiFanList))
				knownRPM, knownPercent := 0, 0
				for _, f := range ipmiFanList {
					if f.RPMAvailable { knownRPM++ }
					if f.PWM >= 0 && f.ControlMethod == "ipmi-readonly" { knownPercent++ }
				}
				if knownRPM == 0 && knownPercent > 0 {
					ipmiStatus = "connected_percent"
					ipmiStatusMessage = fmt.Sprintf("BMC odpowiada: %d czujników, dostępne wartości prędkości w procentach dla %d wentylatorów; RPM nie jest raportowane.", len(ipmiFanList), knownPercent)
				} else if knownRPM == 0 {
					ipmiStatus = "connected_no_rpm"
					ipmiStatusMessage = fmt.Sprintf("BMC odpowiada i zwróciło %d czujników, ale nie podało RPM ani procentowej wartości prędkości.", len(ipmiFanList))
				}
			}
		}
	}
	iloControl := isHP && ilo4FanControlConfigured()
	if iloControl {
		for i := range ipmiFans {
			ipmiFans[i].ControlMethod = "ilo4-ssh"
			ipmiFans[i].Controllable = true
		}
	}
	// Na HPE priorytetem jest lista fizycznych wentylatorów z iLO/BMC,
	// ponieważ hwmon może pokazywać niepowiązane kanały PWM lub niepełne dane.
	if isHP && len(ipmiFans) > 0 {
		fans = append([]FanInfo(nil), ipmiFans...)
	} else if len(fans) == 0 {
		fans = append(fans, ipmiFans...)
	}

	fanAutoMu.Lock(); autoOn := fanAutoEnabled; fanAutoMu.Unlock()
	fanCfgMu.RLock(); cfg := fanCfg; fanCfgMu.RUnlock()
	fanAutoRuntimeMu.RLock()
	autoLastTemp, autoLastPWM, autoLastAt, autoLastError := fanAutoLastTemp, fanAutoLastPWM, fanAutoLastAt, fanAutoLastError
	fanAutoRuntimeMu.RUnlock()

	tempHistory.mu.Lock()
	cpuH := append([]float64{}, tempHistory.CPU...)
	mbH  := append([]float64{}, tempHistory.MB...)
	pwmH := append([]float64{}, tempHistory.PWM...)
	tempHistory.mu.Unlock()

	jsonOK(w, map[string]any{
		"installed":              installed,
		"i8k_installed":          i8kInstalled(),
		"hwmon_fans":             len(discoverHwmonFans()) > 0,
		"is_hp_server":           isHP,
		"hardware_vendor":        hardwareVendor,
		"ipmi_available":         ipmiAvailable,
		"ilo_data_status":        ipmiStatus,
		"ilo_data_message":       ipmiStatusMessage,
		"ilo_data_checked_at":    time.Now().Format(time.RFC3339),
		"ilo_data_method":        "ipmitool sensor list",
		"ipmi_fans_controllable": iloControl,
		"ilo4_control_configured": iloControl,
		"auto_mode":              autoOn,
		"auto_last_temp":         autoLastTemp,
		"auto_last_pwm":          autoLastPWM,
		"auto_last_percent":      func() int { if autoLastPWM < 0 { return -1 }; return int(float64(autoLastPWM)*100.0/255.0+0.5) }(),
		"auto_last_update":       func() string { if autoLastAt.IsZero() { return "" }; return autoLastAt.Format(time.RFC3339) }(),
		"auto_last_error":        autoLastError,
		"preset":                 cfg.Preset,
		"fan_config":             cfg,
		"groups":                 groups,
		"fans":                   fans,     // wentylatory hwmon/i8k — sterowalne przez handleFanControl
		"ipmi_fans":              ipmiFans, // wentylatory z BMC — tylko odczyt (RPM/%)
		"history":                map[string]any{"cpu": cpuH, "mb": mbH, "pwm": pwmH},
	})
}

func (s *Server) handleTempsInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", 405); return }
	out, err := runCmd("apt-get", "install", "-y", "lm-sensors", "fancontrol")
	if err != nil { jsonErr(w, dockerCommandError(out, err), 500); return }
	// best-effort: sensors-detect bywa niekompletny na części sprzętu, ale sensors działa i bez niego
	runCmd("sensors-detect", "--auto")
	jsonOK(w, map[string]string{"status": "ok", "output": out})
}

func (s *Server) handleFanControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", 405); return }

	var req struct {
		Fan     int    `json:"fan"`      // 0=wszystkie, 1,2...=konkretny (1-based)
		PWM     int    `json:"pwm"`      // 0-255
		PWMFile string `json:"pwm_file"` // opcjonalnie: bezpośrednia ścieżka /sys/.../pwmN
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }

	if req.PWM < 0 || req.PWM > 255 {
		jsonErr(w, "pwm must be 0-255", 400); return
	}

	// Wentylatory iLO4 sterujemy przez SSH tylko po jawnej konfiguracji.
	if strings.HasPrefix(strings.ToLower(req.PWMFile), "ilo4:") || (req.PWMFile == "" && len(discoverHwmonFans()) == 0 && isHPServer() && ilo4FanControlConfigured()) {
		fan := req.Fan
		if strings.HasPrefix(strings.ToLower(req.PWMFile), "ilo4:") {
			parsed, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(req.PWMFile), "ilo4:"))
			if err != nil { jsonErr(w, "invalid iLO fan identifier", 400); return }
			fan = parsed
		}
		pwm := req.PWM
		if pwm < 23 { pwm = 23 }
		if err := ilo4FanCommand(fan, pwm); err != nil { jsonErr(w, err.Error(), 502); return }
		jsonOK(w, map[string]any{"status":"ok","pwm":pwm,"percent":int((float64(pwm)/255.0)*100.0+0.5),"fan":fan,"method":"ilo4-ssh"})
		return
	}

	hwFans := discoverHwmonFans()

	if len(hwFans) == 0 {
		level := 0
		switch { case req.PWM >= 200: level=3; case req.PWM >= 130: level=2; case req.PWM >= 60: level=1 }
		if !i8kInstalled() { jsonErr(w, "brak obsługi sterowania wentylatorami (hwmon/i8k/iLO4)", 501); return }
		out, err := runCmd("i8kctl", "fan", strconv.Itoa(level), strconv.Itoa(level))
		if err != nil { jsonErr(w, strings.TrimSpace(out), 502); return }
		jsonOK(w, map[string]any{"status":"ok","pwm":req.PWM,"method":"i8k"})
		return
	}

	// Jeśli podano bezpośrednią ścieżkę — użyj jej
	if req.PWMFile != "" {
		// Walidacja bezpieczeństwa — tylko /sys/class/hwmon/
		// Sam prefiks nie wystarczał ("/sys/class/hwmon/../../etc/x") — dopuszczamy tylko wykryte kanały PWM
		known := false
		for _, hf := range hwFans {
			if hf.pwmFile == req.PWMFile { known = true; break }
		}
		if !known {
			jsonErr(w, "invalid pwm_file path", 400); return
		}
		if err := setPWMManual(req.PWMFile, req.PWM); err != nil { jsonErr(w, err.Error(), 500); return }
	} else if req.Fan == 0 {
		// Ustaw wszystkie
		var errs []string
		for _, hf := range hwFans {
			if err := setPWMManual(hf.pwmFile, req.PWM); err != nil { errs = append(errs, err.Error()) }
		}
		if len(errs) > 0 { jsonErr(w, strings.Join(errs, "; "), 500); return }
	} else if req.Fan >= 1 && req.Fan <= len(hwFans) {
		if err := setPWMManual(hwFans[req.Fan-1].pwmFile, req.PWM); err != nil { jsonErr(w, err.Error(), 500); return }
	} else {
		jsonErr(w, "nieprawidłowy numer wentylatora", 400); return
	}

	time.Sleep(300 * time.Millisecond)
	result := buildFanList()
	jsonOK(w, map[string]any{"status":"ok","pwm":req.PWM,"fans":result,"method":"hwmon"})
}

func (s *Server) handleFanAuto(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", 405); return }

	// Krzywa automatyczna Nimbus zapisuje PWM przez hwmon/i8k, a nie przez iLO.
	// Nie pozwól UI udawać trybu AUTO na serwerze HPE, gdy brakuje lokalnego PWM.
	if isHPServer() {
		var probe struct { Enable *bool `json:"enable"`; Preset string `json:"preset"` }
		// Pusty body jest dozwolony (enable=false), ale uszkodzony JSON nie może po cichu wyłączyć trybu Auto
		if err := json.NewDecoder(r.Body).Decode(&probe); err != nil && !errors.Is(err, io.EOF) { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		enable := probe.Enable != nil && *probe.Enable
		if !ilo4FanControlConfigured() {
			jsonErr(w, "Tryb Auto iLO4 wymaga zapisanej i włączonej konfiguracji SSH.", 400)
			return
		}
		if probe.Preset != "" {
			fanCfgMu.Lock()
			if probe.Preset == "silent" || probe.Preset == "balanced" || probe.Preset == "turbo" { fanCfg.Preset = probe.Preset }
			err := saveFanConfig(fanCfg)
			fanCfgMu.Unlock()
			if err != nil { jsonErr(w, "zapis konfiguracji wentylatorów: "+err.Error(), 500); return }
		}
		fanAutoMu.Lock()
		defer fanAutoMu.Unlock()
		if enable && !fanAutoEnabled {
			// Najpierw pełna prędkość PWM 255; krzywa dostosuje ją po pomiarze.
			if err := setILO4AllFans(255); err != nil { jsonErr(w, err.Error(), 502); return }
			fanAutoStop = make(chan struct{})
			fanAutoEnabled = true
			lastPWM = 255
			saveFanAutoState(true)
			startFanAutoLoop()
		} else if !enable && fanAutoEnabled {
			close(fanAutoStop)
			fanAutoEnabled = false
			saveFanAutoState(false)
			// Po wyłączeniu Auto oddaj sterowanie krzywej termicznej iLO.
			if err := ilo4UnlockAllFans(); err != nil { jsonErr(w, err.Error(), 502); return }
			lastPWM = -1
		}
		fanCfgMu.RLock(); preset := fanCfg.Preset; fanCfgMu.RUnlock()
		jsonOK(w, map[string]any{"status":"ok","auto":fanAutoEnabled,"preset":preset})
		return
	}

	var req struct {
		Enable bool   `json:"enable"`
		Preset string `json:"preset"`
	}
	req.Enable = true
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) { jsonErr(w, "invalid request", http.StatusBadRequest); return }

	if req.Preset != "" {
		if req.Preset != "silent" && req.Preset != "balanced" && req.Preset != "turbo" { jsonErr(w, "nieprawidłowy profil", 400); return }
		fanCfgMu.Lock()
		fanCfg.Preset = req.Preset
		err := saveFanConfig(fanCfg)
		fanCfgMu.Unlock()
		if err != nil { jsonErr(w, "zapis konfiguracji wentylatorów: "+err.Error(), 500); return }
	}

	fanAutoMu.Lock()
	defer fanAutoMu.Unlock()

	if req.Enable && !fanAutoEnabled {
		fanAutoStop = make(chan struct{})
		fanAutoEnabled = true
		lastPWM = -1
		saveFanAutoState(true)
		startFanAutoLoop()
		fanCfgMu.RLock(); preset := fanCfg.Preset; fanCfgMu.RUnlock()
		jsonOK(w, map[string]any{"status":"ok","auto":true,"preset":preset})
	} else if !req.Enable && fanAutoEnabled {
		close(fanAutoStop)
		fanAutoEnabled = false
		saveFanAutoState(false)
		// Przywróć sterowanie automatyczne BIOS
		var errs []string
		for _, hf := range discoverHwmonFans() {
			if err := setPWMAuto(hf.pwmFile); err != nil { errs = append(errs, err.Error()) }
		}
		if len(errs) > 0 { jsonErr(w, "tryb Auto wyłączony, ale nie przywrócono sterowania BIOS: "+strings.Join(errs, "; "), 500); return }
		jsonOK(w, map[string]any{"status":"ok","auto":false})
	} else {
		fanCfgMu.RLock(); preset := fanCfg.Preset; fanCfgMu.RUnlock()
		jsonOK(w, map[string]any{"status":"ok","auto":fanAutoEnabled,"preset":preset})
	}
}

func (s *Server) handleFanAutoStatus(w http.ResponseWriter, r *http.Request) {
	fanAutoMu.Lock(); autoOn := fanAutoEnabled; fanAutoMu.Unlock()
	fanCfgMu.RLock(); cfg := fanCfg; fanCfgMu.RUnlock()
	jsonOK(w, map[string]any{"auto":autoOn,"preset":cfg.Preset,"config":cfg})
}

func (s *Server) handleFanConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		fanCfgMu.RLock(); cfg := fanCfg; fanCfgMu.RUnlock()
		jsonOK(w, cfg)
	case http.MethodPost:
		var req FanConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErr(w, "invalid JSON", 400); return
		}
		if req.Preset != "silent" && req.Preset != "balanced" && req.Preset != "turbo" { req.Preset = "balanced" }
		if req.Hyst <= 0 || req.Hyst > 20 { req.Hyst = 5 }
		if req.NightFrom < 0 || req.NightFrom > 23 { req.NightFrom = 22 }
		if req.NightTo   < 0 || req.NightTo   > 23 { req.NightTo = 6 }
		fanCfgMu.Lock(); fanCfg = req; saveErr := saveFanConfig(req); fanCfgMu.Unlock()
		if saveErr != nil { jsonErr(w, "zapis konfiguracji wentylatorów: "+saveErr.Error(), 500); return }
		lastPWM = -1
		if isHPServer() && ilo4FanControlConfigured() {
			// Kliknięcie Cichy/Zbalansowany/Turbo od razu aplikuje profil
			// do wszystkich kanałów 0–5, nie tylko zapisuje go w JSON.
			// Profil uwzględnia aktualną temperaturę. Przy braku odczytu
			// używamy 100%, a nie ryzykujemy zbyt niskich obrotów.
			temp := cpuTempNow()
			percent := 100
			if temp > 0 { percent = ilo4PresetLimit(temp, req.Preset) }
			pwm := int(float64(percent)*255.0/100.0 + 0.5)
			if pwm < 23 { pwm = 23 }
			if err := setILO4AllFans(pwm); err != nil { jsonErr(w, "Profil zapisano, ale iLO4 nie zastosowało go: "+err.Error(), 502); return }
			lastPWM = pwm
		}
		jsonOK(w, map[string]any{"status":"ok","config":req})
	default:
		jsonErr(w, "method not allowed", 405)
	}
}

func (s *Server) handleFanDebug(w http.ResponseWriter, r *http.Request) {
	hwFans := discoverHwmonFans()
	var info []map[string]any
	for i, hf := range hwFans {
		pwmVal := readPWM(hf.pwmFile)
		pwmMode := readPWMMode(hf.pwmFile)
		rpm := readRPM(hf.rpmFile)
		pwmEnable, _ := os.ReadFile(hf.pwmFile + "_enable")
		info = append(info, map[string]any{
			"index":      i + 1,
			"hwmon":      hf.hwmonPath,
			"pwm_file":   hf.pwmFile,
			"rpm_file":   hf.rpmFile,
			"label":      hf.label,
			"pwm":        pwmVal,
			"pwm_mode":   pwmMode,
			"pwm_enable": strings.TrimSpace(string(pwmEnable)),
			"rpm":        rpm,
			"pwm_min":    hf.pwmMin,
			"pwm_max":    hf.pwmMax,
		})
	}
	// Też sprawdź raw /sys
	rawPaths, _ := filepath.Glob("/sys/class/hwmon/hwmon*/pwm*")
	jsonOK(w, map[string]any{
		"hwmon_fans":  info,
		"raw_pwm_paths": rawPaths,
		"i8k": i8kInstalled(),
	})
}
