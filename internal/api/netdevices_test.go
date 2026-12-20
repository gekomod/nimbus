package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type ndFake struct {
	arp   []wolNeighbor
	notes []string
	now   time.Time
}

func ndSetup(t *testing.T) *ndFake {
	t.Helper()
	dir := t.TempDir()
	f := &ndFake{now: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
	oui := filepath.Join(dir, "oui.txt")
	os.WriteFile(oui, []byte("A4-BB-6D   (hex)\t\tDell Inc.\nF0-18-98   (hex)\t\tApple, Inc.\n"), 0o644)
	old := []any{netDevFile, netDevNow, netDevArp, netDevLeases, netDevOwnMACs, netDevProbe, netDevNotify, netDevOUIs}
	netDevFile = filepath.Join(dir, "nd.json")
	netDevNow = func() time.Time { return f.now }
	netDevArp = func() []wolNeighbor { return f.arp }
	netDevLeases = func() []dhcpLease {
		return []dhcpLease{{IP: "192.168.1.57", MAC: "F0:18:98:AA:BB:CC", Hostname: "iPhone-Ani"}}
	}
	netDevOwnMACs = func() map[string]bool { return map[string]bool{"02:42:00:00:00:01": true} }
	netDevProbe = func() {}
	netDevNotify = func(title, msg string) { f.notes = append(f.notes, title+" | "+msg) }
	netDevOUIs = []string{oui}
	netDevOUIOnce, netDevOUI, netDevRunning = sync.Once{}, nil, false
	t.Cleanup(func() {
		netDevFile, netDevNow, netDevArp, netDevLeases = old[0].(string), old[1].(func() time.Time), old[2].(func() []wolNeighbor), old[3].(func() []dhcpLease)
		netDevOwnMACs, netDevProbe, netDevNotify, netDevOUIs = old[4].(func() map[string]bool), old[5].(func()), old[6].(func(string, string)), old[7].([]string)
		netDevOUIOnce, netDevOUI = sync.Once{}, nil
	})
	return f
}

func ndCall(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{}).handleNetDevices(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func ndDevices(t *testing.T) map[string]map[string]any {
	_, g := ndCall(t, "GET", "/api/net-devices", "")
	m := map[string]map[string]any{}
	for _, d := range g["devices"].([]any) {
		x := d.(map[string]any)
		m[x["mac"].(string)] = x
	}
	return m
}

func TestNetDevicesBaselineThenAlert(t *testing.T) {
	f := ndSetup(t)
	f.arp = []wolNeighbor{{IP: "192.168.1.1", MAC: "a4:bb:6d:00:00:01"}, {IP: "192.168.1.10", MAC: "02:42:00:00:00:01"}}
	netDevScan() // pierwszy skan: wszystko znane, bez powiadomień
	if len(f.notes) != 0 {
		t.Fatalf("alarm przy pierwszym skanie: %v", f.notes)
	}
	d := ndDevices(t)
	if len(d) != 1 || d["a4:bb:6d:00:00:01"]["known"] != true || d["a4:bb:6d:00:00:01"]["vendor"] != "Dell Inc." {
		t.Fatalf("po pierwszym skanie: %v", d) // własna karta serwera pominięta
	}

	// nowy telefon: nazwa z DHCP, producent z OUI
	f.now = f.now.Add(5 * time.Minute)
	f.arp = append(f.arp, wolNeighbor{IP: "192.168.1.57", MAC: "f0:18:98:aa:bb:cc"})
	if n := netDevScan(); len(n) != 1 {
		t.Fatalf("nowe: %v", n)
	}
	if len(f.notes) != 1 || f.notes[0] != "Nowe urządzenie w sieci | iPhone-Ani · 192.168.1.57 · Apple, Inc. · f0:18:98:aa:bb:cc. Jeśli go nie znasz — sprawdź w panelu: Sieć → Urządzenia w sieci." {
		t.Fatalf("powiadomienie: %v", f.notes)
	}
	// ponowny skan — już nie nowe
	f.now = f.now.Add(5 * time.Minute)
	netDevScan()
	if len(f.notes) != 1 {
		t.Fatalf("powtórka: %v", f.notes)
	}
	d = ndDevices(t)
	if d["f0:18:98:aa:bb:cc"]["known"] != false {
		t.Fatal("niezaakceptowane powinno zostać „nowe”")
	}

	// nadanie nazwy = rozpoznane
	if code, _ := ndCall(t, "POST", "/api/net-devices/F0-18-98-AA-BB-CC/save", `{"name":"Telefon Ani"}`); code != 200 {
		t.Fatalf("save %d", code)
	}
	if d = ndDevices(t); d["f0:18:98:aa:bb:cc"]["known"] != true || d["f0:18:98:aa:bb:cc"]["name"] != "Telefon Ani" {
		t.Fatalf("po nazwaniu: %v", d["f0:18:98:aa:bb:cc"])
	}

	// zapomniane — przy kolejnym pojawieniu się znów alarm
	ndCall(t, "POST", "/api/net-devices/f0:18:98:aa:bb:cc/delete", "")
	f.now = f.now.Add(5 * time.Minute)
	netDevScan()
	if len(f.notes) != 2 {
		t.Fatalf("po zapomnieniu: %v", f.notes)
	}

	// wiele naraz — jedno zbiorcze powiadomienie; losowy MAC opisany
	f.now = f.now.Add(5 * time.Minute)
	for i := 0; i < 7; i++ {
		f.arp = append(f.arp, wolNeighbor{IP: fmt.Sprintf("192.168.1.%d", 100+i), MAC: fmt.Sprintf("da:00:00:00:00:%02x", i)})
	}
	netDevScan()
	if len(f.notes) != 3 || !strings.HasPrefix(f.notes[2], "Nowe urządzenia w sieci: 7 | ") || !strings.Contains(f.notes[2], "prywatny adres MAC") || !strings.Contains(f.notes[2], "…i 2 więcej") {
		t.Fatalf("zbiorcze: %v", f.notes)
	}
	ndCall(t, "POST", "/api/net-devices/accept-all", "")
	for mac, x := range ndDevices(t) {
		if x["known"] != true {
			t.Fatalf("accept-all: %s", mac)
		}
	}

	// wyłączone powiadomienia
	ndCall(t, "POST", "/api/net-devices/settings", `{"alerts":false}`)
	f.now = f.now.Add(5 * time.Minute)
	f.arp = append(f.arp, wolNeighbor{IP: "192.168.1.200", MAC: "a4:bb:6d:00:00:99"})
	netDevScan()
	if len(f.notes) != 3 {
		t.Fatalf("mimo wyłączenia: %v", f.notes)
	}
	if code, _ := ndCall(t, "POST", "/api/net-devices/zz/save", `{}`); code != 400 {
		t.Fatal("zły MAC")
	}
}

func TestNetDevicesTickInterval(t *testing.T) {
	f := ndSetup(t)
	scans := 0
	netDevProbe = func() { scans++ }
	netDevicesTick()
	waitFor(t, "pierwszy skan", func() bool { netDevMu.Lock(); defer netDevMu.Unlock(); return !netDevRunning && scans == 1 })
	f.now = f.now.Add(3 * time.Minute)
	netDevicesTick() // za wcześnie
	f.now = f.now.Add(3 * time.Minute)
	netDevicesTick()
	waitFor(t, "drugi skan", func() bool { netDevMu.Lock(); defer netDevMu.Unlock(); return !netDevRunning && scans == 2 })
	if scans != 2 {
		t.Fatalf("skanów: %d", scans)
	}
}
