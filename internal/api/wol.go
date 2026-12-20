package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// Wake-on-LAN: lista komputerów do budzenia; „magiczny pakiet” wysyła sam panel (UDP,
// rozgłoszenie w każdej sieci serwera) — bez programów wakeonlan/etherwake. Stan „włączony”
// sprawdzany pingiem, jeśli znany jest adres IP. Propozycje urządzeń z tablicy ARP
// i dzierżaw DHCP; adres MAC można odczytać po IP, gdy komputer jest włączony.

type WolDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	MAC  string `json:"mac"`
	IP   string `json:"ip,omitempty"`
}

type wolTarget struct {
	Local string `json:"local"` // adres serwera, z którego wysłać (pusty = dowolny)
	Bcast string `json:"broadcast"`
}

type wolNeighbor struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Hostname string `json:"hostname,omitempty"`
}

var (
	wolConfigFile = "/etc/nas-panel/wol.json"
	wolArpFile    = "/proc/net/arp"
	wolPorts      = []int{9, 7} // zwyczajowe porty magicznego pakietu
	wolMu         sync.Mutex
	wolSend       = wolSendReal
	wolTargets    = wolTargetsReal
	wolPing       = func(ctx context.Context, ip string) (bool, error) {
		err := exec.CommandContext(ctx, "ping", "-c", "1", "-W", "1", "-n", ip).Run()
		if errors.Is(err, exec.ErrNotFound) {
			return false, err
		}
		return err == nil, nil
	}
	wolLeases = func() []dhcpLease { return readDHCPLeases(readDHCPConfig()) }
)

func readWolDevices() []WolDevice {
	var c struct {
		Devices []WolDevice `json:"devices"`
	}
	if b, err := os.ReadFile(wolConfigFile); err == nil {
		json.Unmarshal(b, &c)
	}
	if c.Devices == nil {
		c.Devices = []WolDevice{}
	}
	return c.Devices
}

func writeWolDevices(ds []WolDevice) error {
	return writeJSONFile(wolConfigFile, map[string]any{"devices": ds}, 0o640)
}

// wolNormMAC: „AA-BB-CC-DD-EE-FF”, „aabb.ccdd.eeff”, „aabbccddeeff” → „aa:bb:cc:dd:ee:ff”.
func wolNormMAC(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) == 12 && !strings.ContainsAny(s, ":-.") {
		var b strings.Builder
		for i := 0; i < 12; i += 2 {
			if i > 0 {
				b.WriteByte(':')
			}
			b.WriteString(s[i : i+2])
		}
		s = b.String()
	}
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return "", errors.New("adres MAC: 6 par znaków, np. a4:bb:6d:12:34:56")
	}
	if hw.String() == "00:00:00:00:00:00" || hw.String() == "ff:ff:ff:ff:ff:ff" || hw[0]&1 == 1 {
		return "", errors.New("to nie jest adres MAC karty sieciowej")
	}
	return hw.String(), nil
}

func validateWolDevice(d *WolDevice) error {
	d.Name, d.IP = strings.TrimSpace(d.Name), strings.TrimSpace(d.IP)
	if !monNameRE.MatchString(d.Name) {
		return errors.New("nazwa: do 60 znaków (litery, cyfry, spacje i . _ - ( ) / : + &)")
	}
	mac, err := wolNormMAC(d.MAC)
	if err != nil {
		return err
	}
	d.MAC = mac
	if d.IP != "" {
		ip := net.ParseIP(d.IP)
		if ip == nil || ip.To4() == nil {
			return errors.New("adres IP: np. 192.168.1.20 (albo zostaw puste)")
		}
		d.IP = ip.To4().String()
	}
	return nil
}

// wolPacket: 6 × 0xFF, potem MAC powtórzony 16 razy.
func wolPacket(mac string) ([]byte, error) {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return nil, errors.New("nieprawidłowy adres MAC")
	}
	p := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		p = append(p, 0xff)
	}
	for i := 0; i < 16; i++ {
		p = append(p, hw...)
	}
	return p, nil
}

