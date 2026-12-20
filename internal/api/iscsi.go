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
	"sync"
	"time"
	"unicode/utf8"
)

// iSCSI target (LIO + targetcli-fb). Stan czytamy z zapisanej konfiguracji
// targetcli (saveconfig.json), zmiany robimy poleceniami targetcli i od razu
// zapisujemy (saveconfig), żeby przetrwały restart. Jeden dysk iSCSI = jeden
// target (IQN) z jednym LUN-em, listą dozwolonych inicjatorów i opcjonalnym CHAP.

type ISCSIDisk struct {
	Name       string   `json:"name"`
	IQN        string   `json:"iqn"`
	Backend    string   `json:"backend"` // block | fileio
	Device     string   `json:"device"`  // /dev/zvol/... lub ścieżka pliku
	SizeBytes  int64    `json:"size_bytes"`
	Initiators []string `json:"initiators"`
	CHAPUser   string   `json:"chap_user"`
	CHAP       bool     `json:"chap"`
}

type ISCSICreate struct {
	Name       string   `json:"name"`
	Source     string   `json:"source"` // zvol | block | file
	Pool       string   `json:"pool"`   // dla zvol
	SizeGB     int      `json:"size_gb"`
	Device     string   `json:"device"` // dla block
	File       string   `json:"file"`   // dla file
	Initiators []string `json:"initiators"`
	CHAPUser   string   `json:"chap_user"`
	CHAPPass   string   `json:"chap_password"`
}

