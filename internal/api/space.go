package api

import (
	"container/heap"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nimbus/internal/sys"
)

// Co zajmuje miejsce: skan pul ZFS i dysków z danymi → drzewo folderów z rozmiarami
// (przycinane w trakcie skanu, żeby miliony plików nie zajęły pamięci), największe pliki,
// typy plików, porównanie z poprzednim skanem. Dla ZFS — ile zajmują migawki.
// „Przenieś do kosza” korzysta z kosza udziału SMB (<udział>/.kosz/<właściciel>/…)
// albo z .kosz na tym samym systemie plików (samo przemianowanie — natychmiastowe).

type spaceNode struct {
	Name     string       `json:"n"`
	Size     int64        `json:"s"`
	Files    int64        `json:"f"`
	Dir      bool         `json:"d,omitempty"`
	Mtime    int64        `json:"m,omitempty"`
	Other    int          `json:"o,omitempty"` // „pozostałe”: ile elementów zebrano razem
	Skip     string       `json:"x,omitempty"` // osobny system plików / migawki .zfs — nie liczone
	Children []*spaceNode `json:"c,omitempty"`
}

type spaceFile struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

type spaceType struct {
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
}

type spaceScan struct {
	Root     string      `json:"root"`
	Started  time.Time   `json:"started"`
	Finished time.Time   `json:"finished"`
	Errors   int64       `json:"errors"`
	Tree     *spaceNode  `json:"tree"`
	Largest  []spaceFile `json:"largest"`
	Types    []spaceType `json:"types"`
	Dirty    bool        `json:"dirty,omitempty"` // zmienione przez kosz po skanie
}

type spaceProgress struct {
	Root    string    `json:"root"`
	Started time.Time `json:"started"`
	Files   int64     `json:"files"`
	Bytes   int64     `json:"bytes"`
	Current string    `json:"current"`
	Status  string    `json:"status"` // running | done | failed | cancelled
	Error   string    `json:"error,omitempty"`
	cancel  context.CancelFunc
	files   atomic.Int64
	bytes   atomic.Int64
	cur     atomic.Value
}

type spaceMount struct {
	Path, FS, Device string
}

var (
	spaceDir     = "/var/lib/nimbus/space"
	spaceCfgFile = "/etc/nas-panel/space.json"
	spaceMu      sync.Mutex
	spaceJob     *spaceProgress
	spaceLast    = map[string]*spaceProgress{} // ostatni wynik skanu (błąd/anulowanie) per wolumin
	spaceCache   = map[string]*spaceScan{}
	spaceRun     = runCmd
	spaceNow     = time.Now
	// wszystkie montowania, także /proc, /sys, /run, tmpfs i udziały sieciowe — skan ich nie liczy
	spaceMountsFn = func() []spaceMount {
		b, err := os.ReadFile("/proc/mounts")
		if err != nil {
			return nil
		}
		res := []spaceMount{}
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if len(f) >= 3 {
				res = append(res, spaceMount{Path: spaceUnescape(f[1]), FS: f[2], Device: spaceUnescape(f[0])})
			}
		}
		return res
	}
	spaceDF         = func() []sys.MountPoint { return cachedMounts() }
	spaceShareRoots = func() []string { // ścieżki udziałów SMB z włączonym koszem
		lines, err := readSmbConfLines()
		if err != nil {
			return nil
		}
		res := []string{}
		for _, l := range lines {
			if smbKey(l) == "path" {
				_, v, _ := strings.Cut(l, "=")
				p := filepath.Clean(strings.TrimSpace(v))
				if fi, err := os.Lstat(filepath.Join(p, recycleDir)); err == nil && fi.IsDir() {
					res = append(res, p)
				}
			}
		}
		return res
	}
	spaceChown = os.Lchown
)

// spaceUnescape: /proc/mounts zapisuje spację jako \040 itd.
func spaceUnescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

const (
	spaceKeepPerDir = 40
	spaceTopFiles   = 200
)

// ── Woluminy ─────────────────────────────────────────────────────────────────

type spaceVolume struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	FS      string `json:"fs"`
	Pool    string `json:"pool,omitempty"`
	Size    int64  `json:"size"`
	Used    int64  `json:"used"`
	Avail   int64  `json:"avail"`
	Scanned string `json:"scanned,omitempty"`
}

