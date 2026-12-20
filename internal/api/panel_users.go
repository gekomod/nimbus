package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ograniczone konta w panelu. Konto systemowe spoza grup administratorów może
// dostać dostęp tylko do: menedżera plików we wskazanych folderach, własnych
// linków do udostępniania i podglądu własnych limitów miejsca. Wszystko inne
// jest zabronione po stronie serwera (lista dozwolonych, nie zabronionych).

type PanelFolder struct {
	Path  string `json:"path"`
	Write bool   `json:"write"`
}

type PanelUser struct {
	Enabled    bool          `json:"enabled"`
	Folders    []PanelFolder `json:"folders"`
	ShareLinks bool          `json:"share_links"`
}

var (
	panelUsersFile = "/etc/nas-panel/panel-users.json"
	panelUsersMu   sync.Mutex
	panelUsersMod  time.Time
	panelUsersData map[string]PanelUser
	panelChown     = func(path, username string) {
		u, err := user.Lookup(username)
		if err != nil {
			return
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		os.Lchown(path, uid, gid)
	}
)

func readPanelUsers() map[string]PanelUser {
	panelUsersMu.Lock()
	defer panelUsersMu.Unlock()
	st, err := os.Stat(panelUsersFile)
	if err != nil {
		panelUsersData, panelUsersMod = map[string]PanelUser{}, time.Time{}
		return map[string]PanelUser{}
	}
	if panelUsersData == nil || !st.ModTime().Equal(panelUsersMod) {
		var c struct {
			Users map[string]PanelUser `json:"users"`
		}
		if b, err := os.ReadFile(panelUsersFile); err == nil {
			_ = json.Unmarshal(b, &c)
		}
		if c.Users == nil {
			c.Users = map[string]PanelUser{}
		}
		panelUsersData, panelUsersMod = c.Users, st.ModTime()
	}
	out := make(map[string]PanelUser, len(panelUsersData))
	for k, v := range panelUsersData {
		out[k] = v
	}
	return out
}

func writePanelUsers(users map[string]PanelUser) error {
	panelUsersMu.Lock()
	defer panelUsersMu.Unlock()
	panelUsersData = nil // wymuś ponowny odczyt
	return writeJSONFile(panelUsersFile, map[string]any{"users": users}, 0o600)
}

// panelUserAllowed — podpinane do auth.Manager.UserAllowed.
func panelUserAllowed(username string) bool {
	u, ok := readPanelUsers()[username]
	return ok && u.Enabled && len(u.Folders) > 0
}

// ── Sprawdzanie ścieżek ──────────────────────────────────────────────────────

type userScope struct {
	User string
	Conf PanelUser
}

type scopeCtxKey struct{}

func scopeFrom(r *http.Request) *userScope {
	s, _ := r.Context().Value(scopeCtxKey{}).(*userScope)
	return s
}

var errScope = errors.New("brak dostępu do tej lokalizacji")

func inDir(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// resolveEntry: rzeczywista ścieżka elementu (rodzic rozwiązany, sam element nie —
// usuwamy/przenosimy dowiązanie, a nie to, na co wskazuje).
func resolveEntry(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errScope
	}
	c := filepath.Clean(p)
	parent, err := filepath.EvalSymlinks(filepath.Dir(c))
	if err != nil {
		return "", errScope
	}
	return filepath.Join(parent, filepath.Base(c)), nil
}

// resolveTarget: rzeczywista ścieżka tego, co zostanie odczytane albo w czym się zapisze.
func resolveTarget(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errScope
	}
	r, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		if os.IsNotExist(err) {
			return resolveEntry(p)
		}
		return "", errScope
	}
	return r, nil
}

// check sprawdza ścieżkę już rozwiązaną. notRoot: nie wolno ruszać samego udostępnionego folderu.
func (s *userScope) check(real string, write, notRoot bool) error {
	var best *PanelFolder // przy zagnieżdżonych folderach decyduje najbliższy
	for i, f := range s.Conf.Folders {
		if inDir(real, f.Path) && (best == nil || len(f.Path) > len(best.Path)) {
			best = &s.Conf.Folders[i]
		}
	}
	if best == nil {
		return errScope
	}
	for _, f := range s.Conf.Folders {
		if notRoot && real == f.Path {
			return errors.New("tego folderu nie można usunąć, przenieść ani zmienić mu nazwy — udostępnił go administrator")
		}
	}
	if write && !best.Write {
		return errors.New("ten folder jest tylko do odczytu")
	}
	return nil
}

