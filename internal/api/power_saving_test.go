package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSpindownValues(t *testing.T) {
	want := map[int]int{0: 0, 10: 120, 20: 240, 30: 241, 60: 242, 120: 244, 240: 248}
	for m, v := range want {
		if got := spindownValue(m); got != v {
			t.Errorf("%d min: %d, oczekiwano %d", m, got, v)
		}
	}
	r := powerUdevRules(map[string]int{"WD-ABC123": 20, "ZA1B2C": 0, `zly"; rm`: 10}, "/usr/sbin/hdparm")
	if !strings.Contains(r, `ENV{ID_SERIAL_SHORT}=="WD-ABC123", RUN+="/usr/sbin/hdparm -S 240 /dev/%k"`) || strings.Contains(r, "ZA1B2C") || strings.Contains(r, "zly") {
		t.Fatalf("reguły:\n%s", r)
	}
	if powerUdevRules(map[string]int{"X": 0}, "h") != "" {
		t.Fatal("bez dysków do usypiania reguła ma zniknąć")
	}
}

func TestCPUPowerApply(t *testing.T) {
	dir := t.TempDir()
	oldSys, oldTmp := powerSysCPU, powerTmpfiles
	powerSysCPU, powerTmpfiles = dir, filepath.Join(dir, "tmpfiles", "nimbus-cpu.conf")
	defer func() { powerSysCPU, powerTmpfiles = oldSys, oldTmp }()
	for _, c := range []string{"cpu0", "cpu1"} {
		d := filepath.Join(dir, c, "cpufreq")
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "scaling_governor"), []byte("performance\n"), 0o644)
		os.WriteFile(filepath.Join(d, "energy_performance_preference"), []byte("performance\n"), 0o644)
	}
	if errs := applyCPUPower(PowerConfig{Governor: "powersave", EPP: "balance_power"}); len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, c := range []string{"cpu0", "cpu1"} {
		if g := readSysValue(filepath.Join(dir, c, "cpufreq", "scaling_governor")); g != "powersave" {
			t.Errorf("%s governor %q", c, g)
		}
		if e := readSysValue(filepath.Join(dir, c, "cpufreq", "energy_performance_preference")); e != "balance_power" {
			t.Errorf("%s epp %q", c, e)
		}
	}
	tmp, _ := os.ReadFile(powerTmpfiles)
	if !strings.Contains(string(tmp), "scaling_governor - - - - powersave") || !strings.Contains(string(tmp), "energy_performance_preference - - - - balance_power") {
		t.Fatalf("tmpfiles:\n%s", tmp)
	}
	applyCPUPower(PowerConfig{})
	if _, err := os.Stat(powerTmpfiles); !os.IsNotExist(err) {
		t.Fatal("po wyłączeniu plik tmpfiles powinien zniknąć")
	}
}

func TestPowerScheduleSlots(t *testing.T) {
	loc := time.Local
	s := PowerSchedule{Enabled: true, Off: "23:30", On: "07:00", Days: [7]bool{true, true, true, true, true, false, false}} // pn–pt
	// piątek 18.12.2026 23:40 → slot piątek 23:30, pobudka sobota 7:00
	now := time.Date(2026, 12, 18, 23, 40, 0, 0, loc)
	slot, ok := powerOffSlot(s, now)
	if !ok || !slot.Equal(time.Date(2026, 12, 18, 23, 30, 0, 0, loc)) {
		t.Fatalf("slot %v", slot)
	}
	if w := powerWakeTime(s, now); !w.Equal(time.Date(2026, 12, 19, 7, 0, 0, 0, loc)) {
		t.Fatalf("pobudka %v", w)
	}
	// niedziela 20.12 23:45 — niedziela nie jest w harmonogramie → ostatni slot to piątek
	slot, _ = powerOffSlot(s, time.Date(2026, 12, 20, 23, 45, 0, 0, loc))
	if !slot.Equal(time.Date(2026, 12, 18, 23, 30, 0, 0, loc)) {
		t.Fatalf("niedziela: %v", slot)
	}
	// wyłączenie rano, włączenie wieczorem tego samego dnia
	s2 := PowerSchedule{Off: "09:00", On: "17:00", Days: [7]bool{true, true, true, true, true, true, true}}
	if w := powerWakeTime(s2, time.Date(2026, 12, 21, 9, 1, 0, 0, loc)); !w.Equal(time.Date(2026, 12, 21, 17, 0, 0, 0, loc)) {
		t.Fatalf("ten sam dzień: %v", w)
	}
}