func spaceVolumes() []spaceVolume {
	vols := []spaceVolume{}
	// ZFS: najwyżej położone zamontowane zbiory danych (zwykle korzeń puli; gdy korzeń ma
	// mountpoint=none — jego zamontowane zbiory podrzędne). Zbiory pod nimi liczą się w drzewie.
	if out, err := spaceRun("zfs", "list", "-Hp", "-t", "filesystem", "-o", "name,used,avail,mountpoint,mounted"); err == nil {
		type ds struct {
			name, mnt   string
			used, avail int64
		}
		all := []ds{}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(l, "\t")
			if len(f) != 5 || !strings.HasPrefix(f[3], "/") || f[4] != "yes" {
				continue
			}
			used, _ := strconv.ParseInt(f[1], 10, 64)
			avail, _ := strconv.ParseInt(f[2], 10, 64)
			all = append(all, ds{f[0], f[3], used, avail})
		}
		for _, d := range all {
			covered := false
			for _, a := range all {
				if strings.HasPrefix(d.name, a.name+"/") && (d.mnt == a.mnt || strings.HasPrefix(d.mnt, strings.TrimSuffix(a.mnt, "/")+"/")) {
					covered = true
				}
			}
			if covered {
				continue
			}
			pool := strings.SplitN(d.name, "/", 2)[0]
			name := "pula " + d.name
			if d.name != pool {
				name = "zbiór " + d.name
			}
			vols = append(vols, spaceVolume{Path: d.mnt, Name: name, FS: "zfs", Pool: pool, Used: d.used, Avail: d.avail, Size: d.used + d.avail})
		}
	}
	for _, m := range spaceDF() {
		if !histDataFS(m) {
			continue
		}
		name := m.MountAt
		if name == "/" {
			name = "dysk systemowy (/)"
		}
		vols = append(vols, spaceVolume{Path: m.MountAt, Name: name, FS: m.FS, Size: int64(m.TotalB), Used: int64(m.TotalB - m.FreeB), Avail: int64(m.FreeB)})
	}
	return vols
}

func spaceVolumeFor(p string) (spaceVolume, bool) {
	best := spaceVolume{}
	for _, v := range spaceVolumes() {
		if inDir(p, v.Path) && len(v.Path) > len(best.Path) {
			best = v
		}
	}
	return best, best.Path != ""
}

// ── Skan ─────────────────────────────────────────────────────────────────────

func spaceFileKey(root string) string {
	h := sha1.Sum([]byte(root))
	return filepath.Join(spaceDir, hex.EncodeToString(h[:8]))
}

func spaceLoad(root string, prev bool) *spaceScan {
	key := root
	if prev {
		key += "\x00prev"
	}
	if s, ok := spaceCache[key]; ok {
		return s
	}
	name := spaceFileKey(root) + ".json"
	if prev {
		name = spaceFileKey(root) + ".prev.json"
	}
	b, err := os.ReadFile(name)
	if err != nil {
		return nil
	}
	s := &spaceScan{}
	if json.Unmarshal(b, s) != nil || s.Tree == nil {
		return nil
	}
	spaceCache[key] = s
	return s
}

