package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testIfaces = []dhcpIface{{Name: "eth0", CIDR: "192.168.1.10/24"}, {Name: "eth1", CIDR: "10.0.0.1/16"}}

func goodDHCP() DHCPConfig {
	return DHCPConfig{Enabled: true, Backend: "kea", RangeStart: "192.168.1.100", RangeEnd: "192.168.1.200", LeaseHours: 12,
		Gateway: "192.168.1.1", DNS: []string{"1.1.1.1", " 9.9.9.9 "},
		Reservations: []DHCPReservation{{MAC: "AA-BB-CC-DD-EE-01", IP: "192.168.1.50", Hostname: "drukarka"}}}
}

func TestDHCPValidation(t *testing.T) {
	cfg := goodDHCP()
	ifc, subnet, err := validateDHCPConfig(&cfg, testIfaces)
	if err != nil { t.Fatal(err) }
	if ifc.Name != "eth0" || subnet.String() != "192.168.1.0/24" { t.Errorf("iface %v subnet %v", ifc, subnet) }
	if cfg.Reservations[0].MAC != "aa:bb:cc:dd:ee:01" || cfg.DNS[1] != "9.9.9.9" { t.Errorf("normalizacja: %+v", cfg) }

	bad := map[string]func(c *DHCPConfig){
		"backend":       func(c *DHCPConfig) { c.Backend = "isc" },
		"odwrócony":     func(c *DHCPConfig) { c.RangeStart, c.RangeEnd = "192.168.1.200", "192.168.1.100" },
		"obca sieć":     func(c *DHCPConfig) { c.RangeStart, c.RangeEnd = "172.16.0.10", "172.16.0.20" },
		"dwie sieci":    func(c *DHCPConfig) { c.RangeEnd = "10.0.0.50" },
		"adres serwera": func(c *DHCPConfig) { c.RangeStart = "192.168.1.5" },
		"broadcast":     func(c *DHCPConfig) { c.RangeEnd = "192.168.1.255" },
		"sieć":          func(c *DHCPConfig) { c.RangeStart = "192.168.1.0"; c.RangeEnd = "192.168.1.9" },
		"brama poza":    func(c *DHCPConfig) { c.Gateway = "10.0.0.1" },
		"dns":           func(c *DHCPConfig) { c.DNS = []string{"dns.google"} },
		"lease":         func(c *DHCPConfig) { c.LeaseHours = 0 },
		"mac":           func(c *DHCPConfig) { c.Reservations[0].MAC = "zz:bb:cc:dd:ee:01" },
		"ip rezerwacji": func(c *DHCPConfig) { c.Reservations[0].IP = "10.0.0.5" },
		"hostname":      func(c *DHCPConfig) { c.Reservations[0].Hostname = "zła nazwa" },
		"dup mac":       func(c *DHCPConfig) { c.Reservations = append(c.Reservations, DHCPReservation{MAC: "aa:bb:cc:dd:ee:01", IP: "192.168.1.51"}) },
		"dup ip":        func(c *DHCPConfig) { c.Reservations = append(c.Reservations, DHCPReservation{MAC: "aa:bb:cc:dd:ee:02", IP: "192.168.1.50"}) },
	}
	for name, mod := range bad {
		c := goodDHCP()
		mod(&c)
		if _, _, err := validateDHCPConfig(&c, testIfaces); err == nil { t.Errorf("%s: przeszło", name) }
	}
}

