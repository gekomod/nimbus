package api

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const zstDegraded = `  pool: tank
 state: DEGRADED
status: One or more devices could not be used because the label is missing or
	invalid.  Sufficient replicas exist for the pool to continue
	functioning in a degraded state.
action: Replace the device using 'zpool replace'.
   see: https://openzfs.github.io/openzfs-docs/msg/ZFS-8000-4J
  scan: scrub repaired 0B in 03:12:44 with 0 errors on Sun Dec 13 03:36:45 2026
config:

	NAME                                   STATE     READ WRITE CKSUM
	tank                                   DEGRADED     0     0     0
	  raidz1-0                             DEGRADED     0     0     0
	    /dev/disk/by-id/ata-WDC_A-part1    ONLINE       0     0     0
	    9182736455463728190                UNAVAIL      0     0     0  was /dev/disk/by-id/ata-WDC_B-part1
	    /dev/disk/by-id/ata-WDC_C-part1    ONLINE       3     0    12
	logs
	  /dev/nvme0n1p2                       ONLINE       0     0     0
	cache
	  /dev/nvme0n1p3                       ONLINE       0     0     0
	spares
	  /dev/disk/by-id/ata-WDC_S-part1      AVAIL

errors: No known data errors
`

const zstResilver = `  pool: tank
 state: DEGRADED
status: One or more devices is currently being resilvered.  The pool will
	continue to function, possibly in a degraded state.
action: Wait for the resilver to complete.
  scan: resilver in progress since Sun Dec 20 18:00:01 2026
	1.20T scanned at 1.10G/s, 600G issued at 550M/s, 2.40T total
	150G resilvered, 25.00% done, 00:57:12 to go
config:

	NAME                                   STATE     READ WRITE CKSUM
	tank                                   DEGRADED     0     0     0
	  raidz1-0                             DEGRADED     0     0     0
	    /dev/disk/by-id/ata-WDC_A-part1    ONLINE       0     0     0
	    replacing-1                        DEGRADED     0     0     0
	      9182736455463728190              UNAVAIL      0     0     0  was /dev/disk/by-id/ata-WDC_B-part1
	      /dev/disk/by-id/ata-WDC_NEW      ONLINE       0     0     0  (resilvering)
	    /dev/disk/by-id/ata-WDC_C-part1    ONLINE       0     0     0

errors: No known data errors
`

const zstSingle = `  pool: usb
 state: ONLINE
config:

	NAME           STATE     READ WRITE CKSUM
	usb            ONLINE       0     0     0
	  /dev/sdg1    ONLINE       0     0     0

errors: No known data errors
`

func TestParseZpoolStatusTree(t *testing.T) {
	p := parseZpoolStatus(zstDegraded)
	if p.Name != "tank" || p.State != "DEGRADED" || !strings.Contains(p.Status, "Sufficient replicas exist") || p.Errors != "No known data errors" || p.Resilver {
		t.Fatalf("nagłówek: %+v", p)
	}
	got := map[string]poolDevice{}
	for _, d := range p.Devices {
		got[d.Name] = d
	}
	if got["tank"].Kind != "pool" || got["raidz1-0"].Kind != "group" || got["logs"].Kind != "section" {
		t.Fatalf("rodzaje: %+v", p.Devices)
	}
	b := got["9182736455463728190"]
	if b.Kind != "disk" || b.State != "UNAVAIL" || b.Note != "was /dev/disk/by-id/ata-WDC_B-part1" || !b.Replace || b.NoRedund {
		t.Fatalf("brakujący dysk: %+v", b)
	}
	if c := got["/dev/disk/by-id/ata-WDC_C-part1"]; c.Read != "3" || c.Cksum != "12" || !c.Replace {
		t.Fatalf("liczniki: %+v", c)
	}
	if got["/dev/nvme0n1p3"].Replace || got["/dev/disk/by-id/ata-WDC_S-part1"].Replace || !got["/dev/nvme0n1p2"].Replace {
		t.Fatal("cache/spare nie do wymiany, log tak")
	}

	r := parseZpoolStatus(zstResilver)
	if !r.Resilver || r.Progress != 25 || r.ETA != "00:57:12" || !r.Replacing {
		t.Fatalf("resilver: %+v", r)
	}
	for _, d := range r.Devices {
		if d.Replace {
			t.Fatalf("w trakcie odbudowy nic nie jest do wymiany: %s", d.Name)
		}
	}
	s := parseZpoolStatus(zstSingle)
	if d := s.Devices[1]; d.Name != "/dev/sdg1" || !d.NoRedund || !d.Replace {
		t.Fatalf("pula jednodyskowa: %+v", s.Devices)
	}
}

