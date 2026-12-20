package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func bayMapPost(t *testing.T, body string) (int, bayMap) {
	t.Helper()
	rec := httptest.NewRecorder()
	(&Server{}).handleBayMap(rec, httptest.NewRequest("POST", "/api/bays/map", bytes.NewBufferString(body)))
	var m bayMap
	json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m
}

func TestBayMapAssignMoveAndShrink(t *testing.T) {
	old := bayMapFile
	bayMapFile = filepath.Join(t.TempDir(), "bay-map.json")
	t.Cleanup(func() { bayMapFile = old })

	if c, m := bayMapPost(t, `{"bays":4}`); c != 200 || m.Bays != 4 {
		t.Fatal("liczba kieszeni", c, m)
	}
	bayMapPost(t, `{"serial":"VK1A0001","slot":1}`)
	bayMapPost(t, `{"serial":"VK1A0002","slot":3}`)
	// inny dysk w zajętej kieszeni wypiera poprzedni
	if _, m := bayMapPost(t, `{"serial":"ZA1B0003","slot":3}`); m.Serials["ZA1B0003"] != 3 || m.Serials["VK1A0002"] != 0 || m.Serials["VK1A0001"] != 1 {
		t.Fatalf("wyparcie: %v", m.Serials)
	}
	// przeniesienie dysku
	if _, m := bayMapPost(t, `{"serial":"VK1A0001","slot":4}`); m.Serials["VK1A0001"] != 4 || len(m.Serials) != 2 {
		t.Fatalf("przeniesienie: %v", m.Serials)
	}
	for _, bad := range []string{`{"serial":"VK1A0001","slot":5}`, `{"serial":"—","slot":1}`, `{"serial":"","slot":1}`, `{"bays":0}`, `{"bays":61}`, `nie-json`} {
		if c, _ := bayMapPost(t, bad); c != 400 {
			t.Fatalf("przyjęto %s", bad)
		}
	}
	// zmniejszenie liczby kieszeni usuwa przypisania spoza zakresu
	if _, m := bayMapPost(t, `{"bays":3}`); m.Serials["VK1A0001"] != 0 || m.Serials["ZA1B0003"] != 3 {
		t.Fatalf("zmniejszenie: %v", m.Serials)
	}
	if _, m := bayMapPost(t, `{"serial":"ZA1B0003","slot":0}`); len(m.Serials) != 0 {
		t.Fatalf("usunięcie: %v", m.Serials)
	}
	if m := readBayMap(); m.Bays != 3 {
		t.Fatalf("zapis: %+v", m)
	}
}
