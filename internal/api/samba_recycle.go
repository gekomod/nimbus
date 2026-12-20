package api

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Kosz w udziałach SMB (vfs_recycle): plik skasowany przez sieć trafia do
// <udział>/.kosz/<użytkownik>/… z zachowaniem folderów. Katalogi kosza powstają
// z prawami 0700 jako dany użytkownik, więc każdy widzi tylko swój kosz.
// Panel co godzinę usuwa z kosza pliki starsze niż ustawiona liczba dni.

const recycleDir = ".kosz"

var (
	recycleConfigFile = "/etc/nas-panel/smb-recycle.json"
	recycleMu         sync.Mutex
	recycleNow        = time.Now
)

var recycleLines = []string{
	"   recycle:repository = " + recycleDir + "/%U",
	"   recycle:keeptree = yes",
	"   recycle:versions = yes",
	"   recycle:touch_mtime = yes",
	"   recycle:directory_mode = 0700",
	"   recycle:subdir_mode = 0700",
	"   recycle:exclude = *.tmp,*.temp,~$*,*.~*,Thumbs.db,.DS_Store,._*",
	"   recycle:exclude_dir = " + recycleDir + ",.zfs",
}

type recycleConfig struct {
	Days map[string]int `json:"days"` // udział → po ilu dniach usuwać (0 = nigdy)
}

func readRecycleConfig() recycleConfig {
	c := recycleConfig{Days: map[string]int{}}
	if b, err := os.ReadFile(recycleConfigFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Days == nil {
		c.Days = map[string]int{}
	}
	return c
}

func writeRecycleConfig(c recycleConfig) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(filepath.Dir(recycleConfigFile), 0o755); err != nil {
		return err
	}
	return writeFileAtomicMode(recycleConfigFile, b, 0o644)
}

func setSectionRecycle(lines []string, name string, enable bool) ([]string, error) {
	return setSectionVFS(lines, name, "recycle", "recycle:", recycleLines, enable)
}

// sharePath zwraca ścieżkę udziału z smb.conf.
func sharePath(name string) string {
	lines, err := readSmbConfLines()
	if err != nil {
		return ""
	}
	start, end := smbSectionBounds(lines, name)
	if start < 0 {
		return ""
	}
	for _, l := range lines[start+1 : end] {
		if smbKey(l) == "path" {
			_, v, _ := strings.Cut(l, "=")
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// recycleRoot to <udział>/.kosz — tylko jeśli to prawdziwy katalog (nie dowiązanie).
func recycleRoot(share string) (string, bool) {
	p := sharePath(share)
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	root := filepath.Join(filepath.Clean(p), recycleDir)
	fi, err := os.Lstat(root)
	if err != nil || !fi.IsDir() {
		return root, false
	}
	return root, true
}

type recycleUsage struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// walkRecycle przechodzi kosz bez podążania za dowiązaniami. Gdy olderThan > 0,
// usuwa pliki o mtime starszym niż olderThan i puste katalogi, które przez to zostały.
func walkRecycle(root string, olderThan time.Duration) (recycleUsage, int) {
	var u recycleUsage
	removed := 0
	cutoff := recycleNow().Add(-olderThan)
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root {
				dirs = append(dirs, p)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if olderThan > 0 && info.ModTime().Before(cutoff) {
			if os.Remove(p) == nil {
				removed++
				return nil
			}
		}
		u.Files++
		if info.Mode().IsRegular() {
			u.Bytes += info.Size()
		}
		return nil
	})
	if olderThan > 0 {
		// od najgłębszych; os.Remove nie usunie katalogu, w którym coś zostało
		sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
		for _, d := range dirs {
			if fi, err := os.Lstat(d); err == nil && fi.IsDir() && fi.ModTime().Before(cutoff) {
				_ = os.Remove(d)
			}
		}
	}
	return u, removed
}

// emptyRecycle usuwa całą zawartość kosza, zostawiając sam katalog .kosz.
func emptyRecycle(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

var lastRecycleClean time.Time

// recycleTick co godzinę czyści stare pliki ze wszystkich koszy.
func recycleTick() {
	recycleMu.Lock()
	defer recycleMu.Unlock()
	now := recycleNow()
	if now.Sub(lastRecycleClean) < time.Hour {
		return
	}
	lastRecycleClean = now
	c := readRecycleConfig()
	for share, days := range c.Days {
		if days <= 0 || !shareHasVFS(share, "recycle") {
			continue
		}
		if root, ok := recycleRoot(share); ok {
			walkRecycle(root, time.Duration(days)*24*time.Hour)
		}
	}
}

// GET/POST /services/samba/shares/<nazwa>/recycle, POST …/recycle/empty
func handleSambaRecycle(w http.ResponseWriter, r *http.Request, name, action string) {
	if !sambaShareName.MatchString(name) || strings.EqualFold(name, "global") {
		jsonErr(w, "nieprawidłowa nazwa udziału", http.StatusBadRequest)
		return
	}
	if sharePath(name) == "" {
		jsonErr(w, "nie ma udziału "+name, http.StatusNotFound)
		return
	}
	switch {
	case action == "empty" && r.Method == http.MethodPost:
		recycleMu.Lock()
		defer recycleMu.Unlock()
		root, ok := recycleRoot(name)
		if ok {
			if err := emptyRecycle(root); err != nil {
				jsonErr(w, "opróżnianie kosza: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		jsonOK(w, map[string]any{"status": "ok"})

	case action == "" && r.Method == http.MethodGet:
		days := 30
		if d, ok := readRecycleConfig().Days[name]; ok {
			days = d
		}
		u := recycleUsage{}
		if root, ok := recycleRoot(name); ok {
			u, _ = walkRecycle(root, 0)
		}
		jsonOK(w, map[string]any{"enabled": shareHasVFS(name, "recycle"), "days": days, "files": u.Files, "bytes": u.Bytes, "folder": recycleDir})

	case action == "" && r.Method == http.MethodPost:
		var req struct {
			Enabled bool `json:"enabled"`
			Days    int  `json:"days"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErr(w, "invalid request", http.StatusBadRequest)
			return
		}
		if req.Days < 0 || req.Days > 3650 {
			jsonErr(w, "liczba dni: od 0 (nie usuwaj) do 3650", http.StatusBadRequest)
			return
		}
		lines, err := readSmbConfLines()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		next, err := setSectionRecycle(lines, name, req.Enabled)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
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
		recycleMu.Lock()
		c := readRecycleConfig()
		c.Days[name] = req.Days
		err = writeRecycleConfig(c)
		recycleMu.Unlock()
		if err != nil {
			jsonErr(w, "zapis ustawień kosza: "+err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]any{"status": "ok", "enabled": req.Enabled, "days": req.Days})

	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
