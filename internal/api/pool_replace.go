package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Wymiana dysku w puli ZFS: drzewo urządzeń puli (stan, błędy, dysk i numer
// seryjny), wybór wolnego dysku i zpool replace; postęp odbudowy (resilver).

type poolDevice struct {
	Name      string `json:"name"`  // jak w zpool status (ścieżka albo GUID)
	Label     string `json:"label"` // krótka nazwa do wyświetlenia
	Depth     int    `json:"depth"`
	Kind      string `json:"kind"` // pool | group | disk | section
	Section   string `json:"section,omitempty"`
	State     string `json:"state"`
	Read      string `json:"read,omitempty"`
	Write     string `json:"write,omitempty"`
	Cksum     string `json:"cksum,omitempty"`
	Note      string `json:"note,omitempty"`
	Disk      string `json:"disk,omitempty"` // sdX / nvme0n1
	Model     string `json:"model,omitempty"`
	Serial    string `json:"serial,omitempty"`
	Size      int64  `json:"size,omitempty"`
	SizeGuess bool   `json:"size_guess,omitempty"` // rozmiar niedostępnego dysku wzięty z pozostałych w grupie
	Replace   bool   `json:"replaceable"`
	NoRedund  bool   `json:"no_redundancy,omitempty"` // pula/vdev bez nadmiarowości
}

type poolInfo struct {
	Name      string       `json:"name"`
	State     string       `json:"state"`
	Status    string       `json:"status,omitempty"`
	Scan      string       `json:"scan"`
	Resilver  bool         `json:"resilvering"`
	Progress  float64      `json:"progress"`
	ETA       string       `json:"eta,omitempty"`
	Errors    string       `json:"errors,omitempty"`
	Devices   []poolDevice `json:"devices"`
	Replacing bool         `json:"replacing"`
}

type blkDev struct {
	Name, Path, PKName, Type, Model, Serial, Tran, FSType, Mountpoint string
	Size                                                              int64
}

type freeDisk struct {
	Name    string `json:"name"`
	Path    string `json:"path"` // stabilna ścieżka /dev/disk/by-id/…
	Model   string `json:"model"`
	Serial  string `json:"serial"`
	Size    int64  `json:"size"`
	Tran    string `json:"tran"`
	HasData bool   `json:"has_data"` // partycje / stary system plików — wymaga nadpisania
	Detail  string `json:"detail,omitempty"`
}

var (
	replRun      = runCmd
	replEval     = filepath.EvalSymlinks
	replByIDDir  = "/dev/disk/by-id"
	replPctRe    = regexp.MustCompile(`([\d.]+)% done`)
	replEtaRe    = regexp.MustCompile(`([\d:]+|[\d]+ days? [\d:]+) to go`)
	replGroupRe  = regexp.MustCompile(`^(mirror|raidz[123]?|draid[123]?[:\w]*|replacing|spare)-\d+$`)
	replSections = map[string]bool{"logs": true, "cache": true, "spares": true, "special": true, "dedup": true}
	replPartRe   = regexp.MustCompile(`-part\d+$`)
)

// parseZpoolStatus czyta tekstowe zpool status -P jednej puli.
func parseZpoolStatus(out string) poolInfo {
	var p poolInfo
	lines := strings.Split(out, "\n")
	inCfg := false
	section := ""
	var key string
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if !inCfg {
			switch {
			case strings.HasPrefix(t, "pool:"):
				p.Name, key = strings.TrimSpace(t[5:]), ""
			case strings.HasPrefix(t, "state:"):
				p.State, key = strings.TrimSpace(t[6:]), ""
			case strings.HasPrefix(t, "status:"):
				p.Status, key = strings.TrimSpace(t[7:]), "status"
			case strings.HasPrefix(t, "action:"), strings.HasPrefix(t, "see:"), strings.HasPrefix(t, "scan:"), strings.HasPrefix(t, "remove:"):
				key = ""
			case t == "config:":
				inCfg = true
			default:
				if key == "status" && t != "" {
					p.Status += " " + t
				}
			}
			continue
		}
		if strings.HasPrefix(t, "errors:") {
			p.Errors = strings.TrimSpace(t[7:])
			break
		}
		if t == "" || strings.HasPrefix(t, "NAME ") {
			continue
		}
		// wcięcie: tabulator + 2 spacje na poziom
		rest := strings.TrimLeft(raw, "\t")
		indent := len(rest) - len(strings.TrimLeft(rest, " "))
		depth := indent / 2
		f := strings.Fields(t)
		d := poolDevice{Name: f[0], Depth: depth, Section: section}
		if len(f) == 1 && replSections[f[0]] {
			section = f[0]
			d.Kind, d.Section = "section", f[0]
			p.Devices = append(p.Devices, d)
			continue
		}
		if len(f) >= 2 {
			d.State = f[1]
		}
		if len(f) >= 5 {
			d.Read, d.Write, d.Cksum = f[2], f[3], f[4]
			d.Note = strings.Join(f[5:], " ")
		} else if len(f) > 2 {
			d.Note = strings.Join(f[2:], " ")
		}
		switch {
		case depth == 0 && section == "":
			d.Kind = "pool"
		case replGroupRe.MatchString(f[0]):
			d.Kind = "group"
			if strings.HasPrefix(f[0], "replacing") {
				p.Replacing = true
			}
		default:
			d.Kind = "disk"
		}
		p.Devices = append(p.Devices, d)
	}
	p.Scan = parseZpoolScan(out)
	if strings.Contains(p.Scan, "resilver in progress") {
		p.Resilver = true
		if m := replPctRe.FindStringSubmatch(p.Scan); m != nil {
			p.Progress, _ = strconv.ParseFloat(m[1], 64)
		}
		if m := replEtaRe.FindStringSubmatch(p.Scan); m != nil {
			p.ETA = m[1]
		}
	}
	// kto może być wymieniony: dyski danych (bez sekcji cache/spares) poza grupą „replacing”
	for i := range p.Devices {
		d := &p.Devices[i]
		if d.Kind != "disk" || d.Section == "spares" || d.Section == "cache" {
			continue
		}
		parent := ""
		for j := i - 1; j >= 0; j-- {
			if p.Devices[j].Depth < d.Depth {
				parent = p.Devices[j].Name
				d.NoRedund = p.Devices[j].Kind == "pool"
				break
			}
		}
		d.Replace = !strings.HasPrefix(parent, "replacing") && !strings.HasPrefix(parent, "spare") && !p.Resilver
	}
	return p
}

