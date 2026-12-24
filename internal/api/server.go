package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"nimbus/internal/auth"
	"nimbus/internal/sys"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	Port         int
	WebDir       string
	FallbackUser string
	FallbackPass string
	Version      string
}

type Server struct {
	cfg     Config
	auth    *auth.Manager
	mux     *http.ServeMux
	dlProxy *httputil.ReverseProxy // proxy do nimbus-dl
}

func NewServer(cfg Config) *Server {
	s := &Server{cfg: cfg, auth: auth.NewManager(cfg.FallbackUser, cfg.FallbackPass), mux: http.NewServeMux()}
	s.auth.UserAllowed = panelUserAllowed
	if cfg.Version != "" {
		selfUpdVersion = cfg.Version
	}
	// Utwórz wymagane katalogi przy starcie
	for _, dir := range []string{"/opt/stacks", "/etc/nas-panel"} {
		os.MkdirAll(dir, 0755)
	}
	startDDNSScheduler()

	// Inicjalizuj proxy do nimbus-dl
	dlTarget, _ := url.Parse("http://127.0.0.1:9797")
	s.dlProxy = httputil.NewSingleHostReverseProxy(dlTarget)
	// Gdy nimbus-dl nie odpowiada — zwróć 503 zamiast domyślnego crash
	s.dlProxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("nimbus-dl proxy error %s %s: %v", r.Method, r.URL.Path, err)
		jsonErr(w, "nimbus-dl niedostępny: "+err.Error(), http.StatusServiceUnavailable)
	}

	recoverNetworkChange()
	startLoginGuard()
	s.routes()
	go s.startWebDAV()
	go s.startDataProtection()
	go runStartupTasks()
	sys.StartMonitor()
	StartAlertEngine()
	StartMetricsCollector()

	// nimbus-dl jest zarządzany przez systemd jako osobna usługa (nimbus-dl.service)
	// server.go tylko proxy-uje żądania do localhost:9797

	return s
}

func (s *Server) ListenAndServe() error {
	// HTTP musi być dostępne na porcie 80 dla walidacji Let's Encrypt HTTP-01.
	// Jeżeli panel działa na niestandardowym porcie, uruchamiamy osobny listener
	// na :80 wyłącznie z handlerem challenge + tras proxy.
	httpHandler := s.proxyHTTPHandler()
	httpSrv := &http.Server{
		Addr:              fmt.Sprintf(":%d", s.cfg.Port),
		Handler:           httpHandler,
		ReadTimeout:       2 * time.Hour,
		WriteTimeout:      2 * time.Hour,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	// HTTPS reverse proxy działa na standardowym porcie 443.
	go func() {
		httpsSrv := &http.Server{
			Addr:              ":443",
			Handler:           s.ProxyHandler(panelSecurityHeaders(s.mux)),
			TLSConfig:         s.acmeTLSConfig(),
			ReadTimeout:       2 * time.Hour,
			WriteTimeout:      2 * time.Hour,
			IdleTimeout:       120 * time.Second,
			ReadHeaderTimeout: 5 * time.Second,
			MaxHeaderBytes:    1 << 20,
		}
		log.Printf("Nimbus ACME: uruchamiam HTTPS reverse proxy na :443")
		if err := httpsSrv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
			log.Printf("Nimbus ACME: HTTPS listener :443 nie wystartował: %v", err)
		}
	}()

	if s.cfg.Port != 80 {
		go func() {
			challengeSrv := &http.Server{
				Addr:              ":80",
				Handler:           httpHandler,
				ReadHeaderTimeout: 5 * time.Second,
				IdleTimeout:       30 * time.Second,
			}
			log.Printf("Nimbus ACME: uruchamiam listener HTTP-01 na :80 (panel na :%d)", s.cfg.Port)
			if err := challengeSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("Nimbus ACME: listener HTTP-01 :80 nie wystartował: %v", err)
			}
		}()
	}

	log.Printf("Nimbus HTTP nasłuchuje na :%d", s.cfg.Port)
	time.AfterFunc(2*time.Second, startExistingACMECertificates)
	return httpSrv.ListenAndServe()
}

