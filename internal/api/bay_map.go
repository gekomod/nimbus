package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
)

// Ręczna mapa kieszeni — dla obudów bez kontrolera, który zna fizyczne zatoki (wtedy
// kolejność sda/sdb/… nie odpowiada kieszeniom). Dysk wskazuje się po numerze seryjnym,
// więc przypisanie przetrwa zmianę nazw urządzeń po restarcie.

type bayMap struct {
	Bays    int            `json:"bays"`
	Serials map[string]int `json:"serials"`
}

var (
	bayMapFile = "/etc/nas-panel/bay-map.json"
	bayMapMu   sync.Mutex
)

func readBayMap() bayMap {
	m := bayMap{Serials: map[string]int{}}
	if b, err := os.ReadFile(bayMapFile); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m.Serials == nil {
		m.Serials = map[string]int{}
	}
	return m
}

// /api/bays/map  GET · POST {bays} albo {serial, slot} (slot 0 = usuń przypisanie)
func (s *Server) handleBayMap(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		jsonOK(w, readBayMap())
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Bays   *int   `json:"bays"`
		Serial string `json:"serial"`
		Slot   *int   `json:"slot"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req) != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
		return
	}
	bayMapMu.Lock()
	defer bayMapMu.Unlock()
	m := readBayMap()
	if req.Bays != nil {
		if *req.Bays < 1 || *req.Bays > 60 {
			jsonErr(w, "liczba kieszeni: od 1 do 60", http.StatusBadRequest)
			return
		}
		m.Bays = *req.Bays
		for sn, slot := range m.Serials { // kieszenie poza nowym zakresem tracą przypisanie
			if slot > m.Bays {
				delete(m.Serials, sn)
			}
		}
	}
	if req.Slot != nil {
		sn := strings.TrimSpace(req.Serial)
		if sn == "" || sn == "—" || len(sn) > 64 || strings.ContainsAny(sn, "\x00\n\r\t") {
			jsonErr(w, "dysk bez numeru seryjnego nie może mieć stałej kieszeni", http.StatusBadRequest)
			return
		}
		limit := m.Bays
		if limit == 0 {
			limit = 60
		}
		if *req.Slot < 0 || *req.Slot > limit {
			jsonErr(w, "nieprawidłowy numer kieszeni", http.StatusBadRequest)
			return
		}
		for other, slot := range m.Serials { // w kieszeni mieści się jeden dysk
			if slot == *req.Slot && other != sn {
				delete(m.Serials, other)
			}
		}
		if *req.Slot == 0 {
			delete(m.Serials, sn)
		} else {
			m.Serials[sn] = *req.Slot
		}
	}
	if err := writeJSONFile(bayMapFile, m, 0o644); err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, m)
}