// wolTargetsReal: adres rozgłoszeniowy każdej sieci IPv4 serwera (z mostkami i VLAN-ami).
// Jeśli znany jest IP urządzenia — tylko sieć, w której leży (gdy taka jest).
func wolTargetsReal(deviceIP string) []wolTarget {
	var all, match []wolTarget
	ifs, _ := net.Interfaces()
	dip := net.ParseIP(deviceIP).To4()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil {
				continue
			}
			ip4, mask := n.IP.To4(), net.IP(n.Mask).To4()
			if mask == nil {
				continue
			}
			b := make(net.IP, 4)
			for i := range b {
				b[i] = ip4[i] | ^mask[i]
			}
			t := wolTarget{Local: ip4.String(), Bcast: b.String()}
			all = append(all, t)
			if dip != nil && n.Contains(dip) {
				match = append(match, t)
			}
		}
	}
	if len(match) > 0 {
		return match
	}
	return all
}

func wolSendReal(pkt []byte, targets []wolTarget) error {
	sent := 0
	var lastErr error
	send := func(local, dst string, port int) {
		var laddr *net.UDPAddr
		if local != "" {
			laddr = &net.UDPAddr{IP: net.ParseIP(local)}
		}
		c, err := net.ListenUDP("udp4", laddr)
		if err != nil {
			lastErr = err
			return
		}
		defer c.Close()
		if _, err := c.WriteToUDP(pkt, &net.UDPAddr{IP: net.ParseIP(dst), Port: port}); err != nil {
			lastErr = err
			return
		}
		sent++
	}
	for _, t := range targets {
		for _, port := range wolPorts {
			send(t.Local, t.Bcast, port)
		}
	}
	if len(targets) == 0 {
		send("", "255.255.255.255", wolPorts[0])
	}
	if sent == 0 {
		if lastErr != nil {
			return fmt.Errorf("nie udało się wysłać pakietu: %v", lastErr)
		}
		return errors.New("serwer nie ma żadnej sieci IPv4 do rozgłoszenia")
	}
	return nil
}

// wolArp: sąsiedzi z tablicy ARP (tylko kompletne wpisy).
func wolArp() []wolNeighbor {
	b, err := os.ReadFile(wolArpFile)
	if err != nil {
		return nil
	}
	var out []wolNeighbor
	for _, l := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(l)
		if len(f) < 6 || f[2] != "0x2" {
			continue
		}
		if mac, err := wolNormMAC(f[3]); err == nil {
			out = append(out, wolNeighbor{IP: f[0], MAC: mac})
		}
	}
	return out
}

// wolOnline: ping równolegle (1 s); nil = nie da się sprawdzić (brak IP / brak programu ping).
func wolOnline(ds []WolDevice) map[string]*bool {
	out := map[string]*bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, d := range ds {
		if d.IP == "" {
			continue
		}
		wg.Add(1)
		go func(d WolDevice) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			ok, err := wolPing(ctx, d.IP)
			cancel()
			if err != nil {
				return
			}
			mu.Lock()
			out[d.ID] = &ok
			mu.Unlock()
		}(d)
	}
	wg.Wait()
	return out
}

// ── HTTP ─────────────────────────────────────────────────────────────────────

// GET  /api/wol                  urządzenia + stan (ping)
// GET  /api/wol/discover         propozycje z ARP i DHCP
// GET  /api/wol/lookup?ip=       adres MAC włączonego urządzenia
// GET  /api/wol/<id>/status      czy już odpowiada (po budzeniu)
// POST /api/wol                  zapis (nowe albo zmiana)
// POST /api/wol/<id>/wake        obudź
// POST /api/wol/<id>/delete      usuń
func (s *Server) handleWoL(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/wol"), "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		ds := readWolDevices()
		jsonOK(w, map[string]any{"devices": ds, "online": wolOnline(ds), "networks": wolTargets("")})
		return
	case rest == "" && r.Method == http.MethodPost:
		wolSave(w, r)
		return
	case rest == "discover" && r.Method == http.MethodGet:
		jsonOK(w, map[string]any{"neighbors": wolDiscover()})
		return
	case rest == "lookup" && r.Method == http.MethodGet:
		wolLookup(w, r)
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	var dev *WolDevice
	devs := readWolDevices()
	for i := range devs {
		if devs[i].ID == id {
			dev = &devs[i]
		}
	}
	if dev == nil {
		jsonErr(w, "nie ma takiego urządzenia", http.StatusNotFound)
		return
	}
	switch {
	case action == "status" && r.Method == http.MethodGet:
		on := wolOnline([]WolDevice{*dev})[dev.ID]
		jsonOK(w, map[string]any{"online": on})
	case action == "wake" && r.Method == http.MethodPost:
		pkt, err := wolPacket(dev.MAC)
		if err == nil {
			err = wolSend(pkt, wolTargets(dev.IP))
		}
		if err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]any{"status": "ok", "can_check": dev.IP != ""})
	case action == "delete" && r.Method == http.MethodPost:
		wolMu.Lock()
		defer wolMu.Unlock()
		kept := []WolDevice{}
		for _, x := range readWolDevices() {
			if x.ID != id {
				kept = append(kept, x)
			}
		}
		if err := writeWolDevices(kept); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "not found", http.StatusNotFound)
	}
}

