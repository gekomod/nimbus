package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// „Poprzednie wersje” w Eksploratorze Windows (prawy klik → Właściwości →
// Poprzednie wersje) dla udziałów SMB leżących na ZFS. vfs_shadow_copy2 pokazuje
// automatyczne migawki panelu z katalogu .zfs/snapshot zbioru danych.
//
// Nazwy migawek: nimbus-auto-<hourly|daily|weekly|monthly>-YYYY-MM-DD_HH-MM (czas lokalny).
// shadow_copy2 szuka ogranicznika przez strstr i parsuje od niego czas formatem,
// który zaczyna się od ogranicznika. "ly-" występuje w nazwie po raz pierwszy
// zaraz przed datą we wszystkich czterech rodzajach (hourly-, daily-, weekly-, monthly-).
var shadowCopyLines = []string{
	"   shadow:snapdir = .zfs/snapshot",
	"   shadow:snapprefix = ^nimbus-auto-[a-z]*ly",
	"   shadow:delimiter = ly-",
	"   shadow:format = ly-%Y-%m-%d_%H-%M",
	"   shadow:localtime = yes",
	"   shadow:sort = desc",
}

func smbKey(line string) string {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
		return ""
	}
	k, _, ok := strings.Cut(t, "=")
	if !ok {
		return ""
	}
	return strings.ToLower(strings.Join(strings.Fields(k), " "))
}

func vfsHasShadow(v string) bool {
	for _, o := range strings.Fields(v) {
		if o == "shadow_copy2" {
			return true
		}
	}
	return false
}

// setSectionPreviousVersions włącza lub wyłącza shadow_copy2 w sekcji [name],
// nie ruszając pozostałych ustawień (np. vfs fruit z Time Machine).
func setSectionPreviousVersions(lines []string, name string, enable bool) ([]string, error) {
	start, end := -1, len(lines)
	for i, l := range lines {
		if sec, ok := smbSectionName(l); ok {
			if start >= 0 {
				end = i
				break
			}
			if strings.EqualFold(sec, name) {
				start = i
			}
		}
	}
	if start < 0 {
		return nil, os.ErrNotExist
	}
	body := []string{}
	vfs := []string{}
	for _, l := range lines[start+1 : end] {
		k := smbKey(l)
		if strings.HasPrefix(k, "shadow:") {
			continue
		}
		if k == "vfs objects" || k == "vfs object" {
			_, v, _ := strings.Cut(l, "=")
			for _, o := range strings.Fields(v) {
				if o != "shadow_copy2" {
					vfs = append(vfs, o)
				}
			}
			continue
		}
		body = append(body, l)
	}
	// końcowe puste linie sekcji zostają na końcu
	trail := 0
	for trail < len(body) && strings.TrimSpace(body[len(body)-1-trail]) == "" {
		trail++
	}
	core := append([]string{}, body[:len(body)-trail]...)
	tail := append([]string{}, body[len(body)-trail:]...)
	if enable {
		vfs = append([]string{"shadow_copy2"}, vfs...)
	}
	if len(vfs) > 0 {
		core = append(core, "   vfs objects = "+strings.Join(vfs, " "))
	}
	if enable {
		core = append(core, shadowCopyLines...)
	}
	out := append([]string{}, lines[:start+1]...)
	out = append(out, core...)
	out = append(out, tail...)
	return append(out, lines[end:]...), nil
}

func sharePreviousVersions(name string) bool {
	lines, err := readSmbConfLines()
	if err != nil {
		return false
	}
	in := false
	for _, l := range lines {
		if sec, ok := smbSectionName(l); ok {
			in = strings.EqualFold(sec, name)
			continue
		}
		if in {
			if k := smbKey(l); k == "vfs objects" || k == "vfs object" {
				_, v, _ := strings.Cut(l, "=")
				return vfsHasShadow(v)
			}
		}
	}
	return false
}

// POST /services/samba/shares/<nazwa>/previous-versions {enabled}
func handleSambaPreviousVersions(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonErr(w, "invalid request", http.StatusBadRequest)
		return
	}
	if !sambaShareName.MatchString(name) || strings.EqualFold(name, "global") {
		jsonErr(w, "nieprawidłowa nazwa udziału", http.StatusBadRequest)
		return
	}
	lines, err := readSmbConfLines()
	if err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	next, err := setSectionPreviousVersions(lines, name, req.Enabled)
	if os.IsNotExist(err) {
		jsonErr(w, "nie ma udziału "+name, http.StatusNotFound)
		return
	}
	if err := writeSmbConf(next); err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	if out, err := runCmd("systemctl", "reload", "smbd"); err != nil && serviceActive("smbd") {
		jsonErr(w, fmt.Sprintf("przeładowanie smbd: %s", dockerCommandError(out, err)), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"status": "ok", "previous_versions": req.Enabled})
}
