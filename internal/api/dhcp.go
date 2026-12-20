package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Serwer DHCP: jedna konfiguracja w panelu (/etc/nas-panel/dhcp.json), którą
// zapisujemy do wybranego serwera — dnsmasq (plik w /etc/dnsmasq.d) albo ISC Kea
// (/etc/kea/kea-dhcp4.conf). Naraz działa tylko jeden: włączenie jednego wyłącza
// DHCP w drugim (dnsmasq zostaje jako DNS, jeśli działał).

type DHCPReservation struct {
	MAC      string `json:"mac"`
	IP       string `json:"ip"`
	Hostname string `json:"hostname"`
}

type DHCPConfig struct {
	Enabled      bool              `json:"enabled"`
	Backend      string            `json:"backend"` // dnsmasq | kea
	RangeStart   string            `json:"range_start"`
	RangeEnd     string            `json:"range_end"`
	LeaseHours   int               `json:"lease_hours"`
	Gateway      string            `json:"gateway"`
	DNS          []string          `json:"dns"`
	Reservations []DHCPReservation `json:"reservations"`
}

type dhcpIface struct {
	Name string `json:"name"`
	CIDR string `json:"cidr"` // adres serwera z maską, np. 192.168.1.10/24
}

var (
	dhcpConfigFile    = "/etc/nas-panel/dhcp.json"
	dhcpDnsmasqFile   = "/etc/dnsmasq.d/nimbus-dhcp.conf"
	dhcpDnsmasqMain   = "/etc/dnsmasq.conf"
	dhcpKeaFile       = "/etc/kea/kea-dhcp4.conf"
	dhcpKeaLeases     = "/var/lib/kea/kea-leases4.csv"
	dhcpDnsmasqLeases = []string{"/var/lib/misc/dnsmasq.leases", "/var/lib/dnsmasq/dnsmasq.leases"}
	dhcpRun           = runCmd
	dhcpInstalled     = func(backend string) bool {
		if backend == "kea" { return isInstalled("kea-dhcp4") }
		return isInstalled("dnsmasq")
	}
	dhcpActive = func(backend string) bool { return serviceActive(dhcpService(backend)) }
	dhcpIfaces = systemIPv4Ifaces
	dhcpNow    = time.Now
	dhcpMu     sync.Mutex

	dhcpMACRE      = regexp.MustCompile(`^([0-9a-fA-F]{2}[:-]){5}[0-9a-fA-F]{2}$`)
	dhcpHostnameRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

const dhcpManagedHeader = "# Zarządzane przez panel Nimbus (Sieć → DHCP) — zmiany ręczne zostaną nadpisane.\n"

func dhcpService(backend string) string {
	if backend == "kea" { return "kea-dhcp4-server" }
	return "dnsmasq"
}

func systemIPv4Ifaces() []dhcpIface {
	out := []dhcpIface{}
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 { continue }
		if strings.HasPrefix(ifc.Name, "docker") || strings.HasPrefix(ifc.Name, "veth") || strings.HasPrefix(ifc.Name, "br-") { continue }
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				ones, _ := ipn.Mask.Size()
				out = append(out, dhcpIface{Name: ifc.Name, CIDR: fmt.Sprintf("%s/%d", ipn.IP.To4(), ones)})
			}
		}
	}
	return out
}

func readDHCPConfig() DHCPConfig {
	cfg := DHCPConfig{LeaseHours: 24, DNS: []string{}, Reservations: []DHCPReservation{}}
	if b, err := os.ReadFile(dhcpConfigFile); err == nil {
		json.Unmarshal(b, &cfg)
	} else {
		importDnsmasqMain(&cfg)
	}
	if cfg.DNS == nil { cfg.DNS = []string{} }
	if cfg.Reservations == nil { cfg.Reservations = []DHCPReservation{} }
	if cfg.LeaseHours <= 0 { cfg.LeaseHours = 24 }
	if cfg.Backend == "" {
		cfg.Backend = "dnsmasq"
		if !dhcpInstalled("dnsmasq") && dhcpInstalled("kea") { cfg.Backend = "kea" }
	}
	return cfg
}