func TestDHCPRender(t *testing.T) {
	cfg := goodDHCP()
	ifc, subnet, _ := validateDHCPConfig(&cfg, testIfaces)
	d := renderDnsmasqDHCP(cfg)
	for _, want := range []string{"dhcp-range=192.168.1.100,192.168.1.200,12h", "dhcp-option=3,192.168.1.1", "dhcp-option=6,1.1.1.1,9.9.9.9", "dhcp-host=aa:bb:cc:dd:ee:01,192.168.1.50,drukarka"} {
		if !strings.Contains(d, want+"\n") { t.Errorf("dnsmasq: brak %q w\n%s", want, d) }
	}
	b, err := renderKeaDHCP(cfg, ifc, subnet)
	if err != nil { t.Fatal(err) }
	var doc struct {
		Dhcp4 struct {
			Interfaces struct{ Interfaces []string } `json:"interfaces-config"`
			Valid      int                           `json:"valid-lifetime"`
			Subnet4    []struct {
				ID     int    `json:"id"`
				Subnet string `json:"subnet"`
				Pools  []struct{ Pool string }
				Option []struct{ Name, Data string } `json:"option-data"`
				Res    []map[string]string           `json:"reservations"`
			} `json:"subnet4"`
		}
	}
	if err := json.Unmarshal(b, &doc); err != nil { t.Fatal(err) }
	s := doc.Dhcp4.Subnet4[0]
	if doc.Dhcp4.Interfaces.Interfaces[0] != "eth0" || doc.Dhcp4.Valid != 43200 || s.ID != 1 || s.Subnet != "192.168.1.0/24" ||
		s.Pools[0].Pool != "192.168.1.100 - 192.168.1.200" || len(s.Option) != 2 || s.Option[1].Data != "1.1.1.1, 9.9.9.9" ||
		s.Res[0]["hw-address"] != "aa:bb:cc:dd:ee:01" || s.Res[0]["hostname"] != "drukarka" {
		t.Errorf("kea:\n%s", b)
	}
}

func TestDHCPLeaseParsers(t *testing.T) {
	d := parseDnsmasqLeases("1766300000 AA:BB:CC:00:00:01 192.168.1.101 laptop 01:aa\n1766300100 aa:bb:cc:00:00:02 192.168.1.102 * *\nśmieci\n")
	if len(d) != 2 || d[0].MAC != "aa:bb:cc:00:00:01" || d[1].Hostname != "" { t.Errorf("dnsmasq: %+v", d) }

	csvData := "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n" +
		"192.168.1.101,aa:bb:cc:00:00:01,,43200,2000,1,0,0,stary.,0,,0\n" +
		"192.168.1.101,aa:bb:cc:00:00:01,,43200,5000,1,0,0,laptop.,0,,0\n" + // nowszy wpis wygrywa
		"192.168.1.102,aa:bb:cc:00:00:02,,43200,5000,1,0,0,tel,0,,0\n" +
		"192.168.1.102,aa:bb:cc:00:00:02,,0,5000,1,0,0,tel,0,,0\n" + // zwolniony
		"192.168.1.103,aa:bb:cc:00:00:03,,43200,500,1,0,0,,0,,0\n" + // wygasł
		"192.168.1.104,aa:bb:cc:00:00:04,,43200,5000,1,0,0,,1,,0\n" // odrzucony (declined)
	m := map[string]dhcpLease{}
	parseKeaLeases(strings.NewReader(csvData), 1000, m)
	if len(m) != 1 || m["192.168.1.101"].Hostname != "laptop" || m["192.168.1.101"].Expires != 5000 { t.Errorf("kea: %+v", m) }
}