func spaceSave(s *spaceScan, rotate bool) error {
	os.MkdirAll(spaceDir, 0o750)
	base := spaceFileKey(s.Root)
	if rotate {
		if _, err := os.Stat(base + ".json"); err == nil {
			os.Rename(base+".json", base+".prev.json")
			delete(spaceCache, s.Root+"\x00prev")
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	spaceCache[s.Root] = s
	return writeFileAtomicMode(base+".json", b, 0o640)
}

type fileHeap []spaceFile

func (h fileHeap) Len() int            { return len(h) }
func (h fileHeap) Less(i, j int) bool  { return h[i].Size < h[j].Size }
func (h fileHeap) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *fileHeap) Push(x interface{}) { *h = append(*h, x.(spaceFile)) }
func (h *fileHeap) Pop() interface{} {
	o := *h
	x := o[len(o)-1]
	*h = o[:len(o)-1]
	return x
}

var spaceKinds = map[string]string{}

func init() {
	for kind, exts := range map[string]string{
		"Wideo":          "mp4 mkv avi mov m4v wmv flv webm ts m2ts mpg mpeg vob 3gp",
		"Zdjęcia":        "jpg jpeg png gif heic heif webp tif tiff bmp raw cr2 cr3 nef arw dng orf rw2 psd",
		"Muzyka":         "mp3 flac wav aac m4a ogg opus wma alac aiff",
		"Dokumenty":      "pdf doc docx xls xlsx ppt pptx odt ods odp txt rtf md csv epub",
		"Archiwa":        "zip rar 7z tar gz tgz bz2 xz zst",
		"Obrazy dysków":  "iso img qcow2 vmdk vdi vhd vhdx raw dmg",
		"Kopie zapasowe": "bak tib vbk vib dar sparsebundle",
		"Bazy danych":    "db sqlite sqlite3 sql mdb",
	} {
		for _, e := range strings.Fields(exts) {
			if _, ok := spaceKinds[e]; !ok {
				spaceKinds[e] = kind
			}
		}
	}
}

func spaceKind(name string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if k, ok := spaceKinds[ext]; ok {
		return k
	}
	return "Inne"
}

type spaceWalker struct {
	ctx      context.Context
	prog     *spaceProgress
	minAbs   int64
	skip     map[string]string // ścieżka → powód (osobny system plików)
	seen     map[uint64]bool   // i-węzły z twardymi dowiązaniami
	top      fileHeap
	types    map[string]*spaceType
	errors   int64
	lastBeat time.Time
}

// prune zostawia największe dzieci (≥ minAbs, do 40), resztę łączy w „pozostałe”
// razem z drobnymi plikami, które nawet nie dostały węzła (small).
func (w *spaceWalker) prune(n *spaceNode, small *spaceNode) {
	sort.Slice(n.Children, func(a, b int) bool { return n.Children[a].Size > n.Children[b].Size })
	keep := []*spaceNode{}
	other := small
	kept := 0
	for _, c := range n.Children {
		if c.Skip != "" {
			keep = append(keep, c)
			continue
		}
		if kept < spaceKeepPerDir && c.Size >= w.minAbs {
			kept++
			keep = append(keep, c)
			continue
		}
		other.Size += c.Size
		other.Files += c.Files
		other.Other++
	}
	if other.Other > 0 {
		keep = append(keep, other)
	}
	n.Children = keep
}

func (w *spaceWalker) walk(dir, name string) *spaceNode {
	n := &spaceNode{Name: name, Dir: true}
	if w.ctx.Err() != nil {
		return n
	}
	if time.Since(w.lastBeat) > 300*time.Millisecond {
		w.prog.cur.Store(dir)
		w.lastBeat = time.Now()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		w.errors++
		return n
	}
	small := &spaceNode{}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			if why, ok := w.skip[p]; ok {
				n.Children = append(n.Children, &spaceNode{Name: e.Name(), Dir: true, Skip: why})
				continue
			}
			c := w.walk(p, e.Name())
			n.Size += c.Size
			n.Files += c.Files
			if c.Mtime > n.Mtime {
				n.Mtime = c.Mtime
			}
			n.Children = append(n.Children, c)
			continue
		}
		fi, err := e.Info()
		if err != nil {
			w.errors++
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		alloc, ino, links := spaceStat(fi)
		if links > 1 && ino != 0 {
			if w.seen[ino] {
				continue
			}
			w.seen[ino] = true
		}
		mt := fi.ModTime().Unix()
		n.Size += alloc
		n.Files++
		if mt > n.Mtime {
			n.Mtime = mt
		}
		w.prog.files.Add(1)
		w.prog.bytes.Add(alloc)
		t := w.types[spaceKind(e.Name())]
		if t == nil {
			t = &spaceType{Kind: spaceKind(e.Name())}
			w.types[t.Kind] = t
		}
		t.Size += alloc
		t.Files++
		if len(w.top) < spaceTopFiles {
			heap.Push(&w.top, spaceFile{p, alloc, mt})
		} else if alloc > w.top[0].Size {
			w.top[0] = spaceFile{p, alloc, mt}
			heap.Fix(&w.top, 0)
		}
		if alloc >= w.minAbs {
			n.Children = append(n.Children, &spaceNode{Name: e.Name(), Size: alloc, Files: 1, Mtime: mt})
		} else {
			small.Size += alloc
			small.Files++
			small.Other++
		}
	}
	w.prune(n, small)
	return n
}

