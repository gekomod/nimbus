package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Nowe urządzenie w sieci: co 5 minut panel „puka” do każdego adresu sieci lokalnej
// (jeden pakiet UDP na port 9 — jądro samo pyta wtedy przez ARP, kto ma ten adres),
// czyta tablicę sąsiadów i nazwy z dzierżaw DHCP. Pierwszy skan tylko zapamiętuje
// to, co już jest; później każdy nieznany adres MAC to powiadomienie.

type netDevice struct {
	MAC       string    `json:"mac"`
	IP        string    `json:"ip"`
	Hostname  string    `json:"hostname,omitempty"`
	Vendor    string    `json:"vendor,omitempty"`
	Name      string    `json:"name,omitempty"` // nadana przez użytkownika
	Known     bool      `json:"known"`          // zaakceptowane (lub z pierwszego skanu)
	Random    bool      `json:"random"`         // prywatny (losowy) adres MAC — telefony, laptopy
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

type netDevStore struct {
	Alerts   bool                  `json:"alerts"`
	Baseline bool                  `json:"baseline"` // pierwszy skan już był
	LastScan time.Time             `json:"last_scan"`
	Devices  map[string]*netDevice `json:"devices"`
}

var (
	netDevFile    = "/var/lib/nimbus/net-devices.json"
	netDevNow     = time.Now
	netDevMu      sync.Mutex
	netDevScanMu  sync.Mutex
	netDevArp     = wolArp
	netDevLeases  = func() []dhcpLease { return wolLeases() }
	netDevOwnMACs = func() map[string]bool {
		own := map[string]bool{}
		if ifs, err := net.Interfaces(); err == nil {
			for _, i := range ifs {
				own[i.HardwareAddr.String()] = true
			}
		}
		return own
	}
	netDevProbe   = netDevProbeReal
	netDevNotify  = func(title, msg string) { dataProtectNotify(title, msg, "warn") }
	netDevOUIs    = []string{"/usr/share/ieee-data/oui.txt", "/usr/share/hwdata/oui.txt", "/usr/share/misc/oui.txt", "/usr/share/nmap/nmap-mac-prefixes", "/usr/share/arp-scan/ieee-oui.txt"}
	netDevOUIOnce sync.Once
	netDevOUI     map[string]string
)

const netDevInterval = 5 * time.Minute

func netDevLoad() *netDevStore {
	st := &netDevStore{Alerts: true}
	if b, err := os.ReadFile(netDevFile); err == nil {
		json.Unmarshal(b, st)
	}
	if st.Devices == nil {
		st.Devices = map[string]*netDevice{}
	}
	return st
}

func netDevSave(st *netDevStore) error { return writeJSONFile(netDevFile, st, 0o600) }

// netDevRandomMAC: bit „lokalnie administrowany” — adres wylosowany przez urządzenie.
func netDevRandomMAC(mac string) bool {
	if len(mac) < 2 {
		return false
	}
	var b byte
	fmt.Sscanf(mac[:2], "%02x", &b)
	return b&0x02 != 0
}

// netDevVendor: producent karty z bazy OUI, jeśli system ją ma (bez instalowania czegokolwiek).
func netDevVendor(mac string) string {
	netDevOUIOnce.Do(func() {
		netDevOUI = map[string]string{}
		for _, p := range netDevOUIs {
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				l := sc.Text()
				// oui.txt: "00-1A-2B   (hex)		Firma"; nmap: "001A2B Firma"; arp-scan: "001A2B\tFirma"
				if i := strings.Index(l, "(hex)"); i > 0 {
					k := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(l[:i]), "-", ""))
					if len(k) == 6 {
						netDevOUI[k] = strings.TrimSpace(l[i+5:])
					}
				} else if len(l) > 7 && !strings.HasPrefix(l, "#") && (l[6] == ' ' || l[6] == '\t') {
					netDevOUI[strings.ToLower(l[:6])] = strings.TrimSpace(l[7:])
				}
			}
			f.Close()
			if len(netDevOUI) > 0 {
				break
			}
		}
	})
	k := strings.ReplaceAll(mac, ":", "")
	if len(k) < 6 {
		return ""
	}
	return netDevOUI[k[:6]]
}