func (s *Server) routes() {
	// public
	s.mux.HandleFunc("/api/login", s.handleLogin)
	s.mux.HandleFunc("/api/login/verify-totp", s.handleVerifyTOTP)
	s.mux.HandleFunc("/api/logout", s.handleLogout)
	s.mux.HandleFunc("/api/check-auth", s.handleCheckAuth)
	s.mux.HandleFunc("/api/status", s.handlePublicStatus) // bez auth — dla strony logowania
	s.mux.HandleFunc("/s/", s.handleSharePublic)           // bez auth — linki do udostępnionych plików

	a := func(p string, fn http.HandlerFunc) { s.mux.HandleFunc(p, s.auth_(fn)) }

	// system
	a("/api/overview", s.handleOverview)
	a("/api/dashboard/io", s.handleDashboardIO)
	a("/api/cpu", s.handleCPU)
	a("/api/memory", s.handleMemory)
	a("/api/system-health", s.handleSystemHealth)
	a("/api/system-restart", s.handleSystemRestart)
	a("/api/system-shutdown", s.handleSystemShutdown)
	a("/api/system/schedule-shutdown", s.handleScheduleShutdown)
	a("/api/system/cancel-shutdown", s.handleCancelShutdown)
	a("/api/system/update", s.handleSystemUpdate)
	a("/api/system/schedule-update", s.handleScheduleUpdate)
	a("/api/system/users", s.handleSystemUsers)
	a("/api/system/users/", s.handleSystemUserAction)
	a("/api/system/groups", s.handleGroups)
	a("/api/system/backup/create", s.handleBackupCreate)
	a("/api/system/backup/list", s.handleBackupList)
	a("/api/system/backup/history", s.handleBackupHistory)
	a("/api/system/backup/schedule", s.handleBackupSchedule)
	a("/api/system/backup/delete/", s.handleBackupDelete)
	a("/system/settings", s.handleSystemSettings)
	a("/system/updates/check", s.handleUpdatesCheck)
	a("/system/updates/packages", s.handleUpdatesPackages)
	a("/system/updates/install", s.handleUpdatesInstall)
	a("/system/updates/changelog", s.handleUpdatesChangelog)
	a("/system/updates/details", s.handleUpdatesDetails)
	a("/system/updates/install-log", s.handleUpdatesInstallLog)
	a("/system/updates/history", s.handleUpdatesHistory)
	a("/system/updates/auto-config", s.handleUpdatesAutoConfig)
	a("/system/updates/reboot-required", s.handleUpdatesRebootRequired)
	a("/system/cron-jobs", s.handleCronJobs)
	a("/api/system/cron-ddns", s.handleCronDDNS)
	a("/system/cron-jobs/", s.handleCronJobAction)
	a("/system/webserver-config", s.handleWebserverConfig)
	a("/system/save-webserver-config", s.handleWebserverConfigSave)

	// logs / processes
	a("/api/logs", s.handleLogs)
	a("/api/processes", s.handleProcesses)
	a("/api/system-logs", s.handleSystemLogs)

	// Bays
	a("/api/bays/info", s.handleBaysInfo)
	a("/api/bays/tools", s.handleBaysTools)
	a("/api/bays/scan", s.handleBaysScan)
	a("/api/bays/all-off", s.handleBaysAllOff)
	a("/api/bays/locate", s.handleBayLocate)
	a("/api/bays/map", s.handleBayMap)
	a("/api/bays/locate/stop", s.handleBayLocate)
	a("/api/bays", s.handleBays)
	a("/api/bays/", s.handleBayLED)

	// storage
	a("/api/storage/jobs", s.handleDiscJobs)
	a("/api/storage/jobs/", s.handleDiscJobs)
	a("/api/storage/jobs-health", s.handleDiscHealth)
	a("/api/storage/devices", s.handleStorageDevices)
	a("/api/storage/device-layout", s.handleStorageDeviceLayout)
	a("/api/storage/debug-devices", s.handleStorageDebugDevices)
	a("/api/storage/disk-size", s.handleStorageDiskSize)
	a("/api/storage/check-device", s.handleStorageCheckDevice)
	a("/api/storage/rescan", s.discOperation("rescan"))
	a("/api/storage/mounts", s.handleMounts)
	a("/api/storage/pools", s.handleStoragePools)
	a("/api/mounts", s.handleMounts)
	a("/api/storage/mount", s.discOperation("mount"))
	a("/api/storage/unmount", s.discOperation("unmount"))
	a("/api/storage/format", s.discOperation("format"))
	a("/api/storage/fstab", s.handleStorageFstab)
	a("/api/storage/fstab-content", s.handleStorageFstabContent)
	a("/api/storage/save-fstab", s.discOperation("fstab.save"))
	a("/api/storage/edit-fstab", s.discOperation("fstab.save"))
	a("/api/storage/fstab-check", s.handleStorageFstabCheck)
	a("/api/storage/exec-command", s.handleStorageExecCommand)
	a("/api/filesystems/list-directories", s.handleListDirectories)
	a("/api/storage/lvm", s.handleStorageLVM)
	a("/api/storage/lvm-volumes", s.handleStorageLVMVolumes)
	a("/api/storage/scan-lvm", s.discOperation("lvm.scan"))
	a("/api/storage/raid", s.handleStorageRAID)
	a("/api/storage/raid/start", s.handleStorageRAIDStart)
	a("/api/storage/scan-raid", s.discOperation("raid.scan"))
	a("/api/storage/create-raid", s.discOperation("raid.create"))
	a("/api/storage/smart", s.handleStorageSMART)
	a("/api/storage/smart/monitoring", s.handleStorageSMARTMonitoring)
	a("/api/storage/smart/details/", s.handleStorageSMARTDetails)
	a("/api/storage/smart/diagnostics/", s.handleStorageSMARTDiag)
	a("/api/storage/smart/repair-status/", s.handleStorageSMARTRepairStatus)
	a("/api/storage/smart/test-status/", s.handleStorageSMARTTestStatus)
	a("/api/storage/smart/sector-details/", s.handleStorageSMARTSectorDetails)
	a("/api/storage/smart/repair-bad-sectors", s.handleStorageSMARTAction)
	a("/api/storage/smart/ata-secure-erase", s.handleStorageSMARTAction)
	a("/api/storage/smart/run-extended-test", s.handleStorageSMARTAction)
	a("/api/storage/smart/enable-automatic-offline", s.handleStorageSMARTAction)
	a("/api/storage/smart/fix-load-cycle-count", s.handleStorageSMARTAction)
	a("/api/storage/smart/refresh-attributes", s.handleStorageSMARTAction)
	a("/api/storage/smart/force-reallocation", s.handleStorageSMARTAction)
	a("/api/storage/smart/fix-physical-issues", s.handleStorageSMARTAction)
	a("/api/storage/smart/run-test", s.handleStorageSMARTRunTest)
	a("/api/storage/smart-debug", s.handleStorageSMARTDebug)
	a("/api/zfs/pools", s.handleZFSPools)
	a("/api/zfs/snapshots", s.handleZFSSnapshots)
	a("/api/zfs/snapshots/", s.handleDiscSnapshot)
	a("/api/zfs/datasets", s.handleZFSDatasets)
	a("/api/zfs/snap-policy", s.handleZFSSnapPolicy)

	// network
	a("/api/network", s.networkOverviewWithRealStates(s.handleNetworkOverview))
	a("/network/changes", s.handleNetworkChanges)
	a("/network/interfaces", s.handleNetworkInterfaces)
	a("/network/interfaces/details/", s.handleNetworkInterfaceDetail)
	a("/network/interfaces/add", s.handleNetworkInterfaceAdd)
	a("/network/interfaces/remove/", s.handleNetworkInterfaceRemove)
	a("/network/firewall/status", s.handleFirewallStatus)
	a("/network/firewall/status/", s.handleFirewallStatusAction)
	a("/network/firewall/rules", s.handleFirewallRules)
	a("/network/firewall/rules/", s.handleFirewallRuleDelete)
	a("/network/firewall/stats", s.handleFirewallStats)
	a("/network/iptables/rules", s.handleIPTablesRules)
	a("/network/iptables/rules/", s.handleIPTablesRuleDelete)
	a("/network/docker/debug-rules", s.handleNetDockerDebugRules)
	a("/network/docker/status", s.handleNetDockerStatus)
	a("/network/docker/install-ufw-docker", s.handleNetDockerInstallUFW)
	a("/network/docker/containers", s.handleNetDockerContainers)
	a("/network/docker/ufw-rule", s.handleNetDockerUFWRule)
	a("/network/docker/ufw-rules", s.handleNetDockerUFWRules)
	a("/network/speedtest/status", s.handleSpeedtestStatus)
	a("/network/speedtest/install", s.handleSpeedtestInstall)
	a("/network/speedtest/servers", s.handleSpeedtestServers)
	a("/network/speedtest/quick", s.handleSpeedtestQuick)
	a("/api/modules", s.handleModules)

	// KVM / libvirt
	a("/api/kvm/status", s.handleKVMStatus)
	a("/api/kvm/vms", s.handleKVMList)
	a("/api/kvm/action", s.handleKVMAction)
	a("/api/kvm/create", s.handleKVMCreate)
	a("/api/kvm/snapshots", s.handleKVMSnapshots)
	a("/api/kvm/install", s.handleKVMInstall)
	a("/api/kvm/isos", s.handleKVMISOs)
	a("/api/kvm/config", s.handleKVMConfig)
	a("/api/kvm/novnc-diag", s.handleKVMNoVNCDiag)
	a("/api/kvm/iso-download", s.handleKVMISODownload)
	a("/api/kvm/vnc-config", s.handleKVMVNCConfig)
	a("/api/kvm/vnc-proxy", s.handleKVMVNCProxy)
	a("/api/kvm/networks", s.handleKVMNetworks)
	a("/api/kvm/delete", s.handleKVMDelete)
	a("/api/kvm/templates", s.handleKVMTemplates)
	a("/api/kvm/template-deploy", s.handleKVMTemplateDeploy)
	a("/api/kvm/template-jobs", s.handleKVMTemplateJobs)
	a("/api/remote-access/status", s.handleRemoteAccessStatus)
	a("/api/remote-access/action", s.handleRemoteAccessAction)

	// Security center: status and package installation (authenticated)
	a("/api/security/status", s.handleSecurityStatus)
	a("/api/security/install", s.handleSecurityInstall)
	a("/api/security/action", s.handleSecurityAction)
	a("/api/security/login-guard", s.handleLoginGuard)
	a("/api/security/login-guard/unban", s.handleLoginGuardUnban)
	a("/api/security/login-guard/ban", s.handleLoginGuardBan)

	// Fail2Ban
	a("/api/system/fail2ban-status", s.handleFail2BanStatus)

	// Network detail — bandwidth, container traffic, firewall
	a("/api/network/bandwidth", s.handleNetworkBandwidth)
	a("/api/network/containers", s.handleContainerNetwork)
	a("/api/network/firewall/rules", s.handleFirewallRulesDirect)

	// Temperatury i wentylatory
	a("/api/temps", s.handleTemps)
	a("/api/temps/install", s.handleTempsInstall)
	a("/api/fans/control", s.handleFanControl)
	a("/api/fans/auto", s.handleFanAuto)
	a("/api/fans/auto/status", s.handleFanAutoStatus)
	a("/api/fans/config", s.handleFanConfig)
	a("/api/fans/debug", s.handleFanDebug)
	a("/api/fans/ilo4/config", s.handleILO4SSHConfig)
	a("/api/fans/ilo4/test", s.handleILO4SSHTest)

	// UPS
	a("/api/ups/status", s.handleUPSStatus)
	a("/api/ups/info", s.handleUPSDetails)
	a("/api/ups/command", s.handleUPSCommand)
	a("/api/ups/config", s.handleUPSConfig)
	a("/api/ups/ports", s.handleUPSPorts)
	a("/api/ups/events", s.handleUPSEvents)
	a("/api/ups/upsmon", s.handleUPSUpsmonConf)
	a("/api/ups/notif-channels", s.handleUPSNotifChannels)
	a("/api/ups/voltage-history", s.handleUPSVoltageHistory)
	a("/api/ups/voltage-export", s.handleUPSVoltageExport)
	a("/api/ups/nut-config", s.handleUPSNutConfig)
	a("/api/ups/upsmon-config", s.handleUPSUpsmonConfig)
	a("/api/ups/slaves", s.handleUPSSlaves)
	a("/api/ups/selftests", s.handleUPSSelftests)
	a("/api/ups/rules", s.handleUPSRules)
	a("/api/ups/simulate", s.handleUPSSimulate)
	a("/api/ups/client-config", s.handleUPSClientConfig)
	a("/api/ups/service", s.handleUPSServiceAction)
	// ClamAV antivirus
	a("/api/clamav/status", s.handleClamStatus)
	a("/api/clamav/scan", s.handleClamScan)
	a("/api/clamav/scan/", s.handleClamScanItem)
	a("/api/clamav/history", s.handleClamHistory)
	a("/api/clamav/quarantine", s.handleClamQuarantine)
	a("/api/clamav/signatures", s.handleClamSignatures)
	a("/api/clamav/schedules", s.handleClamSchedules)
	a("/api/clamav/logs", s.handleClamLogs)
	a("/api/clamav/config", s.handleClamConfig)
	a("/api/clamav/service", s.handleClamService)
	a("/api/clamav/onaccess", s.handleClamOnAccess)
	a("/api/clamav/virustotal", s.handleClamVirusTotal)
	a("/api/clamav/freshclam", s.handleClamFreshclam)

	// Sprzęt
	a("/api/hardware", s.handleHardware)
	a("/api/hardware/install", s.handleHardwareInstall)

	// IPMI / BMC
	a("/api/ipmi", s.handleIPMI)
	a("/api/ipmi/install", s.handleIPMIInstall)
	a("/api/ipmi/cooling-diagnostics", s.handleIPMICoolingDiagnostics)
	a("/api/ipmi/sel/clear", s.handleIPMISELClear)

	// Poczta
	a("/api/mail/status", s.handleMailStatus)
	a("/api/mail/queue", s.handleMailQueue)
	a("/api/mail/queue/flush", s.handleMailQueueFlush)
	a("/api/mail/queue/action", s.handleMailQueueAction)
	a("/api/mail/queue/detail/", s.handleMailQueueDetail)
	a("/api/mail/domains", s.handleMailDomains)
	a("/api/mail/domains/", s.handleMailDomainDelete)
	a("/api/mail/accounts", s.handleMailAccounts)
	a("/api/mail/accounts/", s.handleMailAccountDelete)
	a("/api/mail/service", s.handleMailService)
	a("/api/mail/config", s.handleMailConfig)
	a("/api/mail/install", s.handleMailInstall)
	a("/api/mail/postfix/config", s.handlePostfixConfig)
	a("/api/mail/postfix/sasl", s.handlePostfixSASL)
	a("/api/mail/postfix/profile", s.handlePostfixApplyProfile)
	a("/api/mail/postfix/diag", s.handlePostfixDiag)
	a("/api/mail/postfix/fix", s.handlePostfixFix)
	a("/api/mail/dns-diag", s.handleMailDNSDiag)
	a("/api/mail/aliases", s.handleMailAlias)
	a("/api/mail/accounts/debug", s.handleMailAccountsDebug)
	a("/api/mail/accounts/password", s.handleMailAccountPassword)
	a("/api/mail/dovecot/setup", s.handleDovecotSetupPassdb)

	// Webmail IMAP
	a("/api/webmail/login", s.handleWebmailLogin)
 a("/api/webmail/folders",s.handleWebmailFolders)
 a("/api/webmail/password",s.handleWebmailPassword)
	a("/api/webmail/messages", s.handleWebmailMessages)
	a("/api/webmail/message", s.handleWebmailMessage)
	a("/api/webmail/counts", s.handleWebmailCounts)
	a("/api/webmail/send", s.handleWebmailSend)
	a("/api/webmail/delete", s.handleWebmailDelete)
	a("/api/webmail/move", s.handleWebmailMove)
	a("/api/webmail/diag", s.handleWebmailDiag)
	a("/api/webmail/debug", s.handleWebmailDebug)

	// DHCP
	a("/api/network/dhcp/leases", s.handleDHCPLeases)
	a("/api/network/dhcp/config", s.handleDHCPConfig)
	a("/api/network/dhcp/install", s.handleDHCPInstall)

	// DNS
	a("/api/network/dns/status", s.handleDNSStatus)
	a("/api/network/dns/hosts", s.handleDNSHosts)
	a("/api/network/dns/upstream", s.handleDNSUpstream)

	a("/network/dynamic-dns", s.handleDynDNS)
	a("/network/dynamic-dns/update-all", s.handleDynDNSUpdateAll)
	a("/network/dynamic-dns/settings", s.handleDynDNSSettings)
	a("/network/dynamic-dns/install-cron", s.handleDynDNSInstallCron)
	a("/network/dynamic-dns/cron-status", s.handleDynDNSCronStatus)
	a("/network/dynamic-dns/", s.handleDynDNSItem)

	// vpn
	a("/api/vpn/overview", s.handleVPNOverview)
	a("/api/vpn/connections", s.handleVPNConnections)
	a("/api/vpn/statistics", s.handleVPNStatistics)
	a("/api/vpn/logs/", s.handleVPNLogs)
	a("/api/vpn/wireguard-keys/generate", s.handleVPNWGGenKeys)
	a("/api/vpn/wireguard", s.handleVPNWireguard)
	a("/api/vpn/wireguard/", s.handleVPNWireguardIface)
	a("/api/vpn/openvpn", s.handleVPNOpenVPN)
	a("/api/vpn/openvpn/", s.handleVPNOpenVPNItem)
	a("/api/vpn/ipsec", s.handleVPNIPSec)
	a("/api/vpn/install-wireguard", s.handleVPNInstallWireGuard)
	a("/api/vpn/install-openvpn", s.handleVPNInstallOpenVPN)
	a("/api/vpn/install-ipsec", s.handleVPNInstallIPSec)
	// Peer CRUD
	a("/api/vpn/peers", s.handleVPNPeerCreate)
	a("/api/vpn/peers/", s.handleVPNPeerRouter)
	a("/api/vpn/ipsec/", s.handleVPNIPSecAction)

	// docker
	a("/services/docker/health", s.handleDockerHealth)
	a("/services/docker/status", s.handleDockerStatus)
	a("/services/docker/start", s.handleDockerStart)
	a("/services/docker/stop", s.handleDockerStop)
	a("/services/docker/restart", s.handleDockerRestart)
	a("/services/docker/install", s.handleDockerInstall)
	a("/services/docker/cleanup", s.handleDockerCleanup)
	a("/services/docker/config", s.handleDockerConfig)
	a("/services/docker/containers", s.handleDockerContainers)
	a("/services/docker/container/create", s.handleDockerContainerCreate)
	a("/services/docker/container/logs/", s.handleDockerContainerLogs)
	a("/services/docker/container/status/", s.handleDockerContainerStatus)
	a("/services/docker/container/", s.handleDockerContainerAction)
	a("/api/docker/inspect/", s.handleDockerInspect)
	a("/api/docker/exec/", s.handleDockerExec)
	a("/services/docker/images", s.handleDockerImages)
	a("/services/docker/images/pull", s.handleDockerImagePull)
	a("/services/docker/images/remove", s.handleDockerImageRemove)
	a("/services/docker/images/search", s.handleDockerImageSearch)
	a("/services/docker/images/inspect/", s.handleDockerImageInspect)
	a("/services/docker/images/history/", s.handleDockerImageHistory)
	a("/services/docker/images/cleanup", s.handleDockerImageCleanup)
	a("/services/docker/autoupdate", s.handleDockerAutoUpdate)
	a("/services/docker/autoupdate/run", s.handleDockerAutoUpdate)
	a("/services/docker/networks", s.handleDockerNetworks)
	a("/api/docker/networks", s.handleDockerNetworks)
	a("/services/docker/networks/prune", s.handleDockerNetworkPrune)
	a("/services/docker/networks/", s.handleDockerNetworkItem)
	a("/services/docker/volumes", s.handleDockerVolumes)
	a("/services/docker/volumes/stats", s.handleDockerVolumeStats)
	a("/services/docker/volumes/prune", s.handleDockerVolumePrune)
	a("/services/docker/volumes/", s.handleDockerVolumeItem)
	a("/services/docker/compose", s.handleDockerCompose)
	a("/api/docker/compose/create", s.handleDockerComposeCreate)
	a("/services/docker/compose/deploy", s.handleDockerComposeDeploy)
	a("/services/docker/compose_add", s.handleDockerComposeAdd)
	a("/services/docker/compose/", s.handleDockerComposeItem)
	a("/services/docker/stats/batch", s.handleDockerStatsBatch)
	a("/services/docker/stats/container/", s.handleDockerStatsContainer)
	a("/services/docker/registry/list", s.handleDockerRegistryList)
	a("/services/docker/registry/login", s.handleDockerRegistryLogin)
	a("/services/docker/backup", s.handleDockerBackup)
	a("/services/docker/backup/list", s.handleDockerBackupList)
	a("/services/docker/backup/restore", s.handleDockerBackupRestore)
	a("/services/docker/backup/schedule", s.handleDockerBackupSchedule)
	a("/services/docker/backup/schedules", s.handleDockerBackupSchedules)
	a("/services/docker/backup/schedule/", s.handleDockerBackupScheduleItem)
	a("/services/docker/builds", s.handleDockerBuilds)
	a("/services/docker/build", s.handleDockerBuild)
	a("/services/docker/build/github", s.handleDockerBuildGitHub)
	a("/services/docker/build/", s.handleDockerBuildItem)
	a("/services/docker/composer/deploy-stream", s.handleDockerComposeStream)
	a("/services/docker/templates", s.handleDockerTemplates)
	a("/services/docker/templates/install", s.handleDockerTemplateInstall)
	a("/api/services/config", s.handleServicesConfig)

	// samba
	a("/services/samba/status", s.handleSambaStatus)
	a("/services/samba/toggle", s.handleSambaToggle)
	a("/services/samba/restart", s.handleSambaRestart)
	a("/services/samba/install", s.handleSambaInstall)
	a("/services/samba/settings", s.handleSambaSettings)
	a("/services/samba/settings/homedirs", s.handleSambaHomedirs)
	a("/services/samba/shares", s.handleSambaShares)
	a("/services/samba/shares/", s.handleSambaShareItem)
	a("/services/samba/users", s.handleSambaUsers)
	a("/services/samba/connections", s.handleSambaConnections)
	a("/services/samba/users-list", s.handleSambaUsersList)

	// SSH - zaktualizowane endpointy
	a("/services/ssh/status", s.handleSSHStatus)
	a("/services/ssh/toggle", s.handleSSHToggle)
	a("/services/ssh/config", s.handleSSHConfig)
	a("/services/ssh/keys", s.handleSSHKeys)
	a("/services/ssh/keys/delete", s.handleSSHKeyDelete)
	a("/services/ssh/connections", s.handleSSHConnections)

	// ftp/sftp
	a("/api/services/ftp-sftp/status", s.handleFTPStatus)
	a("/api/services/ftp-sftp/toggle", s.handleFTPToggle)
	a("/api/services/ftp-sftp/config", s.handleFTPConfig)
	a("/api/services/ftp-sftp/shares", s.handleFTPShares)
	a("/api/services/ftp-sftp/users", s.handleFTPUsers)
	a("/api/services/ftp-sftp/create-user", s.handleFTPCreateUser)
	a("/api/services/ftp-sftp/users/", s.handleFTPUserItem)
	a("/api/services/ftp-sftp/connections", s.handleFTPConnections)
	a("/api/services/ftp-sftp/install", s.handleFTPInstall)
	a("/api/services/ftp-sftp/kill-connection", s.handleFTPKillConn)
	a("/api/services/ftp-sftp/repair-config", s.handleFTPRepairConfig)
	a("/api/services/ftp-sftp/test-config", s.handleFTPTestConfig)

	// nfs client
	a("/api/nfs/role", s.handleNFSRole)
	a("/api/nfs/networks", s.handleNFSNetworks)
	a("/api/nfs/mounts", s.handleNFSMounts)
	a("/api/nfs/mount", s.handleNFSMount)
	a("/api/nfs/umount", s.handleNFSUmount)
	a("/api/nfs/scan-network-start", s.handleNFSScanNetStart)
	a("/api/nfs/scan-network-status", s.handleNFSScanNetStatus)
	a("/api/nfs/discover-start", s.handleNFSDiscoverStart)
	a("/api/nfs/discover-status", s.handleNFSDiscoverStatus)
	a("/api/nfs/benchmark", s.handleNFSBenchmark)
	a("/api/nfs/exports/", s.handleNFSExports)
	a("/api/nfs/scan-ip/", s.handleNFSScanIP)

	// nfs server
	a("/api/nfs-server/status", s.handleNFSServerStatus)
	a("/api/nfs-server/toggle", s.handleNFSServerToggle)
	a("/api/nfs-server/exports", s.handleNFSServerExports)
	a("/api/nfs-server/exports/add", s.handleNFSServerExportAdd)
	a("/api/nfs-server/exports/", s.handleNFSServerExportItem)
	a("/api/nfs-server/stats", s.handleNFSServerStats)
	a("/api/nfs-server/logs", s.handleNFSServerLogs)
	a("/api/nfs-server/test", s.handleNFSServerTest)
	a("/api/nfs-server/clients", s.handleNFSServerClients)
	a("/api/nfs-server/config", s.handleNFSServerConfig)
	a("/api/nfs-server/install", s.handleNFSServerInstall)

	// webdav
	a("/services/webdav/status", s.handleWebDAVStatus)
	a("/services/webdav/toggle", s.handleWebDAVToggle)
	a("/services/webdav/config", s.handleWebDAVConfig)
	a("/services/timemachine", s.handleTimeMachine)
	a("/services/timemachine/status", s.handleTimeMachineStatus)
	a("/services/timemachine/", s.handleTimeMachineItem)
	a("/services/rsync/status", s.handleRsyncStatus)
	a("/services/rsync/toggle", s.handleRsyncToggle)
	a("/services/rsync/config", s.handleRsyncConfig)
	a("/services/rsync/users", s.handleRsyncUsers)
	a("/api/iscsi/status", s.handleISCSIStatus)
	a("/api/iscsi/toggle", s.handleISCSIToggle)
	a("/api/iscsi/devices", s.handleISCSIDevices)
	a("/api/iscsi/disks", s.handleISCSIDisks)
	a("/api/iscsi/disks/", s.handleISCSIDiskItem)
	a("/api/zfs/auto", s.handleZFSAuto)
	a("/api/zfs/scrub", s.handleZFSScrub)
	a("/api/quotas", s.handleQuotas)
	a("/api/backup/jobs", s.handleBackupJobs)
	a("/api/backup/jobs/", s.handleBackupJobItem)
	a("/api/backup/sshkey", s.handleBackupSSHKey)
	a("/api/backup/install", s.handleBackupInstall)

	// loadbalancer
	a("/services/loadbalancer/status", s.handleLBStatus)
	a("/services/loadbalancer/config", s.handleLBConfig)
	a("/services/loadbalancer/test", s.handleLBTest)
	a("/services/loadbalancer/apply", s.handleLBApply)

	// terminal
	s.mux.HandleFunc("/terminal/ws", s.auth_(s.handleTerminalWS)) // WebSocket â€” bez CSRF
	a("/terminal/sessions", s.handleTerminalSessions)
	a("/terminal/sessions/", s.handleTerminalSessionItem)
	a("/terminal/shells", s.handleTerminalShells)
	a("/terminal/preferences", s.handleTerminalPreferences)
	a("/terminal/stats", s.handleTerminalStats)
	a("/terminal/system-info", s.handleTerminalSysInfo)
	a("/terminal/ls", s.handleTerminalLS)
	a("/terminal/cleanup", s.handleTerminalCleanup)

	// diagnostics
	a("/api/diagnostics/system-health", s.handleDiagHealth)
	a("/api/diagnostics/system-logs", s.handleDiagSystemLogs)
	a("/api/diagnostics/system-logs/", s.handleDiagSystemLogFile)
	a("/api/diagnostics/debug-logs", s.handleDiagDebugLogs)
	a("/api/diagnostics/create-test-logs", s.handleDiagCreateTestLogs)
	a("/api/diagnostics/simple-logs", s.handleDiagSimpleLogs)
	a("/api/diagnostics/journal-logs", s.handleDiagJournalLogs)
	a("/api/diagnostics/service-status/", s.handleDiagServiceStatus)
	a("/api/diagnostics/service-control/", s.handleDiagServiceControl)
	a("/api/diagnostics/export-logs", s.handleDiagExportLogs)
	a("/api/diagnostics/nas-panel/errors", s.handleDiagNASErrors)
	a("/api/diagnostics/processes", s.handleDiagProcesses)
	a("/api/diagnostics/remote-logs", s.handleDiagRemoteLogs)
	a("/api/diagnostics/remote-logs/config", s.handleDiagRemoteLogsConfig)
	a("/diagnostics/system-logs", s.handleDiagSystemLogs)
	a("/diagnostics/system-logs/", s.handleDiagSystemLogFile)
	a("/diagnostics/remote-logs/", s.handleDiagRemoteLogItem)
	a("/diagnostics/processes", s.handleDiagProcesses)
	a("/diagnostics/processes/kill", s.handleDiagProcessKill)

	// power / ups / wol
	a("/power/action", s.handlePowerAction)
	a("/api/power-saving", s.handlePowerSaving)
	a("/api/config-backup", s.handleConfigBackup)
	a("/api/weekly-report", s.handleWeeklyReport)
	a("/api/maintenance", s.handleMaintenance)
	a("/api/pool-disks", s.handlePoolDisks)
	a("/api/replication", s.handleReplication)
	a("/api/encryption", s.handleEncryption)
	a("/api/audit", s.handleAudit)
	a("/api/panel-users", s.handlePanelUsers)
	a("/api/self-update", s.handleSelfUpdate)
	a("/api/self-update/", s.handleSelfUpdate)
	a("/api/me", s.handleMe)
	a("/api/audit/", s.handleAudit)
	a("/api/encryption/", s.handleEncryption)
	a("/api/replication/", s.handleReplication)
	a("/api/pool-disks/", s.handlePoolDisks)
	a("/api/maintenance/", s.handleMaintenance)
	a("/api/weekly-report/", s.handleWeeklyReport)
	a("/api/config-backup/", s.handleConfigBackup)
	a("/power/history", s.handlePowerHistory)
	a("/power/schedules", s.handlePowerSchedules)
	a("/power/schedules/", s.handlePowerScheduleItem)
	a("/energy/status", s.handleEnergyStatus)
	a("/energy/history", s.handleEnergyHistory)
	a("/energy/devices", s.handleEnergyDevices)
	a("/energy/rate", s.handleEnergyRate)
	a("/ups/status", s.handleUPSStatus)
	a("/ups/details", s.handleUPSDetails)
	a("/ups/config", s.handleUPSConfig)
	a("/ups/config/nut", s.handleUPSConfigNUT)
	a("/ups/events", s.handleUPSEvents)
	a("/ups/logs", s.handleUPSLogs)
	a("/ups/service/restart", s.handleUPSServiceRestart)
	a("/ups/test", s.handleUPSTest)

	// antivirus
	a("/api/antivirus/status", s.handleAVStatus)
	a("/api/antivirus/debug", s.handleAVDebug)
	a("/api/antivirus/virusdb", s.handleAVVirusDB)
	a("/api/antivirus/scan/history", s.handleAVScanHistory)
	a("/api/antivirus/scan/history/", s.handleAVScanHistoryItem)
	a("/api/antivirus/settings", s.handleAVSettings)
	a("/api/antivirus/scan", s.handleAVScan)
	a("/api/antivirus/update", s.handleAVUpdate)
	a("/api/antivirus/threats/", s.handleAVThreatItem)
	a("/api/antivirus/install", s.handleAVInstall)
	a("/api/antivirus/realtime", s.handleAVRealtime)

	// servers (multi-host)
	a("/api/servers", s.handleServers)
	a("/api/servers/", s.handleServerItem)
	a("/api/sync", s.handleLocalSync)
	a("/api/sync/profiles", s.handleSyncProfiles)

	// routers — Xiaomi MiWiFi, Cudy/OpenWrt ubus, MikroTik RouterOS
	a("/api/routers/models", s.handleRouterModels)
	a("/api/routers/probe", s.handleRouterProbe)
	a("/api/routers/dedup", s.handleRouterDedup)
	a("/api/routers", s.handleRouters)
	a("/api/routers/", s.handleRouterItem)

	// 2FA TOTP
	a("/api/totp/status", s.handleTOTPStatus)
	a("/api/totp/setup", s.handleTOTPSetup)
	a("/api/totp/disable", s.handleTOTPDisable)
	a("/api/totp/toggle", s.handleTOTPGlobalToggle)

	// Metryki historyczne
	a("/api/metrics", s.handleMetrics)
	a("/api/history", s.handleHistory)
	a("/api/history/forecast", s.handleForecast)
	a("/api/space", s.handleSpace)
	a("/api/files/search", s.handleFileSearch)
	a("/api/monitor", s.handleMonitor)
	a("/api/wol", s.handleWoL)
	a("/api/dupes", s.handleDupes)
	a("/api/push", s.handlePush)
	a("/api/quick-actions", s.handleQuickActions)
	a("/api/quick-actions/", s.handleQuickActions)
	a("/api/ransomware", s.handleRansomware)
	a("/api/ransomware/", s.handleRansomware)
	a("/api/net-devices", s.handleNetDevices)
	a("/api/net-devices/", s.handleNetDevices)
	a("/api/connections", s.handleConnections)
	a("/api/connections/", s.handleConnections)
	a("/api/traffic", s.handleTraffic)
	a("/api/traffic/settings", s.handleTraffic)
	a("/api/push/", s.handlePush)
	a("/api/dupes/", s.handleDupes)
	a("/api/wol/", s.handleWoL)
	a("/api/monitor/", s.handleMonitor)
	a("/api/files/search/rebuild", s.handleFileSearch)
	a("/api/space/", s.handleSpace)

	// Alert fire (dla startup.go)
	a("/api/notifications/fire", s.handleNotifFire)
	a("/api/notifications/default-rules", s.handleNotifDefaultRules)

	// dashboard — jeden endpoint zamiast 14
	a("/api/dashboard", s.handleDashboard)
	a("/api/docker/compose-file", s.handleDockerComposeFile)
	a("/api/docker/workspace/compose", s.handleDockerProjectWrite)

	// proxy routes management — nimbus built-in reverse proxy
	a("/api/proxy/routes", s.handleProxyRoutes)
	a("/api/proxy/routes/", s.handleProxyRouteItem)
	a("/api/proxy/status", s.handleProxyStatus)
	a("/api/proxy/certificates", s.handleProxyCertificates)
	a("/api/settings/panel-domain", s.handlePanelDomain)
	a("/api/settings/panel-domain/issue", s.handlePanelDomainIssue)
	a("/api/proxy/preview", s.handleProxyPreview)

	// startup tasks
	a("/api/startup/config", s.handleStartupConfig)
	a("/api/startup/log", s.handleStartupLog)
	a("/api/startup/", s.handleStartupAction)
	a("/api/startup/nfs", s.handleStartupNFSEntries)

	// media - wszystkie endpointy
	a("/api/media/discover", s.handleMediaDiscover)
 a("/api/media/history", s.handleMediaHistory)
 a("/api/media/proxy/", withMediaHistory(s.handleMediaProxy))
	a("/api/media/health", s.handleMediaHealth)
	a("/api/media/config", withMediaHistory(s.handleMediaConfig))        // GET/POST konfiguracja
	a("/api/media/status/all", s.handleMediaStatusAll) // status wszystkich
	a("/api/media/status/", s.handleMediaStatusSingle) // status pojedynczego
	a("/api/media/libraries/", s.handleMediaLibraries) // biblioteki
	a("/api/media/sync", s.handleMediaSync)            // synchronizacja (opcjonalnie)
	a("/api/media/{id}/", withMediaHistory(s.handleMediaItem))           // /api/media/:id/:action

	// notifications
	a("/api/notifications/channels", s.handleNotifChannels)
	a("/api/notifications/channels/", s.handleNotifChannelItem)
	a("/api/notifications/rules", s.handleNotifRules)
	a("/api/notifications/rules/", s.handleNotifRuleItem)
	a("/api/notifications/history", s.handleNotifHistory)

	// File manager
	a("/api/files/list", s.handleFilesList)
	a("/api/files/mkdir", s.handleFilesMkdir)
	a("/api/files/delete", s.handleFilesDelete)
	a("/api/files/rename", s.handleFilesRename)
	a("/api/files/move", s.handleFilesMove)
	a("/api/files/chmod", s.handleFilesChmod)
	a("/api/files/preview", s.handleFilesPreview)
	a("/api/files/download", s.handleFilesDownload)
	a("/api/files/upload", s.handleFilesUpload)
	a("/api/files/mounts", s.handleFilesMounts)
	a("/api/share-links", s.handleShareLinks)
	a("/api/share-links/", s.handleShareLinks)

	// ZFS pool create
	a("/api/zfs/pool/create", s.discOperation("zfs.create"))

	// Download Center — wszystkie żądania proxy-owane do nimbus-dl (:9797)
	// arr/rss to nowe endpointy dodane w nimbus-dl, nieobecne w starym downloads.go
	for _, path := range []string{
		"/api/downloads",
		"/api/downloads/add",
		"/api/downloads/cancel",
		"/api/downloads/delete",
		"/api/downloads/clear-done",
		"/api/downloads/retry",
		"/api/downloads/config",
		"/api/downloads/config/save",
		"/api/downloads/tools",
		"/api/downloads/install-tool",
		"/api/downloads/cda-config",
		"/api/downloads/cda-config/save",
		"/api/downloads/cda-test",
		"/api/downloads/cda-preview",
		"/api/downloads/cda-folder",
		// *arr integracje (nowe)
		"/api/downloads/arr/services",
		"/api/downloads/arr/services/save",
		"/api/downloads/arr/services/test",
		"/api/downloads/arr/status",
		"/api/downloads/arr/notify",
		"/api/downloads/arr/queue",
		// Nimbus Node Agent — ustawienia i test połączenia
		"/api/downloads/rsync/config",
		"/api/downloads/rsync/config/save",
		"/api/downloads/rsync/test",
		// Automatyczny transfer qBittorrent → Node Agent → Radarr
		"/api/downloads/qbit-transfers",
		// RSS monitorowanie (nowe)
		"/api/downloads/rss",
		"/api/downloads/rss/save",
		"/api/downloads/rss/refresh",
		"/api/downloads/rss/history",
		// Health nimbus-dl
		"/api/dl/status",
	} {
		a(path, s.handleDownloadsProxy)
	}

	// Direct Node Agent upload: the per-transfer random token is the authorization.
	// Do not require a browser session cookie; proxy still injects NIMBUS_DL_TOKEN.
	s.mux.HandleFunc("/api/downloads/qbit-transfers/upload/", s.handleDownloadsProxy)

	// Optional application catalog and streamed installs
	a("/api/optional-apps", s.handleOptionalApps)
	a("/api/optional-apps/install", s.handleOptionalAppInstall)

	// Package manager
	a("/api/packages/installed", s.handlePkgInstalled)
	a("/api/packages/search", s.handlePkgSearch)
	a("/api/packages/show", s.handlePkgShow)
	a("/api/packages/install", s.handlePkgInstall)
	a("/api/packages/remove", s.handlePkgRemove)
	a("/api/packages/mark-manual", s.handlePkgMarkManual)
	a("/api/packages/autoremove", s.handlePkgAutoremove)
	a("/api/packages/update", s.handlePkgUpdate)
	a("/api/packages/stats", s.handlePkgStats)
	a("/api/packages/repositories", s.handleAptRepositories)

	// service status helper
	a("/services/status/", s.handleServiceStatusHelper)

	// noVNC — serwuj pliki z katalogu noVNC na dysku
	a("/novnc/", s.handleNoVNC)

	// static — must be last
	s.mux.HandleFunc("/", s.handleStatic)
}

