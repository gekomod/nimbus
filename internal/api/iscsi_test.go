package api

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const lioSample = `{
 "storage_objects": [
  {"name":"vm1","plugin":"block","dev":"/dev/zvol/tank/iscsi-vm1","size":21474836480},
  {"name":"gry","plugin":"fileio","dev":"/mnt/tank/iscsi/gry.img","size":107374182400}
 ],
 "targets": [
  {"wwn":"iqn.2026-12.nimbus.nas:vm1","tpgs":[{"attributes":{"authentication":1},
    "luns":[{"storage_object":"/backstores/block/vm1"}],
    "node_acls":[{"node_wwn":"iqn.1991-05.com.microsoft:pc","chap_userid":"kuba","chap_password":"tajnehaslo123"}]}]},
  {"wwn":"iqn.2026-12.nimbus.nas:gry","tpgs":[{"attributes":{"authentication":0},
    "luns":[{"storage_object":"/backstores/fileio/gry"}],
    "node_acls":[{"node_wwn":"iqn.2004-10.com.ubuntu:01:abc"},{"node_wwn":"iqn.1991-05.com.microsoft:laptop"}]}]}
 ]
}`

func withISCSIConfig(t *testing.T, content string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "saveconfig.json")
	if content != "" { os.WriteFile(p, []byte(content), 0600) }
	old := iscsiSaveConfig
	iscsiSaveConfig = p
	t.Cleanup(func() { iscsiSaveConfig = old })
}

func TestISCSIReadDisks(t *testing.T) {
	withISCSIConfig(t, lioSample)
	disks, err := readISCSIDisks()
	if err != nil || len(disks) != 2 { t.Fatalf("%v %+v", err, disks) }
	gry, vm := disks[0], disks[1]
	if gry.Name != "gry" || gry.Backend != "fileio" || gry.SizeBytes != 107374182400 || len(gry.Initiators) != 2 || gry.CHAP {
		t.Errorf("gry: %+v", gry)
	}
	if vm.Name != "vm1" || vm.Device != "/dev/zvol/tank/iscsi-vm1" || !vm.CHAP || vm.CHAPUser != "kuba" {
		t.Errorf("vm1: %+v", vm)
	}
	// Brak pliku = brak dysków, nie błąd.
	withISCSIConfig(t, "")
	if d, err := readISCSIDisks(); err != nil || len(d) != 0 { t.Errorf("pusty: %v %v", d, err) }
}

func TestISCSIValidation(t *testing.T) {
	existing := []ISCSIDisk{{Name: "vm1", Device: "/dev/zvol/tank/iscsi-vm1"}}
	ini := []string{"iqn.1991-05.com.microsoft:pc"}
	good := []ISCSICreate{
		{Name: "Dane", Source: "zvol", Pool: "tank", SizeGB: 100, Initiators: ini},
		{Name: "lv", Source: "block", Device: "/dev/vg0/dane", Initiators: ini},
		{Name: "img", Source: "file", File: "/mnt/tank/iscsi/x.img", SizeGB: 10, Initiators: ini, CHAPUser: "kuba", CHAPPass: "Haslo.123456"},
	}
	for i, c := range good {
		if _, err := validateISCSICreate(c, existing); err != nil { t.Errorf("poprawny %d: %v", i, err) }
	}
	bad := []ISCSICreate{
		{Name: "vm1", Source: "zvol", Pool: "tank", SizeGB: 1, Initiators: ini},                      // duplikat
		{Name: "a b", Source: "zvol", Pool: "tank", SizeGB: 1, Initiators: ini},                      // nazwa
		{Name: "x", Source: "zvol", Pool: "tank", SizeGB: 0, Initiators: ini},                        // rozmiar
		{Name: "x", Source: "zvol", Pool: "tank;rm", SizeGB: 1, Initiators: ini},                     // pula
		{Name: "x", Source: "block", Device: "/dev/sda", Initiators: ini},                            // cały dysk
		{Name: "x", Source: "block", Device: "/dev/nvme0n1", Initiators: ini},                        // cały dysk
		{Name: "x", Source: "block", Device: "/dev/zvol/tank/iscsi-vm1", Initiators: ini},            // już użyty
		{Name: "x", Source: "block", Device: "/dev/vg0/../sda", Initiators: ini},                     // ..
		{Name: "x", Source: "file", File: "/mnt/a b.img", SizeGB: 1, Initiators: ini},                // spacja
		{Name: "x", Source: "file", File: "/mnt/x.txt", SizeGB: 1, Initiators: ini},                  // rozszerzenie
		{Name: "x", Source: "zvol", Pool: "tank", SizeGB: 1},                                         // brak inicjatora
		{Name: "x", Source: "zvol", Pool: "tank", SizeGB: 1, Initiators: []string{"komputer"}},       // zły IQN
		{Name: "x", Source: "zvol", Pool: "tank", SizeGB: 1, Initiators: ini, CHAPUser: "k", CHAPPass: "krotkie"},          // hasło za krótkie
		{Name: "x", Source: "zvol", Pool: "tank", SizeGB: 1, Initiators: ini, CHAPUser: "k", CHAPPass: "haslo z spacja1"},  // spacja w haśle
		{Name: "x", Source: "nic", Initiators: ini},
	}
	for i, c := range bad {
		if _, err := validateISCSICreate(c, existing); err == nil { t.Errorf("zły %d przeszedł: %+v", i, c) }
	}
}

