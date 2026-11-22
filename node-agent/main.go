package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type response map[string]any

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func commandOutput(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(b)) + " (command error: " + err.Error() + ")"
	}
	return strings.TrimSpace(string(b))
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8765", "HTTPS listen address")
	tokenFile := flag.String("token-file", "/etc/nimbus-node/token", "file containing the bearer token")
	certFile := flag.String("tls-cert", "/etc/nimbus-node/tls.crt", "TLS certificate file")
	keyFile := flag.String("tls-key", "/etc/nimbus-node/tls.key", "TLS private key file")
	flag.Parse()

	tokenBytes, err := os.ReadFile(*tokenFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nimbus-node: cannot read token file %s: %v\n", *tokenFile, err)
		os.Exit(1)
	}
	token := strings.TrimSpace(string(tokenBytes))
	if len(token) < 32 {
		fmt.Fprintln(os.Stderr, "nimbus-node: bearer token must be at least 32 characters")
		os.Exit(1)
	}
	if st, err := os.Stat(*keyFile); err != nil || st.Mode().Perm()&0077 != 0 {
		fmt.Fprintln(os.Stderr, "nimbus-node: TLS private key must exist and have permissions 0600 or stricter")
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, response{"status": "ok", "service": "nimbus-node", "time": time.Now().UTC().Format(time.RFC3339)})
	})
	mux.HandleFunc("GET /api/v1/inventory", func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		writeJSON(w, http.StatusOK, response{
			"hostname": host, "os": runtime.GOOS, "architecture": runtime.GOARCH,
			"go_version": runtime.Version(), "num_cpu": runtime.NumCPU(),
			"kernel": commandOutput("uname", "-sr"),
			"uptime": commandOutput("uptime", "-p"),
		})
	})
	mux.HandleFunc("GET /api/v1/network", func(w http.ResponseWriter, r *http.Request) {
		ifaces, err := net.Interfaces()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, response{"error": err.Error()})
			return
		}
		out := make([]response, 0, len(ifaces))
		for _, iface := range ifaces {
			addrs, _ := iface.Addrs()
			addrStrings := make([]string, 0, len(addrs))
			for _, addr := range addrs {
				addrStrings = append(addrStrings, addr.String())
			}
			out = append(out, response{"name": iface.Name, "index": iface.Index, "mtu": iface.MTU, "mac": iface.HardwareAddr.String(), "flags": iface.Flags.String(), "addresses": addrStrings})
		}
		writeJSON(w, http.StatusOK, response{"interfaces": out})
	})
	mux.HandleFunc("GET /api/v1/storage", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, response{
			"block_devices": commandOutput("lsblk", "-J", "-O"),
			"filesystem_usage": commandOutput("df", "-PT"),
			"zpool_status": commandOutput("zpool", "status", "-x"),
			"smart_devices": commandOutput("smartctl", "--scan-open"),
			"controllers": commandOutput("lspci", "-nn"),
		})
	})
	mux.HandleFunc("GET /api/v1/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, response{
			"failed_units": commandOutput("systemctl", "--failed", "--no-pager"),
			"memory": commandOutput("free", "-b"),
			"disk_io": commandOutput("cat", "/proc/diskstats"),
			"kernel_errors": commandOutput("journalctl", "-k", "-p", "err", "-n", "80", "--no-pager"),
		})
	})
	mux.HandleFunc("POST /api/v1/transfers", handleTransferStart)
	mux.HandleFunc("GET /api/v1/transfers/{id}", handleTransferStatus)
	mux.HandleFunc("POST /api/v1/transfers/{id}/cleanup", handleTransferCleanup)

	authenticated := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				writeJSON(w, http.StatusUnauthorized, response{"error": "unauthorized"})
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})

	server := &http.Server{
		Addr: *listen, Handler: authenticated,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	fmt.Printf("Nimbus Node Agent HTTPS listening on %s (inventory and restricted rsync transfer API)\n", *listen)
	if err := server.ListenAndServeTLS(*certFile, *keyFile); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "nimbus-node:", err)
		os.Exit(1)
	}
}