func (s *userScope) target(p string, write bool) error {
	r, err := resolveTarget(p)
	if err != nil {
		return err
	}
	return s.check(r, write, false)
}

func (s *userScope) entry(p string, write bool) error {
	r, err := resolveEntry(p)
	if err != nil {
		return err
	}
	return s.check(r, write, write)
}

// readJSONBody czyta treść żądania i oddaje ją z powrotem handlerowi.
func readJSONBody(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	return json.Unmarshal(b, v)
}

type bodyRecorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (b *bodyRecorder) WriteHeader(c int) {
	if b.status == 0 {
		b.status = c
	}
	b.ResponseWriter.WriteHeader(c)
}

func (b *bodyRecorder) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	if b.buf.Len() < 4096 {
		b.buf.Write(p[:min(len(p), 4096-b.buf.Len())])
	}
	return b.ResponseWriter.Write(p)
}

func (b *bodyRecorder) Flush() {
	if f, ok := b.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// scopedHandler zwraca handler dozwolony dla konta ograniczonego albo nil.
func (s *Server) scopedHandler(path string) http.HandlerFunc {
	p := strings.TrimSuffix(path, "/")
	deny := func(w http.ResponseWriter, err error) { jsonErr(w, err.Error(), http.StatusForbidden) }
	bad := func(w http.ResponseWriter) { jsonErr(w, "nieprawidłowe żądanie", http.StatusBadRequest) }
	switch p {
	case "/api/me":
		return s.handleMe
	case "/api/files/list", "/api/files/preview", "/api/files/download":
		next := map[string]http.HandlerFunc{"/api/files/list": s.handleFilesList, "/api/files/preview": s.handleFilesPreview, "/api/files/download": s.handleFilesDownload}[p]
		return func(w http.ResponseWriter, r *http.Request) {
			if err := scopeFrom(r).target(r.URL.Query().Get("path"), false); err != nil {
				deny(w, err)
				return
			}
			next(w, r)
		}
	case "/api/files/upload":
		return func(w http.ResponseWriter, r *http.Request) {
			sc := scopeFrom(r)
			if err := sc.target(r.URL.Query().Get("path"), true); err != nil {
				deny(w, err)
				return
			}
			rec := &bodyRecorder{ResponseWriter: w}
			s.handleFilesUpload(rec, r)
			var res struct {
				Path string `json:"path"`
			}
			if rec.status < 300 && json.Unmarshal(rec.buf.Bytes(), &res) == nil && res.Path != "" {
				panelChown(res.Path, sc.User)
			}
		}
	case "/api/files/mkdir":
		return func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Path string `json:"path"`
			}
			sc := scopeFrom(r)
			if readJSONBody(r, &req) != nil {
				bad(w)
				return
			}
			if err := sc.entry(req.Path, true); err != nil {
				deny(w, err)
				return
			}
			rec := &bodyRecorder{ResponseWriter: w}
			s.handleFilesMkdir(rec, r)
			if rec.status < 300 {
				panelChown(filepath.Clean(req.Path), sc.User)
			}
		}
	case "/api/files/delete":
		return func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Paths []string `json:"paths"`
			}
			if readJSONBody(r, &req) != nil {
				bad(w)
				return
			}
			for _, x := range req.Paths {
				if err := scopeFrom(r).entry(x, true); err != nil {
					deny(w, err)
					return
				}
			}
			s.handleFilesDelete(w, r)
		}
	case "/api/files/rename":
		return func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				From string `json:"from"`
				To   string `json:"to"`
			}
			if readJSONBody(r, &req) != nil {
				bad(w)
				return
			}
			sc := scopeFrom(r)
			if err := sc.entry(req.From, true); err != nil {
				deny(w, err)
				return
			}
			if err := sc.entry(req.To, true); err != nil {
				deny(w, err)
				return
			}
			s.handleFilesRename(w, r)
		}
	case "/api/files/move":
		return func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Paths       []string `json:"paths"`
				Destination string   `json:"destination"`
			}
			if readJSONBody(r, &req) != nil {
				bad(w)
				return
			}
			sc := scopeFrom(r)
			if err := sc.target(req.Destination, true); err != nil {
				deny(w, err)
				return
			}
			for _, x := range req.Paths {
				if err := sc.entry(x, true); err != nil {
					deny(w, err)
					return
				}
			}
			s.handleFilesMove(w, r)
		}
	case "/api/share-links":
		return s.handleShareLinks // zakres sprawdza sam handler (scopeFrom)
	case "/api/files/search":
		return s.handleFileSearch // wyniki tylko z folderów konta (scopeFrom)
	}
	if strings.HasPrefix(p, "/api/share-links/") {
		return s.handleShareLinks
	}
	return nil
}