// netDevProbeReal: po jednym pakiecie UDP do każdego adresu w sieciach prywatnych serwera
// (najwyżej /22), potem chwila na odpowiedzi ARP.
func netDevProbeReal() {
	ifs, err := net.Interfaces()
	if err != nil {
		return
	}
	sent := 0
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || !ipn.IP.IsPrivate() {
				continue
			}
			ones, bits := ipn.Mask.Size()
			if bits != 32 || ones < 22 || ones > 30 {
				continue
			}
			base := ip4ToU(ipn.IP.Mask(ipn.Mask))
			n := uint32(1) << (32 - ones)
			self := ip4ToU(ipn.IP)
			for h := uint32(1); h < n-1 && sent < 4096; h++ {
				if base+h == self {
					continue
				}
				v := base + h
				ip := net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
				if c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: 9}); err == nil {
					c.Write([]byte{0})
					c.Close()
					sent++
				}
				if sent%64 == 0 {
					time.Sleep(20 * time.Millisecond) // nie zalewać sieci
				}
			}
		}
	}
	if sent > 0 {
		time.Sleep(3 * time.Second)
	}
}

func netDevLabel(d *netDevice) string {
	parts := []string{}
	if d.Name != "" {
		parts = append(parts, d.Name)
	} else if d.Hostname != "" {
		parts = append(parts, d.Hostname)
	}
	parts = append(parts, d.IP)
	if d.Vendor != "" {
		parts = append(parts, d.Vendor)
	} else if d.Random {
		parts = append(parts, "prywatny adres MAC (telefon lub laptop)")
	}
	parts = append(parts, d.MAC)
	return strings.Join(parts, " · ")
}

// netDevScan: jeden skan; zwraca nowo wykryte (nieznane) urządzenia.
func netDevScan() []netDevice {
	netDevScanMu.Lock()
	defer netDevScanMu.Unlock()
	netDevProbe()
	now := netDevNow()
	own := netDevOwnMACs()
	host := map[string]string{}
	for _, l := range netDevLeases() {
		if mac, err := wolNormMAC(l.MAC); err == nil && l.Hostname != "" && l.Hostname != "*" {
			host[mac] = l.Hostname
		}
	}
	netDevMu.Lock()
	defer netDevMu.Unlock()
	st := netDevLoad()
	var fresh []netDevice
	for _, n := range netDevArp() {
		if own[n.MAC] || n.MAC == "00:00:00:00:00:00" {
			continue
		}
		d := st.Devices[n.MAC]
		isNew := d == nil
		if isNew {
			d = &netDevice{MAC: n.MAC, FirstSeen: now, Known: !st.Baseline, Random: netDevRandomMAC(n.MAC), Vendor: netDevVendor(n.MAC)}
			st.Devices[n.MAC] = d
		}
		d.IP, d.LastSeen = n.IP, now
		if h := host[n.MAC]; h != "" {
			d.Hostname = h
		}
		if isNew && st.Baseline {
			fresh = append(fresh, *d)
		}
	}
	st.Baseline = true
	st.LastScan = now
	netDevSave(st)
	if st.Alerts && len(fresh) > 0 {
		if len(fresh) == 1 {
			netDevNotify("Nowe urządzenie w sieci", netDevLabel(&fresh[0])+". Jeśli go nie znasz — sprawdź w panelu: Sieć → Urządzenia w sieci.")
		} else {
			lines := []string{}
			for i := range fresh {
				if i == 5 {
					lines = append(lines, fmt.Sprintf("…i %d więcej", len(fresh)-5))
					break
				}
				lines = append(lines, netDevLabel(&fresh[i]))
			}
			netDevNotify(fmt.Sprintf("Nowe urządzenia w sieci: %d", len(fresh)), strings.Join(lines, "\n"))
		}
	}
	return fresh
}

