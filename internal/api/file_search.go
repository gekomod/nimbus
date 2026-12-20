package api

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Wyszukiwarka plików na całym serwerze: panel sam buduje indeks nazw plików i folderów
// ze wszystkich pul ZFS i dysków z danymi (co noc i przy pierwszym uruchomieniu) — bez
// dodatkowych pakietów. Indeks to plik binarny na wolumin, czytany sekwencyjnie przy każdym
// wyszukiwaniu (kilka milionów nazw to ułamek sekundy z pamięci podręcznej systemu).
//
// Format: "NSI1", potem rekordy:
//   'D' len ścieżka                    — początek folderu (kolejne rekordy to jego zawartość)
//   'F'|'d' len nazwa size mtime       — plik albo podfolder w bieżącym folderze

type searchResult struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size,omitempty"`
	Mtime int64  `json:"mtime"`
	Trash bool   `json:"trash,omitempty"`
	score int
}

type searchIndexInfo struct {
	Root  string    `json:"root"`
	Name  string    `json:"name"`
	Built time.Time `json:"built"`
	Files int64     `json:"files"`
	Dirs  int64     `json:"dirs"`
}

type searchBuild struct {
	Running bool      `json:"running"`
	Started time.Time `json:"started"`
	Volume  string    `json:"volume"`
	Count   int64     `json:"count"`
	Error   string    `json:"error,omitempty"`
}

var (
	searchDir        = "/var/lib/nimbus/search"
	searchNow        = time.Now
	searchMu         sync.Mutex
	searchState      = &searchBuild{}
	searchTriedOnce  bool
	searchCount      atomic.Int64 // pliki policzone w bieżącym budowaniu
	searchMaxCollect = 20000
)

const searchMagic = "NSI1"

// ── Normalizacja: małe litery, bez polskich (i popularnych) znaków diakrytycznych ──

var searchFoldMap = map[rune]rune{
	'ą': 'a', 'ć': 'c', 'ę': 'e', 'ł': 'l', 'ń': 'n', 'ó': 'o', 'ś': 's', 'ź': 'z', 'ż': 'z',
	'á': 'a', 'à': 'a', 'â': 'a', 'ä': 'a', 'ã': 'a', 'å': 'a', 'č': 'c', 'ç': 'c', 'ď': 'd',
	'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e', 'ě': 'e', 'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i',
	'ň': 'n', 'ñ': 'n', 'ô': 'o', 'ö': 'o', 'ò': 'o', 'õ': 'o', 'ø': 'o', 'ř': 'r', 'š': 's',
	'ť': 't', 'ú': 'u', 'ù': 'u', 'û': 'u', 'ü': 'u', 'ů': 'u', 'ý': 'y', 'ž': 'z', 'ß': 's',
}

