package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Szyfrowane foldery: natywne szyfrowanie ZFS (aes-256-gcm, klucz z hasła).
// Po starcie serwera są zablokowane, dopóki ktoś nie poda hasła w panelu.

type encDataset struct {
	Name       string `json:"name"`
	Mountpoint string `json:"mountpoint"`
	Mounted    bool   `json:"mounted"`
	Encryption string `json:"encryption"`
	KeyStatus  string `json:"keystatus"` // available | unavailable | -
	Root       string `json:"encryptionroot"`
	KeyFormat  string `json:"keyformat"`
	KeyLoc     string `json:"keylocation"`
	Used       int64  `json:"used"`
	Avail      int64  `json:"avail"`
	Children   int    `json:"children,omitempty"`
}

var (
	encRun       = runCmd
	encRunInput  = runCmdInput
	encHave      = func() bool { return isInstalled("zfs") }
	encChattr    = func(path string, on bool) { encChattrDefault(path, on) }
	encNameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	encStartedAt = time.Now()
	encNotified  bool
	encHistory   = notifAddHistory
)

func encChattrDefault(path string, on bool) {
	if path == "" || !strings.HasPrefix(path, "/") {
		return
	}
	if ents, err := os.ReadDir(path); err != nil || len(ents) > 0 {
		return // tylko pusty katalog-punkt montowania
	}
	flag := "-i"
	if on {
		flag = "+i"
	}
	runCmd("chattr", flag, path)
}

func encList() ([]encDataset, error) {
	out, err := encRun("zfs", "list", "-H", "-p", "-t", "filesystem", "-o", "name,mountpoint,mounted,encryption,keystatus,encryptionroot,keyformat,keylocation,used,avail")
	if err != nil {
		return nil, errors.New(lastLines(dockerCommandError(out, err), 2))
	}
	var res []encDataset
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 10 {
			continue
		}
		used, _ := strconv.ParseInt(f[8], 10, 64)
		avail, _ := strconv.ParseInt(f[9], 10, 64)
		mp := f[1]
		if mp == "none" || mp == "-" || mp == "legacy" {
			mp = ""
		}
		res = append(res, encDataset{Name: f[0], Mountpoint: mp, Mounted: f[2] == "yes", Encryption: f[3], KeyStatus: f[4], Root: f[5], KeyFormat: f[6], KeyLoc: f[7], Used: used, Avail: avail})
	}
	return res, nil
}

func (d encDataset) encrypted() bool {
	return d.Encryption != "" && d.Encryption != "off" && d.Encryption != "-"
}
func (d encDataset) isRoot() bool { return d.encrypted() && d.Root == d.Name }
func (d encDataset) locked() bool { return d.isRoot() && d.KeyStatus == "unavailable" }

func encUnderOrSelf(name, root string) bool { return name == root || strings.HasPrefix(name, root+"/") }

// encPoolsWithoutFeature: pule, w których funkcja szyfrowania jest wyłączona.
func encPoolsWithoutFeature() map[string]bool {
	res := map[string]bool{}
	out, err := encRun("zpool", "get", "-H", "-o", "name,value", "feature@encryption")
	if err != nil {
		return res
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && f[1] == "disabled" {
			res[f[0]] = true
		}
	}
	return res
}

func encLockedRoots() []string {
	ds, err := encList()
	if err != nil {
		return nil
	}
	var res []string
	for _, d := range ds {
		if d.locked() {
			res = append(res, d.Name)
		}
	}
	return res
}

// encryptionTick: kilka minut po starcie przypomnij, że foldery czekają na hasło.
func encryptionTick() {
	if encNotified || time.Since(encStartedAt) < 3*time.Minute {
		return
	}
	encNotified = true
	if !encHave() {
		return
	}
	if locked := encLockedRoots(); len(locked) > 0 {
		dataProtectNotify("Szyfrowane foldery czekają na odblokowanie",
			"Po starcie serwera zablokowane: "+strings.Join(locked, ", ")+". Odblokuj je w panelu: Magazyn → Szyfrowane foldery.", "warn")
	}
}

func encFind(ds []encDataset, name string) *encDataset {
	for i := range ds {
		if ds[i].Name == name {
			return &ds[i]
		}
	}
	return nil
}

func encPassCheck(p string) error {
	if len(p) < 8 {
		return errors.New("hasło musi mieć co najmniej 8 znaków")
	}
	if len(p) > 512 || strings.ContainsAny(p, "\r\n\x00") {
		return errors.New("hasło jest za długie albo zawiera niedozwolone znaki")
	}
	return nil
}