func replTestEnv(t *testing.T, status string) *[]string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"ata-WDC_A", "ata-WDC_A-part1", "ata-WDC_C", "ata-WDC_C-part1", "ata-NEW_F", "wwn-0x5000f", "ata-OLD_POOL_H", "ata-SMALL_J"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	oldRun, oldEval, oldDir, oldZ := replRun, replEval, replByIDDir, isInstalledZpool
	t.Cleanup(func() { replRun, replEval, replByIDDir, isInstalledZpool = oldRun, oldEval, oldDir, oldZ })
	replByIDDir = dir
	isInstalledZpool = func() bool { return true }
	links := map[string]string{"ata-WDC_A": "sda", "ata-WDC_A-part1": "sda1", "ata-WDC_C": "sdc", "ata-WDC_C-part1": "sdc1", "ata-NEW_F": "sdf", "wwn-0x5000f": "sdf", "ata-OLD_POOL_H": "sdh", "ata-SMALL_J": "sdj"}
	replEval = func(p string) (string, error) {
		if l, ok := links[filepath.Base(p)]; ok {
			return "/dev/" + l, nil
		}
		if strings.HasPrefix(p, "/dev/") && !strings.Contains(p, "by-id") {
			return p, nil
		}
		return "", errors.New("brak")
	}
	var calls []string
	replRun = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch {
		case name == "zpool" && args[0] == "list":
			return "tank\n", nil
		case name == "zpool" && args[0] == "status":
			return status, nil
		case name == "lsblk":
			return `{"blockdevices":[
 {"name":"sda","path":"/dev/sda","type":"disk","size":4000787030016,"model":"WDC A","serial":"A1","children":[{"name":"sda1","path":"/dev/sda1","pkname":"sda","type":"part","size":4000000000000,"fstype":"zfs_member"}]},
 {"name":"sdc","path":"/dev/sdc","type":"disk","size":4000787030016,"model":"WDC C","serial":"C1","children":[{"name":"sdc1","path":"/dev/sdc1","pkname":"sdc","type":"part","size":4000000000000,"fstype":"zfs_member"}]},
 {"name":"sde","path":"/dev/sde","type":"disk","size":240057409536,"model":"SSD system","children":[{"name":"sde1","pkname":"sde","type":"part","size":1000,"fstype":"vfat","mountpoint":"/boot/efi"},{"name":"sde2","pkname":"sde","type":"part","size":2000,"fstype":"ext4","mountpoint":"/"}]},
 {"name":"sdf","path":"/dev/sdf","type":"disk","size":8001563222016,"model":"NEW F","serial":"F1"},
 {"name":"sdh","path":"/dev/sdh","type":"disk","size":4000787030016,"model":"OLD","serial":"H1","fstype":"zfs_member"},
 {"name":"sdi","path":"/dev/sdi","type":"disk","size":4000787030016,"model":"LVM","serial":"I1","children":[{"name":"sdi1","pkname":"sdi","type":"part","size":4000,"fstype":"LVM2_member","children":[{"name":"vg-data","pkname":"sdi1","type":"lvm","size":4000}]}]},
 {"name":"sdj","path":"/dev/sdj","type":"disk","size":2000398934016,"model":"SMALL","serial":"J1"},
 {"name":"zram0","type":"disk","size":1000,"mountpoint":"[SWAP]","fstype":"swap"}]}`, nil
		case name == "zpool" && args[0] == "replace":
			return "", nil
		}
		return "", nil
	}
	return &calls
}