// userGate: wywoływane z auth_ dla sesji z rolą "user".
func (s *Server) userGate(w http.ResponseWriter, r *http.Request, token, username string) {
	conf, ok := readPanelUsers()[username]
	if !ok || !conf.Enabled || len(conf.Folders) == 0 {
		s.auth.LogoutUser(username)
		jsonErr(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	h := s.scopedHandler(r.URL.Path)
	if h == nil {
		h = func(w http.ResponseWriter, r *http.Request) {
			jsonErr(w, "Brak dostępu — to konto ma ograniczony dostęp do panelu.", http.StatusForbidden)
		}
	}
	ctx := context.WithValue(r.Context(), scopeCtxKey{}, &userScope{User: username, Conf: conf})
	auditWrap(username, h)(w, r.WithContext(ctx))
}

// ── /api/me (konto ograniczone i administrator) ─────────────────────────────

type meQuota struct {
	Dataset    string `json:"dataset"`
	Mountpoint string `json:"mountpoint"`
	Used       int64  `json:"used"`
	Quota      int64  `json:"quota"`
}

func panelUserQuotas(username string, folders []PanelFolder) []meQuota {
	res := []meQuota{}
	if !quotaHaveZFS() {
		return res
	}
	ds, err := quotaDatasets()
	if err != nil {
		return res
	}
	mp := map[string]string{}
	for _, d := range ds {
		mp[d.Name] = d.Mountpoint
	}
	out, err := quotaRun("zfs", "get", "-H", "-p", "-t", "filesystem", "-o", "name,property,value", "userused@"+username+",userquota@"+username)
	if err != nil {
		return res
	}
	byDS := map[string]*meQuota{}
	var order []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 3 {
			continue
		}
		q := byDS[f[0]]
		if q == nil {
			q = &meQuota{Dataset: f[0], Mountpoint: mp[f[0]]}
			byDS[f[0]] = q
			order = append(order, f[0])
		}
		if strings.HasPrefix(f[1], "userquota@") {
			q.Quota = parseQuotaNum(f[2])
		} else {
			q.Used = parseQuotaNum(f[2])
		}
	}
	for _, name := range order {
		q := byDS[name]
		related := q.Quota > 0
		for _, f := range folders {
			if q.Mountpoint != "" && (inDir(f.Path, q.Mountpoint) || inDir(q.Mountpoint, f.Path)) && q.Used > 0 {
				related = true
			}
		}
		if related {
			res = append(res, *q)
		}
	}
	return res
}

// GET /api/me
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sc := scopeFrom(r)
	if sc == nil {
		user := ""
		if c, err := r.Cookie("nimbus_session"); err == nil {
			user = s.auth.SessionUser(c.Value)
		}
		jsonOK(w, map[string]any{"username": user, "role": "admin"})
		return
	}
	type folderView struct {
		Path   string `json:"path"`
		Name   string `json:"name"`
		Write  bool   `json:"write"`
		Exists bool   `json:"exists"`
	}
	folders := []folderView{}
	for _, f := range sc.Conf.Folders {
		_, err := os.Stat(f.Path)
		folders = append(folders, folderView{f.Path, filepath.Base(f.Path), f.Write, err == nil})
	}
	jsonOK(w, map[string]any{"username": sc.User, "role": "user", "folders": folders, "share_links": sc.Conf.ShareLinks,
		"quotas": panelUserQuotas(sc.User, sc.Conf.Folders)})
}

