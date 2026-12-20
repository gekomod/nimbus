package api

import (
	"archive/zip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Linki do udostępniania plików i folderów osobom bez konta w panelu:
// /s/<kod> — strona pobierania (folder: lista z podfolderami i ZIP-em).
// Opcjonalnie hasło, data wygaśnięcia i limit pobrań.
//
// Bezpieczeństwo:
//   - kod to 128 losowych bitów; link obejmuje tylko wskazany plik/folder
//     (ścieżka rozwiązywana z dowiązaniami i sprawdzana przy każdym żądaniu),
//   - katalogów systemowych nie da się udostępnić, ukryte pliki (".") są niewidoczne,
//   - pliki zawsze jako załącznik + nosniff — przesłany HTML nie wykona się
//     w domenie panelu,
//   - hasło: bcrypt, ograniczenie prób z jednego adresu jak przy logowaniu.

type ShareLink struct {
	ID           string    `json:"id"`
	Path         string    `json:"path"`
	IsDir        bool      `json:"is_dir"`
	Created      time.Time `json:"created"`
	Expires      time.Time `json:"expires"` // zero = bez daty
	PasswordHash string    `json:"password_hash,omitempty"`
	MaxDownloads int       `json:"max_downloads"` // 0 = bez limitu
	Downloads    int       `json:"downloads"`
	LastAccess   time.Time `json:"last_access"`
	Owner        string    `json:"owner,omitempty"` // konto ograniczone, które utworzyło link
}

var (
	shareLinksFile = "/etc/nas-panel/share-links.json"
	shareKeyFile   = "/etc/nas-panel/share-links.key"
	shareLinksMu   sync.Mutex
	shareNow       = time.Now
	shareLinkID    = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)
	shareLimiter   = &loginLimiter{fails: map[string][]time.Time{}}
)

// Katalogi, których nie wolno udostępnić (ani niczego pod nimi).
var shareForbidden = []string{"/etc", "/root", "/proc", "/sys", "/dev", "/boot", "/run", "/usr", "/bin", "/sbin",
	"/lib", "/lib32", "/lib64", "/libx32", "/var", "/opt", "/snap", "/tmp", "/lost+found"}

func readShareLinks() []ShareLink {
	var l []ShareLink
	if b, err := os.ReadFile(shareLinksFile); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

func writeShareLinks(l []ShareLink) error {
	if l == nil {
		l = []ShareLink{}
	}
	b, _ := json.MarshalIndent(l, "", "  ")
	if err := os.MkdirAll(filepath.Dir(shareLinksFile), 0o755); err != nil {
		return err
	}
	return writeFileAtomicMode(shareLinksFile, b, 0o600)
}

// shareSecret: klucz do podpisywania ciasteczka po podaniu hasła.
func shareSecret() []byte {
	if b, err := os.ReadFile(shareKeyFile); err == nil && len(b) >= 32 {
		return b
	}
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	_ = os.MkdirAll(filepath.Dir(shareKeyFile), 0o755)
	_ = writeFileAtomicMode(shareKeyFile, k, 0o600)
	return k
}

func newShareID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (l ShareLink) expired(now time.Time) bool {
	return !l.Expires.IsZero() && now.After(l.Expires)
}

func (l ShareLink) exhausted() bool {
	return l.MaxDownloads > 0 && l.Downloads >= l.MaxDownloads
}

// validateSharePath zwraca rzeczywistą ścieżkę (bez dowiązań) albo błąd.
func validateSharePath(p string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(p) {
		return "", nil, fmt.Errorf("podaj pełną ścieżkę")
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return "", nil, fmt.Errorf("nie ma takiego pliku ani folderu")
	}
	real = filepath.ToSlash(real)
	if real == "/" {
		return "", nil, fmt.Errorf("nie można udostępnić całego dysku systemowego")
	}
	for _, f := range shareForbidden {
		if real == f || strings.HasPrefix(real, f+"/") {
			return "", nil, fmt.Errorf("%s to katalog systemowy — nie można go udostępnić", f)
		}
	}
	for _, part := range strings.Split(strings.Trim(real, "/"), "/") {
		if strings.HasPrefix(part, ".") {
			return "", nil, fmt.Errorf("ukrytych plików i folderów nie można udostępniać")
		}
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", nil, err
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("można udostępnić tylko zwykły plik albo folder")
	}
	return real, fi, nil
}

// resolveInShare zamienia ścieżkę względną z adresu na ścieżkę w udostępnionym
// folderze; odrzuca wyjście poza folder (także przez dowiązania) i ukryte elementy.
func resolveInShare(root, rel string) (string, error) {
	clean := path.Clean("/" + rel)
	for _, part := range strings.Split(strings.Trim(clean, "/"), "/") {
		if strings.HasPrefix(part, ".") {
			return "", os.ErrNotExist
		}
	}
	full := filepath.Join(filepath.FromSlash(root), filepath.FromSlash(clean))
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", os.ErrNotExist
	}
	rootReal, err := filepath.EvalSymlinks(filepath.FromSlash(root))
	// udostępniony folder podmieniony na dowiązanie (np. do /etc) — odmawiamy
	if err != nil || filepath.ToSlash(rootReal) != root {
		return "", os.ErrNotExist
	}
	if real != rootReal && !strings.HasPrefix(real, rootReal+string(os.PathSeparator)) {
		return "", os.ErrNotExist
	}
	return real, nil
}