func TestDHCPApplyKeaRollbackAndSwitch(t *testing.T) {
	dir := t.TempDir()
	oldKea, oldDns, oldMain, oldRun, oldInst, oldAct := dhcpKeaFile, dhcpDnsmasqFile, dhcpDnsmasqMain, dhcpRun, dhcpInstalled, dhcpActive
	t.Cleanup(func() {
		dhcpKeaFile, dhcpDnsmasqFile, dhcpDnsmasqMain, dhcpRun, dhcpInstalled, dhcpActive = oldKea, oldDns, oldMain, oldRun, oldInst, oldAct
	})
	dhcpKeaFile = filepath.Join(dir, "kea-dhcp4.conf")
	dhcpDnsmasqFile = filepath.Join(dir, "nimbus-dhcp.conf")
	dhcpDnsmasqMain = filepath.Join(dir, "dnsmasq.conf")
	os.WriteFile(dhcpKeaFile, []byte(`{"Dhcp4":{"oryginal":true}}`), 0644)
	os.WriteFile(dhcpDnsmasqFile, []byte("dhcp-range=stare\n"), 0644)
	os.WriteFile(dhcpDnsmasqMain, []byte("port=53\ndhcp-range=192.168.1.2,192.168.1.9,12h\ndhcp-option=3,192.168.1.1\n"), 0644)
	dhcpInstalled = func(string) bool { return true }
	dhcpActive = func(string) bool { return true }
	var ran []string
	failTest := true
	dhcpRun = func(name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		if name == "kea-dhcp4" && failTest { return "DHCP4_PARSER_FAIL", errors.New("exit 1") }
		return "", nil
	}
	cfg := goodDHCP()
	ifc, subnet, _ := validateDHCPConfig(&cfg, testIfaces)

	// Test Kea nie przechodzi → stary plik wraca, dnsmasq nietknięty.
	if err := applyDHCP(cfg, ifc, subnet); err == nil || !strings.Contains(err.Error(), "Kea odrzuciła") { t.Fatalf("err=%v", err) }
	if b, _ := os.ReadFile(dhcpKeaFile); string(b) != `{"Dhcp4":{"oryginal":true}}` { t.Errorf("brak przywrócenia: %s", b) }
	if _, err := os.Stat(dhcpDnsmasqFile); err != nil { t.Errorf("dnsmasq nie powinien być ruszany przy błędzie Kea") }

	// Udane przełączenie na Kea: DHCP w dnsmasq wyłączony, Kea włączona.
	failTest, ran = false, nil
	if err := applyDHCP(cfg, ifc, subnet); err != nil { t.Fatal(err) }
	if _, err := os.Stat(dhcpDnsmasqFile); !os.IsNotExist(err) { t.Errorf("plik DHCP dnsmasq powinien zniknąć") }
	all := strings.Join(ran, "\n")
	for _, want := range []string{"systemctl restart dnsmasq", "systemctl enable kea-dhcp4-server", "systemctl restart kea-dhcp4-server"} {
		if !strings.Contains(all, want) { t.Errorf("brak %q w:\n%s", want, all) }
	}
	if _, err := os.Stat(dhcpKeaFile + ".nimbus-bak"); err != nil { t.Errorf("brak kopii oryginalnej konfiguracji Kea") }

	// Przełączenie z powrotem na dnsmasq: Kea zatrzymana, stare linie z dnsmasq.conf usunięte.
	cfg.Backend, ran = "dnsmasq", nil
	if err := applyDHCP(cfg, ifc, subnet); err != nil { t.Fatal(err) }
	all = strings.Join(ran, "\n")
	if !strings.Contains(all, "systemctl disable --now kea-dhcp4-server") || !strings.Contains(all, "dnsmasq --test") { t.Errorf("polecenia:\n%s", all) }
	if b, _ := os.ReadFile(dhcpDnsmasqMain); strings.Contains(string(b), "dhcp-range") || !strings.Contains(string(b), "port=53") { t.Errorf("dnsmasq.conf:\n%s", b) }
	if b, _ := os.ReadFile(dhcpDnsmasqFile); !strings.Contains(string(b), "dhcp-host=aa:bb:cc:dd:ee:01,192.168.1.50,drukarka") { t.Errorf("nimbus-dhcp.conf:\n%s", b) }
}

func TestDHCPImportOldPanelConfig(t *testing.T) {
	dir := t.TempDir()
	oldMain, oldCfg := dhcpDnsmasqMain, dhcpConfigFile
	t.Cleanup(func() { dhcpDnsmasqMain, dhcpConfigFile = oldMain, oldCfg })
	dhcpDnsmasqMain = filepath.Join(dir, "dnsmasq.conf")
	dhcpConfigFile = filepath.Join(dir, "brak.json")
	os.WriteFile(dhcpDnsmasqMain, []byte("dhcp-range=192.168.1.100,192.168.1.150,48h\ndhcp-option=3,192.168.1.1\ndhcp-option=6,1.1.1.1,8.8.8.8\n"), 0644)
	c := readDHCPConfig()
	if !c.Enabled || c.Backend != "dnsmasq" || c.RangeEnd != "192.168.1.150" || c.LeaseHours != 48 || c.Gateway != "192.168.1.1" || len(c.DNS) != 2 {
		t.Errorf("%+v", c)
	}
}