// importDnsmasqMain: starsza wersja panelu pisała dhcp-range/dhcp-option wprost do
// /etc/dnsmasq.conf — przy pierwszym otwarciu przejmujemy te wartości.
func importDnsmasqMain(cfg *DHCPConfig) {
	b, err := os.ReadFile(dhcpDnsmasqMain)
	if err != nil { return }
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "dhcp-range="):
			p := strings.Split(strings.TrimPrefix(l, "dhcp-range="), ",")
			if len(p) >= 2 && net.ParseIP(p[0]) != nil && net.ParseIP(p[1]) != nil {
				cfg.RangeStart, cfg.RangeEnd, cfg.Enabled, cfg.Backend = p[0], p[1], true, "dnsmasq"
				if len(p) >= 3 {
					if h := strings.TrimSuffix(p[len(p)-1], "h"); h != p[len(p)-1] {
						if n, e := strconv.Atoi(h); e == nil && n > 0 { cfg.LeaseHours = n }
					}
				}
			}
		case strings.HasPrefix(l, "dhcp-option=3,"):
			cfg.Gateway = strings.TrimPrefix(l, "dhcp-option=3,")
		case strings.HasPrefix(l, "dhcp-option=6,"):
			for _, d := range strings.Split(strings.TrimPrefix(l, "dhcp-option=6,"), ",") {
				if d = strings.TrimSpace(d); d != "" { cfg.DNS = append(cfg.DNS, d) }
			}
		}
	}
}

func ip4ToU(ip net.IP) uint32 {
	v := ip.To4()
	return uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
}

// validateDHCPConfig sprawdza dane i zwraca interfejs serwera, w którego sieci leży zakres.
func validateDHCPConfig(cfg *DHCPConfig, ifaces []dhcpIface) (dhcpIface, *net.IPNet, error) {
	var none dhcpIface
	if cfg.Backend != "dnsmasq" && cfg.Backend != "kea" { return none, nil, fmt.Errorf("wybierz serwer DHCP: dnsmasq albo Kea") }
	start, end := net.ParseIP(strings.TrimSpace(cfg.RangeStart)).To4(), net.ParseIP(strings.TrimSpace(cfg.RangeEnd)).To4()
	if start == nil || end == nil { return none, nil, fmt.Errorf("zakres: podaj dwa adresy IPv4") }
	cfg.RangeStart, cfg.RangeEnd = start.String(), end.String()
	if ip4ToU(start) > ip4ToU(end) { return none, nil, fmt.Errorf("zakres: adres początkowy jest większy niż końcowy") }
	var ifc dhcpIface
	var subnet *net.IPNet
	for _, i := range ifaces {
		ip, n, err := net.ParseCIDR(i.CIDR)
		if err != nil || ip.To4() == nil { continue }
		if n.Contains(start) && n.Contains(end) {
			ifc, subnet = i, n
			if ip4ToU(ip.To4()) >= ip4ToU(start) && ip4ToU(ip.To4()) <= ip4ToU(end) {
				return none, nil, fmt.Errorf("zakres obejmuje adres samego serwera (%s) — zawęź go", ip)
			}
			break
		}
	}
	if subnet == nil {
		return none, nil, fmt.Errorf("zakres %s–%s nie należy do żadnej sieci serwera — DHCP rozdaje adresy tylko w sieci, w której serwer ma adres", cfg.RangeStart, cfg.RangeEnd)
	}
	if ip4ToU(start) == ip4ToU(subnet.IP.To4()) || ip4ToU(end) == ip4ToU(subnet.IP.To4())|^ipMaskU(subnet.Mask) {
		return none, nil, fmt.Errorf("zakres nie może zawierać adresu sieci ani rozgłoszeniowego")
	}
	if cfg.LeaseHours < 1 || cfg.LeaseHours > 24*365 { return none, nil, fmt.Errorf("czas dzierżawy: od 1 godziny do roku") }
	cfg.Gateway = strings.TrimSpace(cfg.Gateway)
	if cfg.Gateway != "" {
		g := net.ParseIP(cfg.Gateway).To4()
		if g == nil || !subnet.Contains(g) { return none, nil, fmt.Errorf("brama musi być adresem IPv4 w sieci %s", subnet) }
		cfg.Gateway = g.String()
	}
	dns := []string{}
	for _, d := range cfg.DNS {
		if d = strings.TrimSpace(d); d == "" { continue }
		ip := net.ParseIP(d).To4()
		if ip == nil { return none, nil, fmt.Errorf("nieprawidłowy serwer DNS: %s", d) }
		dns = append(dns, ip.String())
	}
	if len(dns) > 4 { return none, nil, fmt.Errorf("najwyżej 4 serwery DNS") }
	cfg.DNS = dns
	seenMAC, seenIP := map[string]bool{}, map[string]bool{}
	res := []DHCPReservation{}
	for _, r := range cfg.Reservations {
		r.MAC = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(r.MAC), "-", ":"))
		r.Hostname = strings.TrimSpace(r.Hostname)
		if !dhcpMACRE.MatchString(r.MAC) { return none, nil, fmt.Errorf("nieprawidłowy adres MAC: %s", r.MAC) }
		ip := net.ParseIP(strings.TrimSpace(r.IP)).To4()
		if ip == nil || !subnet.Contains(ip) { return none, nil, fmt.Errorf("rezerwacja %s: adres musi być w sieci %s", r.MAC, subnet) }
		r.IP = ip.String()
		if r.Hostname != "" && !dhcpHostnameRE.MatchString(r.Hostname) { return none, nil, fmt.Errorf("nieprawidłowa nazwa hosta: %s (litery, cyfry, -)", r.Hostname) }
		if seenMAC[r.MAC] { return none, nil, fmt.Errorf("MAC %s jest zarezerwowany dwa razy", r.MAC) }
		if seenIP[r.IP] { return none, nil, fmt.Errorf("adres %s jest zarezerwowany dwa razy", r.IP) }
		seenMAC[r.MAC], seenIP[r.IP] = true, true
		res = append(res, r)
	}
	cfg.Reservations = res
	return ifc, subnet, nil
}