func findShareLink(id string) (ShareLink, bool) {
	if !shareLinkID.MatchString(id) {
		return ShareLink{}, false
	}
	for _, l := range readShareLinks() {
		if subtle.ConstantTimeCompare([]byte(l.ID), []byte(id)) == 1 {
			return l, true
		}
	}
	return ShareLink{}, false
}

// countShareDownload zwiększa licznik; false, gdy limit został już wyczerpany.
func countShareDownload(id string) bool {
	shareLinksMu.Lock()
	defer shareLinksMu.Unlock()
	links := readShareLinks()
	for i := range links {
		if links[i].ID == id {
			if links[i].exhausted() {
				return false
			}
			links[i].Downloads++
			links[i].LastAccess = shareNow()
			_ = writeShareLinks(links)
			return true
		}
	}
	return false
}

func shareCookieName(id string) string { return "nimbus_s_" + id }

func shareCookieValue(l ShareLink) string {
	m := hmac.New(sha256.New, shareSecret())
	m.Write([]byte(l.ID + "\x00" + l.PasswordHash))
	return hex.EncodeToString(m.Sum(nil))
}

func shareUnlocked(r *http.Request, l ShareLink) bool {
	if l.PasswordHash == "" {
		return true
	}
	c, err := r.Cookie(shareCookieName(l.ID))
	return err == nil && hmac.Equal([]byte(c.Value), []byte(shareCookieValue(l)))
}

// ── Panel: zarządzanie linkami ───────────────────────────────────────────────

type shareLinkView struct {
	ID           string    `json:"id"`
	Path         string    `json:"path"`
	Name         string    `json:"name"`
	IsDir        bool      `json:"is_dir"`
	Created      time.Time `json:"created"`
	Expires      time.Time `json:"expires"`
	HasPassword  bool      `json:"has_password"`
	MaxDownloads int       `json:"max_downloads"`
	Downloads    int       `json:"downloads"`
	LastAccess   time.Time `json:"last_access"`
	State        string    `json:"state"` // active | expired | exhausted | missing
	URL          string    `json:"url"`
	Owner        string    `json:"owner,omitempty"`
}

func viewShareLink(l ShareLink, now time.Time) shareLinkView {
	v := shareLinkView{ID: l.ID, Path: l.Path, Name: path.Base(l.Path), IsDir: l.IsDir, Created: l.Created, Expires: l.Expires,
		HasPassword: l.PasswordHash != "", MaxDownloads: l.MaxDownloads, Downloads: l.Downloads, LastAccess: l.LastAccess,
		State: "active", URL: "/s/" + l.ID, Owner: l.Owner}
	switch {
	case l.expired(now):
		v.State = "expired"
	case l.exhausted():
		v.State = "exhausted"
	default:
		if _, err := os.Stat(l.Path); err != nil {
			v.State = "missing"
		}
	}
	return v
}

