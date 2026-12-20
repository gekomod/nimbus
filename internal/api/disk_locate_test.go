package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type locateWorld struct {
	mu     sync.Mutex
	leds   []string
	bursts int
	tool   string
	ledOK  bool
	burstE error
}

func (w *locateWorld) count() (int, []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bursts, append([]string(nil), w.leds...)
}

func locateTestWorld(t *testing.T) *locateWorld {
	t.Helper()
	w := &locateWorld{tool: "ledctl", ledOK: true}
	o1, o2, o3, o4, o5 := locateDevExists, locateFindSlot, locateLED, locateBurst, locatePeriod
	t.Cleanup(func() {
		for _, d := range []string{"/dev/sda", "/dev/sdb", "/dev/nvme0n1"} {
			locateStop(d)
		}
		locateDevExists, locateFindSlot, locateLED, locateBurst, locatePeriod = o1, o2, o3, o4, o5
	})
	locatePeriod = 10 * time.Millisecond
	locateDevExists = func(dev string) bool { return dev != "/dev/sdz" }
	locateFindSlot = func(dev string) (BaySlot, EnclosureInfo, bool) {
		if dev == "/dev/sda" {
			return BaySlot{Slot: 3, Device: dev, Occupied: true}, EnclosureInfo{Tool: w.tool}, true
		}
		return BaySlot{}, EnclosureInfo{Tool: w.tool}, false
	}
	locateLED = func(s BaySlot, action string, enc EnclosureInfo) LEDResult {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.leds = append(w.leds, action)
		if !w.ledOK {
			return LEDResult{Error: "No enclosure"}
		}
		return LEDResult{OK: true}
	}
	locateBurst = func(ctx context.Context, dev string, d time.Duration) error {
		w.mu.Lock()
		w.bursts++
		e := w.burstE
		w.mu.Unlock()
		return e
	}
	return w
}

func locateCall(t *testing.T, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	method := "POST"
	if body == nil {
		method = "GET"
	}
	rec := httptest.NewRecorder()
	(&Server{}).handleBayLocate(rec, httptest.NewRequest(method, path, bytes.NewReader(b)))
	var m map[string]any
	json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("nie doczekano się: " + what)
}

func TestLocateUsesBayLEDAndTurnsItOff(t *testing.T) {
	w := locateTestWorld(t)
	j, err := locateStart("/dev/sda", "auto", 80*time.Millisecond)
	if err != nil || j.Method != "led" || j.Slot != 3 {
		t.Fatalf("start: %+v %v", j, err)
	}
	if l := locateList(); len(l) != 1 || l[0].Device != "/dev/sda" {
		t.Fatalf("lista: %+v", l)
	}
	waitFor(t, "zgaszenie diody", func() bool { _, l := w.count(); return len(l) == 2 && len(locateList()) == 0 })
	if b, l := w.count(); l[0] != "locate-on" || l[1] != "locate-off" || b != 0 {
		t.Fatalf("dioda: %v, odczyty: %d", l, b)
	}
	// ręczne zatrzymanie gasi od razu
	locateStart("/dev/sda", "auto", time.Hour)
	if !locateStop("/dev/sda") {
		t.Fatal("stop")
	}
	if _, l := w.count(); l[len(l)-1] != "locate-off" || len(locateList()) != 0 {
		t.Fatalf("po stop: %v %v", l, locateList())
	}
}