func ipMaskU(m net.IPMask) uint32 {
	if len(m) == 16 { m = m[12:] }
	return uint32(m[0])<<24 | uint32(m[1])<<16 | uint32(m[2])<<8 | uint32(m[3])
}

func renderDnsmasqDHCP(cfg DHCPConfig) string {
	var b strings.Builder
	b.WriteString(dhcpManagedHeader)
	fmt.Fprintf(&b, "dhcp-range=%s,%s,%dh\n", cfg.RangeStart, cfg.RangeEnd, cfg.LeaseHours)
	if cfg.Gateway != "" { fmt.Fprintf(&b, "dhcp-option=3,%s\n", cfg.Gateway) }
	if len(cfg.DNS) > 0 { fmt.Fprintf(&b, "dhcp-option=6,%s\n", strings.Join(cfg.DNS, ",")) }
	for _, r := range cfg.Reservations {
		if r.Hostname != "" {
			fmt.Fprintf(&b, "dhcp-host=%s,%s,%s\n", r.MAC, r.IP, r.Hostname)
		} else {
			fmt.Fprintf(&b, "dhcp-host=%s,%s\n", r.MAC, r.IP)
		}
	}
	b.WriteString("dhcp-authoritative\n")
	return b.String()
}

func renderKeaDHCP(cfg DHCPConfig, ifc dhcpIface, subnet *net.IPNet) ([]byte, error) {
	life := cfg.LeaseHours * 3600
	opts := []map[string]any{}
	if cfg.Gateway != "" { opts = append(opts, map[string]any{"name": "routers", "data": cfg.Gateway}) }
	if len(cfg.DNS) > 0 { opts = append(opts, map[string]any{"name": "domain-name-servers", "data": strings.Join(cfg.DNS, ", ")}) }
	res := []map[string]any{}
	for _, r := range cfg.Reservations {
		m := map[string]any{"hw-address": r.MAC, "ip-address": r.IP}
		if r.Hostname != "" { m["hostname"] = r.Hostname }
		res = append(res, m)
	}
	doc := map[string]any{
		"Dhcp4": map[string]any{
			"interfaces-config": map[string]any{"interfaces": []string{ifc.Name}},
			"lease-database":    map[string]any{"type": "memfile", "persist": true, "name": dhcpKeaLeases, "lfc-interval": 3600},
			"authoritative":     true,
			"valid-lifetime":    life,
			"renew-timer":       life / 2,
			"rebind-timer":      life * 7 / 8,
			"subnet4": []map[string]any{{
				"id":           1,
				"subnet":       subnet.String(),
				"pools":        []map[string]any{{"pool": cfg.RangeStart + " - " + cfg.RangeEnd}},
				"option-data":  opts,
				"reservations": res,
			}},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

// writeWithRollback zapisuje plik, uruchamia test; przy błędzie przywraca poprzednią treść.
func writeWithRollback(path string, data []byte, mode os.FileMode, test func() error) error {
	old, oldErr := os.ReadFile(path)
	if err := writeFileAtomicMode(path, data, mode); err != nil { return err }
	if test == nil { return nil }
	if err := test(); err != nil {
		if oldErr == nil { writeFileAtomicMode(path, old, mode) } else { os.Remove(path) }
		return err
	}
	return nil
}

func stripDnsmasqMainDHCP() error {
	b, err := os.ReadFile(dhcpDnsmasqMain)
	if err != nil { return nil }
	var kept []string
	changed := false
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "dhcp-range=") || strings.HasPrefix(t, "dhcp-option=3,") || strings.HasPrefix(t, "dhcp-option=6,") {
			changed = true
			continue
		}
		kept = append(kept, l)
	}
	if !changed { return nil }
	if _, err := os.Stat(dhcpDnsmasqMain + ".nimbus-bak"); os.IsNotExist(err) { os.WriteFile(dhcpDnsmasqMain+".nimbus-bak", b, 0644) }
	return writeFileAtomicMode(dhcpDnsmasqMain, []byte(strings.Join(kept, "\n")+"\n"), 0644)
}

func dhcpCmdErr(what string, out string, err error) error {
	return fmt.Errorf("%s: %s", what, dockerCommandError(out, err))
}

// disableDnsmasqDHCP usuwa nasz plik; dnsmasq działa dalej jako DNS, jeśli działał.
func disableDnsmasqDHCP() error {
	if _, err := os.Stat(dhcpDnsmasqFile); os.IsNotExist(err) { return nil }
	if err := os.Remove(dhcpDnsmasqFile); err != nil { return err }
	if dhcpActive("dnsmasq") {
		if out, err := dhcpRun("systemctl", "restart", "dnsmasq"); err != nil { return dhcpCmdErr("restart dnsmasq", out, err) }
	}
	return nil
}

func disableKeaDHCP() error {
	if !dhcpInstalled("kea") { return nil }
	if out, err := dhcpRun("systemctl", "disable", "--now", "kea-dhcp4-server"); err != nil && dhcpActive("kea") {
		return dhcpCmdErr("zatrzymanie Kea", out, err)
	}
	return nil
}

func applyDHCP(cfg DHCPConfig, ifc dhcpIface, subnet *net.IPNet) error {
	if !cfg.Enabled {
		if err := disableDnsmasqDHCP(); err != nil { return err }
		return disableKeaDHCP()
	}
	if !dhcpInstalled(cfg.Backend) {
		return fmt.Errorf("%s nie jest zainstalowany", map[string]string{"kea": "Kea", "dnsmasq": "dnsmasq"}[cfg.Backend])
	}
	switch cfg.Backend {
	case "dnsmasq":
		if err := disableKeaDHCP(); err != nil { return err }
		if err := stripDnsmasqMainDHCP(); err != nil { return err }
		os.MkdirAll(filepath.Dir(dhcpDnsmasqFile), 0755)
		err := writeWithRollback(dhcpDnsmasqFile, []byte(renderDnsmasqDHCP(cfg)), 0644, func() error {
			if out, err := dhcpRun("dnsmasq", "--test", "--conf-file="+dhcpDnsmasqMain, "--conf-dir=/etc/dnsmasq.d,.dpkg-dist,.dpkg-old,.dpkg-new"); err != nil {
				return dhcpCmdErr("dnsmasq odrzucił konfigurację", out, err)
			}
			return nil
		})
		if err != nil { return err }
		if out, err := dhcpRun("systemctl", "enable", "dnsmasq"); err != nil { return dhcpCmdErr("dnsmasq", out, err) }
		if out, err := dhcpRun("systemctl", "restart", "dnsmasq"); err != nil { return dhcpCmdErr("restart dnsmasq", out, err) }
	case "kea":
		data, err := renderKeaDHCP(cfg, ifc, subnet)
		if err != nil { return err }
		if b, e := os.ReadFile(dhcpKeaFile); e == nil && !strings.Contains(string(b), `"name": "`+dhcpKeaLeases+`"`) {
			if _, e := os.Stat(dhcpKeaFile + ".nimbus-bak"); os.IsNotExist(e) { os.WriteFile(dhcpKeaFile+".nimbus-bak", b, 0640) }
		}
		err = writeWithRollback(dhcpKeaFile, data, 0644, func() error {
			if out, err := dhcpRun("kea-dhcp4", "-t", dhcpKeaFile); err != nil { return dhcpCmdErr("Kea odrzuciła konfigurację", out, err) }
			return nil
		})
		if err != nil { return err }
		if err := disableDnsmasqDHCP(); err != nil { return err }
		if out, err := dhcpRun("systemctl", "enable", "kea-dhcp4-server"); err != nil { return dhcpCmdErr("Kea", out, err) }
		if out, err := dhcpRun("systemctl", "restart", "kea-dhcp4-server"); err != nil { return dhcpCmdErr("restart Kea", out, err) }
	}
	return nil
}

// ── Dzierżawy ────────────────────────────────────────────────────────────────

type dhcpLease struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Hostname string `json:"hostname"`
	Expires  int64  `json:"expires"` // unix; 0 = bez końca
	Static   bool   `json:"static"`
}