func replBlockDevices() (map[string]blkDev, error) {
	out, err := replRun("lsblk", "-J", "-b", "-o", "NAME,PATH,PKNAME,TYPE,SIZE,MODEL,SERIAL,TRAN,FSTYPE,MOUNTPOINT")
	if err != nil {
		return nil, fmt.Errorf("lsblk: %s", lastLines(out, 1))
	}
	var lb struct {
		Blockdevices []json.RawMessage `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(out), &lb); err != nil {
		return nil, err
	}
	res := map[string]blkDev{}
	var walk func(raw json.RawMessage, parent string)
	walk = func(raw json.RawMessage, parent string) {
		var n struct {
			Name, Path, Pkname, Type, Model, Serial, Tran, Fstype, Mountpoint string
			Size                                                              any
			Children                                                          []json.RawMessage
		}
		if json.Unmarshal(raw, &n) != nil {
			return
		}
		size := anyInt64(n.Size)
		pk := n.Pkname
		if pk == "" {
			pk = parent
		}
		if n.Path == "" {
			n.Path = "/dev/" + n.Name
		}
		res[n.Name] = blkDev{Name: n.Name, Path: n.Path, PKName: pk, Type: n.Type, Model: strings.TrimSpace(n.Model), Serial: strings.TrimSpace(n.Serial), Tran: n.Tran, FSType: n.Fstype, Mountpoint: n.Mountpoint, Size: size}
		for _, c := range n.Children {
			walk(c, n.Name)
		}
	}
	for _, b := range lb.Blockdevices {
		walk(b, "")
	}
	return res, nil
}

// replDiskOf: nazwa dysku (sdX) dla ścieżki urządzenia z zpool status.
func replDiskOf(path string, blk map[string]blkDev) string {
	if !strings.HasPrefix(path, "/dev/") {
		return ""
	}
	real, err := replEval(path)
	if err != nil {
		return ""
	}
	name := filepath.Base(filepath.ToSlash(real))
	b, ok := blk[name]
	for i := 0; ok && b.Type != "disk" && b.PKName != "" && i < 4; i++ {
		name = b.PKName
		b, ok = blk[name]
	}
	if !ok || b.Type != "disk" {
		return ""
	}
	return name
}

func replShortLabel(name string) string {
	base := filepath.Base(name)
	return replPartRe.ReplaceAllString(base, "")
}

func replPools() ([]poolInfo, map[string]blkDev, error) {
	out, err := replRun("zpool", "list", "-H", "-o", "name")
	if err != nil {
		return nil, nil, fmt.Errorf("zpool: %s", lastLines(out, 1))
	}
	blk, _ := replBlockDevices()
	if blk == nil {
		blk = map[string]blkDev{}
	}
	pools := []poolInfo{}
	for _, name := range strings.Fields(out) {
		st, _ := replRun("zpool", "status", "-P", name)
		p := parseZpoolStatus(st)
		if p.Name == "" {
			p.Name = name
		}
		for i := range p.Devices {
			d := &p.Devices[i]
			if d.Kind != "disk" {
				d.Label = d.Name
				continue
			}
			path := d.Name
			if !strings.HasPrefix(path, "/dev/") && strings.HasPrefix(d.Note, "was /dev/") {
				path = strings.TrimPrefix(d.Note, "was ")
			}
			d.Label = replShortLabel(path)
			if dk := replDiskOf(d.Name, blk); dk != "" {
				b := blk[dk]
				d.Disk, d.Model, d.Serial, d.Size = dk, b.Model, b.Serial, b.Size
			}
		}
		// niedostępny dysk: rozmiar jak największy z pozostałych dysków tej samej grupy
		for i := range p.Devices {
			d := &p.Devices[i]
			if d.Kind != "disk" || d.Size > 0 {
				continue
			}
			for j := i - 1; j >= 0; j-- {
				if p.Devices[j].Depth < d.Depth {
					if p.Devices[j].Kind != "group" {
						break
					}
					for k := j + 1; k < len(p.Devices) && p.Devices[k].Depth > p.Devices[j].Depth; k++ {
						if s := p.Devices[k]; s.Depth == d.Depth && s.Size > d.Size {
							d.Size, d.SizeGuess = s.Size, true
						}
					}
					break
				}
			}
		}
		pools = append(pools, p)
	}
	return pools, blk, nil
}

func replByID(disk string) string {
	entries, _ := os.ReadDir(replByIDDir)
	var best string
	score := -1
	for _, e := range entries {
		n := e.Name()
		if replPartRe.MatchString(n) {
			continue
		}
		real, err := replEval(filepath.Join(replByIDDir, n))
		if err != nil || filepath.Base(filepath.ToSlash(real)) != disk {
			continue
		}
		s := 1
		switch {
		case strings.HasPrefix(n, "ata-"), strings.HasPrefix(n, "nvme-") && !strings.HasPrefix(n, "nvme-eui."), strings.HasPrefix(n, "scsi-S"), strings.HasPrefix(n, "usb-"):
			s = 3
		case strings.HasPrefix(n, "wwn-"):
			s = 2
		}
		if s > score || (s == score && n < best) {
			best, score = n, s
		}
	}
	if best == "" {
		return "/dev/" + disk
	}
	return replByIDDir + "/" + best
}

// replFreeDisks: całe dyski, które nie należą do żadnej puli, nie są zamontowane
// ani nie mają zamontowanych partycji (dysk systemowy jest więc pominięty).
func replFreeDisks(pools []poolInfo, blk map[string]blkDev) []freeDisk {
	used := map[string]bool{}
	for _, p := range pools {
		for _, d := range p.Devices {
			if d.Disk != "" {
				used[d.Disk] = true
			}
		}
	}
	busy := map[string]bool{}
	hasChild := map[string]bool{}
	for _, b := range blk {
		if b.Mountpoint != "" || b.FSType == "swap" {
			busy[b.Name] = true
			for n, i := b.PKName, 0; n != "" && i < 4; i++ {
				busy[n] = true
				n = blk[n].PKName
			}
		}
		if b.PKName != "" && b.Type == "part" {
			hasChild[b.PKName] = true
		}
	}
	// holderzy (LVM, mdraid) też oznaczają użycie
	for _, b := range blk {
		if (b.Type == "lvm" || strings.HasPrefix(b.Type, "raid") || b.Type == "crypt") && b.PKName != "" {
			for n, i := b.PKName, 0; n != "" && i < 4; i++ {
				busy[n] = true
				n = blk[n].PKName
			}
		}
	}
	var out []freeDisk
	for _, b := range blk {
		if b.Type != "disk" || used[b.Name] || busy[b.Name] || strings.HasPrefix(b.Name, "zram") || strings.HasPrefix(b.Name, "loop") || b.Size == 0 {
			continue
		}
		fd := freeDisk{Name: b.Name, Path: replByID(b.Name), Model: b.Model, Serial: b.Serial, Size: b.Size, Tran: b.Tran}
		switch {
		case b.FSType == "zfs_member":
			fd.HasData, fd.Detail = true, "ślady innej puli ZFS"
		case b.FSType != "":
			fd.HasData, fd.Detail = true, "system plików "+b.FSType
		case hasChild[b.Name]:
			fd.HasData, fd.Detail = true, "ma partycje"
		}
		out = append(out, fd)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// GET /api/pool-disks — pule z urządzeniami + wolne dyski;
// POST /api/pool-disks/replace {pool, old, new, confirm, overwrite}
func (s *Server) handlePoolDisks(w http.ResponseWriter, r *http.Request) {
	switch strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/pool-disks"), "/") {
	case "":
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !isInstalledZpool() {
			jsonOK(w, map[string]any{"zfs": false, "pools": []any{}, "free": []any{}})
			return
		}
		pools, blk, err := replPools()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		free := replFreeDisks(pools, blk)
		if free == nil {
			free = []freeDisk{}
		}
		jsonOK(w, map[string]any{"zfs": true, "pools": pools, "free": free})
	case "replace":
		if r.Method != http.MethodPost {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Pool      string `json:"pool"`
			Old       string `json:"old"`
			New       string `json:"new"` // nazwa dysku, np. sdf
			Confirm   string `json:"confirm"`
			Overwrite bool   `json:"overwrite"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req) != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
		if req.Confirm != req.New {
			jsonErr(w, "wpisz nazwę nowego dysku, żeby potwierdzić", http.StatusBadRequest)
			return
		}
		pools, blk, err := replPools()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var pool *poolInfo
		for i := range pools {
			if pools[i].Name == req.Pool {
				pool = &pools[i]
			}
		}
		if pool == nil {
			jsonErr(w, "nie ma takiej puli", http.StatusBadRequest)
			return
		}
		if pool.Resilver {
			jsonErr(w, "w tej puli trwa odbudowa — poczekaj na jej koniec", http.StatusConflict)
			return
		}
		var old *poolDevice
		for i := range pool.Devices {
			if d := pool.Devices[i]; d.Kind == "disk" && d.Name == req.Old && d.Replace {
				old = &pool.Devices[i]
			}
		}
		if old == nil {
			jsonErr(w, "tego dysku nie można wymienić", http.StatusBadRequest)
			return
		}
		var nd *freeDisk
		free := replFreeDisks(pools, blk)
		for i := range free {
			if free[i].Name == req.New {
				nd = &free[i]
			}
		}
		if nd == nil {
			jsonErr(w, "ten dysk nie jest wolny (należy do puli, jest zamontowany albo to dysk systemowy)", http.StatusBadRequest)
			return
		}
		if old.Size > 0 && nd.Size < old.Size {
			jsonErr(w, fmt.Sprintf("nowy dysk jest mniejszy (%s) niż wymieniany (%s)", plBytes(float64(nd.Size)), plBytes(float64(old.Size))), http.StatusBadRequest)
			return
		}
		if nd.HasData && !req.Overwrite {
			jsonErr(w, "nowy dysk zawiera dane ("+nd.Detail+") — zaznacz, że można je nadpisać", http.StatusBadRequest)
			return
		}
		args := []string{"replace"}
		if nd.HasData {
			args = append(args, "-f")
		}
		args = append(args, pool.Name, old.Name, nd.Path)
		if out, err := replRun("zpool", args...); err != nil {
			jsonErr(w, "zpool replace: "+lastLines(dockerCommandError(out, err), 3), http.StatusConflict)
			return
		}
		notifAddHistory("Wymiana dysku w puli "+pool.Name, "info", fmt.Sprintf("%s → %s (%s %s)", old.Label, nd.Name, nd.Model, nd.Serial), "nimbus", false)
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}

var isInstalledZpool = func() bool { return isInstalled("zpool") }

// anyInt64: liczba z JSON-a lsblk — nowsze wersje podają ją jako liczbę
// (float64 po dekodowaniu), starsze jako tekst.
func anyInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}
