package api

import (
	"encoding/json"
 "context"
 "net"
 "os/exec"
 "time"
	"fmt"
	"net/http"
	"nimbus/internal/sys"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var ifaceNameRE = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,32}$`)
var hostsNameRE = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,252})$`)

func validIface(name string) bool {
	return ifaceNameRE.MatchString(name) && name != "lo"
}

func (s *Server) handleNetworkOverview(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"hostname": sys.Hostname(), "interfaces": sys.AllNetInterfaces()})
}

func (s *Server) handleNetworkInterfaces(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"interfaces": sys.AllNetInterfaces()})
}

// A network operation has a total budget, including DHCP fallbacks.
func networkCommand(ctx context.Context, name string, args ...string) (string,error) {
 limit:=5*time.Second
 if name=="nmcli" || name=="dhclient" {limit=12*time.Second}
 child,cancel:=context.WithTimeout(ctx,limit);defer cancel()
 cmd:=exec.CommandContext(child,name,args...);cmd.WaitDelay=time.Second
 out,err:=cmd.CombinedOutput()
 if child.Err()!=nil {return strings.TrimSpace(string(out)),fmt.Errorf("%s: przekroczono czas oczekiwania; sprawdź aktualny stan interfejsu",name)}
 return strings.TrimSpace(string(out)),err
}