func TestPoolDisksFreeAndReplace(t *testing.T) {
	calls := replTestEnv(t, zstDegraded)
	pools, blk, err := replPools()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range pools[0].Devices {
		if d.Name == "/dev/disk/by-id/ata-WDC_C-part1" && (d.Disk != "sdc" || d.Serial != "C1" || d.Label != "ata-WDC_C") {
			t.Fatalf("mapowanie: %+v", d)
		}
		if d.Name == "9182736455463728190" && (d.Label != "ata-WDC_B" || d.Size != 4000787030016 || !d.SizeGuess) {
			t.Fatalf("etykieta brakującego: %+v", d)
		}
	}
	free := replFreeDisks(pools, blk)
	var names []string
	for _, f := range free {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "sdf,sdh,sdj" {
		t.Fatalf("wolne: %v", names)
	}
	if free[0].Path != replByIDDir+"/ata-NEW_F" || free[0].HasData || !free[1].HasData || free[1].Detail != "ślady innej puli ZFS" {
		t.Fatalf("szczegóły: %+v", free)
	}

	post := func(body string) (int, string) {
		w := httptest.NewRecorder()
		(&Server{}).handlePoolDisks(w, httptest.NewRequest("POST", "/api/pool-disks/replace", bytes.NewReader([]byte(body))))
		return w.Code, w.Body.String()
	}
	old := `"pool":"tank","old":"9182736455463728190"`
	for name, body := range map[string]string{
		"bez potwierdzenia":    `{` + old + `,"new":"sdf","confirm":"sdx"}`,
		"dysk systemowy":       `{` + old + `,"new":"sde","confirm":"sde"}`,
		"dysk z puli":          `{` + old + `,"new":"sda","confirm":"sda"}`,
		"za mały":              `{"pool":"tank","old":"/dev/disk/by-id/ata-WDC_C-part1","new":"sdj","confirm":"sdj"}`,
		"dane bez zgody":       `{` + old + `,"new":"sdh","confirm":"sdh"}`,
		"za mały za brakujący": `{` + old + `,"new":"sdj","confirm":"sdj"}`,
		"spare":                `{"pool":"tank","old":"/dev/disk/by-id/ata-WDC_S-part1","new":"sdf","confirm":"sdf"}`,
	} {
		if code, _ := post(body); code == 200 {
			t.Errorf("%s: przeszło", name)
		}
	}
	if code, b := post(`{` + old + `,"new":"sdf","confirm":"sdf"}`); code != 200 {
		t.Fatalf("wymiana: %d %s", code, b)
	}
	if code, b := post(`{` + old + `,"new":"sdh","confirm":"sdh","overwrite":true}`); code != 200 {
		t.Fatalf("wymiana z nadpisaniem: %d %s", code, b)
	}
	var rep []string
	for _, c := range *calls {
		if strings.HasPrefix(c, "zpool replace") {
			rep = append(rep, c)
		}
	}
	if len(rep) != 2 || rep[0] != "zpool replace tank 9182736455463728190 "+replByIDDir+"/ata-NEW_F" || rep[1] != "zpool replace -f tank 9182736455463728190 "+replByIDDir+"/ata-OLD_POOL_H" {
		t.Fatalf("polecenia: %v", rep)
	}
}

func TestPoolReplaceBlockedDuringResilver(t *testing.T) {
	replTestEnv(t, zstResilver)
	w := httptest.NewRecorder()
	(&Server{}).handlePoolDisks(w, httptest.NewRequest("POST", "/api/pool-disks/replace", bytes.NewReader([]byte(`{"pool":"tank","old":"/dev/disk/by-id/ata-WDC_C-part1","new":"sdf","confirm":"sdf"}`))))
	if w.Code != 409 {
		t.Fatalf("w trakcie odbudowy: %d", w.Code)
	}
}

func TestResilverFinishedNotifies(t *testing.T) {
	e := maintTestEnv(t)
	e.scan["tank"] = "resilver in progress since Sun Dec 20 18:00:01 2026 150G resilvered, 25.00% done"
	maintWatchScrubs()
	e.scan["tank"] = "resilvered 1.2T in 05:12:00 with 0 errors on Sun Dec 20 23:12:31 2026"
	maintWatchScrubs()
	if len(e.notes) != 1 || e.notes[0] != "info: Odbudowa puli tank zakończona" {
		t.Fatalf("%v", e.notes)
	}
}