var (
	iscsiSaveConfig = "/etc/rtslib-fb-target/saveconfig.json"
	iscsiRun        = runCmd
	iscsiMu         sync.Mutex
	iscsiNow        = time.Now

	iscsiNameRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	iscsiIQNRE       = regexp.MustCompile(`^(iqn\.[0-9]{4}-[0-9]{2}\.[a-z0-9][a-z0-9.-]*(:[A-Za-z0-9._:-]+)?|eui\.[0-9A-Fa-f]{16}|naa\.[0-9A-Fa-f]{16,32})$`)
	iscsiCHAPUserRE  = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	iscsiPoolRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,200}$`)
	// Tylko zvole, woluminy LVM/device-mapper i RAID md — nigdy cały surowy dysk.
	iscsiBlockDevRE  = regexp.MustCompile(`^/dev/(zvol/[A-Za-z0-9_.:/-]+|mapper/[A-Za-z0-9_.+-]+|[A-Za-z0-9_.+-]+/[A-Za-z0-9_.+-]+|md[0-9]+)$`)
	// targetcli skleja argumenty w jedną linię poleceń — bez spacji i znaków specjalnych.
	iscsiFileRE      = regexp.MustCompile(`^/[A-Za-z0-9_.+/-]+\.(img|raw)$`)
	iscsiPassCharsRE = regexp.MustCompile(`^[A-Za-z0-9._@+-]+$`)
	iscsiHostCleanRE = regexp.MustCompile(`[^a-z0-9.-]+`)
	iscsiRedactRE    = regexp.MustCompile(`password=\S+`)
	iscsiRawDiskRE   = regexp.MustCompile(`^/dev/(sd[a-z]+|nvme|vd[a-z]+|hd[a-z]+|xvd|disk/)`)
)

// iscsiBaseIQN: iqn.RRRR-MM.nimbus.<host> — stały prefiks targetów tego serwera.
func iscsiBaseIQN(host string) string {
	h := strings.ToLower(host)
	h = iscsiHostCleanRE.ReplaceAllString(h, "-")
	h = strings.Trim(h, ".-")
	if h == "" { h = "nas" }
	return "iqn." + iscsiNow().Format("2006-01") + ".nimbus." + h
}

// ── Odczyt stanu z saveconfig.json ───────────────────────────────────────────

type lioSave struct {
	StorageObjects []struct {
		Name   string `json:"name"`
		Plugin string `json:"plugin"`
		Dev    string `json:"dev"`
		Size   int64  `json:"size"`
	} `json:"storage_objects"`
	Targets []struct {
		WWN  string `json:"wwn"`
		TPGs []struct {
			Attributes map[string]any `json:"attributes"`
			LUNs       []struct {
				StorageObject string `json:"storage_object"`
			} `json:"luns"`
			NodeACLs []struct {
				NodeWWN    string `json:"node_wwn"`
				CHAPUserID string `json:"chap_userid"`
			} `json:"node_acls"`
		} `json:"tpgs"`
	} `json:"targets"`
}

func readISCSIDisks() ([]ISCSIDisk, error) {
	disks := []ISCSIDisk{}
	b, err := os.ReadFile(iscsiConfigPath())
	if err != nil {
		if os.IsNotExist(err) { return disks, nil }
		return nil, err
	}
	var cfg lioSave
	if err := json.Unmarshal(b, &cfg); err != nil { return nil, fmt.Errorf("nieczytelny %s: %v", iscsiConfigPath(), err) }
	type so struct {
		plugin, dev string
		size        int64
	}
	objs := map[string]so{}
	for _, o := range cfg.StorageObjects {
		objs["/backstores/"+o.Plugin+"/"+o.Name] = so{o.Plugin, o.Dev, o.Size}
	}
	for _, t := range cfg.Targets {
		d := ISCSIDisk{IQN: t.WWN, Initiators: []string{}}
		if i := strings.LastIndex(t.WWN, ":"); i >= 0 { d.Name = t.WWN[i+1:] } else { d.Name = t.WWN }
		for _, tpg := range t.TPGs {
			if v, ok := tpg.Attributes["authentication"]; ok && fmt.Sprint(v) == "1" { d.CHAP = true }
			for _, l := range tpg.LUNs {
				if o, ok := objs[l.StorageObject]; ok && d.Device == "" {
					d.Backend, d.Device, d.SizeBytes = o.plugin, o.dev, o.size
				}
			}
			for _, a := range tpg.NodeACLs {
				d.Initiators = append(d.Initiators, a.NodeWWN)
				if a.CHAPUserID != "" { d.CHAPUser = a.CHAPUserID; d.CHAP = true }
			}
		}
		disks = append(disks, d)
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].Name < disks[j].Name })
	return disks, nil
}

// ── Walidacja i plan poleceń ─────────────────────────────────────────────────

func validateISCSICreate(req ISCSICreate, existing []ISCSIDisk) (ISCSICreate, error) {
	req.Name = strings.ToLower(strings.TrimSpace(req.Name))
	if !iscsiNameRE.MatchString(req.Name) {
		return req, fmt.Errorf("nazwa: małe litery, cyfry, - i _, do 32 znaków")
	}
	for _, d := range existing {
		if d.Name == req.Name { return req, fmt.Errorf("dysk iSCSI %s już istnieje", req.Name) }
	}
	switch req.Source {
	case "zvol":
		req.Pool = strings.Trim(strings.TrimSpace(req.Pool), "/")
		if !iscsiPoolRE.MatchString(req.Pool) || strings.Contains(req.Pool, "..") { return req, fmt.Errorf("wybierz pulę ZFS") }
		if req.SizeGB < 1 || req.SizeGB > 1<<20 { return req, fmt.Errorf("rozmiar: od 1 GB") }
	case "block":
		req.Device = strings.TrimSpace(req.Device)
		if !iscsiBlockDevRE.MatchString(req.Device) || iscsiRawDiskRE.MatchString(req.Device) || strings.Contains(req.Device, "..") {
			return req, fmt.Errorf("wybierz zvol lub wolumin LVM z listy")
		}
		for _, d := range existing {
			if d.Device == req.Device { return req, fmt.Errorf("urządzenie %s jest już udostępnione jako %s", req.Device, d.Name) }
		}
	case "file":
		req.File = filepath.ToSlash(filepath.Clean(strings.TrimSpace(req.File)))
		if !iscsiFileRE.MatchString(req.File) || strings.Contains(req.File, "..") {
			return req, fmt.Errorf("plik obrazu: bezwzględna ścieżka z rozszerzeniem .img, np. /mnt/tank/iscsi/dysk.img")
		}
		if req.SizeGB < 1 || req.SizeGB > 1<<20 { return req, fmt.Errorf("rozmiar: od 1 GB") }
		if _, err := os.Stat(req.File); err == nil { return req, fmt.Errorf("plik %s już istnieje — wybierz inną nazwę", req.File) }
	default:
		return req, fmt.Errorf("wybierz źródło: nowy zvol, istniejące urządzenie lub plik obrazu")
	}
	seen := map[string]bool{}
	inits := []string{}
	for _, i := range req.Initiators {
		i = strings.TrimSpace(i)
		if i == "" || seen[strings.ToLower(i)] { continue }
		if !iscsiIQNRE.MatchString(i) { return req, fmt.Errorf("nieprawidłowy IQN inicjatora: %s (np. iqn.1991-05.com.microsoft:komputer)", i) }
		seen[strings.ToLower(i)] = true
		inits = append(inits, i)
	}
	if len(inits) == 0 { return req, fmt.Errorf("dodaj co najmniej jeden IQN inicjatora — tylko te komputery zobaczą dysk") }
	req.Initiators = inits
	req.CHAPUser = strings.TrimSpace(req.CHAPUser)
	if req.CHAPUser != "" || req.CHAPPass != "" {
		if !iscsiCHAPUserRE.MatchString(req.CHAPUser) { return req, fmt.Errorf("nieprawidłowa nazwa użytkownika CHAP") }
		n := utf8.RuneCountInString(req.CHAPPass)
		if n < 12 || n > 16 || !iscsiPassCharsRE.MatchString(req.CHAPPass) {
			return req, fmt.Errorf("hasło CHAP: 12–16 znaków (wymóg Windows) — litery, cyfry oraz . _ @ + -")
		}
	}
	return req, nil
}

// iscsiCreatePlan zwraca polecenia targetcli (bez wykonania) i polecenia
// cofające, wykonywane w odwrotnej kolejności przy błędzie.
func iscsiCreatePlan(req ISCSICreate, iqn string) (steps [][]string, undo [][]string, dev string) {
	backend := "block"
	switch req.Source {
	case "zvol":
		ds := req.Pool + "/iscsi-" + req.Name
		dev = "/dev/zvol/" + ds
		steps = append(steps, []string{"zfs", "create", "-s", "-V", strconv.Itoa(req.SizeGB) + "G", ds})
		undo = append(undo, []string{"zfs", "destroy", ds})
		steps = append(steps, []string{"udevadm", "settle"})
		undo = append(undo, nil)
		steps = append(steps, []string{"targetcli", "/backstores/block", "create", "name=" + req.Name, "dev=" + dev})
	case "block":
		dev = req.Device
		steps = append(steps, []string{"targetcli", "/backstores/block", "create", "name=" + req.Name, "dev=" + dev})
	case "file":
		backend, dev = "fileio", req.File
		steps = append(steps, []string{"targetcli", "/backstores/fileio", "create", "name=" + req.Name, "file_or_dev=" + dev, "size=" + strconv.Itoa(req.SizeGB) + "G", "sparse=true"})
	}
	undo = append(undo, []string{"targetcli", "/backstores/" + backend, "delete", req.Name})
	tpg := "/iscsi/" + iqn + "/tpg1"
	steps = append(steps, []string{"targetcli", "/iscsi", "create", iqn})
	undo = append(undo, []string{"targetcli", "/iscsi", "delete", iqn})
	steps = append(steps, []string{"targetcli", tpg + "/luns", "create", "/backstores/" + backend + "/" + req.Name})
	undo = append(undo, nil)
	chap := req.CHAPUser != ""
	steps = append(steps, []string{"targetcli", tpg, "set", "attribute", "authentication=" + map[bool]string{true: "1", false: "0"}[chap], "generate_node_acls=0", "demo_mode_write_protect=1"})
	undo = append(undo, nil)
	for _, i := range req.Initiators {
		steps = append(steps, []string{"targetcli", tpg + "/acls", "create", i})
		undo = append(undo, nil)
		if chap {
			steps = append(steps, []string{"targetcli", tpg + "/acls/" + i, "set", "auth", "userid=" + req.CHAPUser, "password=" + req.CHAPPass})
			undo = append(undo, nil)
		}
	}
	steps = append(steps, []string{"targetcli", "saveconfig"})
	undo = append(undo, nil)
	return steps, undo, dev
}

func iscsiExec(steps, undo [][]string) error {
	for i, st := range steps {
		if out, err := iscsiRun(st[0], st[1:]...); err != nil {
			for j := i - 1; j >= 0; j-- {
				if undo[j] != nil { iscsiRun(undo[j][0], undo[j][1:]...) }
			}
			return fmt.Errorf("%s: %s", iscsiStepLabel(st), dockerCommandError(redactCHAP(out), err))
		}
	}
	return nil
}

func iscsiStepLabel(st []string) string {
	if st[0] == "zfs" { return "tworzenie zvol" }
	if len(st) > 2 { return "targetcli " + st[1] + " " + st[2] }
	return strings.Join(st, " ")
}

func redactCHAP(s string) string {
	return iscsiRedactRE.ReplaceAllString(s, "password=••••")
}

// iscsiConfigPath: Debian/Ubuntu trzymają zapis w /etc/rtslib-fb-target, RHEL w /etc/target.
func iscsiConfigPath() string {
	if _, err := os.Stat(iscsiSaveConfig); err == nil || iscsiSaveConfig != "/etc/rtslib-fb-target/saveconfig.json" { return iscsiSaveConfig }
	if _, err := os.Stat("/etc/target/saveconfig.json"); err == nil { return "/etc/target/saveconfig.json" }
	return iscsiSaveConfig
}

func iscsiServiceName() string {
	for _, n := range []string{"rtslib-fb-targetctl", "target"} {
		if _, err := os.Stat("/lib/systemd/system/" + n + ".service"); err == nil { return n }
		if _, err := os.Stat("/usr/lib/systemd/system/" + n + ".service"); err == nil { return n }
	}
	return "rtslib-fb-targetctl"
}

// ── Urządzenia do wyboru ─────────────────────────────────────────────────────

type iscsiDevice struct {
	Path      string `json:"path"`
	Label     string `json:"label"`
	SizeBytes int64  `json:"size_bytes"`
	Kind      string `json:"kind"` // zvol | lvm
}

func parseZvols(out string) []iscsiDevice {
	devs := []iscsiDevice{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 2 || f[0] == "" { continue }
		size, _ := strconv.ParseInt(f[1], 10, 64)
		devs = append(devs, iscsiDevice{Path: "/dev/zvol/" + f[0], Label: f[0], SizeBytes: size, Kind: "zvol"})
	}
	return devs
}

func parseLVs(out string) []iscsiDevice {
	devs := []iscsiDevice{}
	var rep struct {
		Report []struct {
			LV []struct {
				Name string `json:"lv_name"`
				VG   string `json:"vg_name"`
				Size string `json:"lv_size"`
			} `json:"lv"`
		} `json:"report"`
	}
	if json.Unmarshal([]byte(out), &rep) != nil { return devs }
	for _, r := range rep.Report {
		for _, lv := range r.LV {
			size, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(lv.Size), "B"), 10, 64)
			devs = append(devs, iscsiDevice{Path: "/dev/" + lv.VG + "/" + lv.Name, Label: lv.VG + "/" + lv.Name, SizeBytes: size, Kind: "lvm"})
		}
	}
	return devs
}

// ── Handlery ─────────────────────────────────────────────────────────────────

// GET /api/iscsi/status
func (s *Server) handleISCSIStatus(w http.ResponseWriter, r *http.Request) {
	disks, _ := readISCSIDisks()
	svc := iscsiServiceName()
	jsonOK(w, map[string]any{
		"active": serviceActive(svc), "enabled": serviceEnabled(svc), "service": svc,
		"installed": isInstalled("targetcli"), "disks": len(disks), "port": 3260,
	})
}

// POST /api/iscsi/toggle {enable}
func (s *Server) handleISCSIToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct{ Enable bool `json:"enable"` }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
	}
	if !isInstalled("targetcli") { jsonErr(w, "targetcli nie jest zainstalowany (apt install targetcli-fb)", http.StatusConflict); return }
	action := "disable"
	if req.Enable { action = "enable" }
	if out, err := iscsiRun("systemctl", action, "--now", iscsiServiceName()); err != nil {
		jsonErr(w, "iSCSI: "+dockerCommandError(out, err), http.StatusInternalServerError); return
	}
	jsonOK(w, map[string]string{"status": "ok"})
}

// GET /api/iscsi/devices — zvole, woluminy LVM i pule ZFS do wyboru.
func (s *Server) handleISCSIDevices(w http.ResponseWriter, r *http.Request) {
	devs := []iscsiDevice{}
	if out, err := iscsiRun("zfs", "list", "-H", "-p", "-t", "volume", "-o", "name,volsize"); err == nil { devs = append(devs, parseZvols(out)...) }
	if out, err := iscsiRun("lvs", "--reportformat", "json", "--units", "b", "--nosuffix", "-o", "lv_name,vg_name,lv_size"); err == nil { devs = append(devs, parseLVs(out)...) }
	pools := []string{}
	if out, err := iscsiRun("zpool", "list", "-H", "-o", "name"); err == nil {
		for _, p := range strings.Fields(out) { pools = append(pools, p) }
	}
	disks, _ := readISCSIDisks()
	used := map[string]string{}
	for _, d := range disks { used[d.Device] = d.Name }
	out := []map[string]any{}
	for _, d := range devs {
		out = append(out, map[string]any{"path": d.Path, "label": d.Label, "size_bytes": d.SizeBytes, "kind": d.Kind, "used_by": used[d.Path]})
	}
	jsonOK(w, map[string]any{"devices": out, "pools": pools})
}

// GET/POST /api/iscsi/disks
func (s *Server) handleISCSIDisks(w http.ResponseWriter, r *http.Request) {
	iscsiMu.Lock()
	defer iscsiMu.Unlock()
	switch r.Method {
	case http.MethodGet:
		disks, err := readISCSIDisks()
		if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		host, _ := os.Hostname()
		jsonOK(w, map[string]any{"disks": disks, "base_iqn": iscsiBaseIQN(host)})
	case http.MethodPost:
		if !isInstalled("targetcli") { jsonErr(w, "targetcli nie jest zainstalowany (apt install targetcli-fb)", http.StatusConflict); return }
		var req ISCSICreate
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		existing, err := readISCSIDisks()
		if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		req, err = validateISCSICreate(req, existing)
		if err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		if req.Source == "file" {
			if err := os.MkdirAll(filepath.Dir(req.File), 0750); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		}
		host, _ := os.Hostname()
		iqn := iscsiBaseIQN(host) + ":" + req.Name
		steps, undo, dev := iscsiCreatePlan(req, iqn)
		if err := iscsiExec(steps, undo); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status": "ok", "iqn": iqn, "device": dev})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// DELETE /api/iscsi/disks/<nazwa> — usuwa udostępnienie; dane (zvol, plik) zostają.
func (s *Server) handleISCSIDiskItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	iscsiMu.Lock()
	defer iscsiMu.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/api/iscsi/disks/")
	if !iscsiNameRE.MatchString(name) { jsonErr(w, "nieprawidłowa nazwa", http.StatusBadRequest); return }
	disks, err := readISCSIDisks()
	if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
	var d *ISCSIDisk
	for i := range disks {
		if disks[i].Name == name { d = &disks[i] }
	}
	if d == nil { jsonErr(w, "nie ma takiego dysku iSCSI", http.StatusNotFound); return }
	steps := [][]string{{"targetcli", "/iscsi", "delete", d.IQN}}
	if d.Backend == "block" || d.Backend == "fileio" {
		steps = append(steps, []string{"targetcli", "/backstores/" + d.Backend, "delete", d.Name})
	}
	steps = append(steps, []string{"targetcli", "saveconfig"})
	for _, st := range steps {
		if out, err := iscsiRun(st[0], st[1:]...); err != nil {
			jsonErr(w, iscsiStepLabel(st)+": "+dockerCommandError(out, err), http.StatusInternalServerError); return
		}
	}
	jsonOK(w, map[string]any{"status": "ok", "kept": d.Device})
}