func TestPowerTick(t *testing.T) {
	dir := t.TempDir()
	oldC, oldS, oldNow, oldOff, oldN, oldD := powerConfigFile, powerStateFile, powerNow, powerShutdown, dataProtectNotify, dockerAutoStateFile
	powerConfigFile, powerStateFile, dockerAutoStateFile = filepath.Join(dir, "p.json"), filepath.Join(dir, "s.json"), filepath.Join(dir, "d.json")
	defer func() {
		powerConfigFile, powerStateFile, powerNow, powerShutdown, dataProtectNotify, dockerAutoStateFile = oldC, oldS, oldNow, oldOff, oldN, oldD
	}()
	var notes []string
	dataProtectNotify = func(title, msg, sev string) { notes = append(notes, title) }
	var woke []time.Time
	powerShutdown = func(w time.Time) error { woke = append(woke, w); return nil }
	writeJSONFile(powerConfigFile, PowerConfig{Schedule: PowerSchedule{Enabled: true, Off: "01:00", On: "07:00", Days: [7]bool{true, true, true, true, true, true, true}}}, 0o644)
	at := func(h, m int) { powerNow = func() time.Time { return time.Date(2026, 12, 21, h, m, 0, 0, time.Local) } }

	// trwa kopia → czeka
	backupMu.Lock()
	backupRunning["x"] = context.CancelFunc(func() {})
	backupMu.Unlock()
	at(1, 0)
	powerTick()
	at(1, 1)
	powerTick()
	if len(woke) != 0 || len(notes) != 1 || notes[0] != "Wyłączenie serwera wstrzymane" {
		t.Fatalf("w trakcie kopii: woke=%v notes=%v", woke, notes)
	}
	backupMu.Lock()
	delete(backupRunning, "x")
	backupMu.Unlock()
	at(1, 20)
	powerTick()
	if len(woke) != 1 || !woke[0].Equal(time.Date(2026, 12, 21, 7, 0, 0, 0, time.Local)) {
		t.Fatalf("po kopii: %v", woke)
	}
	// po pobudce (7:00) ten sam slot nie wyłącza ponownie
	at(7, 1)
	powerTick()
	if len(woke) != 1 {
		t.Fatal("wyłączył się zaraz po włączeniu")
	}
	// następnej nocy, ale włączony ręcznie o 3:30 (slot 1:00 sprzed >2h) — nie wyłącza
	powerNow = func() time.Time { return time.Date(2026, 12, 22, 3, 30, 0, 0, time.Local) }
	powerTick()
	if len(woke) != 1 {
		t.Fatal("wyłączył się za zaległą porę")
	}
}

func TestPowerSavingValidation(t *testing.T) {
	dir := t.TempDir()
	oldC, oldSys := powerConfigFile, powerSysCPU
	powerConfigFile, powerSysCPU = filepath.Join(dir, "p.json"), filepath.Join(dir, "sys")
	defer func() { powerConfigFile, powerSysCPU = oldC, oldSys }()
	d := filepath.Join(powerSysCPU, "cpu0", "cpufreq")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "scaling_available_governors"), []byte("performance powersave\n"), 0o644)
	post := func(c PowerConfig) int {
		b, _ := json.Marshal(c)
		r := httptest.NewRecorder()
		(&Server{}).handlePowerSaving(r, httptest.NewRequest("POST", "/api/power-saving", bytes.NewReader(b)))
		return r.Code
	}
	for name, c := range map[string]PowerConfig{
		"zły czas":      {Disks: map[string]int{"ABC": 15}},
		"zły serial":    {Disks: map[string]int{`a"b`: 10}},
		"nieznany tryb": {Governor: "turbo"},
		"wstrzyknięcie": {Governor: "powersave\nw /etc/shadow"},
		"te same godz.": {Schedule: PowerSchedule{Enabled: true, Off: "07:00", On: "07:00", Days: [7]bool{true}}},
		"bez dni":       {Schedule: PowerSchedule{Enabled: true, Off: "01:00", On: "07:00"}},
		"zła godzina":   {Schedule: PowerSchedule{Enabled: true, Off: "25:00", On: "07:00", Days: [7]bool{true}}},
	} {
		if c := post(c); c == 200 {
			t.Errorf("%s: przeszło", name)
		}
	}
	if c := post(PowerConfig{Governor: "powersave"}); c != 200 {
		t.Fatalf("poprawne: %d", c)
	}
}
