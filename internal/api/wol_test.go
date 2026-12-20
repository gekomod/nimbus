package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func wolSetup(t *testing.T) (*[][]wolTarget, *[][]byte) {
	t.Helper()
	dir := t.TempDir()
	oldCfg, oldArp, oldSend, oldTargets, oldPing, oldLeases := wolConfigFile, wolArpFile, wolSend, wolTargets, wolPing, wolLeases
	wolConfigFile, wolArpFile = filepath.Join(dir, "wol.json"), filepath.Join(dir, "arp")
	sentTo, pkts := &[][]wolTarget{}, &[][]byte{}
	wolSend = func(p []byte, ts []wolTarget) error {
		*pkts = append(*pkts, p)
		*sentTo = append(*sentTo, ts)
		return nil
	}
	wolTargets = func(ip string) []wolTarget {
		if strings.HasPrefix(ip, "10.0.0.") {
			return []wolTarget{{"10.0.0.2", "10.0.0.255"}}
		}
		return []wolTarget{{"192.168.1.5", "192.168.1.255"}, {"10.0.0.2", "10.0.0.255"}}
	}
	wolPing = func(ctx context.Context, ip string) (bool, error) { return ip == "192.168.1.20", nil }
	wolLeases = func() []dhcpLease {
		return []dhcpLease{{IP: "192.168.1.20", MAC: "A4:BB:6D:12:34:56", Hostname: "komputer-ani"}, {IP: "192.168.1.40", MAC: "00:11:22:33:44:55", Hostname: "telewizor"}}
	}
	os.WriteFile(wolArpFile, []byte("IP address       HW type     Flags       HW address            Mask     Device\n"+
		"192.168.1.20     0x1         0x2         a4:bb:6d:12:34:56     *        br0\n"+
		"192.168.1.30     0x1         0x2         3c:7c:3f:aa:bb:cc     *        br0\n"+
		"192.168.1.99     0x1         0x0         00:00:00:00:00:00     *        br0\n"), 0o644)
	t.Cleanup(func() {
		wolConfigFile, wolArpFile, wolSend, wolTargets, wolPing, wolLeases = oldCfg, oldArp, oldSend, oldTargets, oldPing, oldLeases
	})
	return sentTo, pkts
}