// ── Administracja: /api/panel-users ─────────────────────────────────────────

func validatePanelFolder(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("podaj pełną ścieżkę folderu: " + p)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return "", errors.New("nie ma takiego folderu: " + p)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", errors.New("to nie jest folder: " + p)
	}
	slash := filepath.ToSlash(real)
	if slash == "/" || filepath.Dir(real) == real {
		return "", errors.New("nie można udostępnić całego dysku systemowego")
	}
	for _, f := range shareForbidden {
		if slash == f || strings.HasPrefix(slash, f+"/") {
			return "", errors.New(f + " to katalog systemowy — nie można go udostępnić")
		}
	}
	return real, nil
}

// GET/POST /api/panel-users  (tylko administrator)
func (s *Server) handlePanelUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		users := readPanelUsers()
		type row struct {
			Username string `json:"username"`
			PanelUser
			Admin bool `json:"admin"`
		}
		accounts := localAccounts(quotaPasswdFile)
		admins := map[string]bool{}
		for _, a := range accounts {
			if panelIsAdmin(a) {
				admins[a] = true
			}
		}
		seen := map[string]bool{}
		rows := []row{}
		for _, a := range accounts {
			seen[a] = true
			u := users[a]
			if u.Folders == nil {
				u.Folders = []PanelFolder{}
			}
			rows = append(rows, row{a, u, admins[a]})
		}
		for name, u := range users { // konta skonfigurowane, których już nie ma w systemie
			if !seen[name] {
				rows = append(rows, row{name, u, false})
			}
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Username < rows[j].Username })
		jsonOK(w, map[string]any{"users": rows})
	case http.MethodPost:
		var req struct {
			Username string `json:"username"`
			PanelUser
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) != nil || !ownerRE.MatchString(req.Username) {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		if req.Username == "root" || panelIsAdmin(req.Username) {
			jsonErr(w, "to konto jest administratorem — ma pełny dostęp do panelu", http.StatusBadRequest)
			return
		}
		if len(req.Folders) > 50 {
			jsonErr(w, "za dużo folderów (maks. 50)", http.StatusBadRequest)
			return
		}
		seen := map[string]bool{}
		var folders []PanelFolder
		for _, f := range req.Folders {
			real, err := validatePanelFolder(f.Path)
			if err != nil {
				jsonErr(w, err.Error(), http.StatusBadRequest)
				return
			}
			if !seen[real] {
				seen[real] = true
				folders = append(folders, PanelFolder{real, f.Write})
			}
		}
		if req.Enabled && len(folders) == 0 {
			jsonErr(w, "wskaż co najmniej jeden folder, do którego konto ma mieć dostęp", http.StatusBadRequest)
			return
		}
		if folders == nil {
			folders = []PanelFolder{}
		}
		users := readPanelUsers()
		users[req.Username] = PanelUser{Enabled: req.Enabled, Folders: folders, ShareLinks: req.ShareLinks}
		if err := writePanelUsers(users); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		ended := 0
		if !req.Enabled {
			ended = s.auth.LogoutUser(req.Username)
		}
		jsonOK(w, map[string]any{"status": "ok", "sessions_ended": ended})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// panelIsAdmin: czy konto należy do grupy administratorów panelu.
var panelIsAdmin = func(username string) bool {
	if username == "root" {
		return true
	}
	groups := map[string]bool{}
	list := os.Getenv("NIMBUS_ADMIN_GROUPS")
	if strings.TrimSpace(list) == "" {
		list = "sudo,wheel,admin,nimbus"
	}
	for _, g := range strings.Split(list, ",") {
		groups[strings.TrimSpace(g)] = true
	}
	u, err := user.Lookup(username)
	if err != nil {
		return false
	}
	ids, err := u.GroupIds()
	if err != nil {
		return false
	}
	for _, id := range ids {
		if g, err := user.LookupGroupId(id); err == nil && groups[g.Name] {
			return true
		}
	}
	return false
}