func parseDnsmasqLeases(data string) []dhcpLease {
	out := []dhcpLease{}
	for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || net.ParseIP(f[2]) == nil { continue }
		exp, _ := strconv.ParseInt(f[0], 10, 64)
		host := f[3]
		if host == "*" { host = "" }
		out = append(out, dhcpLease{IP: f[2], MAC: strings.ToLower(f[1]), Hostname: host, Expires: exp})
	}
	return out
}

// parseKeaLeases czyta pliki memfile (CSV, dopisywane): ostatni wpis dla adresu wygrywa;
// pomijamy zwolnione (valid_lifetime 0), wygasłe i nie-aktywne (state != 0).
func parseKeaLeases(r io.Reader, now int64, into map[string]dhcpLease) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	head, err := cr.Read()
	if err != nil { return }
	col := map[string]int{}
	for i, h := range head { col[strings.TrimSpace(h)] = i }
	get := func(rec []string, k string) string {
		if i, ok := col[k]; ok && i < len(rec) { return rec[i] }
		return ""
	}
	for {
		rec, err := cr.Read()
		if err == io.EOF { break }
		if err != nil { continue }
		ip := get(rec, "address")
		life, _ := strconv.ParseInt(get(rec, "valid_lifetime"), 10, 64)
		exp, _ := strconv.ParseInt(get(rec, "expire"), 10, 64)
		state := get(rec, "state")
		if ip == "" { continue }
		if life == 0 || (exp > 0 && exp < now) || (state != "" && state != "0") {
			delete(into, ip)
			continue
		}
		host := strings.TrimSuffix(strings.ReplaceAll(get(rec, "hostname"), "&#x2c", ","), ".")
		into[ip] = dhcpLease{IP: ip, MAC: strings.ToLower(get(rec, "hwaddr")), Hostname: host, Expires: exp}
	}
}