func TestWoLPacketAndMAC(t *testing.T) {
	for in, want := range map[string]string{"A4-BB-6D-12-34-56": "a4:bb:6d:12:34:56", "a4bb6d123456": "a4:bb:6d:12:34:56", "a4bb.6d12.3456": "a4:bb:6d:12:34:56", " a4:bb:6d:12:34:56 ": "a4:bb:6d:12:34:56"} {
		if got, err := wolNormMAC(in); err != nil || got != want {
			t.Errorf("%q → %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "a4:bb:6d:12:34", "ff:ff:ff:ff:ff:ff", "00:00:00:00:00:00", "01:00:5e:00:00:01", "zz:bb:6d:12:34:56", "00:00:00:00:fe:80:00:00:00:00:00:00:00:00:00:00:00:00:00:00"} {
		if _, err := wolNormMAC(bad); err == nil {
			t.Errorf("przeszło: %q", bad)
		}
	}
	p, err := wolPacket("a4:bb:6d:12:34:56")
	if err != nil || len(p) != 102 || !bytes.Equal(p[:6], []byte{255, 255, 255, 255, 255, 255}) {
		t.Fatalf("pakiet: %v %x", err, p)
	}
	mac := []byte{0xa4, 0xbb, 0x6d, 0x12, 0x34, 0x56}
	for i := 0; i < 16; i++ {
		if !bytes.Equal(p[6+i*6:12+i*6], mac) {
			t.Fatalf("powtórzenie %d: %x", i, p[6+i*6:12+i*6])
		}
	}
}

// Prawdziwe wysłanie przez UDP na lokalny port — pakiet dochodzi w całości.
func TestWoLSendRealDelivers(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	defer c.Close()
	oldPorts := wolPorts
	wolPorts = []int{c.LocalAddr().(*net.UDPAddr).Port}
	defer func() { wolPorts = oldPorts }()
	pkt, _ := wolPacket("a4:bb:6d:12:34:56")
	if err := wolSendReal(pkt, []wolTarget{{Local: "127.0.0.1", Bcast: "127.0.0.1"}}); err != nil {
		t.Fatalf("wolSendReal: %v", err)
	}
	buf := make([]byte, 200)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := c.ReadFromUDP(buf)
	if err != nil || !bytes.Equal(buf[:n], pkt) {
		t.Fatalf("odebrano %d bajtów: %v", n, err)
	}
}

func TestWoLHandler(t *testing.T) {
	sentTo, pkts := wolSetup(t)
	s := &Server{}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleWoL(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := call("POST", "/api/wol", `{"name":"Komputer Ani","mac":"A4-BB-6D-12-34-56","ip":"192.168.1.20"}`)
	var saved struct{ Device WolDevice }
	json.Unmarshal(rec.Body.Bytes(), &saved)
	if rec.Code != 200 || saved.Device.MAC != "a4:bb:6d:12:34:56" {
		t.Fatalf("zapis: %s", rec.Body)
	}
	if rec := call("POST", "/api/wol", `{"name":"Inny","mac":"a4bb6d123456"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "Komputer Ani") {
		t.Fatalf("ten sam MAC: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/wol", `{"name":"Serwer gier","mac":"3c:7c:3f:aa:bb:cc","ip":"10.0.0.7"}`); rec.Code != 200 {
		t.Fatalf("drugi: %s", rec.Body)
	}
	if rec := call("POST", "/api/wol", `{"name":"X","mac":"3c:7c:3f:aa:bb:01","ip":"fe80::1"}`); rec.Code != 400 {
		t.Fatalf("IPv6: %d", rec.Code)
	}
	// stan: ping
	rec = call("GET", "/api/wol", "")
	var g struct {
		Devices []WolDevice
		Online  map[string]*bool
	}
	json.Unmarshal(rec.Body.Bytes(), &g)
	if len(g.Devices) != 2 || g.Online[saved.Device.ID] == nil || !*g.Online[saved.Device.ID] || *g.Online[g.Devices[1].ID] {
		t.Fatalf("GET: %s", rec.Body)
	}
	// budzenie: pakiet z właściwym MAC, tylko do sieci urządzenia
	rec = call("POST", "/api/wol/"+g.Devices[1].ID+"/wake", "")
	if rec.Code != 200 || len(*pkts) != 1 || !bytes.Equal((*pkts)[0][6:12], []byte{0x3c, 0x7c, 0x3f, 0xaa, 0xbb, 0xcc}) || len((*sentTo)[0]) != 1 || (*sentTo)[0][0].Bcast != "10.0.0.255" {
		t.Fatalf("budzenie: %d %v", rec.Code, *sentTo)
	}
	// propozycje: bez zapisanych, z nazwami z DHCP, bez niepełnych wpisów ARP
	call("POST", "/api/wol/"+g.Devices[1].ID+"/delete", "")
	rec = call("GET", "/api/wol/discover", "")
	var d struct{ Neighbors []wolNeighbor }
	json.Unmarshal(rec.Body.Bytes(), &d)
	if len(d.Neighbors) != 2 || d.Neighbors[0].Hostname != "telewizor" || d.Neighbors[1].MAC != "3c:7c:3f:aa:bb:cc" {
		t.Fatalf("propozycje: %+v", d.Neighbors)
	}
	// MAC po IP
	rec = call("GET", "/api/wol/lookup?ip=192.168.1.30", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "3c:7c:3f:aa:bb:cc") {
		t.Fatalf("lookup: %s", rec.Body)
	}
	if rec := call("GET", "/api/wol/lookup?ip=192.168.1.77", ""); rec.Code != 404 {
		t.Fatalf("lookup brak: %d", rec.Code)
	}
	if rec := call("POST", "/api/wol/nie-ma/wake", ""); rec.Code != 404 {
		t.Fatalf("nieznane: %d", rec.Code)
	}
}