func TestISCSICreatePlanAndRollback(t *testing.T) {
	req, err := validateISCSICreate(ISCSICreate{Name: "dane", Source: "zvol", Pool: "tank", SizeGB: 50,
		Initiators: []string{"iqn.1991-05.com.microsoft:pc"}, CHAPUser: "kuba", CHAPPass: "Haslo.123456"}, nil)
	if err != nil { t.Fatal(err) }
	iqn := "iqn.2026-12.nimbus.nas:dane"
	steps, undo, dev := iscsiCreatePlan(req, iqn)
	if dev != "/dev/zvol/tank/iscsi-dane" || len(steps) != len(undo) { t.Fatalf("dev=%s steps=%d undo=%d", dev, len(steps), len(undo)) }
	all := []string{}
	for _, s := range steps { all = append(all, strings.Join(s, " ")) }
	joined := strings.Join(all, "\n")
	for _, want := range []string{
		"zfs create -s -V 50G tank/iscsi-dane",
		"targetcli /backstores/block create name=dane dev=/dev/zvol/tank/iscsi-dane",
		"targetcli /iscsi create " + iqn,
		"targetcli /iscsi/" + iqn + "/tpg1/luns create /backstores/block/dane",
		"authentication=1 generate_node_acls=0",
		"targetcli /iscsi/" + iqn + "/tpg1/acls create iqn.1991-05.com.microsoft:pc",
		"set auth userid=kuba password=Haslo.123456",
		"targetcli saveconfig",
	} {
		if !strings.Contains(joined, want) { t.Errorf("brak kroku %q w:\n%s", want, joined) }
	}

	// Błąd przy tworzeniu targetu cofa backstore i zvol, w odwrotnej kolejności.
	var ran []string
	old := iscsiRun
	iscsiRun = func(name string, args ...string) (string, error) {
		c := name + " " + strings.Join(args, " ")
		ran = append(ran, c)
		if strings.HasPrefix(c, "targetcli /iscsi create") { return "Could not create Target password=Haslo.123456", errors.New("exit 1") }
		return "", nil
	}
	defer func() { iscsiRun = old }()
	err = iscsiExec(steps, undo)
	if err == nil || strings.Contains(err.Error(), "Haslo.123456") { t.Fatalf("błąd: %v", err) }
	tail := strings.Join(ran[len(ran)-2:], " | ")
	if tail != "targetcli /backstores/block delete dane | zfs destroy tank/iscsi-dane" { t.Errorf("cofanie: %s", tail) }
}

func TestISCSIDeviceParsers(t *testing.T) {
	z := parseZvols("tank/vm1\t21474836480\ntank/iscsi-x\t1073741824\n")
	if len(z) != 2 || z[0].Path != "/dev/zvol/tank/vm1" || z[0].SizeBytes != 21474836480 { t.Errorf("zvol: %+v", z) }
	l := parseLVs(`{"report":[{"lv":[{"lv_name":"dane","vg_name":"vg0","lv_size":"53687091200"}]}]}`)
	if len(l) != 1 || l[0].Path != "/dev/vg0/dane" || l[0].SizeBytes != 53687091200 { t.Errorf("lvm: %+v", l) }
	if !strings.HasPrefix(iscsiBaseIQN("Nimbus NAS"), "iqn.") || strings.Contains(iscsiBaseIQN("Nimbus NAS"), " ") { t.Errorf("iqn: %s", iscsiBaseIQN("Nimbus NAS")) }
}