func TestLocateFallsBackToActivity(t *testing.T) {
	w := locateTestWorld(t)
	// dysk poza mapą zatok → mruganie aktywnością
	j, err := locateStart("/dev/sdb", "auto", time.Hour)
	if err != nil || j.Method != "activity" || j.Note != "" {
		t.Fatalf("sdb: %+v %v", j, err)
	}
	waitFor(t, "kilka odczytów", func() bool { b, _ := w.count(); return b >= 4 })
	locateStop("/dev/sdb")
	b, _ := w.count()
	time.Sleep(50 * time.Millisecond)
	if b2, _ := w.count(); b2 != b {
		t.Fatal("czyta dalej po zatrzymaniu")
	}
	// dioda zawiodła → aktywność z wyjaśnieniem
	w.mu.Lock()
	w.ledOK = false
	w.mu.Unlock()
	j, _ = locateStart("/dev/sda", "auto", time.Hour)
	if j.Method != "activity" || !strings.Contains(j.Note, "No enclosure") {
		t.Fatalf("fallback: %+v", j)
	}
	locateStop("/dev/sda")
	// tryb „tylko dioda” bez diody = błąd, bez odczytów
	if _, err := locateStart("/dev/sdb", "led", time.Hour); err == nil {
		t.Fatal("led bez diody")
	}
	// tylko aktywność — nawet gdy dioda jest
	w.mu.Lock()
	w.ledOK = true
	w.mu.Unlock()
	if j, _ := locateStart("/dev/sda", "activity", time.Hour); j.Method != "activity" {
		t.Fatal("wymuszona aktywność")
	}
	// brak narzędzia LED (mock) → aktywność
	locateStop("/dev/sda")
	w.mu.Lock()
	w.tool = "mock"
	w.mu.Unlock()
	if j, _ := locateStart("/dev/sda", "auto", time.Hour); j.Method != "activity" {
		t.Fatal("mock")
	}
}

func TestLocateValidationAndHTTP(t *testing.T) {
	w := locateTestWorld(t)
	for _, d := range []string{"/dev/sda1", "/dev/../etc/passwd", "/etc/shadow", "/dev/sdz"} {
		if _, err := locateStart(d, "auto", time.Second); err == nil {
			t.Fatalf("przyjęto %s", d)
		}
	}
	w.burstE = errors.New("input/output error")
	if _, err := locateStart("/dev/sdb", "activity", time.Hour); err == nil || !strings.Contains(err.Error(), "input/output error") {
		t.Fatalf("błąd odczytu: %v", err)
	}
	if len(locateList()) != 0 {
		t.Fatal("wpis po błędzie")
	}
	w.burstE = nil
	if c, m := locateCall(t, "/api/bays/locate", map[string]any{"device": "nvme0n1", "seconds": 60}); c != 200 || m["job"].(map[string]any)["method"] != "activity" || m["job"].(map[string]any)["device"] != "/dev/nvme0n1" {
		t.Fatalf("POST: %d %v", c, m)
	}
	if c, _ := locateCall(t, "/api/bays/locate", map[string]any{"device": "sda", "seconds": 5}); c != 400 {
		t.Fatal("za krótko")
	}
	if c, _ := locateCall(t, "/api/bays/locate", map[string]any{"device": "sda", "mode": "boom"}); c != 400 {
		t.Fatal("zły tryb")
	}
	if _, m := locateCall(t, "/api/bays/locate", nil); len(m["active"].([]any)) != 1 {
		t.Fatalf("GET: %v", m)
	}
	if _, m := locateCall(t, "/api/bays/locate/stop", map[string]any{"device": "/dev/nvme0n1"}); m["stopped"] != true || len(m["active"].([]any)) != 0 {
		t.Fatalf("stop: %v", m)
	}
}

func TestReadBurstReadsRealFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "disk.img")
	os.WriteFile(p, make([]byte, 8<<20), 0o600)
	start := time.Now()
	if err := readBurst(context.Background(), p, 30*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 30*time.Millisecond || d > 2*time.Second {
		t.Fatalf("czas odczytu: %v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := readBurst(ctx, p, time.Hour); err != nil {
		t.Fatal("anulowany odczyt powinien od razu wrócić bez błędu")
	}
	if err := readBurst(context.Background(), filepath.Join(t.TempDir(), "brak"), time.Millisecond); err == nil {
		t.Fatal("brak pliku")
	}
}