// netDevicesTick — co minutę z harmonogramu; skan co 5 minut, w tle.
var netDevRunning bool

func netDevicesTick() {
	netDevMu.Lock()
	st := netDevLoad()
	due := netDevNow().Sub(st.LastScan) >= netDevInterval && !netDevRunning
	if due {
		netDevRunning = true
	}
	netDevMu.Unlock()
	if !due {
		return
	}
	go func() {
		netDevScan()
		netDevMu.Lock()
		netDevRunning = false
		netDevMu.Unlock()
	}()
}

// GET  /api/net-devices                 lista
// POST /api/net-devices/scan            skan teraz
// POST /api/net-devices/settings        {alerts}
// POST /api/net-devices/accept-all      wszystkie nowe → znane
// POST /api/net-devices/<mac>/save      {name, known}
// POST /api/net-devices/<mac>/delete    zapomnij (przy kolejnym pojawieniu się — znów nowe)
func (s *Server) handleNetDevices(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/net-devices"), "/")
	if rest == "" {
		if r.Method != http.MethodGet {
			jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		netDevMu.Lock()
		st := netDevLoad()
		running := netDevRunning
		netDevMu.Unlock()
		list := []netDevice{}
		for _, d := range st.Devices {
			list = append(list, *d)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Known != list[j].Known {
				return !list[i].Known
			}
			a, b := net.ParseIP(list[i].IP).To4(), net.ParseIP(list[j].IP).To4()
			if a == nil || b == nil {
				return list[i].IP < list[j].IP
			}
			return ip4ToU(a) < ip4ToU(b)
		})
		jsonOK(w, map[string]any{"devices": list, "alerts": st.Alerts, "baseline": st.Baseline, "last_scan": st.LastScan,
			"scanning": running, "online_window": int((netDevInterval + 2*time.Minute).Seconds())})
		return
	}
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Alerts *bool   `json:"alerts"`
		Name   *string `json:"name"`
		Known  *bool   `json:"known"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
			jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
			return
		}
	}
	switch rest {
	case "scan":
		netDevMu.Lock()
		if netDevRunning {
			netDevMu.Unlock()
			jsonErr(w, "skan już trwa", http.StatusConflict)
			return
		}
		netDevRunning = true
		netDevMu.Unlock()
		fresh := netDevScan()
		netDevMu.Lock()
		netDevRunning = false
		netDevMu.Unlock()
		jsonOK(w, map[string]any{"new": len(fresh)})
		return
	case "settings", "accept-all":
		netDevMu.Lock()
		defer netDevMu.Unlock()
		st := netDevLoad()
		if rest == "settings" && req.Alerts != nil {
			st.Alerts = *req.Alerts
		}
		if rest == "accept-all" {
			for _, d := range st.Devices {
				d.Known = true
			}
		}
		if err := netDevSave(st); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
		return
	}
	macPart, action, _ := strings.Cut(rest, "/")
	mac, err := wolNormMAC(macPart)
	if err != nil {
		jsonErr(w, "nieprawidłowy adres MAC", http.StatusBadRequest)
		return
	}
	netDevMu.Lock()
	defer netDevMu.Unlock()
	st := netDevLoad()
	d := st.Devices[mac]
	if d == nil {
		jsonErr(w, "nie ma takiego urządzenia", http.StatusNotFound)
		return
	}
	switch action {
	case "save":
		if req.Name != nil {
			n := strings.TrimSpace(*req.Name)
			if len([]rune(n)) > 60 {
				jsonErr(w, "nazwa za długa (najwyżej 60 znaków)", http.StatusBadRequest)
				return
			}
			d.Name = n
			if n != "" {
				d.Known = true // nazwane = rozpoznane
			}
		}
		if req.Known != nil {
			d.Known = *req.Known
		}
	case "delete":
		delete(st.Devices, mac)
	default:
		jsonErr(w, "not found", http.StatusNotFound)
		return
	}
	if err := netDevSave(st); err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]string{"status": "ok"})
}
