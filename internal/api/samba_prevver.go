package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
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

// Moduły VFS zarządzane przez panel, w kolejności, w jakiej stoją w "vfs objects"
// przed modułami dodanymi ręcznie (np. catia fruit streams_xattr z Time Machine).
var panelVFSOrder = []string{"shadow_copy2", "recycle"}

func smbSectionBounds(lines []string, name string) (int, int) {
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
	return start, end
}

// setSectionVFS włącza lub wyłącza moduł VFS w sekcji [name] razem z jego
// parametrami (linie "<prefix>..."), nie ruszając pozostałych ustawień udziału.
func setSectionVFS(lines []string, name, module, prefix string, params []string, enable bool) ([]string, error) {
	start, end := smbSectionBounds(lines, name)
	if start < 0 {
		return nil, os.ErrNotExist
	}
	body := []string{}
	vfs := []string{}
	vfsAt := -1 // gdzie stała linia "vfs objects" — zostaje w tym samym miejscu
	for _, l := range lines[start+1 : end] {
		k := smbKey(l)
		if strings.HasPrefix(k, prefix) {
			continue
		}
		if k == "vfs objects" || k == "vfs object" {
			_, v, _ := strings.Cut(l, "=")
			for _, o := range strings.Fields(v) {
				if o != module {
					vfs = append(vfs, o)
				}
			}
			if vfsAt < 0 {
				vfsAt = len(body)
			}
			continue
		}
		body = append(body, l)
	}
	if enable {
		vfs = append(vfs, module)
	}
	// moduły panelu na początku, we własnej kolejności; reszta bez zmian
	ordered := []string{}
	for _, m := range panelVFSOrder {
		for _, o := range vfs {
			if o == m {
				ordered = append(ordered, o)
				break
			}
		}
	}
	for _, o := range vfs {
		if !slices.Contains(panelVFSOrder, o) {
			ordered = append(ordered, o)
		}
	}
	// końcowe puste linie sekcji zostają na końcu
	trail := 0
	for trail < len(body) && strings.TrimSpace(body[len(body)-1-trail]) == "" {
		trail++
	}
	core := append([]string{}, body[:len(body)-trail]...)
	tail := append([]string{}, body[len(body)-trail:]...)
	if len(ordered) > 0 {
		line := "   vfs objects = " + strings.Join(ordered, " ")
		if vfsAt >= 0 && vfsAt <= len(core) {
			core = slices.Insert(core, vfsAt, line)
		} else {
			core = append(core, line)
		}
	}
	if enable {
		core = append(core, params...)
	}
	out := append([]string{}, lines[:start+1]...)
	out = append(out, core...)
	out = append(out, tail...)
	return append(out, lines[end:]...), nil
}

func setSectionPreviousVersions(lines []string, name string, enable bool) ([]string, error) {
	return setSectionVFS(lines, name, "shadow_copy2", "shadow:", shadowCopyLines, enable)
}

func shareHasVFS(name, module string) bool {
	lines, err := readSmbConfLines()
	if err != nil {
		return false
	}
	start, end := smbSectionBounds(lines, name)
	if start < 0 {
		return false
	}
	for _, l := range lines[start+1 : end] {
		if k := smbKey(l); k == "vfs objects" || k == "vfs object" {
			_, v, _ := strings.Cut(l, "=")
			return slices.Contains(strings.Fields(v), module)
		}
	}
	return false
}

func sharePreviousVersions(name string) bool { return shareHasVFS(name, "shadow_copy2") }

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