func readDHCPLeases(cfg DHCPConfig) []dhcpLease {
	var leases []dhcpLease
	if cfg.Backend == "kea" {
		m := map[string]dhcpLease{}
		now := dhcpNow().Unix()
		for _, p := range []string{dhcpKeaLeases + ".2", dhcpKeaLeases} {
			if f, err := os.Open(p); err == nil {
				parseKeaLeases(f, now, m)
				f.Close()
			}
		}
		for _, l := range m { leases = append(leases, l) }
	} else {
		for _, p := range dhcpDnsmasqLeases {
			if b, err := os.ReadFile(p); err == nil { leases = parseDnsmasqLeases(string(b)); break }
		}
	}
	static := map[string]bool{}
	for _, r := range cfg.Reservations { static[r.MAC] = true }
	for i := range leases { leases[i].Static = static[leases[i].MAC] }
	if leases == nil { leases = []dhcpLease{} }
	sort.Slice(leases, func(i, j int) bool {
		a, b := net.ParseIP(leases[i].IP).To4(), net.ParseIP(leases[j].IP).To4()
		if a == nil || b == nil { return leases[i].IP < leases[j].IP }
		return ip4ToU(a) < ip4ToU(b)
	})
	return leases
}

// ── Handlery ─────────────────────────────────────────────────────────────────