// GET/POST /api/share-links, DELETE /api/share-links/<id>
func (s *Server) handleShareLinks(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/share-links"), "/")
	if id != "" {
		if r.Method != http.MethodDelete {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		shareLinksMu.Lock()
		defer shareLinksMu.Unlock()
		links := readShareLinks()
		out := links[:0]
		found := false
		sc := scopeFrom(r)
		for _, l := range links {
			if l.ID == id && (sc == nil || l.Owner == sc.User) {
				found = true
				continue
			}
			out = append(out, l)
		}
		if !found {
			jsonErr(w, "nie ma takiego linku", http.StatusNotFound)
			return
		}
		if err := writeShareLinks(out); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		now := shareNow()
		filter := r.URL.Query().Get("path")
		views := []shareLinkView{}
		sc := scopeFrom(r)
		for _, l := range readShareLinks() {
			if filter != "" && l.Path != filter {
				continue
			}
			if sc != nil && l.Owner != sc.User {
				continue
			}
			views = append(views, viewShareLink(l, now))
		}
		sort.Slice(views, func(i, j int) bool { return views[i].Created.After(views[j].Created) })
		jsonOK(w, map[string]any{"links": views})
	case http.MethodPost:
		var req struct {
			Path         string `json:"path"`
			ExpiresDays  int    `json:"expires_days"` // 0 = bez daty
			Password     string `json:"password"`
			MaxDownloads int    `json:"max_downloads"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErr(w, "invalid request", http.StatusBadRequest)
			return
		}
		if req.ExpiresDays < 0 || req.ExpiresDays > 3650 || req.MaxDownloads < 0 || req.MaxDownloads > 100000 {
			jsonErr(w, "nieprawidłowy czas ważności albo limit pobrań", http.StatusBadRequest)
			return
		}
		if req.Password != "" && len([]rune(req.Password)) < 4 {
			jsonErr(w, "hasło do linku: co najmniej 4 znaki", http.StatusBadRequest)
			return
		}
		real, fi, err := validateSharePath(req.Path)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		owner := ""
		if sc := scopeFrom(r); sc != nil {
			if !sc.Conf.ShareLinks {
				jsonErr(w, "administrator nie pozwolił temu kontu tworzyć linków", http.StatusForbidden)
				return
			}
			if err := sc.check(filepath.FromSlash(real), false, false); err != nil {
				jsonErr(w, err.Error(), http.StatusForbidden)
				return
			}
			owner = sc.User
		}
		now := shareNow()
		l := ShareLink{ID: newShareID(), Path: real, IsDir: fi.IsDir(), Created: now, MaxDownloads: req.MaxDownloads, Owner: owner}
		if req.ExpiresDays > 0 {
			l.Expires = now.Add(time.Duration(req.ExpiresDays) * 24 * time.Hour)
		}
		if req.Password != "" {
			h, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
			if err != nil {
				jsonErr(w, "hasło: "+err.Error(), http.StatusBadRequest)
				return
			}
			l.PasswordHash = string(h)
		}
		shareLinksMu.Lock()
		err = writeShareLinks(append(readShareLinks(), l))
		shareLinksMu.Unlock()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]any{"status": "ok", "link": viewShareLink(l, now)})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// ── Strona publiczna /s/<kod> ────────────────────────────────────────────────

type sharePageEntry struct {
	Name, Rel, Size, Modified string
	IsDir                     bool
}

type sharePageData struct {
	Title, Message, ID, Rel, Size, Error string
	IsDir, NeedPassword                  bool
	Crumbs                               []sharePageEntry
	Entries                              []sharePageEntry
	Expires                              string
}

func shareHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cache-Control", "no-store")
}

func shareSizeText(n int64) string {
	u := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	if f >= 10 {
		return fmt.Sprintf("%.0f %s", f, u[i])
	}
	return strings.Replace(fmt.Sprintf("%.1f %s", f, u[i]), ".", ",", 1)
}

func (s *Server) handleSharePublic(w http.ResponseWriter, r *http.Request) {
	shareHeaders(w)
	rest := strings.TrimPrefix(r.URL.Path, "/s/")
	id, action, _ := strings.Cut(rest, "/")
	l, ok := findShareLink(id)
	if !ok {
		renderSharePage(w, http.StatusNotFound, sharePageData{Title: "Nie ma takiego linku", Message: "Link jest nieprawidłowy albo został usunięty przez właściciela."})
		return
	}
	now := shareNow()
	if l.expired(now) {
		renderSharePage(w, http.StatusGone, sharePageData{Title: "Link wygasł", Message: "Ten link był ważny do " + l.Expires.Local().Format("02.01.2006 15:04") + "."})
		return
	}
	if l.exhausted() {
		renderSharePage(w, http.StatusGone, sharePageData{Title: "Limit pobrań wyczerpany", Message: "Ten link pozwalał na " + fmt.Sprint(l.MaxDownloads) + " pobrań."})
		return
	}
	// Hasło
	if !shareUnlocked(r, l) {
		if r.Method == http.MethodPost && action == "" {
			ip := clientIP(r.RemoteAddr)
			if shareLimiter.blocked(ip) {
				renderSharePage(w, http.StatusTooManyRequests, sharePageData{ID: l.ID, NeedPassword: true, IsDir: l.IsDir, Title: "Udostępniony plik", Error: "Zbyt wiele prób. Spróbuj ponownie za kwadrans."})
				return
			}
			if bcrypt.CompareHashAndPassword([]byte(l.PasswordHash), []byte(r.FormValue("password"))) == nil {
				shareLimiter.reset(ip)
				http.SetCookie(w, &http.Cookie{Name: shareCookieName(l.ID), Value: shareCookieValue(l), Path: "/s/" + l.ID,
					HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, MaxAge: 12 * 3600})
				http.Redirect(w, r, "/s/"+l.ID, http.StatusSeeOther)
				return
			}
			shareLimiter.fail(ip)
			renderSharePage(w, http.StatusUnauthorized, sharePageData{ID: l.ID, NeedPassword: true, IsDir: l.IsDir, Title: "Udostępniony plik", Error: "Nieprawidłowe hasło."})
			return
		}
		renderSharePage(w, http.StatusUnauthorized, sharePageData{ID: l.ID, NeedPassword: true, IsDir: l.IsDir, Title: "Udostępniony plik"})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel := r.URL.Query().Get("p")
	target := l.Path
	if l.IsDir {
		t, err := resolveInShare(l.Path, rel)
		if err != nil {
			renderSharePage(w, http.StatusNotFound, sharePageData{Title: "Nie znaleziono", Message: "Tego elementu nie ma w udostępnionym folderze."})
			return
		}
		target = t
	} else if rel != "" {
		http.NotFound(w, r)
		return
	} else if real, err := filepath.EvalSymlinks(l.Path); err != nil || filepath.ToSlash(real) != l.Path {
		// plik usunięty albo podmieniony na dowiązanie
		renderSharePage(w, http.StatusNotFound, sharePageData{Title: "Plik niedostępny", Message: "Udostępniony plik został usunięty albo przeniesiony."})
		return
	}
	fi, err := os.Stat(target)
	if err != nil {
		renderSharePage(w, http.StatusNotFound, sharePageData{Title: "Plik niedostępny", Message: "Udostępniony element został usunięty albo przeniesiony."})
		return
	}
	switch action {
	case "dl":
		if fi.IsDir() || !fi.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(target)
		if err != nil {
			http.Error(w, "brak dostępu", http.StatusForbidden)
			return
		}
		defer f.Close()
		// Licznik tylko przy pobieraniu od początku (wznawianie fragmentów go nie zwiększa).
		if r.Method == http.MethodGet && (r.Header.Get("Range") == "" || strings.HasPrefix(r.Header.Get("Range"), "bytes=0-")) {
			if !countShareDownload(l.ID) {
				renderSharePage(w, http.StatusGone, sharePageData{Title: "Limit pobrań wyczerpany"})
				return
			}
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fi.Name()}))
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", fi.ModTime(), f)
	case "zip":
		if !fi.IsDir() {
			http.NotFound(w, r)
			return
		}
		if !countShareDownload(l.ID) {
			renderSharePage(w, http.StatusGone, sharePageData{Title: "Limit pobrań wyczerpany"})
			return
		}
		name := fi.Name() + ".zip"
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Content-Type", "application/zip")
		writeShareZip(w, target)
	case "":
		d := sharePageData{ID: l.ID, Rel: path.Clean("/" + rel), IsDir: fi.IsDir(), Title: fi.Name()}
		if !l.Expires.IsZero() {
			d.Expires = l.Expires.Local().Format("02.01.2006 15:04")
		}
		if !fi.IsDir() {
			d.Size = shareSizeText(fi.Size())
		} else {
			d.Crumbs = shareCrumbs(path.Base(l.Path), d.Rel)
			d.Entries = shareListDir(target, d.Rel)
		}
		renderSharePage(w, http.StatusOK, d)
	default:
		http.NotFound(w, r)
	}
}

func shareCrumbs(rootName, rel string) []sharePageEntry {
	out := []sharePageEntry{{Name: rootName, Rel: "/"}}
	acc := ""
	for _, p := range strings.Split(strings.Trim(rel, "/"), "/") {
		if p == "" {
			continue
		}
		acc += "/" + p
		out = append(out, sharePageEntry{Name: p, Rel: acc})
	}
	return out
}

func shareListDir(dir, rel string) []sharePageEntry {
	ents, _ := os.ReadDir(dir)
	out := []sharePageEntry{}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		isDir := info.IsDir()
		if info.Mode()&os.ModeSymlink != 0 { // dowiązanie: pokazujemy, jeśli prowadzi do środka
			if fi, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = fi.IsDir()
				info = fi
			} else {
				continue
			}
		}
		en := sharePageEntry{Name: e.Name(), Rel: path.Join(rel, e.Name()), IsDir: isDir, Modified: info.ModTime().Local().Format("02.01.2006 15:04")}
		if !isDir {
			en.Size = shareSizeText(info.Size())
		}
		out = append(out, en)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// writeShareZip pakuje folder strumieniowo (bez plików tymczasowych);
// pomija ukryte elementy i nie wchodzi w dowiązania.
func writeShareZip(w io.Writer, root string) {
	zw := zip.NewWriter(w)
	defer zw.Close()
	base := filepath.Base(root)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() && !d.IsDir() {
			return nil // dowiązania, gniazda, urządzenia
		}
		rel, _ := filepath.Rel(root, p)
		name := path.Join(base, filepath.ToSlash(rel))
		info, err := d.Info()
		if err != nil {
			return nil
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil
		}
		hdr.Name = name
		if d.IsDir() {
			hdr.Name += "/"
			_, _ = zw.CreateHeader(hdr)
			return nil
		}
		hdr.Method = zip.Deflate
		if shareStoredExt[strings.ToLower(filepath.Ext(p))] {
			hdr.Method = zip.Store // i tak skompresowane — pakowanie byłoby tylko wolniejsze
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		zf, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = io.Copy(zf, f)
		return err // przerwane połączenie kończy pakowanie
	})
}

var shareStoredExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true,
	".mp4": true, ".mkv": true, ".mov": true, ".avi": true, ".mp3": true, ".flac": true, ".m4a": true, ".ogg": true,
	".zip": true, ".7z": true, ".rar": true, ".gz": true, ".xz": true, ".zst": true, ".bz2": true}

var sharePageTmpl = template.Must(template.New("share").Funcs(template.FuncMap{
	"q": func(s string) string { return url.QueryEscape(s) },
}).Parse(`<!DOCTYPE html>
<html lang="pl"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow"><title>{{.Title}} · Nimbus</title>
<style>
:root{--bg:#f4f6fb;--card:#fff;--fg:#1b2333;--dim:#667085;--line:#e3e7ef;--accent:#3d63dd;--err:#c4320a}
@media (prefers-color-scheme:dark){:root{--bg:#0f131a;--card:#171c25;--fg:#e8ecf3;--dim:#98a2b3;--line:#2a3140;--accent:#7b9bff;--err:#ff8a65}}
*{box-sizing:border-box}body{margin:0;font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;background:var(--bg);color:var(--fg)}
main{max-width:760px;margin:6vh auto;padding:0 16px}.card{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:24px}
.brand{color:var(--dim);font-size:13px;margin-bottom:10px;letter-spacing:.02em}h1{font-size:21px;margin:0 0 6px;word-break:break-word}
.meta{color:var(--dim);font-size:13px;margin-bottom:18px}.btn{display:inline-block;background:var(--accent);color:#fff;border:0;border-radius:9px;padding:10px 18px;font:inherit;font-weight:600;text-decoration:none;cursor:pointer}
.btn.sec{background:transparent;color:var(--accent);border:1px solid var(--line)}input{font:inherit;padding:9px 12px;border-radius:9px;border:1px solid var(--line);background:var(--bg);color:var(--fg);width:100%;margin:6px 0 12px}
.err{color:var(--err);margin-bottom:10px}table{width:100%;border-collapse:collapse;margin-top:14px}td{padding:9px 6px;border-top:1px solid var(--line);font-size:14px}
td.n{word-break:break-word}td.s,td.m{color:var(--dim);white-space:nowrap;font-size:13px}td.a{text-align:right}a{color:var(--accent)}
.crumbs{font-size:14px;margin-bottom:4px;word-break:break-word}.crumbs a{text-decoration:none}.ico{display:inline-block;width:1.4em}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}@media(max-width:560px){td.m{display:none}}
</style></head><body><main><div class="card"><div class="brand">Nimbus · udostępniony {{if .IsDir}}folder{{else}}plik{{end}}</div>
{{if .NeedPassword}}<h1>Ten link jest chroniony hasłem</h1>{{if .Error}}<div class="err" role="alert">{{.Error}}</div>{{end}}
<form method="post" action="/s/{{.ID}}"><label for="pw">Hasło</label><input id="pw" name="password" type="password" autocomplete="current-password" autofocus required><button class="btn">Otwórz</button></form>
{{else if .Message}}<h1>{{.Title}}</h1><p class="meta">{{.Message}}</p>
{{else if .IsDir}}<h1>📁 {{.Title}}</h1><div class="crumbs">{{range $i, $c := .Crumbs}}{{if $i}} / {{end}}<a href="/s/{{$.ID}}?p={{q $c.Rel}}">{{$c.Name}}</a>{{end}}</div>
<div class="meta">{{len .Entries}} elementów{{if .Expires}} · link ważny do {{.Expires}}{{end}}</div>
<a class="btn" href="/s/{{.ID}}/zip?p={{q .Rel}}">Pobierz wszystko (ZIP)</a>
{{if .Entries}}<table>{{range .Entries}}<tr>{{if .IsDir}}<td class="n"><span class="ico" aria-hidden="true">📁</span><a href="/s/{{$.ID}}?p={{q .Rel}}">{{.Name}}</a></td><td class="s">folder</td><td class="m">{{.Modified}}</td><td class="a"></td>
{{else}}<td class="n"><span class="ico" aria-hidden="true">📄</span>{{.Name}}</td><td class="s">{{.Size}}</td><td class="m">{{.Modified}}</td><td class="a"><a href="/s/{{$.ID}}/dl?p={{q .Rel}}" aria-label="Pobierz {{.Name}}">Pobierz</a></td>{{end}}</tr>{{end}}</table>
{{else}}<p class="meta">Folder jest pusty.</p>{{end}}
{{else}}<h1>{{.Title}}</h1><div class="meta">{{.Size}}{{if .Expires}} · link ważny do {{.Expires}}{{end}}</div><a class="btn" href="/s/{{.ID}}/dl">Pobierz</a>{{end}}
</div></main></body></html>`))

func renderSharePage(w http.ResponseWriter, code int, d sharePageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(code)
	_ = sharePageTmpl.Execute(w, d)
}
