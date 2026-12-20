package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Wyszukiwarka duplikatów: pliki o identycznej zawartości (nie tylko nazwie).
// 1) lista plików ≥ minimalny rozmiar, pogrupowana po rozmiarze (twarde dowiązania raz),
// 2) w grupach tego samego rozmiaru — skrót z początku i końca pliku (szybkie odsianie),
// 3) dla pozostałych — SHA-256 całości. Wynik zapisany; kopie można przenieść do kosza
// (tego samego co w „Co zajmuje miejsce”), zawsze zostaje co najmniej jedna w grupie.

type dupeFile struct {
	Path  string `json:"path"`
	MTime int64  `json:"mtime"`
	size  int64
	dev   uint64
	ino   uint64
}

type dupeGroup struct {
	Hash  string     `json:"hash"`
	Size  int64      `json:"size"`
	Kind  string     `json:"kind"`
	Files []dupeFile `json:"files"`
}

type dupeResult struct {
	Root     string      `json:"root"` // "" = cały serwer
	MinSize  int64       `json:"min_size"`
	Finished time.Time   `json:"finished"`
	Scanned  int64       `json:"scanned"`
	Groups   []dupeGroup `json:"groups"`
	Wasted   int64       `json:"wasted"`
	More     int         `json:"more"` // grup pominiętych ponad limit
}

type dupeProgress struct {
	Running    bool      `json:"running"`
	Phase      string    `json:"phase"` // list | quick | full
	Root       string    `json:"root"`
	Started    time.Time `json:"started"`
	Files      int64     `json:"files"`
	Candidates int64     `json:"candidates"`
	BytesDone  int64     `json:"bytes_done"`
	BytesTotal int64     `json:"bytes_total"`
	Error      string    `json:"error,omitempty"`
	Canceled   bool      `json:"canceled,omitempty"`
	cancel     context.CancelFunc
}

var (
	dupeFileOut = "/var/lib/nimbus/dupes.json"
	dupeMu      sync.Mutex
	dupeJob     *dupeProgress
	dupeNow     = time.Now
	dupeRoots   = func() []string {
		r := []string{}
		for _, v := range spaceVolumes() {
			r = append(r, v.Path)
		}
		return r
	}
)

const (
	dupeEdge      = 64 << 10 // ile bajtów z początku i z końca w szybkim porównaniu
	dupeMaxGroups = 2000
)