func searchFold(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || (s[i] >= 'A' && s[i] <= 'Z') {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if f, ok := searchFoldMap[r]; ok {
			r = f
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ── Budowanie indeksu ────────────────────────────────────────────────────────

// searchFile: ten sam skrót ścieżki woluminu co w analizatorze miejsca.
func searchFile(root string) string {
	return filepath.Join(searchDir, filepath.Base(spaceFileKey(root))+".idx")
}

type searchWriter struct {
	w   *bufio.Writer
	buf [binary.MaxVarintLen64]byte
}

func (s *searchWriter) str(tag byte, v string) {
	s.w.WriteByte(tag)
	n := binary.PutUvarint(s.buf[:], uint64(len(v)))
	s.w.Write(s.buf[:n])
	s.w.WriteString(v)
}

func (s *searchWriter) num(v int64) {
	n := binary.PutVarint(s.buf[:], v)
	s.w.Write(s.buf[:n])
}

// searchSkips: jak w analizatorze miejsca (inne systemy plików, migawki .zfs), a na dysku
// systemowym dodatkowo katalogi systemu — szukamy w danych, nie w /usr.
func searchSkips(root string) map[string]bool {
	skip := map[string]bool{filepath.Join(root, ".zfs"): true}
	for p := range spaceSkips(root) {
		skip[p] = true
	}
	for _, m := range spaceMountsFn() {
		if m.FS == "zfs" && inDir(m.Path, root) {
			skip[filepath.Join(m.Path, ".zfs")] = true
		}
	}
	for _, f := range shareForbidden {
		if inDir(f, root) {
			skip[f] = true
		}
	}
	return skip
}

func buildSearchIndex(root string) (searchIndexInfo, error) {
	info := searchIndexInfo{Root: root}
	os.MkdirAll(searchDir, 0o750)
	dst := searchFile(root)
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return info, err
	}
	w := &searchWriter{w: bufio.NewWriterSize(f, 1<<20)}
	w.w.WriteString(searchMagic)
	skip := searchSkips(root)
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		w.str('D', dir)
		subdirs := []string{}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if skip[p] {
					continue
				}
				var mt int64
				if fi, err := e.Info(); err == nil {
					mt = fi.ModTime().Unix()
				}
				w.str('d', e.Name())
				w.num(0)
				w.num(mt)
				info.Dirs++
				subdirs = append(subdirs, p)
				continue
			}
			if !e.Type().IsRegular() {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			w.str('F', e.Name())
			w.num(fi.Size())
			w.num(fi.ModTime().Unix())
			info.Files++
			searchCount.Add(1)
		}
		for _, d := range subdirs {
			walk(d)
		}
	}
	walk(root)
	if err := w.w.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return info, err
	}
	f.Close()
	if err := os.Rename(tmp, dst); err != nil {
		return info, err
	}
	info.Built = searchNow()
	return info, nil
}