// spaceSkips: punkty montowania pod korzeniem, których nie liczymy (inne systemy plików);
// zbiory danych tej samej puli ZFS liczymy, katalog .zfs (migawki) — nigdy.
func spaceSkips(root string) map[string]string {
	mounts := spaceMountsFn()
	rootFS, rootPool := "", ""
	for _, m := range mounts {
		if m.Path == root {
			rootFS = m.FS
			rootPool = strings.SplitN(m.Device, "/", 2)[0]
		}
	}
	skip := map[string]string{}
	for _, m := range mounts {
		if m.Path == root || !inDir(m.Path, root) {
			continue
		}
		if rootFS == "zfs" && m.FS == "zfs" && strings.SplitN(m.Device, "/", 2)[0] == rootPool {
			continue
		}
		skip[m.Path] = "osobny system plików (" + m.FS + ")"
	}
	return skip
}

func spaceStart(root string) (*spaceProgress, error) {
	spaceMu.Lock()
	defer spaceMu.Unlock()
	if spaceJob != nil && spaceJob.Status == "running" {
		return nil, errors.New("trwa już skan " + spaceJob.Root + " — poczekaj albo go przerwij")
	}
	vol, ok := spaceVolumeFor(root)
	if !ok || vol.Path != root {
		return nil, errors.New("nieznany wolumin: " + root)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &spaceProgress{Root: root, Started: spaceNow(), Status: "running", cancel: cancel}
	p.cur.Store(root)
	spaceJob = p
	minAbs := vol.Used / 100_000 // 4 TB zajęte → węzły od 40 MB; mniejsze idą do „pozostałe”
	if minAbs < 1<<20 {
		minAbs = 1 << 20
	}
	go func() {
		w := &spaceWalker{ctx: ctx, prog: p, minAbs: minAbs, skip: spaceSkips(root), seen: map[uint64]bool{}, types: map[string]*spaceType{}}
		// katalog .zfs (migawki) liczyłby dane wielokrotnie — także w zbiorach podrzędnych
		w.skip[filepath.Join(root, ".zfs")] = "migawki ZFS"
		for _, m := range spaceMountsFn() {
			if m.FS == "zfs" && inDir(m.Path, root) {
				w.skip[filepath.Join(m.Path, ".zfs")] = "migawki ZFS"
			}
		}
		tree := w.walk(root, root)
		spaceMu.Lock()
		defer spaceMu.Unlock()
		if ctx.Err() != nil {
			p.Status = "cancelled"
			spaceLast[root] = p
			return
		}
		sort.Sort(sort.Reverse(w.top))
		largest := make([]spaceFile, len(w.top))
		copy(largest, w.top)
		sort.Slice(largest, func(a, b int) bool { return largest[a].Size > largest[b].Size })
		types := []spaceType{}
		for _, t := range w.types {
			types = append(types, *t)
		}
		sort.Slice(types, func(a, b int) bool { return types[a].Size > types[b].Size })
		s := &spaceScan{Root: root, Started: p.Started, Finished: spaceNow(), Errors: w.errors, Tree: tree, Largest: largest, Types: types}
		if err := spaceSave(s, true); err != nil {
			p.Status, p.Error = "failed", "nie udało się zapisać wyniku: "+err.Error()
		} else {
			p.Status = "done"
		}
		spaceLast[root] = p
	}()
	return p, nil
}

func (p *spaceProgress) snapshot() spaceProgress {
	cur, _ := p.cur.Load().(string)
	return spaceProgress{Root: p.Root, Started: p.Started, Files: p.files.Load(), Bytes: p.bytes.Load(), Current: cur, Status: p.Status, Error: p.Error}
}

// ── Drzewo: wyszukiwanie, przyrost, zmiany po koszu ──────────────────────────

func spaceFind(t *spaceNode, root, p string) (*spaceNode, []*spaceNode) {
	if p == root {
		return t, []*spaceNode{t}
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, nil
	}
	chain := []*spaceNode{t}
	cur := t
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		var next *spaceNode
		for _, c := range cur.Children {
			if c.Other == 0 && c.Name == part {
				next = c
				break
			}
		}
		if next == nil {
			return nil, chain
		}
		cur = next
		chain = append(chain, cur)
	}
	return cur, chain
}