func (s *Server) handleNetworkInterfaceDetail(w http.ResponseWriter, r *http.Request) {
	// /network/interfaces/details/:interface  or  /network/interfaces/details/:interface/speedtest
	suffix := pathSuffix(r, "/network/interfaces/details/")
	parts  := strings.SplitN(suffix, "/", 2)
	iface  := parts[0]
	sub    := ""
	if len(parts) > 1 { sub = parts[1] }
	if !validIface(iface) { jsonErr(w, "nieprawidłowa nazwa interfejsu", http.StatusBadRequest); return }

	if sub == "speedtest" {
		if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
		out, err := runCmd("speedtest", "--interface="+iface, "--format=json")
		if err != nil { jsonErr(w, "speedtest failed: "+err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, json.RawMessage(safeJSON(out)))
		return
	}

 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
 runCmd:=func(name string,args ...string)(string,error){return networkCommand(ctx,name,args...)}

	switch r.Method {
	case http.MethodGet:
		addr, err := runCmd("ip", "addr", "show", "dev", iface)
        if err!=nil {jsonErr(w,addr+" "+err.Error(),502);return}
		stats, err := runCmd("ip", "-s", "link", "show", "dev", iface)
        if err!=nil {jsonErr(w,stats+" "+err.Error(),502);return}
		jsonOK(w, map[string]any{"interface": iface, "addr": addr, "stats": stats})
	case http.MethodPost:
        if !networkChanges.TryLock() {jsonErr(w,"Trwa inna zmiana sieci. Poczekaj na jej wynik.",409);return}; defer networkChanges.Unlock()
        if networkChanges.Pending!=nil {jsonErr(w,"najpierw potwierdź lub cofnij zmianę sieci",409);return}
		var req struct { Action, IP, Prefix, Mode, Gateway, DNS, VLAN string; MTU int }
		if json.NewDecoder(r.Body).Decode(&req) != nil { jsonErr(w,"nieprawidłowe dane",400); return }
		if _, err := os.Stat("/sys/class/net/"+iface); err != nil { jsonErr(w,"interfejs nie istnieje",404); return }
        if req.Action=="configure" || req.Action=="set-ip" {
         if req.Prefix=="" {req.Prefix="24"}
         if req.Action=="set-ip" || req.Mode!="dhcp" {ip,_,e:=net.ParseCIDR(req.IP+"/"+req.Prefix);if e!=nil || ip.To4()==nil {jsonErr(w,"Nieprawidłowy adres IPv4 lub maska",400);return}}
         if req.MTU!=0 && (req.MTU<576 || req.MTU>9216) {jsonErr(w,"MTU poza zakresem 576–9216",400);return}
         if req.Gateway!="" && net.ParseIP(req.Gateway)==nil {jsonErr(w,"Nieprawidłowa brama",400);return}
         for _,dns:=range strings.Fields(strings.ReplaceAll(req.DNS,","," ")) {if net.ParseIP(dns)==nil {jsonErr(w,"Nieprawidłowy adres DNS",400);return}}
         if req.Mode!="dhcp" && req.DNS!="" {if _,e:=exec.LookPath("resolvectl");e!=nil {jsonErr(w,"DNS nie został zapisany: brak resolvectl",400);return}}
        }
		var out string; var err error
		switch req.Action {
		case "up":   out, err = runCmd("ip", "link", "set", "dev", iface, "up")
		case "down": out, err = runCmd("ip", "link", "set", "dev", iface, "down")
		case "set-ip":
			if req.IP == "" { jsonErr(w,"adres IP jest wymagany",400); return }
			if req.Prefix == "" { req.Prefix="24" }
			out, err = runCmd("ip", "addr", "replace", req.IP+"/"+req.Prefix, "dev", iface)
		case "configure":
			target := iface
			if req.VLAN != "" {
				vid, e := strconv.Atoi(req.VLAN); if e != nil || vid < 1 || vid > 4094 { jsonErr(w,"VLAN musi mieć wartość 1–4094",400); return }
				target = iface+"."+req.VLAN
				if _, e := os.Stat("/sys/class/net/"+target); e != nil { if out,err=runCmd("ip","link","add","link",iface,"name",target,"type","vlan","id",req.VLAN);err!=nil{break} }
			}
			if req.MTU > 0 { if req.MTU < 576 || req.MTU > 9216 { jsonErr(w,"MTU poza zakresem 576–9216",400);return }; if out,err=runCmd("ip","link","set","dev",target,"mtu",strconv.Itoa(req.MTU));err!=nil{break} }
			if out,err=runCmd("ip","link","set","dev",target,"up");err!=nil{break}
			if req.Mode == "dhcp" {
				attempted := false
				for _, client := range []struct{name string; args []string}{
					{"networkctl", []string{"renew", target}},
					{"nmcli", []string{"--wait", "10", "device", "connect", target}},
					{"dhclient", []string{"-1", "-v", target}},
				} {
					if ctx.Err()!=nil {err=fmt.Errorf("Przekroczono łączny limit 20 sekund konfiguracji DHCP");break}
                    if _,e:=exec.LookPath(client.name);e!=nil {continue}
					attempted = true
					out,err=runCmd(client.name,client.args...)
					if err == nil { break }
				}
				if !attempted { err=fmt.Errorf("brak klienta DHCP: networkctl, nmcli lub dhclient") }
			} else {
				if req.IP == "" { jsonErr(w,"adres IP jest wymagany",400);return }; if req.Prefix==""{req.Prefix="24"}
				if out,err=runCmd("ip","addr","replace",req.IP+"/"+req.Prefix,"dev",target);err!=nil{break}
				if req.Gateway!="" { out,err=runCmd("ip","route","replace","default","via",req.Gateway,"dev",target);if err!=nil{break} }
				if req.DNS!="" { dnsArgs:=append([]string{"dns",target},strings.Fields(strings.ReplaceAll(req.DNS,","," "))...);out,err=runCmd("resolvectl",dnsArgs...) }
			}
		default: jsonErr(w,"nieznana akcja",400); return
		}
		if err != nil { jsonErr(w,strings.TrimSpace(out+" "+err.Error()),500);return }
		real := ifaceLinkState(iface)
		jsonOK(w, map[string]string{"status": "ok", "state":real, "output":out, "message":"Polecenia konfiguracji wykonane. Sprawdź adres i stan połączenia."})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleNetworkInterfaceAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { Name, Type string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	if !validIface(req.Name) { jsonErr(w,"nieprawidłowa nazwa interfejsu",400);return }
	if req.Type == "" { req.Type = "dummy" }
	if _, err := runCmd("ip", "link", "add", req.Name, "type", req.Type); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleNetworkInterfaceRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	iface := pathSuffix(r, "/network/interfaces/remove/")
	if !validIface(iface) { jsonErr(w,"nieprawidłowa nazwa interfejsu",400);return }
	if _, err := runCmd("ip", "link", "delete", iface); err != nil { jsonErr(w,err.Error(),500);return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleFirewallStatus(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("ufw", "status", "verbose")
	jsonOK(w, map[string]any{"active": strings.Contains(out, "Status: active"), "output": out})
}

func (s *Server) handleFirewallStatusAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	action := pathSuffix(r, "/network/firewall/status/")
	var out string
	var err error
	switch action {
	case "enable":  out, err = runCmd("ufw", "--force", "enable")
	case "disable": out, err = runCmd("ufw", "disable")
	case "reload":  out, err = runCmd("ufw", "reload")
	default: jsonErr(w, "unknown action: "+action, http.StatusBadRequest); return
	}
	if err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleFirewallRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out, _ := runCmd("ufw", "status", "numbered")
		var rules []string
		for _, l := range strings.Split(out, "\n") { if strings.HasPrefix(l, "[") { rules = append(rules, strings.TrimSpace(l)) } }
		jsonOK(w, map[string]any{"rules": rules, "raw": out})
	case http.MethodPost:
		var req struct { Action, Port, Proto, From, Comment string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		if !validUFWAction(req.Action) { jsonErr(w, "nieprawidłowa akcja (allow, deny, reject, limit)", http.StatusBadRequest); return }
		args := []string{req.Action}
		if req.From != "" { args = append(args, "from", req.From) }
		if req.Port != "" { args = append(args, "to", "any", "port", req.Port) }
		if req.Proto != "" { args = append(args, "proto", req.Proto) }
		if req.Comment != "" { args = append(args, "comment", req.Comment) }
		if out, err := runCmd("ufw", args...); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func validUFWAction(a string) bool { return a == "allow" || a == "deny" || a == "reject" || a == "limit" }

func (s *Server) handleFirewallRuleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	id := pathSuffix(r, "/network/firewall/rules/")
	if n, err := strconv.Atoi(id); err != nil || n < 1 { jsonErr(w, "nieprawidłowy numer reguły", http.StatusBadRequest); return }
	if out, err := runCmd("ufw", "--force", "delete", id); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleFirewallStats(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("ufw", "status", "verbose")
	jsonOK(w, map[string]string{"raw": out})
}

func (s *Server) handleIPTablesRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out, _ := runCmd("iptables", "-L", "-n", "-v", "--line-numbers")
		jsonOK(w, map[string]string{"raw": out})
	case http.MethodPost:
		var req struct { Chain, Rule, Action string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		act := req.Action; if act == "" { act = "-A" }
		// Tylko dodawanie/wstawianie reguł — wcześniej akcja "-F"/"-X" czyściła całe łańcuchy.
		if act != "-A" && act != "-I" { jsonErr(w, "nieprawidłowa akcja (-A lub -I)", http.StatusBadRequest); return }
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,28}$`).MatchString(req.Chain) { jsonErr(w, "nieprawidłowy łańcuch", http.StatusBadRequest); return }
		args := append([]string{act, req.Chain}, strings.Fields(req.Rule)...)
		if out, err := runCmd("iptables", args...); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleIPTablesRuleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	suffix := pathSuffix(r, "/network/iptables/rules/")
	parts := strings.SplitN(suffix, "/", 2)
	if len(parts) < 2 { jsonErr(w, "chain and number required", http.StatusBadRequest); return }
	if r.Method != http.MethodDelete && r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	if n, err := strconv.Atoi(parts[1]); err != nil || n < 1 || !regexp.MustCompile(`^[A-Za-z0-9_-]{1,28}$`).MatchString(parts[0]) {
		jsonErr(w, "nieprawidłowy łańcuch lub numer reguły", http.StatusBadRequest); return
	}
	if out, err := runCmd("iptables", "-D", parts[0], parts[1]); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleNetDockerDebugRules(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("iptables", "-L", "DOCKER-USER", "-n", "-v")
	jsonOK(w, map[string]string{"raw": out})
}

func (s *Server) handleNetDockerStatus(w http.ResponseWriter, r *http.Request) {
	after, _ := runCmd("cat", "/etc/ufw/after.rules")
	jsonOK(w, map[string]any{"docker_installed": isInstalled("docker"), "ufw_docker_installed": strings.Contains(after, "DOCKER")})
}

func (s *Server) handleNetDockerInstallUFW(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	// Wcześniej zwracało sukces bez wykonania czegokolwiek.
	jsonErr(w, "Automatyczna instalacja ufw-docker nie jest obsługiwana — skonfiguruj /etc/ufw/after.rules ręcznie", http.StatusNotImplemented)
}

func (s *Server) handleNetDockerContainers(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("docker", "ps", "--format", "{{json .}}")
	var conts []json.RawMessage
	for _, l := range strings.Split(out, "\n") { if l = strings.TrimSpace(l); l != "" { conts = append(conts, json.RawMessage(l)) } }
	jsonOK(w, map[string]any{"containers": conts})
}

func (s *Server) handleNetDockerUFWRule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct { Action, Port, IP string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	if !validUFWAction(req.Action) { jsonErr(w, "nieprawidłowa akcja (allow, deny, reject, limit)", http.StatusBadRequest); return }
	args := []string{req.Action}
	if req.IP != "" { args = append(args, "from", req.IP) }
	if req.Port != "" { args = append(args, "to", "any", "port", req.Port) }
	if out, err := runCmd("ufw", args...); err != nil { jsonErr(w, dockerCommandError(out, err), http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleNetDockerUFWRules(w http.ResponseWriter, r *http.Request) {
	out, _ := runCmd("ufw", "status", "numbered")
	var rules []string
	for _, l := range strings.Split(out, "\n") { if strings.Contains(strings.ToLower(l), "docker") { rules = append(rules, l) } }
	jsonOK(w, map[string]any{"rules": rules})
}

func (s *Server) handleSpeedtestStatus(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, map[string]any{"installed": isInstalled("speedtest")})
}

func (s *Server) handleSpeedtestInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	// TODO: instalacja w tle bez raportowania błędu (fire-and-forget) — stan sprawdza /status.
	go runCmd("bash", "-c", "curl -s https://packagecloud.io/install/repositories/ookla/speedtest-cli/script.deb.sh | bash && apt-get install -y speedtest")
	jsonOK(w, map[string]string{"status": "ok", "message": "Installing speedtest..."})
}

func (s *Server) handleSpeedtestServers(w http.ResponseWriter, r *http.Request) {
	out, err := runCmd("speedtest", "--servers", "--format=json")
	if err != nil { jsonOK(w, map[string]any{"servers": []any{}}); return }
	jsonOK(w, json.RawMessage(safeJSON(out)))
}

func (s *Server) handleSpeedtestQuick(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("speedtest", "--format=json")
	if err != nil { jsonErr(w, "speedtest failed: "+err.Error(), http.StatusInternalServerError); return }
	jsonOK(w, json.RawMessage(safeJSON(out)))
}

// ── DHCP (dnsmasq) ────────────────────────────────────────────────────────────

func (s *Server) handleDHCPLeases(w http.ResponseWriter, r *http.Request) {
	// Dzierżawy z /var/lib/misc/dnsmasq.leases
	data, err := os.ReadFile("/var/lib/misc/dnsmasq.leases")
	if err != nil {
		// Spróbuj alternatywnej lokalizacji
		data, err = os.ReadFile("/var/lib/dnsmasq/dnsmasq.leases")
	}

	var leases []map[string]any
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 4 { continue }
			leases = append(leases, map[string]any{
				"expires":  fields[0],
				"mac":      fields[1],
				"ip":       fields[2],
				"hostname": fields[3],
				"static":   false,
			})
		}
	}

	// Sprawdź czy dnsmasq jest zainstalowany
	_, errDns := runCmd("which", "dnsmasq")
	installed := errDns == nil

	if leases == nil { leases = []map[string]any{} }
	jsonOK(w, map[string]any{
		"leases":    leases,
		"installed": installed,
		"running":   serviceActive("dnsmasq"),
	})
}

func (s *Server) handleDHCPConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		conf, _ := os.ReadFile("/etc/dnsmasq.conf")
		jsonOK(w, map[string]any{"config": string(conf)})
	case http.MethodPost:
		var req struct {
			RangeStart string `json:"range_start"`
			RangeEnd   string `json:"range_end"`
			LeaseTime  string `json:"lease_time"`
			Gateway    string `json:"gateway"`
			DNS        string `json:"dns"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		if req.RangeStart == "" || req.RangeEnd == "" {
			jsonErr(w, "range_start i range_end są wymagane", http.StatusBadRequest); return
		}
		if net.ParseIP(req.RangeStart) == nil || net.ParseIP(req.RangeEnd) == nil || (req.Gateway != "" && net.ParseIP(req.Gateway) == nil) {
			jsonErr(w, "nieprawidłowy adres IP", http.StatusBadRequest); return
		}
		for _, d := range strings.Split(req.DNS, ",") {
			if d = strings.TrimSpace(d); d != "" && net.ParseIP(d) == nil { jsonErr(w, "nieprawidłowy serwer DNS", http.StatusBadRequest); return }
		}
		if req.LeaseTime == "" { req.LeaseTime = "12h" }
		if !regexp.MustCompile(`^([0-9]+[smhdw]?|infinite)$`).MatchString(req.LeaseTime) { jsonErr(w, "nieprawidłowy czas dzierżawy (np. 12h)", http.StatusBadRequest); return }
		entry := fmt.Sprintf("dhcp-range=%s,%s,%s\n", req.RangeStart, req.RangeEnd, req.LeaseTime)
		if req.Gateway != "" { entry += fmt.Sprintf("dhcp-option=3,%s\n", req.Gateway) }
		if req.DNS != ""     { entry += fmt.Sprintf("dhcp-option=6,%s\n", req.DNS) }

		// Zastąp tylko dhcp-range i dhcp-option=3/6. Wcześniej usuwane były WSZYSTKIE
		// linie dhcp-*, w tym statyczne dzierżawy (dhcp-host), a powłoka dostawała dane wejściowe.
		conf, _ := os.ReadFile("/etc/dnsmasq.conf")
		var kept []string
		for _, l := range strings.Split(strings.TrimRight(string(conf), "\n"), "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "dhcp-range=") || strings.HasPrefix(t, "dhcp-option=3,") || strings.HasPrefix(t, "dhcp-option=6,") { continue }
			kept = append(kept, l)
		}
		data := strings.Join(kept, "\n") + "\n" + entry
		if err := os.WriteFile("/etc/dnsmasq.conf.nimbus-tmp", []byte(data), 0644); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		if err := os.Rename("/etc/dnsmasq.conf.nimbus-tmp", "/etc/dnsmasq.conf"); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		if out, err := runCmd("systemctl", "restart", "dnsmasq"); err != nil { jsonErr(w, "zapisano, ale restart dnsmasq nie powiódł się: "+dockerCommandError(out, err), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDHCPInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	out, err := runCmd("apt-get", "install", "-y", "dnsmasq")
	if err != nil { jsonErr(w, "instalacja nieudana: "+out, http.StatusInternalServerError); return }
	jsonOK(w, map[string]string{"status": "ok"})
}

// ── DNS ───────────────────────────────────────────────────────────────────────

func (s *Server) handleDNSStatus(w http.ResponseWriter, r *http.Request) {
	_, errDns := runCmd("which", "dnsmasq")
	dnsmasqOk := errDns == nil

	// Odczytaj aktualny resolv.conf
	resolvData, _ := os.ReadFile("/etc/resolv.conf")
	var upstream []string
	for _, line := range strings.Split(string(resolvData), "\n") {
		if strings.HasPrefix(line, "nameserver ") {
			upstream = append(upstream, strings.TrimPrefix(line, "nameserver "))
		}
	}

	// Odczytaj /etc/hosts
	hostsData, _ := os.ReadFile("/etc/hosts")
	var hosts []map[string]string
	for _, line := range strings.Split(string(hostsData), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") { continue }
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			hosts = append(hosts, map[string]string{
				"ip": fields[0], "name": strings.Join(fields[1:], " "),
			})
		}
	}

	if upstream == nil { upstream = []string{} }
	if hosts == nil    { hosts = []map[string]string{} }

	jsonOK(w, map[string]any{
		"dnsmasq_installed": dnsmasqOk,
		"dnsmasq_running":   serviceActive("dnsmasq"),
		"upstream":          upstream,
		"hosts":             hosts,
		"resolv_conf":       string(resolvData),
	})
}

func (s *Server) handleDNSHosts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var req struct {
			IP   string `json:"ip"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
		if req.IP == "" || req.Name == "" {
			jsonErr(w, "ip i name są wymagane", http.StatusBadRequest); return
		}
		if net.ParseIP(req.IP) == nil || !hostsNameRE.MatchString(req.Name) {
			jsonErr(w, "nieprawidłowy adres IP lub nazwa hosta", http.StatusBadRequest); return
		}
		entry := fmt.Sprintf("\n%s\t%s", req.IP, req.Name)
		f, err := os.OpenFile("/etc/hosts", os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		_, werr := f.WriteString(entry)
		f.Close()
		if werr != nil { jsonErr(w, werr.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	case http.MethodDelete:
		var req struct{ Name string `json:"name"` }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !hostsNameRE.MatchString(req.Name) { jsonErr(w, "nieprawidłowa nazwa hosta", http.StatusBadRequest); return }
		data, err := os.ReadFile("/etc/hosts")
		if err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		var kept []string
		removed := false
		for _, l := range strings.Split(string(data), "\n") {
			f := strings.Fields(l)
			if len(f) >= 2 && !strings.HasPrefix(f[0], "#") && f[len(f)-1] == req.Name && f[0] != "127.0.0.1" && f[0] != "::1" { removed = true; continue }
			kept = append(kept, l)
		}
		if !removed { jsonErr(w, "nie znaleziono wpisu", http.StatusNotFound); return }
		if err := os.WriteFile("/etc/hosts", []byte(strings.Join(kept, "\n")), 0644); err != nil { jsonErr(w, err.Error(), http.StatusInternalServerError); return }
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleDNSUpstream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { jsonErr(w, "method not allowed", http.StatusMethodNotAllowed); return }
	var req struct{ Servers []string `json:"servers"` }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil { jsonErr(w, "invalid request", http.StatusBadRequest); return }
	if len(req.Servers) == 0 { jsonErr(w, "servers wymagane", http.StatusBadRequest); return }
	for _, srv := range req.Servers {
		if t := strings.TrimSpace(srv); t != "" && net.ParseIP(t) == nil { jsonErr(w, "nieprawidłowy adres serwera DNS: "+t, http.StatusBadRequest); return }
	}

	// Zapisz do /etc/resolv.conf
	content := "# Wygenerowane przez Nimbus\n"
	for _, srv := range req.Servers {
		if strings.TrimSpace(srv) != "" {
			content += fmt.Sprintf("nameserver %s\n", strings.TrimSpace(srv))
		}
	}
	if err := os.WriteFile("/etc/resolv.conf", []byte(content), 0644); err != nil {
		jsonErr(w, err.Error(), http.StatusInternalServerError); return
	}

	// Jeśli dnsmasq działa — też zaktualizuj
	if serviceActive("dnsmasq") {
		if out, err := runCmd("systemctl", "restart", "dnsmasq"); err != nil { jsonErr(w, "Zapisano resolv.conf, ale restart dnsmasq nie powiódł się: "+dockerCommandError(out, err), http.StatusInternalServerError); return }
	}
	jsonOK(w, map[string]string{"status": "ok"})
}

// ── Fail2Ban ──────────────────────────────────────────────────────────────────

func (s *Server) handleFail2BanStatus(w http.ResponseWriter, r *http.Request) {
	// Sprawdź czy fail2ban jest zainstalowany
	_, err := runCmd("which", "fail2ban-client")
	if err != nil {
		jsonOK(w, map[string]any{"installed": false, "jails": []any{}})
		return
	}

	running := serviceActive("fail2ban")

	if !running {
		jsonOK(w, map[string]any{"installed": true, "running": false, "jails": []any{}})
		return
	}

	// Pobierz listę jails
	out, err := runCmd("fail2ban-client", "status")
	if err != nil {
		jsonOK(w, map[string]any{"installed": true, "running": true, "jails": []any{}, "error": err.Error()})
		return
	}

	// Parsuj: "Jail list: sshd, nginx-http-auth"
	var jailNames []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Jail list:") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				for _, j := range strings.Split(parts[1], ",") {
					j = strings.TrimSpace(j)
					if j != "" {
						jailNames = append(jailNames, j)
					}
				}
			}
		}
	}

	// Pobierz szczegóły każdego jail
	var jails []map[string]any
	for _, name := range jailNames {
		jailOut, err := runCmd("fail2ban-client", "status", name)
		banned  := 0
		failed  := 0
		active  := err == nil

		if err == nil {
			for _, line := range strings.Split(jailOut, "\n") {
				line = strings.TrimSpace(line)
				if strings.Contains(line, "Currently banned:") {
					fmt.Sscanf(strings.SplitN(line, ":", 2)[1], "%d", &banned)
				}
				if strings.Contains(line, "Total failed:") {
					fmt.Sscanf(strings.SplitN(line, ":", 2)[1], "%d", &failed)
				}
			}
		}

		jails = append(jails, map[string]any{
			"name":   name,
			"active": active,
			"banned": banned,
			"failed": failed,
		})
	}

	if jails == nil {
		jails = []map[string]any{}
	}

	jsonOK(w, map[string]any{
		"installed": true,
		"running":   running,
		"jails":     jails,
	})
}