func readSearchInfos() map[string]searchIndexInfo {
	m := map[string]searchIndexInfo{}
	if b, err := os.ReadFile(filepath.Join(searchDir, "index.json")); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

// startSearchBuild indeksuje po kolei wszystkie woluminy w tle; false, gdy już trwa.
func startSearchBuild() bool {
	searchMu.Lock()
	if searchState.Running {
		searchMu.Unlock()
		return false
	}
	searchState = &searchBuild{Running: true, Started: searchNow()}
	searchCount.Store(0)
	st := searchState
	searchMu.Unlock()
	go func() {
		infos := map[string]searchIndexInfo{}
		var errs []string
		for _, v := range spaceVolumes() {
			searchMu.Lock()
			st.Volume = v.Name
			searchMu.Unlock()
			info, err := buildSearchIndex(v.Path)
			if err != nil {
				errs = append(errs, v.Name+": "+err.Error())
				continue
			}
			info.Name = v.Name
			infos[v.Path] = info
		}
		b, _ := json.MarshalIndent(infos, "", "  ")
		writeFileAtomicMode(filepath.Join(searchDir, "index.json"), b, 0o640)
		// indeksy woluminów, których już nie ma
		if ents, err := os.ReadDir(searchDir); err == nil {
			keep := map[string]bool{}
			for root := range infos {
				keep[filepath.Base(searchFile(root))] = true
			}
			for _, e := range ents {
				if strings.HasSuffix(e.Name(), ".idx") && !keep[e.Name()] {
					os.Remove(filepath.Join(searchDir, e.Name()))
				}
			}
		}
		searchMu.Lock()
		st.Running, st.Volume, st.Error = false, "", strings.Join(errs, "; ")
		st.Count = searchCount.Load()
		searchMu.Unlock()
	}()
	return true
}

// searchTick: co noc o 4:40 (gdy indeks ma ponad 20 h) i raz po starcie, jeśli indeksu brak.
func searchTick() {
	now := searchNow()
	infos := readSearchInfos()
	oldest := now
	for _, i := range infos {
		if i.Built.Before(oldest) {
			oldest = i.Built
		}
	}
	searchMu.Lock()
	first := !searchTriedOnce
	searchTriedOnce = true
	searchMu.Unlock()
	if len(infos) == 0 && first {
		startSearchBuild()
		return
	}
	if now.Hour() == 4 && now.Minute() >= 40 && now.Sub(oldest) > 20*time.Hour {
		startSearchBuild()
	}
}

// ── Wyszukiwanie ─────────────────────────────────────────────────────────────

type searchQuery struct {
	Terms   []string
	Whole   string // całe zapytanie po normalizacji — dokładne trafienie nazwy
	Kind    string // "" | "Foldery" | rodzaj z analizatora miejsca
	MinSize int64
	Since   int64 // mtime >= Since (0 = bez filtra)
	Under   string
	Allowed []string // konto ograniczone: tylko te foldery
}

func (q *searchQuery) pathAllowed(p string) bool {
	if q.Under != "" && !inDir(p, q.Under) {
		return false
	}
	if q.Allowed == nil {
		return true
	}
	for _, a := range q.Allowed {
		if inDir(p, a) {
			return true
		}
	}
	return false
}

// dirMayMatch: czy w folderze (albo pod nim) mogą być dozwolone wyniki.
func (q *searchQuery) dirMayMatch(dir string) bool {
	if q.Under != "" && !inDir(dir, q.Under) && !inDir(q.Under, dir) {
		return false
	}
	if q.Allowed == nil {
		return true
	}
	for _, a := range q.Allowed {
		if inDir(dir, a) || inDir(a, dir) {
			return true
		}
	}
	return false
}

func searchIndex(file string, q *searchQuery, out *[]searchResult, total *int) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	magic := make([]byte, 4)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != searchMagic {
		return errors.New("uszkodzony indeks")
	}
	readStr := func() (string, error) {
		n, err := binary.ReadUvarint(r)
		if err != nil || n > 1<<16 {
			return "", errors.New("uszkodzony indeks")
		}
		b := make([]byte, n)
		_, err = io.ReadFull(r, b)
		return string(b), err
	}
	dir, dirOK := "", false
	for {
		tag, err := r.ReadByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		s, err := readStr()
		if err != nil {
			return err
		}
		if tag == 'D' {
			dir = s
			dirOK = q.dirMayMatch(dir)
			continue
		}
		size, err1 := binary.ReadVarint(r)
		mt, err2 := binary.ReadVarint(r)
		if err1 != nil || err2 != nil {
			return errors.New("uszkodzony indeks")
		}
		if !dirOK {
			continue
		}
		isDir := tag == 'd'
		if q.Kind == "Foldery" && !isDir || q.Kind != "" && q.Kind != "Foldery" && (isDir || spaceKind(s) != q.Kind) {
			continue
		}
		if size < q.MinSize || mt < q.Since {
			continue
		}
		name := searchFold(s)
		hit := true
		for _, t := range q.Terms {
			if !strings.Contains(name, t) {
				hit = false
				break
			}
		}
		if !hit {
			continue
		}
		p := filepath.Join(dir, s)
		if !q.pathAllowed(p) {
			continue
		}
		*total++
		if len(*out) >= searchMaxCollect {
			continue
		}
		score := 2
		if name == q.Whole {
			score = 0
		} else if len(q.Terms) > 0 && strings.HasPrefix(name, q.Terms[0]) {
			score = 1
		}
		*out = append(*out, searchResult{Path: p, Name: s, Dir: isDir, Size: size, Mtime: mt, Trash: spaceInTrash(p), score: score})
	}
}

func runFileSearch(q *searchQuery, limit int) ([]searchResult, int) {
	infos := readSearchInfos()
	roots := make([]string, 0, len(infos))
	for r := range infos {
		roots = append(roots, r)
	}
	sort.Strings(roots)
	res, total := []searchResult{}, 0
	for _, root := range roots {
		if !q.dirMayMatch(root) && !q.dirMayMatchDeep(root) {
			continue
		}
		searchIndex(searchFile(root), q, &res, &total)
	}
	sort.SliceStable(res, func(a, b int) bool {
		if res[a].Trash != res[b].Trash {
			return !res[a].Trash
		}
		if res[a].score != res[b].score {
			return res[a].score < res[b].score
		}
		return res[a].Mtime > res[b].Mtime
	})
	if len(res) > limit {
		res = res[:limit]
	}
	return res, total
}