func (s *Server) auth_(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("nimbus_session")
		if err != nil || !s.auth.Valid(c.Value) {
			jsonErr(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !sameOriginRequest(r) {
			jsonErr(w, "cross-site request blocked", http.StatusForbidden)
			return
		}
		connTouch(c.Value, r)
		user := s.auth.SessionUser(c.Value)
		if s.auth.SessionRole(c.Value) != auth.RoleAdmin {
			// konto ograniczone: tylko lista dozwolonych ścieżek, każda ze sprawdzeniem zakresu
			s.userGate(w, r, c.Value, user)
			return
		}
		auditWrap(user, next)(w, r)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		jsonErr(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Username == "" || req.Password == "" {
		jsonErr(w, "username and password required", http.StatusBadRequest)
		return
	}

	// Próba liczy się jako nieudana, zanim PAM sprawdzi hasło — równoległe żądania
	// nie ominą limitu. Poprawne hasło zwalnia rezerwację.
	ip := requestIP(r)
	if msg := loginGuardBegin(ip, req.Username, "hasło"); msg != "" {
		auditLogin(r, req.Username, "Próba logowania z zablokowanego adresu", false, msg)
		jsonErr(w, msg, http.StatusTooManyRequests)
		return
	}
	token, userInfo, err := s.auth.Login(req.Username, req.Password)
	if errors.Is(err, auth.ErrNotAdmin) {
		loginGuardRelease(ip)
		auditLogin(r, req.Username, "Odmowa logowania", false, "konto bez dostępu do panelu")
		jsonErr(w, "To konto nie ma dostępu do panelu. Administrator może je włączyć w System → Konta ograniczone (albo dodać do grupy sudo, wheel, admin lub nimbus).", http.StatusForbidden)
		return
	}
	if err != nil {
		// Celowo nie ujawniamy czy użytkownik istnieje
		auditLogin(r, req.Username, "Nieudane logowanie", false, "złe hasło albo nieznany użytkownik")
		auditLoginGuard(r, req.Username, ip, loginGuardFail(ip, req.Username, "hasło"))
		jsonErr(w, "invalid credentials", http.StatusUnauthorized)
		return
	}

	// Jeśli użytkownik ma 2FA — nie twórz sesji, zwróć needs_2fa
	// token jest tymczasowy — zostanie zamieniony na sesję po weryfikacji kodu.
	// Licznik błędów adresu NIE jest zerowany: inaczej znając hasło dałoby się
	// zgadywać kod bez końca, logując się raz po raz.
	if totpEnabled(req.Username) {
		loginGuardRelease(ip)
		// Unieważnij token (usuń sesję) — nie chcemy żeby działał bez 2FA
		s.auth.Logout(token)
		// Zwróć tymczasowy identyfikator do weryfikacji TOTP
		tmpToken := totpCreatePendingSession(req.Username)
		auditLogin(r, req.Username, "Hasło poprawne, czeka na kod 2FA", true, "")
		jsonOK(w, map[string]any{
			"success":   false,
			"needs_2fa": true,
			"tmp_token": tmpToken,
		})
		return
	}

	loginGuardSuccess(ip, req.Username)
	http.SetCookie(w, sessionCookie(r, token))
	auditLogin(r, req.Username, "Zalogowano", true, "")

	jsonOK(w, map[string]any{
		"success": true,
		"user":    userInfo,
	})
}

func (s *Server) handleVerifyTOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		TmpToken string `json:"tmp_token"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		jsonErr(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.TmpToken == "" || req.Code == "" {
		jsonErr(w, "tmp_token i code są wymagane", http.StatusBadRequest)
		return
	}

	// Sprawdź tymczasowy token
	username := totpGetPendingUser(req.TmpToken)
	if username == "" {
		jsonErr(w, "invalid or expired token", http.StatusUnauthorized)
		return
	}

	// Błędne kody 2FA liczą się do tego samego limitu co złe hasła.
	ip := requestIP(r)
	if msg := loginGuardBegin(ip, username, "2FA"); msg != "" {
		totpRemovePendingSession(req.TmpToken)
		auditLogin(r, username, "Próba podania kodu 2FA z zablokowanego adresu", false, msg)
		jsonErr(w, msg, http.StatusTooManyRequests)
		return
	}

	// Weryfikuj kod TOTP
	if !totpVerify(username, req.Code) {
		// Po 5 błędnych kodach token tymczasowy przepada — trzeba zalogować się od nowa.
		totpPendingFail(req.TmpToken)
		auditLogin(r, username, "Błędny kod 2FA", false, "nieprawidłowy kod")
		auditLoginGuard(r, username, ip, loginGuardFail(ip, username, "2FA"))
		jsonErr(w, "invalid_totp", http.StatusUnauthorized)
		return
	}

	// Usuń tymczasowy token
	totpRemovePendingSession(req.TmpToken)

	// Utwórz prawdziwą sesję
	token, userInfo, err := s.auth.LoginDirect(username)
	if err != nil {
		jsonErr(w, "session error: "+err.Error(), http.StatusInternalServerError)
		return
	}

	loginGuardSuccess(ip, username)
	http.SetCookie(w, sessionCookie(r, token))

	auditLogin(r, username, "Zalogowano (z kodem 2FA)", true, "")
	jsonOK(w, map[string]any{"success": true, "user": userInfo})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("nimbus_session"); err == nil {
		if u := s.auth.SessionUser(c.Value); u != "" {
			auditLogin(r, u, "Wylogowano", true, "")
		}
		s.auth.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "nimbus_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: requestHTTPS(r), SameSite: http.SameSiteLaxMode})
	jsonOK(w, map[string]string{"status": "ok"})
}

func (s *Server) handleCheckAuth(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie("nimbus_session")
	if err != nil || !s.auth.Valid(c.Value) {
		jsonErr(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	username := s.auth.SessionUser(c.Value)
	role := s.auth.SessionRole(c.Value)
	if role == auth.RoleUser && !panelUserAllowed(username) {
		s.auth.LogoutUser(username)
		jsonErr(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	jsonOK(w, map[string]any{
		"authenticated": true,
		"username":      username,
		"role":          role,
	})
}

func (s *Server) handleNoVNC(w http.ResponseWriter, r *http.Request) {
	// Znajdź katalog noVNC na dysku
	novncDir := ""
	for _, p := range []string{"/usr/share/novnc", "/opt/novnc", "/usr/local/share/novnc"} {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			novncDir = p
			break
		}
	}
	// Sprawdź też konfigurację
	if novncDir == "" {
		cfg := loadKVMConfig()
		if cfg.NoVNCPath != "" {
			if info, err := os.Stat(cfg.NoVNCPath); err == nil && info.IsDir() {
				novncDir = cfg.NoVNCPath
			}
		}
	}
	if novncDir == "" {
		http.Error(w, "noVNC nie jest zainstalowane. Uruchom: apt install novnc", http.StatusNotFound)
		return
	}
	// Usuń prefix /novnc z URL i serwuj z katalogu noVNC
	http.StripPrefix("/novnc/", http.FileServer(http.Dir(novncDir))).ServeHTTP(w, r)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/" {
		p = "/index.html"
	}
	base := filepath.Clean(s.cfg.WebDir)
	clean := filepath.Clean(filepath.Join(base, p))
	if clean != base && !strings.HasPrefix(clean, base+string(os.PathSeparator)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		// Nieistniejący endpoint API nie może zwracać index.html z kodem 200 —
		// frontend uznawał wtedy wywołanie za udane.
		for _, prefix := range []string{"/api/", "/services/", "/network/", "/system/", "/terminal/"} {
			if strings.HasPrefix(r.URL.Path, prefix) {
				jsonErr(w, "nieznany endpoint: "+r.URL.Path, http.StatusNotFound)
				return
			}
		}
		http.ServeFile(w, r, filepath.Join(s.cfg.WebDir, "index.html"))
		return
	}
	if strings.HasSuffix(clean, ".jsx") {
		w.Header().Set("Content-Type", "application/javascript")
	}
	if strings.HasSuffix(clean, ".webmanifest") {
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "no-cache")
	}
	// Cache dla statyki — wymuszamy rewalidację przy każdym żądaniu
	// (no-cache = zawsze sprawdź z serwerem; nie cache = nigdy nie cachuj)
	if strings.HasSuffix(clean, ".js") || strings.HasSuffix(clean, ".css") {
		w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
	}
	// Gzip jeśli klient obsługuje
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		if strings.HasSuffix(clean, ".js") || strings.HasSuffix(clean, ".css") {
			w.Header().Set("Vary", "Accept-Encoding")
			// Wersja .gz tylko gdy istnieje i nie jest starsza od pliku źródłowego
			// (po "make js-dev" serwowany był nieaktualny bundle, a przy braku .gz
			// zwykły plik szedł z nagłówkiem gzip i strona się psuła).
			gzPath := clean + ".gz"
			if gz, err := os.Stat(gzPath); err == nil && !gz.ModTime().Before(info.ModTime()) {
				w.Header().Set("Content-Encoding", "gzip")
				if strings.HasSuffix(clean, ".js") {
					w.Header().Set("Content-Type", "application/javascript")
				} else {
					w.Header().Set("Content-Type", "text/css")
				}
				http.ServeFile(w, r, gzPath)
				return
			}
		}
	}
	http.ServeFile(w, r, clean)
}

func (s *Server) handleServiceStatusHelper(w http.ResponseWriter, r *http.Request) {
	svc := pathSuffix(r, "/services/status/")
	jsonOK(w, map[string]any{"service": svc, "active": serviceActive(svc), "enabled": serviceEnabled(svc)})
}

// handleModules — GET/POST /api/modules
// Przechowuje stan modułów w /etc/nas-panel/modules.json
func (s *Server) handleModules(w http.ResponseWriter, r *http.Request) {
	const modulesPath = "/etc/nas-panel/modules.json"
	switch r.Method {
	case http.MethodGet:
		data, err := os.ReadFile(modulesPath)
		if err != nil {
			jsonOK(w, map[string]any{"modules": map[string]bool{}})
			return
		}
		var modules map[string]bool
		json.Unmarshal(data, &modules)
		jsonOK(w, map[string]any{"modules": modules})
	case http.MethodPost:
		var req map[string]bool
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonErr(w, "invalid json", http.StatusBadRequest)
			return
		}
		os.MkdirAll("/etc/nas-panel", 0755)
		data, _ := json.MarshalIndent(req, "", "  ")
		if err := os.WriteFile(modulesPath, data, 0644); err != nil {
			jsonErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		jsonOK(w, map[string]string{"status": "ok"})
	default:
		jsonErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// ─── nimbus-dl proxy ──────────────────────────────────────────────────────────

// handleDownloadsProxy przekazuje wszystkie żądania /api/downloads/* do nimbus-dl.
// Uwierzytelnienie jest już sprawdzone przez auth_ wrapper, więc dodajemy tylko
// wewnętrzny token żeby nimbus-dl wiedział że to zaufane żądanie z nimbus.
func (s *Server) handleDownloadsProxy(w http.ResponseWriter, r *http.Request) {
	// Token do nimbus-dl — najpierw env, fallback do pliku
	token := os.Getenv("NIMBUS_DL_TOKEN")
	if token == "" {
		if data, err := os.ReadFile("/etc/nas-panel/dl-token"); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}
	if token != "" {
		r.Header.Set("X-Dl-Token", token)
	}
	// Wydłuż timeout dla streaming endpointów (install-tool)
	if strings.HasSuffix(r.URL.Path, "/install-tool") {
		w.Header().Set("X-Accel-Buffering", "no")
	}
	s.dlProxy.ServeHTTP(w, r)
}