func wolSave(w http.ResponseWriter, r *http.Request) {
	var d WolDevice
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&d); err != nil {
		jsonErr(w, "nieprawidłowe dane", http.StatusBadRequest)
		return
	}
	if err := validateWolDevice(&d); err != nil {
		jsonErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	wolMu.Lock()
	defer wolMu.Unlock()
	devs := readWolDevices()
	idx := -1
	for i, x := range devs {
		if d.ID != "" && x.ID == d.ID {
			idx = i
			continue
		}
		if strings.EqualFold(x.Name, d.Name) {
			jsonErr(w, "urządzenie o nazwie „"+d.Name+"” już jest", http.StatusBadRequest)
			return
		}
		if x.MAC == d.MAC {
			jsonErr(w, "ten adres MAC ma już „"+x.Name+"”", http.StatusBadRequest)
			return
		}
	}
	if d.ID != "" && idx < 0 {
		jsonErr(w, "nie ma takiego urządzenia", http.StatusNotFound)
		return
	}
	if idx < 0 {
		if len(devs) >= 100 {
			jsonErr(w, "najwyżej 100 urządzeń", http.StatusBadRequest)
			return
		}
		b := make([]byte, 6)
		rand.Read(b)
		d.ID = hex.EncodeToString(b)
		devs = append(devs, d)
	} else {
		devs[idx] = d
	}
	if err := writeWolDevices(devs); err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"status": "ok", "device": d})
}

// wolDiscover: urządzenia widoczne w sieci, których jeszcze nie ma na liście; nazwy z DHCP.
func wolDiscover() []wolNeighbor {
	known := map[string]bool{}
	for _, d := range readWolDevices() {
		known[d.MAC] = true
	}
	if ifs, err := net.Interfaces(); err == nil {
		for _, i := range ifs {
			known[i.HardwareAddr.String()] = true // własne karty serwera
		}
	}
	by := map[string]*wolNeighbor{}
	for _, n := range wolArp() {
		n := n
		by[n.MAC] = &n
	}
	for _, l := range wolLeases() {
		mac, err := wolNormMAC(l.MAC)
		if err != nil {
			continue
		}
		host := l.Hostname
		if host == "*" {
			host = ""
		}
		if n := by[mac]; n != nil {
			if n.Hostname == "" {
				n.Hostname = host
			}
		} else {
			by[mac] = &wolNeighbor{IP: l.IP, MAC: mac, Hostname: host}
		}
	}
	out := []wolNeighbor{}
	for mac, n := range by {
		if !known[mac] {
			out = append(out, *n)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Hostname == "") != (out[j].Hostname == "") {
			return out[i].Hostname != ""
		}
		a, b := net.ParseIP(out[i].IP).To4(), net.ParseIP(out[j].IP).To4()
		if a == nil || b == nil {
			return out[i].IP < out[j].IP
		}
		return ip4ToU(a) < ip4ToU(b)
	})
	return out
}

// wolLookup: ping (żeby wpis trafił do ARP), potem odczyt adresu MAC.
func wolLookup(w http.ResponseWriter, r *http.Request) {
	ip := net.ParseIP(strings.TrimSpace(r.URL.Query().Get("ip"))).To4()
	if ip == nil {
		jsonErr(w, "podaj adres IP, np. 192.168.1.20", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	wolPing(ctx, ip.String())
	cancel()
	for _, n := range wolArp() {
		if n.IP == ip.String() {
			jsonOK(w, map[string]any{"mac": n.MAC})
			return
		}
	}
	jsonErr(w, "nie widać urządzenia pod tym adresem — musi być włączone i w tej samej sieci co serwer", http.StatusNotFound)
}