func dupeLoad() *dupeResult {
	b, err := os.ReadFile(dupeFileOut)
	if err != nil {
		return nil
	}
	var r dupeResult
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

func dupeSave(r *dupeResult) error {
	r.Wasted = 0
	for _, g := range r.Groups {
		r.Wasted += g.Size * int64(len(g.Files)-1)
	}
	return writeJSONFile(dupeFileOut, r, 0o640)
}

// dupeWalk: pliki zwykłe ≥ min, bez kosza, migawek, katalogów systemowych i innych dysków.
func dupeWalk(ctx context.Context, roots []string, min int64, p *dupeProgress) map[int64][]dupeFile {
	bySize := map[int64][]dupeFile{}
	seen := map[[2]uint64]bool{}
	for _, root := range roots {
		skip := searchSkips(root)
		var walk func(dir string)
		walk = func(dir string) {
			if ctx.Err() != nil {
				return
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return
			}
			for _, e := range entries {
				path := filepath.Join(dir, e.Name())
				if e.IsDir() {
					if !skip[path] && e.Name() != recycleDir {
						walk(path)
					}
					continue
				}
				if !e.Type().IsRegular() {
					continue
				}
				fi, err := e.Info()
				if err != nil || fi.Size() < min || fi.Size() == 0 {
					continue
				}
				dupeMu.Lock()
				p.Files++
				dupeMu.Unlock()
				dev, ino := dupeInode(fi)
				if ino != 0 {
					k := [2]uint64{dev, ino}
					if seen[k] {
						continue
					}
					seen[k] = true
				}
				bySize[fi.Size()] = append(bySize[fi.Size()], dupeFile{Path: path, MTime: fi.ModTime().Unix(), size: fi.Size(), dev: dev, ino: ino})
			}
		}
		walk(root)
	}
	return bySize
}

// dupeQuick: skrót z rozmiaru, początku i końca pliku. Dla plików ≤ 2×dupeEdge to cała zawartość.
func dupeQuick(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, dupeEdge)
	if size <= 2*dupeEdge {
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	if _, err := io.ReadFull(f, buf); err != nil {
		return "", err
	}
	h.Write(buf)
	if _, err := f.ReadAt(buf, size-dupeEdge); err != nil {
		return "", err
	}
	h.Write(buf)
	return hex.EncodeToString(h.Sum(nil)), nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
	n   func(int)
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(b)
	c.n(n)
	return n, err
}

func dupeFull(ctx context.Context, path string, add func(int)) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, ctxReader{ctx, f, add}, make([]byte, 1<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func dupeRun(ctx context.Context, roots []string, rootLabel string, min int64, p *dupeProgress) (*dupeResult, error) {
	bySize := dupeWalk(ctx, roots, min, p)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// 2) szybkie porównanie w grupach tego samego rozmiaru
	dupeMu.Lock()
	p.Phase = "quick"
	for _, fs := range bySize {
		if len(fs) > 1 {
			p.Candidates += int64(len(fs))
		}
	}
	dupeMu.Unlock()
	type key struct {
		size int64
		h    string
	}
	quick := map[key][]dupeFile{}
	for size, fs := range bySize {
		if len(fs) < 2 {
			continue
		}
		for _, f := range fs {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			h, err := dupeQuick(f.Path, size)
			if err != nil {
				continue
			}
			quick[key{size, h}] = append(quick[key{size, h}], f)
		}
	}
	// 3) pełne SHA-256 (dla małych plików szybki skrót objął całość)
	dupeMu.Lock()
	p.Phase = "full"
	for k, fs := range quick {
		if len(fs) > 1 && k.size > 2*dupeEdge {
			p.BytesTotal += k.size * int64(len(fs))
		}
	}
	dupeMu.Unlock()
	add := func(n int) { dupeMu.Lock(); p.BytesDone += int64(n); dupeMu.Unlock() }
	groups := []dupeGroup{}
	for k, fs := range quick {
		if len(fs) < 2 {
			continue
		}
		if k.size <= 2*dupeEdge {
			groups = append(groups, dupeGroup{Hash: k.h, Size: k.size, Files: fs})
			continue
		}
		full := map[string][]dupeFile{}
		for _, f := range fs {
			h, err := dupeFull(ctx, f.Path, add)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err == nil {
				full[h] = append(full[h], f)
			}
		}
		for h, ff := range full {
			if len(ff) > 1 {
				groups = append(groups, dupeGroup{Hash: h, Size: k.size, Files: ff})
			}
		}
	}
	for i := range groups {
		g := &groups[i]
		sort.Slice(g.Files, func(a, b int) bool {
			if g.Files[a].MTime != g.Files[b].MTime {
				return g.Files[a].MTime < g.Files[b].MTime
			}
			return g.Files[a].Path < g.Files[b].Path
		})
		g.Kind = spaceKind(filepath.Base(g.Files[0].Path))
	}
	sort.Slice(groups, func(i, j int) bool {
		wi, wj := groups[i].Size*int64(len(groups[i].Files)-1), groups[j].Size*int64(len(groups[j].Files)-1)
		if wi != wj {
			return wi > wj
		}
		return groups[i].Files[0].Path < groups[j].Files[0].Path
	})
	res := &dupeResult{Root: rootLabel, MinSize: min, Finished: dupeNow(), Scanned: p.Files, Groups: groups}
	if len(groups) > dupeMaxGroups {
		res.More = len(groups) - dupeMaxGroups
		res.Groups = groups[:dupeMaxGroups]
	}
	return res, nil
}

func dupeStart(root string, min int64) (*dupeProgress, error) {
	roots := dupeRoots()
	if root != "" {
		root = filepath.Clean(root)
		if !filepath.IsAbs(root) {
			return nil, errors.New("nieprawidłowa ścieżka")
		}
		if _, ok := spaceVolumeFor(root); !ok {
			return nil, errors.New("ten folder nie leży na żadnym woluminie z danymi")
		}
		for _, f := range shareForbidden {
			if inDir(root, f) {
				return nil, errors.New("to katalog systemowy — panel go nie przeszukuje")
			}
		}
		if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
			return nil, errors.New("nie ma takiego folderu")
		}
		roots = []string{root}
	}
	if len(roots) == 0 {
		return nil, errors.New("brak woluminów z danymi")
	}
	switch min {
	case 1 << 20, 10 << 20, 100 << 20, 1 << 30:
	default:
		return nil, errors.New("minimalny rozmiar: 1 MB, 10 MB, 100 MB albo 1 GB")
	}
	dupeMu.Lock()
	defer dupeMu.Unlock()
	if dupeJob != nil && dupeJob.Running {
		return nil, errors.New("wyszukiwanie już trwa")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &dupeProgress{Running: true, Phase: "list", Root: root, Started: dupeNow(), cancel: cancel}
	dupeJob = p
	go func() {
		res, err := dupeRun(ctx, roots, root, min, p)
		if err == nil {
			err = dupeSave(res)
		}
		dupeMu.Lock()
		p.Running = false
		if ctx.Err() != nil {
			p.Canceled = true
		} else if err != nil {
			p.Error = err.Error()
		}
		dupeMu.Unlock()
		cancel()
	}()
	return p, nil
}

// dupeTrash: przenosi wskazane kopie do kosza. Odmawia, gdy w grupie nie zostałaby żadna
// kopia, gdy zostająca kopia zniknęła albo plik zmienił się od skanu.
func dupeTrash(paths []string) (moved []string, failed map[string]string, freed int64, err error) {
	dupeMu.Lock()
	defer dupeMu.Unlock()
	if dupeJob != nil && dupeJob.Running {
		return nil, nil, 0, errors.New("poczekaj na koniec wyszukiwania")
	}
	r := dupeLoad()
	if r == nil {
		return nil, nil, 0, errors.New("brak wyniku — uruchom wyszukiwanie")
	}
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	failed = map[string]string{}
	found := map[string]bool{}
	for gi := range r.Groups {
		g := &r.Groups[gi]
		var keep []dupeFile
		var del []dupeFile
		for _, f := range g.Files {
			if want[f.Path] {
				del = append(del, f)
				found[f.Path] = true
			} else {
				keep = append(keep, f)
			}
		}
		if len(del) == 0 {
			continue
		}
		// co najmniej jedna kopia musi zostać i nadal istnieć bez zmian
		ok := false
		for _, k := range keep {
			if fi, e := os.Stat(k.Path); e == nil && fi.Size() == g.Size && fi.ModTime().Unix() == k.MTime {
				ok = true
				break
			}
		}
		if !ok {
			for _, f := range del {
				failed[f.Path] = "w tej grupie nie zostałaby żadna niezmieniona kopia"
			}
			continue
		}
		left := keep
		for _, f := range del {
			fi, e := os.Stat(f.Path)
			if e != nil || fi.Size() != g.Size || fi.ModTime().Unix() != f.MTime {
				failed[f.Path] = "plik zmienił się albo zniknął od wyszukiwania — wyszukaj ponownie"
				if e == nil {
					left = append(left, f)
				}
				continue
			}
			if _, e := spaceTrash(f.Path); e != nil {
				failed[f.Path] = e.Error()
				left = append(left, f)
				continue
			}
			moved = append(moved, f.Path)
			freed += g.Size
		}
		sort.Slice(left, func(a, b int) bool { return left[a].MTime < left[b].MTime })
		g.Files = left
	}
	for _, p := range paths {
		if !found[p] {
			failed[p] = "tego pliku nie ma w wynikach"
		}
	}
	kept := r.Groups[:0]
	for _, g := range r.Groups {
		if len(g.Files) > 1 {
			kept = append(kept, g)
		}
	}
	r.Groups = kept
	if e := dupeSave(r); e != nil {
		return moved, failed, freed, e
	}
	return moved, failed, freed, nil
}

// ── HTTP ─────────────────────────────────────────────────────────────────────

// GET  /api/dupes                 stan wyszukiwania, wynik, woluminy
// POST /api/dupes/scan            {root, min}
// POST /api/dupes/cancel
// POST /api/dupes/trash           {paths: [...]}
func (s *Server) handleDupes(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/dupes"), "/")
	if action == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		dupeMu.Lock()
		var job *dupeProgress
		if dupeJob != nil {
			c := *dupeJob
			job = &c
		}
		dupeMu.Unlock()
		res := dupeLoad()
		if job != nil && job.Running {
			res = nil // stary wynik w trakcie nowego wyszukiwania tylko myli
		}
		vols := []map[string]string{}
		for _, v := range spaceVolumes() {
			vols = append(vols, map[string]string{"path": v.Path, "name": v.Name})
		}
		jsonOK(w, map[string]any{"job": job, "result": res, "volumes": vols})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch action {
	case "scan":
		var req struct {
			Root string `json:"root"`
			Min  int64  `json:"min"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		if _, err := dupeStart(strings.TrimSpace(req.Root), req.Min); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	case "cancel":
		dupeMu.Lock()
		if dupeJob != nil && dupeJob.Running {
			dupeJob.cancel()
		}
		dupeMu.Unlock()
		jsonOK(w, map[string]string{"status": "ok"})
	case "trash":
		var req struct {
			Paths []string `json:"paths"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil || len(req.Paths) == 0 {
			jsonErr(w, "nie wybrano plików", http.StatusBadRequest)
			return
		}
		moved, failed, freed, err := dupeTrash(req.Paths)
		if err != nil && moved == nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		jsonOK(w, map[string]any{"moved": moved, "failed": failed, "freed": freed})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}