// dirMayMatchDeep: korzeń woluminu leży nad dozwolonym folderem (np. / nad /mnt/tank/a).
func (q *searchQuery) dirMayMatchDeep(root string) bool {
	for _, a := range q.Allowed {
		if inDir(a, root) {
			return true
		}
	}
	return q.Under != "" && inDir(q.Under, root)
}

// ── HTTP ─────────────────────────────────────────────────────────────────────

// GET /api/files/search?q=&kind=&min=&days=&under=&limit=   ·   POST /api/files/search/rebuild
func (s *Server) handleFileSearch(w http.ResponseWriter, r *http.Request) {
	sc := scopeFrom(r)
	if strings.TrimSuffix(r.URL.Path, "/") == "/api/files/search/rebuild" {
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if sc != nil {
			jsonErr(w, "Brak dostępu", http.StatusForbidden)
			return
		}
		if !startSearchBuild() {
			jsonErr(w, "indeks już się buduje", http.StatusConflict)
			return
		}
		jsonOK(w, map[string]string{"status": "started"})
		return
	}
	if r.Method != http.MethodGet {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	v := r.URL.Query()
	q := &searchQuery{Kind: v.Get("kind")}
	raw := strings.TrimSpace(v.Get("q"))
	if len([]rune(raw)) > 200 {
		jsonErr(w, "zbyt długie zapytanie", http.StatusBadRequest)
		return
	}
	for _, t := range strings.Fields(searchFold(raw)) {
		if t = strings.Trim(t, "*"); t != "" {
			q.Terms = append(q.Terms, strings.ReplaceAll(t, "*", ""))
		}
	}
	q.Whole = strings.Join(q.Terms, " ")
	if n, err := strconv.ParseInt(v.Get("min"), 10, 64); err == nil && n > 0 {
		q.MinSize = n
	}
	if d, err := strconv.Atoi(v.Get("days")); err == nil && d > 0 {
		q.Since = searchNow().Add(-time.Duration(d) * 24 * time.Hour).Unix()
	}
	if u := v.Get("under"); u != "" {
		if !filepath.IsAbs(u) {
			jsonErr(w, "nieprawidłowy folder", http.StatusBadRequest)
			return
		}
		q.Under = filepath.Clean(u)
	}
	if sc != nil {
		q.Allowed = []string{}
		for _, f := range sc.Conf.Folders {
			q.Allowed = append(q.Allowed, f.Path)
		}
	}
	limit := 300
	if l, err := strconv.Atoi(v.Get("limit")); err == nil && l > 0 && l < limit {
		limit = l
	}

	searchMu.Lock()
	st := *searchState
	if st.Running {
		st.Count = searchCount.Load()
	}
	searchMu.Unlock()
	infos := readSearchInfos()
	idx := map[string]any{"building": st.Running, "progress": st.Count, "volume": st.Volume, "error": st.Error}
	var built time.Time
	var files int64
	for _, i := range infos {
		files += i.Files + i.Dirs
		if built.IsZero() || i.Built.Before(built) {
			built = i.Built
		}
	}
	if sc == nil { // konto ograniczone nie widzi, ile plików ma cały serwer
		idx["entries"], idx["volumes"] = files, len(infos)
	}
	if !built.IsZero() {
		idx["built"] = built
	}
	if len(q.Terms) == 0 && q.Kind == "" && q.MinSize == 0 && q.Since == 0 {
		jsonOK(w, map[string]any{"results": []searchResult{}, "total": 0, "index": idx})
		return
	}
	res, total := runFileSearch(q, limit)
	jsonOK(w, map[string]any{"results": res, "total": total, "index": idx})
}