// encMountTree montuje zbiór i jego podzbiory z tym samym kluczem.
func encMountTree(ds []encDataset, root string) []string {
	var failed []string
	for _, d := range ds { // zfs list zwraca rodziców przed dziećmi
		if !encUnderOrSelf(d.Name, root) || d.Root != root || d.Mounted || d.Mountpoint == "" {
			continue
		}
		if canmount, _ := encRun("zfs", "get", "-H", "-o", "value", "canmount", d.Name); strings.TrimSpace(canmount) != "on" && canmount != "" {
			continue
		}
		if out, err := encRun("zfs", "mount", d.Name); err != nil && !strings.Contains(out, "already mounted") {
			failed = append(failed, d.Name+": "+lastLines(out, 1))
		}
	}
	return failed
}

// POST /api/encryption/{create|unlock|lock|change}, GET /api/encryption
func (s *Server) handleEncryption(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/encryption"), "/")
	if action == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !encHave() {
			jsonOK(w, map[string]any{"zfs": false, "folders": []any{}, "parents": []any{}})
			return
		}
		ds, err := encList()
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		noFeat := encPoolsWithoutFeature()
		type parent struct {
			Name       string `json:"name"`
			Mountpoint string `json:"mountpoint"`
			Avail      int64  `json:"avail"`
			NoFeature  bool   `json:"no_feature,omitempty"`
		}
		folders, parents := []encDataset{}, []parent{}
		for _, d := range ds {
			switch {
			case d.isRoot():
				for _, c := range ds {
					if c.Name != d.Name && encUnderOrSelf(c.Name, d.Name) {
						d.Children++
					}
				}
				folders = append(folders, d)
			case !d.encrypted() && d.Mountpoint != "" && d.Name != "" && !strings.Contains(d.Name, "docker"):
				pool, _, _ := strings.Cut(d.Name, "/")
				parents = append(parents, parent{d.Name, d.Mountpoint, d.Avail, noFeat[pool]})
			}
		}
		sort.SliceStable(folders, func(a, b int) bool { return folders[a].Name < folders[b].Name })
		jsonOK(w, map[string]any{"zfs": true, "folders": folders, "parents": parents})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dataset    string `json:"dataset"`
		Parent     string `json:"parent"`
		Name       string `json:"name"`
		Passphrase string `json:"passphrase"`
		Force      bool   `json:"force"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req) != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
		return
	}
	ds, err := encList()
	if err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if action == "create" {
		p := encFind(ds, req.Parent)
		req.Name = strings.TrimSpace(req.Name)
		switch {
		case p == nil:
			jsonErr(w, "wybierz, gdzie utworzyć folder", http.StatusBadRequest)
			return
		case p.encrypted():
			jsonErr(w, "ten zbiór jest już zaszyfrowany — wybierz niezaszyfrowany", http.StatusBadRequest)
			return
		case !encNameRe.MatchString(req.Name):
			jsonErr(w, "nazwa: litery, cyfry, kropka, myślnik, podkreślenie (bez spacji i polskich znaków)", http.StatusBadRequest)
			return
		case encFind(ds, req.Parent+"/"+req.Name) != nil:
			jsonErr(w, "taki zbiór już istnieje", http.StatusConflict)
			return
		}
		if pool, _, _ := strings.Cut(req.Parent, "/"); encPoolsWithoutFeature()[pool] {
			jsonErr(w, "pula "+pool+" ma wyłączoną funkcję szyfrowania — włącz ją: zpool set feature@encryption=enabled "+pool, http.StatusBadRequest)
			return
		}
		if err := encPassCheck(req.Passphrase); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		full := req.Parent + "/" + req.Name
		if out, err := encRunInput(req.Passphrase, "zfs", "create", "-o", "encryption=aes-256-gcm", "-o", "keyformat=passphrase", "-o", "keylocation=prompt", full); err != nil {
			jsonErr(w, "nie udało się utworzyć: "+lastLines(dockerCommandError(out, err), 2), http.StatusInternalServerError)
			return
		}
		// pusty katalog pod spodem: nie da się do niego nic zapisać, gdy folder jest zablokowany
		mp, _ := encRun("zfs", "get", "-H", "-o", "value", "mountpoint", full)
		mp = strings.TrimSpace(mp)
		if strings.HasPrefix(mp, "/") {
			if _, err := encRun("zfs", "unmount", full); err == nil {
				encChattr(mp, true)
				encRun("zfs", "mount", full)
			}
		}
		encHistory("encryption", "info", "Utworzono szyfrowany folder "+full, "", true)
		jsonOK(w, map[string]any{"status": "ok", "dataset": full, "mountpoint": mp})
		return
	}
	d := encFind(ds, req.Dataset)
	if d == nil || !d.isRoot() {
		jsonErr(w, "to nie jest szyfrowany folder", http.StatusBadRequest)
		return
	}
	switch action {
	case "unlock":
		if d.KeyFormat != "passphrase" || d.KeyLoc != "prompt" {
			jsonErr(w, "ten folder używa klucza z pliku, a nie hasła — panel go nie odblokuje", http.StatusBadRequest)
			return
		}
		if d.KeyStatus != "available" {
			if req.Passphrase == "" {
				jsonErr(w, "podaj hasło", http.StatusBadRequest)
				return
			}
			out, err := encRunInput(req.Passphrase, "zfs", "load-key", d.Name)
			if err != nil && !strings.Contains(out, "already loaded") {
				if strings.Contains(out, "Incorrect key") || strings.Contains(out, "incorrect") {
					time.Sleep(time.Second)
					jsonErr(w, "nieprawidłowe hasło", http.StatusForbidden)
					return
				}
				jsonErr(w, "nie udało się odblokować: "+lastLines(dockerCommandError(out, err), 2), http.StatusInternalServerError)
				return
			}
		}
		failed := encMountTree(ds, d.Name)
		if isInstalled("exportfs") {
			encRun("exportfs", "-ra")
		}
		encHistory("encryption", "info", "Odblokowano szyfrowany folder "+d.Name, "", true)
		if len(failed) > 0 {
			jsonOK(w, map[string]any{"status": "partial", "warning": "odblokowano, ale nie zamontowano: " + strings.Join(failed, "; ")})
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	case "lock":
		if d.KeyStatus != "available" {
			jsonOK(w, map[string]string{"status": "ok"})
			return
		}
		var mounted []encDataset
		for _, c := range ds {
			if encUnderOrSelf(c.Name, d.Name) && c.Mounted {
				mounted = append(mounted, c)
			}
		}
		for i := len(mounted) - 1; i >= 0; i-- {
			args := []string{"unmount"}
			if req.Force {
				args = append(args, "-f")
			}
			if out, err := encRun("zfs", append(args, mounted[i].Name)...); err != nil {
				if strings.Contains(out, "busy") {
					jsonOK(w, map[string]any{"status": "busy", "error": "Folder " + mounted[i].Mountpoint + " jest w użyciu (otwarte pliki, udział SMB, kontener Docker albo terminal w tym katalogu)."})
					return
				}
				jsonErr(w, "nie udało się odmontować: "+lastLines(dockerCommandError(out, err), 2), http.StatusInternalServerError)
				return
			}
		}
		encChattr(d.Mountpoint, true)
		if out, err := encRun("zfs", "unload-key", "-r", d.Name); err != nil {
			jsonErr(w, "odmontowano, ale nie udało się zablokować: "+lastLines(dockerCommandError(out, err), 2), http.StatusInternalServerError)
			return
		}
		encHistory("encryption", "info", "Zablokowano szyfrowany folder "+d.Name, "", true)
		jsonOK(w, map[string]string{"status": "ok"})
	case "change":
		if d.KeyStatus != "available" {
			jsonErr(w, "najpierw odblokuj folder", http.StatusBadRequest)
			return
		}
		if d.KeyFormat != "passphrase" || d.KeyLoc != "prompt" {
			jsonErr(w, "ten folder używa klucza z pliku — panel nie zmienia takiego klucza", http.StatusBadRequest)
			return
		}
		if err := encPassCheck(req.Passphrase); err != nil {
			jsonErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		if out, err := encRunInput(req.Passphrase, "zfs", "change-key", "-o", "keyformat=passphrase", "-o", "keylocation=prompt", d.Name); err != nil {
			jsonErr(w, "nie udało się zmienić hasła: "+lastLines(dockerCommandError(out, err), 2), http.StatusInternalServerError)
			return
		}
		encHistory("encryption", "info", "Zmieniono hasło szyfrowanego folderu "+d.Name, "", true)
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}