func dhcpBackendsState() map[string]any {
	st := map[string]any{}
	for _, b := range []string{"dnsmasq", "kea"} {
		st[b] = map[string]bool{"installed": dhcpInstalled(b), "running": dhcpActive(b)}
	}
	return st
}

// GET /api/network/dhcp/leases
func (s *Server) handleDHCPLeases(w http.ResponseWriter, r *http.Request) {
	cfg := readDHCPConfig()
	jsonOK(w, map[string]any{
		"leases":    readDHCPLeases(cfg),
		"backend":   cfg.Backend,
		"installed": dhcpInstalled("dnsmasq") || dhcpInstalled("kea"),
		"running":   cfg.Enabled && dhcpActive(cfg.Backend),
	})
}

// GET/POST /api/network/dhcp/config
func (s *Server) handleDHCPConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, map[string]any{"config": readDHCPConfig(), "backends": dhcpBackendsState(), "interfaces": dhcpIfaces()})
	case http.MethodPost:
		dhcpMu.Lock()
		defer dhcpMu.Unlock()
		var cfg DHCPConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&cfg); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest); return
		}
		if cfg.Reservations == nil { cfg.Reservations = []DHCPReservation{} }
		var ifc dhcpIface
		var subnet *net.IPNet
		if cfg.Enabled {
			var err error
			if ifc, subnet, err = validateDHCPConfig(&cfg, dhcpIfaces()); err != nil { jsonErr(w, err.Error(), http.StatusBadRequest); return }
		} else if cfg.Backend != "dnsmasq" && cfg.Backend != "kea" {
			cfg.Backend = readDHCPConfig().Backend
		}
		if err := applyDHCP(cfg, ifc, subnet); err != nil { jsonErr(w, err.Error(), http.StatusConflict); return }
		b, _ := json.MarshalIndent(cfg, "", "  ")
		os.MkdirAll("/etc/nas-panel", 0750)
		if err := writeFileAtomicMode(dhcpConfigFile, b, 0600); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]any{"status": "ok", "config": cfg})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// POST /api/network/dhcp/install {backend}
func (s *Server) handleDHCPInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct{ Backend string `json:"backend"` }
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req)
	pkg := "dnsmasq"
	if req.Backend == "kea" { pkg = "kea-dhcp4-server" }
	if out, err := dhcpRun("apt-get", "install", "-y", "-q", pkg); err != nil {
		jsonErr(w, "instalacja nieudana: "+dockerCommandError(out, err), http.StatusInternalServerError); return
	}
	if req.Backend == "kea" {
		// Pakiet startuje usługę z przykładową konfiguracją — wyłączamy do czasu konfiguracji w panelu.
		dhcpRun("systemctl", "disable", "--now", "kea-dhcp4-server")
	}
	jsonOK(w, map[string]string{"status": "ok"})
}