type spaceChild struct {
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
	Dir   bool   `json:"dir"`
	Mtime int64  `json:"mtime,omitempty"`
	Other int    `json:"other,omitempty"`
	Skip  string `json:"skip,omitempty"`
	More  bool   `json:"more,omitempty"` // ma podfoldery do otwarcia
	Delta *int64 `json:"delta,omitempty"`
	Trash bool   `json:"trash,omitempty"`
}

func spaceDelta(prev *spaceScan, root, p string, size int64) *int64 {
	if prev == nil {
		return nil
	}
	if n, _ := spaceFind(prev.Tree, root, p); n != nil {
		d := size - n.Size
		return &d
	}
	return nil
}

type spaceGrowth struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Delta int64  `json:"delta"`
}

// spaceGrowthList: foldery, które urosły najbardziej — najgłębszy folder, który
// wyjaśnia co najmniej 80% przyrostu rodzica, zamiast całej ścieżki przodków.
func spaceGrowthList(cur, prev *spaceScan) []spaceGrowth {
	if prev == nil {
		return nil
	}
	res := []spaceGrowth{}
	minDelta := cur.Tree.Size / 10000
	var visit func(n *spaceNode, p string)
	visit = func(n *spaceNode, p string) {
		d := spaceDelta(prev, cur.Root, p, n.Size)
		if d == nil || *d <= minDelta || *d <= 0 {
			return
		}
		explained := false
		for _, c := range n.Children {
			if c.Other > 0 || c.Skip != "" {
				continue
			}
			cp := filepath.Join(p, c.Name)
			if cd := spaceDelta(prev, cur.Root, cp, c.Size); cd != nil && *cd*10 >= *d*8 {
				explained = true
			}
			if c.Dir {
				visit(c, cp)
			}
		}
		if !explained {
			res = append(res, spaceGrowth{p, n.Size, *d})
		}
	}
	visit(cur.Tree, cur.Root)
	sort.Slice(res, func(a, b int) bool { return res[a].Delta > res[b].Delta })
	if len(res) > 20 {
		res = res[:20]
	}
	return res
}

// spaceAdjust: zmiana rozmiaru węzła (kosz) — odejmij od przodków, usuń węzeł.
func spaceRemoveNode(s *spaceScan, p string) (int64, int64) {
	n, chain := spaceFind(s.Tree, s.Root, p)
	if n == nil || len(chain) < 2 {
		return 0, 0
	}
	parent := chain[len(chain)-2]
	for i, c := range parent.Children {
		if c == n {
			parent.Children = append(parent.Children[:i], parent.Children[i+1:]...)
			break
		}
	}
	for _, a := range chain[:len(chain)-1] {
		a.Size -= n.Size
		a.Files -= n.Files
	}
	kept := s.Largest[:0]
	for _, f := range s.Largest {
		if !inDir(f.Path, p) {
			kept = append(kept, f)
		}
	}
	s.Largest = kept
	return n.Size, n.Files
}

// spaceAddNode: dopisz rozmiar pod ścieżką (np. przeniesione do kosza), tworząc brakujące foldery.
func spaceAddNode(s *spaceScan, p string, size, files int64, dir bool) {
	rel, err := filepath.Rel(s.Root, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	cur := s.Tree
	cur.Size += size
	cur.Files += files
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		var next *spaceNode
		for _, c := range cur.Children {
			if c.Other == 0 && c.Name == part {
				next = c
			}
		}
		if next == nil {
			next = &spaceNode{Name: part, Dir: true}
			cur.Children = append(cur.Children, next)
		}
		next.Size += size
		next.Files += files
		cur = next
	}
	cur.Dir = dir
}

// ── Kosz ─────────────────────────────────────────────────────────────────────

func spaceMountOf(p string) string {
	best := ""
	for _, m := range spaceMountsFn() {
		if inDir(p, m.Path) && len(m.Path) > len(best) {
			best = m.Path
		}
	}
	return best
}

func spaceInTrash(p string) bool {
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == recycleDir || part == ".zfs" {
			return true
		}
	}
	return false
}

// spaceTrashTarget: gdzie trafi element. Kosz udziału SMB (ten sam system plików) albo
// <punkt montowania>/.kosz; wewnątrz — <właściciel>/<ścieżka względna>, jak w koszu Samby.
func spaceTrashTarget(p string) (dest, base string, uid, gid int, err error) {
	mnt := spaceMountOf(p)
	if mnt == "" {
		return "", "", 0, 0, errors.New("nie znaleziono systemu plików dla " + p)
	}
	base, relBase := filepath.Join(mnt, recycleDir), mnt
	for _, sp := range spaceShareRoots() {
		if inDir(p, sp) && p != sp && spaceMountOf(sp) == mnt && len(sp) > len(relBase) {
			base, relBase = filepath.Join(sp, recycleDir), sp
		}
	}
	owner := "root"
	uid, gid, ok := fileOwner(p)
	if ok {
		if u, e := user.LookupId(strconv.Itoa(uid)); e == nil {
			owner = u.Username
		}
	}
	rel, _ := filepath.Rel(relBase, p)
	dest = filepath.Join(base, owner, rel)
	for i := 2; ; i++ {
		if _, e := os.Lstat(dest); e != nil {
			break
		}
		dest = filepath.Join(base, owner, rel) + fmt.Sprintf(" (%d)", i)
	}
	return dest, base, uid, gid, nil
}

func spaceCheckTarget(p string) (spaceVolume, error) {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return spaceVolume{}, errors.New("nieprawidłowa ścieżka")
	}
	vol, ok := spaceVolumeFor(p)
	if !ok {
		return vol, errors.New("ścieżka nie leży na żadnym woluminie z danymi")
	}
	if p == vol.Path {
		return vol, errors.New("nie można przenieść do kosza całego woluminu")
	}
	for _, f := range shareForbidden {
		if inDir(p, f) {
			return vol, errors.New("to katalog systemowy — panel go nie rusza")
		}
	}
	if spaceMountOf(p) == p {
		return vol, errors.New("to punkt montowania (osobny zbiór danych lub dysk) — usuń go w Dyski i pule")
	}
	if _, err := os.Lstat(p); err != nil {
		return vol, errors.New("element już nie istnieje — przeskanuj ponownie")
	}
	return vol, nil
}

func spaceTrash(p string) (string, error) {
	vol, err := spaceCheckTarget(p)
	if err != nil {
		return "", err
	}
	if spaceInTrash(p) {
		return "", errors.New("to już jest w koszu — użyj „Opróżnij kosz”")
	}
	fi, _ := os.Lstat(p)
	isDir := fi != nil && fi.IsDir()
	dest, base, uid, gid, err := spaceTrashTarget(p)
	if err != nil {
		return "", err
	}
	// brakujące katalogi kosza: 0700 dla właściciela, jak w koszu Samby
	var created []string
	for d := filepath.Dir(dest); d != base && !inDir(base, d); d = filepath.Dir(d) {
		if _, e := os.Lstat(d); e == nil {
			break
		}
		created = append([]string{d}, created...)
	}
	_, baseErr := os.Lstat(base)
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return "", err
	}
	if baseErr != nil { // nowy .kosz: każdy wejdzie do swojego podfolderu (0700)
		os.Chmod(base, 0o755)
	}
	for _, d := range created {
		spaceChown(d, uid, gid)
	}
	if err := os.Rename(p, dest); err != nil {
		if strings.Contains(err.Error(), "cross-device") {
			return "", errors.New("kosz leży na innym systemie plików — tego elementu nie da się przenieść bez kopiowania")
		}
		return "", err
	}
	// jak recycle:touch_mtime w Sambie — czas w koszu liczy się od przeniesienia,
	// więc automatyczne czyszczenie kosza nie usunie od razu starych plików
	now := spaceNow()
	filepath.WalkDir(dest, func(q string, d os.DirEntry, err error) error {
		if err == nil && d.Type()&os.ModeSymlink == 0 {
			os.Chtimes(q, now, now)
		}
		return nil
	})
	spaceMu.Lock()
	if s := spaceLoad(vol.Path, false); s != nil {
		size, files := spaceRemoveNode(s, p)
		spaceAddNode(s, dest, size, files, isDir)
		s.Dirty = true
		spaceSave(s, false)
	}
	spaceMu.Unlock()
	return dest, nil
}

func spaceEmptyTrash(p string) (int64, error) {
	vol, err := spaceCheckTarget(p)
	if err != nil {
		return 0, err
	}
	if filepath.Base(p) != recycleDir {
		return 0, errors.New("opróżnić można tylko folder kosza (.kosz)")
	}
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return 0, errors.New("to nie jest folder kosza")
	}
	if err := emptyRecycle(p); err != nil {
		return 0, err
	}
	var freed int64
	spaceMu.Lock()
	if s := spaceLoad(vol.Path, false); s != nil {
		if n, _ := spaceFind(s.Tree, s.Root, p); n != nil {
			freed, _ = spaceRemoveNode(s, p)
			spaceAddNode(s, p, 0, 0, true) // pusty folder kosza zostaje
			s.Dirty = true
			spaceSave(s, false)
		}
	}
	spaceMu.Unlock()
	return freed, nil
}

// ── ZFS: zbiory danych i migawki ─────────────────────────────────────────────

type spaceDataset struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Used      int64  `json:"used"`
	Data      int64  `json:"data"`
	Snapshots int64  `json:"snapshots"`
	Children  int64  `json:"children"`
	Reserved  int64  `json:"reserved"`
	Mount     string `json:"mount,omitempty"`
}

func spaceDatasets(pool string) []spaceDataset {
	out, err := spaceRun("zfs", "list", "-Hp", "-r", "-t", "filesystem,volume", "-o", "name,type,used,usedbydataset,usedbysnapshots,usedbychildren,usedbyrefreservation,mountpoint", pool)
	if err != nil {
		return nil
	}
	res := []spaceDataset{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 8 {
			continue
		}
		n := func(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
		d := spaceDataset{Name: f[0], Type: f[1], Used: n(f[2]), Data: n(f[3]), Snapshots: n(f[4]), Children: n(f[5]), Reserved: n(f[6])}
		if strings.HasPrefix(f[7], "/") {
			d.Mount = f[7]
		}
		res = append(res, d)
	}
	return res
}

// ── Automatyczne skany ───────────────────────────────────────────────────────

type spaceConfig struct {
	Auto    string    `json:"auto"` // off | daily | weekly
	LastRun time.Time `json:"last_run"`
}

func readSpaceConfig() spaceConfig {
	c := spaceConfig{Auto: "off"}
	if b, err := os.ReadFile(spaceCfgFile); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

var spaceQueue []string

// spaceTick (co minutę): o 3:15 (codziennie albo w niedzielę) skanuje po kolei wszystkie woluminy.
func spaceTick() {
	now := spaceNow()
	spaceMu.Lock()
	busy := spaceJob != nil && spaceJob.Status == "running"
	next := ""
	if len(spaceQueue) > 0 && !busy {
		next, spaceQueue = spaceQueue[0], spaceQueue[1:]
	}
	spaceMu.Unlock()
	if next != "" {
		spaceStart(next)
		return
	}
	if busy {
		return
	}
	c := readSpaceConfig()
	if c.Auto == "off" || now.Hour() != 3 || now.Minute() < 15 || now.Sub(c.LastRun) < 20*time.Hour {
		return
	}
	if c.Auto == "weekly" && now.Weekday() != time.Sunday {
		return
	}
	c.LastRun = now
	writeJSONFile(spaceCfgFile, c, 0o644)
	vols := spaceVolumes()
	spaceMu.Lock()
	for _, v := range vols {
		spaceQueue = append(spaceQueue, v.Path)
	}
	spaceMu.Unlock()
}

// ── HTTP ─────────────────────────────────────────────────────────────────────

// GET  /api/space                     woluminy, stan skanu, ustawienia
// GET  /api/space/view?root=&path=    folder z dziećmi (+ przyrost), migawki ZFS, największe pliki, typy
// POST /api/space/scan {root} · /cancel · /trash {path} · /empty-trash {path} · /settings {auto}
func (s *Server) handleSpace(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/space"), "/")
	if r.Method == http.MethodGet {
		switch action {
		case "":
			spaceMu.Lock()
			vols := spaceVolumes()
			for i, v := range vols {
				if sc := spaceLoad(v.Path, false); sc != nil {
					vols[i].Scanned = sc.Finished.Format(time.RFC3339)
				}
			}
			var job any
			if spaceJob != nil {
				job = spaceJob.snapshot()
			}
			last := map[string]spaceProgress{}
			for k, p := range spaceLast {
				last[k] = p.snapshot()
			}
			spaceMu.Unlock()
			jsonOK(w, map[string]any{"volumes": vols, "job": job, "last": last, "settings": readSpaceConfig(), "queue": spaceQueue})
		case "view":
			s.spaceView(w, r)
		default:
			jsonErr(w, "not found", http.StatusNotFound)
		}
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Root string `json:"root"`
		Path string `json:"path"`
		Auto string `json:"auto"`
	}
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
	switch action {
	case "scan":
		p, err := spaceStart(filepath.Clean(req.Root))
		if err != nil {
			jsonErr(w, err.Error(), http.StatusConflict)
			return
		}
		jsonOK(w, map[string]any{"job": p.snapshot()})
	case "cancel":
		spaceMu.Lock()
		if spaceJob != nil && spaceJob.Status == "running" {
			spaceJob.cancel()
		}
		spaceQueue = nil
		spaceMu.Unlock()
		jsonOK(w, map[string]string{"status": "ok"})
	case "trash":
		dest, err := spaceTrash(req.Path)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		jsonOK(w, map[string]string{"status": "ok", "dest": dest})
	case "empty-trash":
		freed, err := spaceEmptyTrash(req.Path)
		if err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		jsonOK(w, map[string]any{"status": "ok", "freed": freed})
	case "settings":
		if req.Auto != "off" && req.Auto != "daily" && req.Auto != "weekly" {
			jsonErr(w, "auto: off, daily albo weekly", http.StatusBadRequest)
			return
		}
		c := readSpaceConfig()
		c.Auto = req.Auto
		if err := writeJSONFile(spaceCfgFile, c, 0o644); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, c)
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}

func (s *Server) spaceView(w http.ResponseWriter, r *http.Request) {
	root := filepath.Clean(r.URL.Query().Get("root"))
	p := filepath.Clean(r.URL.Query().Get("path"))
	if r.URL.Query().Get("path") == "" {
		p = root
	}
	vol, ok := spaceVolumeFor(root)
	if !ok || vol.Path != root {
		jsonErr(w, "nieznany wolumin", http.StatusNotFound)
		return
	}
	resp := map[string]any{"volume": vol}
	if vol.Pool != "" {
		resp["datasets"] = spaceDatasets(vol.Pool)
	}
	spaceMu.Lock()
	defer spaceMu.Unlock()
	sc := spaceLoad(root, false)
	if sc == nil {
		jsonOK(w, resp)
		return
	}
	prev := spaceLoad(root, true)
	n, chain := spaceFind(sc.Tree, root, p)
	if n == nil {
		n, p = sc.Tree, root
		chain = []*spaceNode{sc.Tree}
	}
	crumbs := []map[string]string{}
	cp := root
	for i, c := range chain {
		if i > 0 {
			cp = filepath.Join(cp, c.Name)
		}
		name := c.Name
		if i == 0 {
			name = vol.Name
		}
		crumbs = append(crumbs, map[string]string{"name": name, "path": cp})
	}
	kids := []spaceChild{}
	for _, c := range n.Children {
		k := spaceChild{Name: c.Name, Size: c.Size, Files: c.Files, Dir: c.Dir, Mtime: c.Mtime, Other: c.Other, Skip: c.Skip}
		if c.Other == 0 {
			k.Path = filepath.Join(p, c.Name)
			k.Delta = spaceDelta(prev, root, k.Path, c.Size)
			k.Trash = c.Name == recycleDir
			for _, gc := range c.Children {
				if gc.Other == 0 && gc.Size > 0 {
					k.More = true
					break
				}
			}
		}
		kids = append(kids, k)
	}
	sort.SliceStable(kids, func(a, b int) bool {
		if (kids[a].Other > 0) != (kids[b].Other > 0) {
			return kids[b].Other > 0
		}
		return kids[a].Size > kids[b].Size
	})
	info := map[string]any{"started": sc.Started, "finished": sc.Finished, "errors": sc.Errors, "dirty": sc.Dirty, "total": sc.Tree.Size, "files": sc.Tree.Files}
	if prev != nil {
		info["prev_finished"] = prev.Finished
	}
	resp["scan"] = info
	resp["path"] = p
	resp["node"] = map[string]any{"size": n.Size, "files": n.Files, "delta": spaceDelta(prev, root, p, n.Size), "in_trash": spaceInTrash(p)}
	resp["crumbs"] = crumbs
	resp["children"] = kids
	resp["largest"] = sc.Largest
	resp["types"] = sc.Types
	resp["growth"] = spaceGrowthList(sc, prev)
	jsonOK(w, resp)
}
