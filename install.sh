#!/usr/bin/env bash
# ╔══════════════════════════════════════════════════════════════╗
# ║  Nimbus NAS Panel — Instalator / Aktualizator               ║
# ║  Użycie: sudo bash install.sh            (menu interaktywne) ║
# ║          sudo bash install.sh --help     (wszystkie opcje)   ║
# ╚══════════════════════════════════════════════════════════════╝
set -euo pipefail

NIMBUS_VERSION="3.5"
GO_VER="1.22.4"          # instalowane, gdy brak Go lub jest starsze niż GO_MIN
GO_MIN="1.22"
ESBUILD_VER="0.28.0"     # przypięta wersja — powtarzalne buildy frontendu

INSTALL_DIR="/opt/nimbus"
NIMBUS_BIN="$INSTALL_DIR/nimbus"
NIMBUS_DL_BIN="$INSTALL_DIR/nimbus-dl"
CONFIG_DIR="/etc/nas-panel"
DATA_DIR="/var/lib/nimbus"
LOG="/var/log/nimbus-install.log"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export DEBIAN_FRONTEND=noninteractive

# ── Kolory i komunikaty ────────────────────────────────────────────────────────
if [ -t 1 ]; then
    RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'
    CYAN='\033[0;36m'; BOLD='\033[1m'; DIM='\033[2m'; NC='\033[0m'
else
    RED=''; GREEN=''; YELLOW=''; CYAN=''; BOLD=''; DIM=''; NC=''
fi
WARNINGS=()
GAUGE=0            # 1 = trwa niebieski ekran postępu (whiptail --gauge)
GAUGE_DETAIL=""
log()   { echo "$*" >>"$LOG" 2>/dev/null || true; }
say()   { if [ "$GAUGE" = "1" ]; then GAUGE_DETAIL="$3$2"; gauge_redraw; else echo -e "$1  $2"; fi; }   # say ZNAK_KOLOR TEKST ZNAK_OKNO
info()  { say "${CYAN}  →${NC}" "$*" ""; log "  -> $*"; }
ok()    { say "${GREEN}  ✓${NC}" "$*" "✓ "; log "  OK $*"; }
warn()  { say "${YELLOW}  ⚠${NC}" "$*" "⚠ "; log "  WARN $*"; WARNINGS+=("$*"); }
die() {
    log "  FAIL $*"
    if [ "$GAUGE" = "1" ]; then
        gauge_stop
        whiptail --title "Błąd instalacji" --msgbox "$*\n\nOstatnie linie logu:\n$(tail -n 12 "$LOG" | cut -c1-74)\n\nPełny log: $LOG" 24 78 </dev/tty >/dev/tty 2>&1 || true
    fi
    echo -e "${RED}  ✗${NC}  $*" >&2
    echo -e "${DIM}  Pełny log: $LOG${NC}" >&2
    exit 1
}

# ── Pasek postępu ──────────────────────────────────────────────────────────────
# Każdy etap (step) przesuwa pasek — tak samo przy instalacji i aktualizacji.
# Z whiptail: niebieski ekran z paskiem i opisem bieżącej czynności; bez niego:
# pasek tekstowy i spinner. Wyjście apt/make zawsze trafia do $LOG.
STEP_CUR=0
STEP_TOTAL=1
STEP_TITLE=""
GAUGE_PCT=0
draw_bar() {   # draw_bar CUR TOTAL [SZEROKOŚĆ]
    local cur=$1 total=$2 width=${3:-40}
    local pct=$(( cur * 100 / total )) fill=$(( cur * width / total ))
    local bar="" i
    for ((i=0; i<fill; i++));  do bar+="█"; done
    for ((i=fill; i<width; i++)); do bar+="░"; done
    printf "%s %3d%%" "$bar" "$pct"
}
gauge_start() {   # gauge_start "tytuł"
    GAUGE_FIFO=$(mktemp -u /tmp/nimbus-gauge.XXXXXX)
    mkfifo -m 600 "$GAUGE_FIFO"
    whiptail --title "$1" --gauge "Przygotowanie…" 12 78 0 <"$GAUGE_FIFO" >/dev/tty 2>&1 &
    GAUGE_PID=$!
    exec 7>"$GAUGE_FIFO"
    exec 5>&1 6>&2 >>"$LOG" 2>&1      # wszystko, co trafiłoby na ekran, idzie do logu
    SAVED_COLORS=("$RED" "$GREEN" "$YELLOW" "$CYAN" "$BOLD" "$DIM" "$NC")
    RED=''; GREEN=''; YELLOW=''; CYAN=''; BOLD=''; DIM=''; NC=''
    GAUGE=1
}
gauge_redraw() {
    [ "$GAUGE" = "1" ] || return 0
    # W podpowłoce: gdyby okno whiptail się zamknęło, SIGPIPE zabije tylko ją, nie instalator.
    ( printf 'XXX\n%d\nKrok %d z %d: %s\n\n%s\nXXX\n' "$GAUGE_PCT" "$STEP_CUR" "$STEP_TOTAL" "$STEP_TITLE" "$GAUGE_DETAIL" >&7 ) 2>/dev/null || true
}
gauge_stop() {
    [ "$GAUGE" = "1" ] || return 0
    GAUGE=0
    exec 7>&-
    wait "$GAUGE_PID" 2>/dev/null || true
    rm -f "$GAUGE_FIFO"
    exec 1>&5 2>&6 5>&- 6>&-
    RED=${SAVED_COLORS[0]}; GREEN=${SAVED_COLORS[1]}; YELLOW=${SAVED_COLORS[2]}; CYAN=${SAVED_COLORS[3]}
    BOLD=${SAVED_COLORS[4]}; DIM=${SAVED_COLORS[5]}; NC=${SAVED_COLORS[6]}
}
trap 'gauge_stop' EXIT
step() {
    STEP_CUR=$((STEP_CUR + 1))
    if [ "$STEP_CUR" -gt "$STEP_TOTAL" ]; then STEP_TOTAL=$STEP_CUR; fi
    STEP_TITLE="$*"
    log ""; log "=== [$STEP_CUR/$STEP_TOTAL] $* ($(date '+%F %T'))"
    if [ "$GAUGE" = "1" ]; then
        GAUGE_PCT=$(( (STEP_CUR - 1) * 100 / STEP_TOTAL )); GAUGE_DETAIL=""
        gauge_redraw
        return 0
    fi
    echo ""
    echo -e "${BOLD}${CYAN}$(draw_bar "$STEP_CUR" "$STEP_TOTAL")  [$STEP_CUR/$STEP_TOTAL] $*${NC}"
}

# run "opis" polecenie args… — uruchamia w tle; pokazuje postęp i czas, przy błędzie
# końcówkę logu. Zwraca kod wyjścia polecenia.
run() {
    local desc="$1"; shift
    log "\$ $*"
    if [ "$GAUGE" = "0" ] && [ ! -t 1 ]; then
        info "$desc"
        if "$@" >>"$LOG" 2>&1; then return 0; else local rc=$?; tail -n 15 "$LOG" | sed 's/^/      /'; return $rc; fi
    fi
    "$@" >>"$LOG" 2>&1 &
    local pid=$! start=$SECONDS frames='-\|/' i=0 el
    local base=$(( (STEP_CUR - 1) * 100 / STEP_TOTAL )) slice=$(( 100 / STEP_TOTAL ))
    while kill -0 "$pid" 2>/dev/null; do
        el=$((SECONDS - start))
        if [ "$GAUGE" = "1" ]; then
            # W obrębie etapu pasek rośnie powoli (asymptotycznie), żeby było widać, że coś się dzieje.
            GAUGE_PCT=$(( base + slice * el / (el + 30) ))
            GAUGE_DETAIL="$desc… ${el} s"
            gauge_redraw
            sleep 1
        else
            printf "\r  ${CYAN}%s${NC}  %s ${DIM}(%ds)${NC}\033[K" "${frames:$((i % 4)):1}" "$desc" "$el"
            i=$((i + 1))
            sleep 0.2
        fi
    done
    local rc=0; wait "$pid" || rc=$?
    if [ "$GAUGE" = "1" ]; then
        if [ $rc -eq 0 ]; then GAUGE_DETAIL="✓ $desc ($((SECONDS - start)) s)"; else GAUGE_DETAIL="✗ $desc (kod $rc)"; fi
        gauge_redraw
        return $rc
    fi
    if [ $rc -eq 0 ]; then
        printf "\r  ${GREEN}✓${NC}  %s ${DIM}(%ds)${NC}\033[K\n" "$desc" $((SECONDS - start))
    else
        printf "\r  ${RED}✗${NC}  %s ${DIM}(kod %d)${NC}\033[K\n" "$desc" "$rc"
        echo -e "${DIM}      ── ostatnie linie logu ($LOG) ──${NC}"
        tail -n 15 "$LOG" | sed 's/^/      /'
    fi
    return $rc
}
must() { local desc="$1"; run "$@" || die "$desc — nie powiodło się"; }

# ── Moduły do wyboru ───────────────────────────────────────────────────────────
# Pakiety rozdzielone spacją; "a|b" = pierwszy dostępny w repozytorium.
# Dwa ekrany wyboru: najpierw magazyn i systemy plików, potem usługi.
STORAGE_COMPONENTS=(zfs bcache mdadm backup disktools iostat lvm btrfs xfs luks cifs ntfs exfat)
SERVICE_COMPONENTS=(docker kvm samba nfs iscsi ftp ups clamav mail wireguard openvpn firewall fail2ban dnsmasq kea sensors hwinfo sched remote ipmi downloads)
COMPONENTS=("${STORAGE_COMPONENTS[@]}" "${SERVICE_COMPONENTS[@]}")
declare -A C_LABEL C_PKGS C_CHECK C_DEF
# ── Magazyn i systemy plików ──
C_LABEL[zfs]="ZFS — pule, snapshoty, RAID-Z";        C_PKGS[zfs]="zfsutils-linux";                   C_CHECK[zfs]=zfs;            C_DEF[zfs]=off
C_LABEL[bcache]="bcache — cache SSD dla dysków HDD"; C_PKGS[bcache]="bcache-tools";                  C_CHECK[bcache]=make-bcache; C_DEF[bcache]=off
C_LABEL[mdadm]="RAID programowy (mdadm)";            C_PKGS[mdadm]="mdadm";                          C_CHECK[mdadm]=mdadm;        C_DEF[mdadm]=off
C_LABEL[disktools]="Narzędzia dysków (SMART, NVMe, diody LED, SCSI)"; C_PKGS[disktools]="smartmontools hdparm nvme-cli sg3-utils lsscsi ledmon"; C_CHECK[disktools]=smartctl; C_DEF[disktools]=on
C_LABEL[iostat]="Statystyki I/O dysków (sysstat)";    C_PKGS[iostat]="sysstat";                       C_CHECK[iostat]=iostat;      C_DEF[iostat]=on
C_LABEL[backup]="Kopie zapasowe (restic)";            C_PKGS[backup]="restic";                        C_CHECK[backup]=restic;      C_DEF[backup]=on
C_LABEL[lvm]="LVM — woluminy logiczne";              C_PKGS[lvm]="lvm2";                             C_CHECK[lvm]=lvm;            C_DEF[lvm]=off
C_LABEL[btrfs]="Btrfs";                              C_PKGS[btrfs]="btrfs-progs";                    C_CHECK[btrfs]=mkfs.btrfs;   C_DEF[btrfs]=off
C_LABEL[xfs]="XFS";                                  C_PKGS[xfs]="xfsprogs";                         C_CHECK[xfs]=mkfs.xfs;       C_DEF[xfs]=off
C_LABEL[luks]="Szyfrowanie dysków LUKS (cryptsetup)"; C_PKGS[luks]="cryptsetup";                     C_CHECK[luks]=cryptsetup;    C_DEF[luks]=off
C_LABEL[cifs]="Montowanie udziałów SMB/CIFS";        C_PKGS[cifs]="cifs-utils";                      C_CHECK[cifs]=mount.cifs;    C_DEF[cifs]=on
C_LABEL[ntfs]="Dyski NTFS (Windows)";                C_PKGS[ntfs]="ntfs-3g";                         C_CHECK[ntfs]=ntfs-3g;       C_DEF[ntfs]=on
C_LABEL[exfat]="Dyski exFAT (pendrive, karty)";      C_PKGS[exfat]="exfatprogs|exfat-utils";         C_CHECK[exfat]=mkfs.exfat;   C_DEF[exfat]=on
# ── Usługi ──
C_LABEL[docker]="Docker + Compose";                  C_PKGS[docker]="docker.io docker-compose-v2|docker-compose";   C_CHECK[docker]=docker;      C_DEF[docker]=on
C_LABEL[kvm]="Maszyny wirtualne KVM + noVNC";        C_PKGS[kvm]="qemu-kvm|qemu-system-x86|qemu-system-arm qemu-utils libvirt-daemon-system libvirt-clients virtinst novnc websockify"; C_CHECK[kvm]=virsh; C_DEF[kvm]=off
C_LABEL[samba]="Udziały SMB + Time Machine (Samba)"; C_PKGS[samba]="samba smbclient avahi-daemon"; C_CHECK[samba]=smbd;         C_DEF[samba]=on
C_LABEL[nfs]="Udziały NFS";                          C_PKGS[nfs]="nfs-kernel-server nfs-common";     C_CHECK[nfs]=exportfs;       C_DEF[nfs]=on
C_LABEL[iscsi]="Dyski iSCSI (LIO / targetcli)";       C_PKGS[iscsi]="targetcli-fb";                   C_CHECK[iscsi]=targetcli;    C_DEF[iscsi]=off
C_LABEL[ftp]="Serwer FTP (vsftpd)";                  C_PKGS[ftp]="vsftpd";                           C_CHECK[ftp]=vsftpd;         C_DEF[ftp]=off
C_LABEL[ups]="Zasilacz UPS (NUT)";                   C_PKGS[ups]="nut";                              C_CHECK[ups]=upsc;           C_DEF[ups]=off
C_LABEL[clamav]="Antywirus ClamAV";                  C_PKGS[clamav]="clamav clamav-daemon clamav-freshclam"; C_CHECK[clamav]=clamscan; C_DEF[clamav]=off
C_LABEL[mail]="Poczta (Postfix + Dovecot)";          C_PKGS[mail]="postfix dovecot-core dovecot-imapd"; C_CHECK[mail]=postfix;    C_DEF[mail]=off
C_LABEL[wireguard]="VPN WireGuard";                  C_PKGS[wireguard]="wireguard-tools qrencode";   C_CHECK[wireguard]=wg;       C_DEF[wireguard]=off
C_LABEL[openvpn]="VPN OpenVPN";                      C_PKGS[openvpn]="openvpn easy-rsa";             C_CHECK[openvpn]=openvpn;    C_DEF[openvpn]=off
C_LABEL[firewall]="Zapora UFW";                      C_PKGS[firewall]="ufw";                         C_CHECK[firewall]=ufw;       C_DEF[firewall]=off
C_LABEL[fail2ban]="Fail2ban — blokada ataków na hasła"; C_PKGS[fail2ban]="fail2ban";               C_CHECK[fail2ban]=fail2ban-client; C_DEF[fail2ban]=on
C_LABEL[dnsmasq]="Serwer DHCP + DNS (dnsmasq)";       C_PKGS[dnsmasq]="dnsmasq";                      C_CHECK[dnsmasq]=dnsmasq;    C_DEF[dnsmasq]=off
C_LABEL[kea]="Serwer DHCP Kea (ISC, zamiast dnsmasq)"; C_PKGS[kea]="kea-dhcp4-server";              C_CHECK[kea]=kea-dhcp4;      C_DEF[kea]=off
C_LABEL[sensors]="Czujniki temperatur (lm-sensors)"; C_PKGS[sensors]="lm-sensors";                   C_CHECK[sensors]=sensors;    C_DEF[sensors]=on
C_LABEL[hwinfo]="Informacje o sprzęcie (dmidecode, lspci, lsusb)"; C_PKGS[hwinfo]="dmidecode pciutils usbutils ethtool mokutil"; C_CHECK[hwinfo]=dmidecode; C_DEF[hwinfo]=on
C_LABEL[sched]="Harmonogram zadań (cron, at)";         C_PKGS[sched]="cron at";                        C_CHECK[sched]=at;           C_DEF[sched]=on
C_LABEL[remote]="Zdalne serwery, synchronizacja, Wake-on-LAN"; C_PKGS[remote]="openssh-client sshpass rsync bind9-dnsutils|dnsutils wakeonlan|etherwake"; C_CHECK[remote]=sshpass; C_DEF[remote]=off
C_LABEL[ipmi]="IPMI / BMC serwera (ipmitool)";       C_PKGS[ipmi]="ipmitool";                        C_CHECK[ipmi]=ipmitool;      C_DEF[ipmi]=off
C_LABEL[downloads]="Download Center (ffmpeg, aria2, yt-dlp)"; C_PKGS[downloads]="ffmpeg wget aria2"; C_CHECK[downloads]=aria2c; C_DEF[downloads]=off

is_installed() { command -v "${C_CHECK[$1]}" &>/dev/null || [ -x "/usr/sbin/${C_CHECK[$1]}" ] || [ -x "/sbin/${C_CHECK[$1]}" ]; }

# ── Argumenty ──────────────────────────────────────────────────────────────────
MODE=""            # install | update | quick
PORT=""
SKIP_BUILD=0
ASSUME_YES=0
NO_REPOS=0
PKG_ARG=""         # "" = zapytaj / domyślne, "none", "all" albo lista id
usage() {
    cat <<EOF
Użycie: sudo bash install.sh [opcje]

Bez opcji instalator pokazuje menu (Nowa instalacja / Aktualizacja / Szybka
aktualizacja) i listę modułów do zainstalowania.

Tryb:
  --install              Nowa instalacja (wybór portu i modułów)
  --update               Aktualizacja — kompilacja ze źródeł, kopia konfiguracji
  --quick-update         Szybka aktualizacja z gotowych plików (bez kompilacji)
Opcje:
  --port PORT            Port HTTP panelu (domyślnie 80; przy aktualizacji zachowany)
  --packages a,b,c       Moduły do zainstalowania (id z listy poniżej)
  --all                  Wszystkie moduły
  --no-packages          Bez dodatkowych modułów
  --skip-build           Użyj gotowych binarek i bundle.js
  --no-repos             Nie zmieniaj źródeł apt (bez dodawania contrib / universe)
  -y, --yes              Bez pytań (wartości domyślne)
  --list-packages        Pokaż dostępne moduły

Log instalacji: $LOG
EOF
}
list_packages() {
    local c
    echo "Magazyn i systemy plików:"
    for c in "${STORAGE_COMPONENTS[@]}"; do
        printf "  %-10s %-42s %s\n" "$c" "${C_LABEL[$c]}" "$(is_installed "$c" && echo '(zainstalowany)' || true)"
    done
    echo "Usługi:"
    for c in "${SERVICE_COMPONENTS[@]}"; do
        printf "  %-10s %-42s %s\n" "$c" "${C_LABEL[$c]}" "$(is_installed "$c" && echo '(zainstalowany)' || true)"
    done
}
while [[ $# -gt 0 ]]; do
    case $1 in
        --install)       MODE=install; shift ;;
        --update)        MODE=update; shift ;;
        --quick-update)  MODE=quick; shift ;;
        --port)          [ $# -ge 2 ] || { echo "--port wymaga wartości" >&2; exit 1; }; PORT="$2"; shift 2 ;;
        --packages)      [ $# -ge 2 ] || { echo "--packages wymaga listy" >&2; exit 1; }; PKG_ARG="$2"; shift 2 ;;
        --all)           PKG_ARG=all; shift ;;
        --no-packages)   PKG_ARG=none; shift ;;
        --skip-build)    SKIP_BUILD=1; shift ;;
        --no-repos)      NO_REPOS=1; shift ;;
        -y|--yes)        ASSUME_YES=1; shift ;;
        --list-packages) list_packages; exit 0 ;;
        -h|--help)       usage; echo; list_packages; exit 0 ;;
        *) echo "Nieznana opcja: $1 (zobacz --help)" >&2; exit 1 ;;
    esac
done
if [ -n "$PORT" ] && ! [[ "$PORT" =~ ^[0-9]+$ && "$PORT" -ge 1 && "$PORT" -le 65535 ]]; then
    echo "Nieprawidłowy port: $PORT" >&2; exit 1
fi

[ "$(id -u)" = "0" ] || { echo -e "${RED}  ✗${NC}  Uruchom jako root: sudo bash install.sh" >&2; exit 1; }
[ "$SCRIPT_DIR" != "$INSTALL_DIR" ] || { echo "Uruchom instalator z katalogu ze źródłami, nie z $INSTALL_DIR" >&2; exit 1; }
log ""; log "######## Nimbus installer $(date '+%F %T') ########"

# ── Interakcja (whiptail, a gdy go brak — zwykłe menu tekstowe) ───────────────
INTERACTIVE=0
if [ "$ASSUME_YES" = "0" ] && ( : </dev/tty ) 2>/dev/null; then INTERACTIVE=1; fi
HAS_WHIPTAIL=0
if command -v whiptail &>/dev/null && [ -t 1 ]; then HAS_WHIPTAIL=1; fi

ask_yes_no() {   # ask_yes_no "pytanie" domyślnie(t/n)
    local q="$1" def="${2:-t}" ans
    if [ "$INTERACTIVE" != "1" ]; then [ "$def" = "t" ]; return; fi
    if [ "$HAS_WHIPTAIL" = "1" ]; then
        local extra=(); [ "$def" = "n" ] && extra=(--defaultno)
        whiptail --title "Nimbus" "${extra[@]}" --yesno "$q" 10 70 </dev/tty >/dev/tty 2>&1; return
    fi
    read -r -p "  $q [$( [ "$def" = t ] && echo 'T/n' || echo 't/N')] " ans </dev/tty || ans=""
    ans="${ans:-$def}"; [[ "$ans" =~ ^[tTyY] ]]
}

EXISTING=0
if [ -x "$NIMBUS_BIN" ] || [ -f /etc/systemd/system/nimbus.service ]; then EXISTING=1; fi
PREBUILT=0
if [ -f "$SCRIPT_DIR/nimbus" ] && [ -f "$SCRIPT_DIR/web/static/bundle.js" ]; then PREBUILT=1; fi

choose_mode() {
    local def=install; [ "$EXISTING" = "1" ] && def=update
    if [ "$INTERACTIVE" = "0" ]; then MODE=$def; return 0; fi
    local status="Nimbus nie jest jeszcze zainstalowany."
    [ "$EXISTING" = "1" ] && status="Wykryto istniejącą instalację w $INSTALL_DIR."
    if [ "$HAS_WHIPTAIL" = "1" ]; then
        local items
        if [ "$EXISTING" = "1" ]; then
            items=(update  "Aktualizacja — kompilacja, kopia konfiguracji, ten sam port"
                   install "Nowa instalacja — wybór portu i modułów (dane zostają)")
            [ "$PREBUILT" = "1" ] && items+=(quick "Szybka aktualizacja — gotowe pliki, bez kompilacji")
        else
            items=(install "Nowa instalacja — wybór portu i modułów")
        fi
        MODE=$(whiptail --title "Nimbus NAS Panel v$NIMBUS_VERSION" --default-item "$def" \
            --ok-button "Dalej" --cancel-button "Wyjście" \
            --menu "$status\n\nCo chcesz zrobić?" 16 78 4 "${items[@]}" 3>&1 1>&2 2>&3 </dev/tty) \
            || { clear; echo "Anulowano."; exit 0; }
        return 0
    fi
    echo -e "  $status\n"
    if [ "$EXISTING" = "1" ]; then
        echo "    1) Aktualizacja         — kompilacja ze źródeł, kopia konfiguracji, ten sam port"
        echo "    2) Nowa instalacja      — wybór portu i modułów (dane zostają)"
        [ "$PREBUILT" = "1" ] && echo "    3) Szybka aktualizacja  — gotowe pliki, bez kompilacji"
    else
        echo "    2) Nowa instalacja      — wybór portu i modułów"
    fi
    echo "    0) Wyjście"
    local d=1 ans; [ "$def" = install ] && d=2
    read -r -p "  Wybór [$d]: " ans </dev/tty || ans=""
    case "${ans:-$d}" in
        1) [ "$EXISTING" = "1" ] && MODE=update || MODE=install ;;
        2) MODE=install ;;
        3) if [ "$PREBUILT" = "1" ]; then MODE=quick; else die "Brak gotowych plików dla szybkiej aktualizacji"; fi ;;
        0) echo "Anulowano."; exit 0 ;;
        *) die "Nieznany wybór: $ans" ;;
    esac
    return 0
}

SELECTED=()
# pick_components TYTUŁ OPIS id… — jeden ekran wyboru; zmienia tablicę "on"
# funkcji choose_packages (bash: zasięg dynamiczny).
pick_components() {
    local title="$1" desc="$2"; shift 2
    local ids=("$@") c
    if [ "$HAS_WHIPTAIL" = "1" ]; then
        local items=() lbl out hint
        for c in "${ids[@]}"; do
            lbl="${C_LABEL[$c]}"; is_installed "$c" && lbl+="  [zainstalowany]"
            items+=("$c" "$lbl" "$([ -n "${on[$c]:-}" ] && echo ON || echo OFF)")
        done
        if [ "$MODE" = "install" ]; then hint="$desc"
        else hint="$desc Zainstalowane są już zaznaczone."; fi
        out=$(whiptail --title "$title" --separate-output --ok-button "Dalej" --cancel-button "Anuluj" \
            --checklist "$hint\nSpacja — zaznacz/odznacz, Tab — przyciski, Enter — dalej.\nOdznaczenie zainstalowanego modułu go nie usuwa." \
            25 78 15 "${items[@]}" 3>&1 1>&2 2>&3 </dev/tty) || { clear; echo "Anulowano."; exit 0; }
        for c in "${ids[@]}"; do unset "on[$c]"; done
        while IFS= read -r c; do [ -n "$c" ] && on[$c]=1; done <<<"$out"
    else
        # Menu tekstowe: numery przełączają moduły, Enter kończy wybór.
        local ans n i mark
        while true; do
            echo ""; echo "  $title — wpisz numery (np. 1 4 7), aby zaznaczyć/odznaczyć; Enter — dalej:"
            i=1
            for c in "${ids[@]}"; do
                mark=" "; [ -n "${on[$c]:-}" ] && mark="x"
                printf "   %2d) [%s] %-42s %s\n" "$i" "$mark" "${C_LABEL[$c]}" "$(is_installed "$c" && echo '✓ zainstalowany' || true)"
                i=$((i + 1))
            done
            read -r -p "  > " ans </dev/tty || ans=""
            [ -z "$ans" ] && break
            for n in $ans; do
                if [[ "$n" =~ ^[0-9]+$ ]] && [ "$n" -ge 1 ] && [ "$n" -le "${#ids[@]}" ]; then
                    c="${ids[$((n - 1))]}"
                    if [ -n "${on[$c]:-}" ]; then unset "on[$c]"; else on[$c]=1; fi
                fi
            done
        done
    fi
}

choose_packages() {
    SELECTED=()
    local c p
    case "$PKG_ARG" in
        none) return 0 ;;
        all)  SELECTED=("${COMPONENTS[@]}"); return 0 ;;
        "")   ;;
        *)    IFS=',' read -ra req <<<"$PKG_ARG"
              for p in "${req[@]}"; do
                  p="${p// /}"; [ -n "$p" ] || continue
                  [ -n "${C_LABEL[$p]:-}" ] || die "Nieznany moduł: $p (zobacz --list-packages)"
                  SELECTED+=("$p")
              done
              return 0 ;;
    esac
    # Zaznaczone od razu: to, co już jest zainstalowane, a przy nowej instalacji
    # także zalecany zestaw. Odznaczenie zainstalowanego modułu go nie usuwa.
    declare -A on=()
    for c in "${COMPONENTS[@]}"; do
        if is_installed "$c"; then on[$c]=1
        elif [ "$MODE" = "install" ] && [ "${C_DEF[$c]}" = on ]; then on[$c]=1; fi
    done
    if [ "$INTERACTIVE" = "1" ]; then
        pick_components "Magazyn i systemy plików" \
            "Wybierz, z jakich technologii dyskowych chcesz korzystać." "${STORAGE_COMPONENTS[@]}"
        pick_components "Usługi" \
            "Wybierz usługi i moduły panelu." "${SERVICE_COMPONENTS[@]}"
    fi
    for c in "${COMPONENTS[@]}"; do
        if [ -n "${on[$c]:-}" ]; then SELECTED+=("$c"); fi
    done
    return 0
}

choose_port() {
    if [ "$MODE" != "install" ] && [ -f /etc/systemd/system/nimbus.service ]; then
        local existing
        existing=$(grep "ExecStart=" /etc/systemd/system/nimbus.service | grep -o '\-port [0-9]*' | awk '{print $2}' || true)
        [ -z "$PORT" ] && PORT="${existing:-80}"
        return 0
    fi
    [ -n "$PORT" ] && return 0
    PORT=80
    [ "$INTERACTIVE" = "1" ] || return 0
    local ans
    if [ "$HAS_WHIPTAIL" = "1" ]; then
        ans=$(whiptail --title "Port panelu" --inputbox "Port HTTP, na którym będzie dostępny panel:" 10 60 80 \
            3>&1 1>&2 2>&3 </dev/tty) || { echo "Anulowano."; exit 0; }
    else
        read -r -p "  Port HTTP panelu [80]: " ans </dev/tty || ans=""
    fi
    ans="${ans:-80}"
    [[ "$ans" =~ ^[0-9]+$ && "$ans" -ge 1 && "$ans" -le 65535 ]] || die "Nieprawidłowy port: $ans"
    PORT="$ans"
    return 0
}

# ── Nagłówek i wybory ──────────────────────────────────────────────────────────
echo ""
echo -e "${CYAN}╔══════════════════════════════════════════════════════════════${NC}"
echo -e "${CYAN}║  ${BOLD}Nimbus NAS Panel${NC}${CYAN}  v$NIMBUS_VERSION — instalator${NC}"
echo -e "${CYAN}╚══════════════════════════════════════════════════════════════${NC}"
echo ""

[ -n "$MODE" ] || choose_mode
if [ "$MODE" != "install" ] && [ "$EXISTING" = "0" ]; then
    echo -e "  ${YELLOW}⚠${NC}  Brak istniejącej instalacji — wykonuję nową instalację."
    MODE=install
fi
if [ "$MODE" = "quick" ]; then SKIP_BUILD=1; fi
choose_port
choose_packages

case "$MODE" in
    install) MODE_LABEL="Nowa instalacja" ;;
    update)  MODE_LABEL="Aktualizacja" ;;
    quick)   MODE_LABEL="Szybka aktualizacja" ;;
esac
TO_INSTALL=()
for c in "${SELECTED[@]}"; do
    if ! is_installed "$c"; then TO_INSTALL+=("$c"); fi
done

if [ ${#TO_INSTALL[@]} -gt 0 ]; then
    MODULES_TXT="$(for c in "${TO_INSTALL[@]}"; do printf '%s, ' "${C_LABEL[$c]}"; done | sed 's/, $//')"
else
    MODULES_TXT="bez nowych modułów"
fi
USE_GAUGE=0
if [ "$INTERACTIVE" = "1" ] && [ "$HAS_WHIPTAIL" = "1" ]; then
    USE_GAUGE=1
    case "$MODE" in
        install) WHAT="zainstaluje Nimbus, skonfiguruje usługi systemd i uruchomi panel." ;;
        update)  WHAT="zrobi kopię konfiguracji, skompiluje nową wersję i zrestartuje panel." ;;
        quick)   WHAT="zrobi kopię konfiguracji, podmieni pliki i zrestartuje panel." ;;
    esac
    whiptail --title "Nimbus — potwierdzenie" --yes-button "Start" --no-button "Anuluj" --yesno \
"Tryb:   $MODE_LABEL
Port:   $PORT
Nowe moduły: $MODULES_TXT

Instalator $WHAT
Szczegóły w logu: $LOG

Rozpocząć?" 18 78 </dev/tty >/dev/tty 2>&1 || { clear; echo "Anulowano."; exit 0; }
else
    echo -e "  ${BOLD}Tryb:${NC}    $MODE_LABEL"
    echo -e "  ${BOLD}Port:${NC}    $PORT"
    echo -e "  ${BOLD}Moduły:${NC}  $MODULES_TXT"
    echo -e "  ${BOLD}Log:${NC}     $LOG"
    if [ "$INTERACTIVE" = "1" ]; then
        echo ""
        ask_yes_no "Rozpocząć: $MODE_LABEL?" t || { echo "Anulowano."; exit 0; }
    fi
fi

# Liczba etapów dla paska postępu
STEP_TOTAL=9                                                    # źródła, system, repozytoria, zależności, katalogi, pliki, systemd, uprawnienia, start
[ ${#TO_INSTALL[@]} -gt 0 ] && STEP_TOTAL=$((STEP_TOTAL + 2))   # moduły + ich konfiguracja
[ "$SKIP_BUILD" = "0" ] && STEP_TOTAL=$((STEP_TOTAL + 2))       # narzędzia + kompilacja
[ "$MODE" != "install" ] && STEP_TOTAL=$((STEP_TOTAL + 1))      # kopia konfiguracji
log "mode=$MODE port=$PORT skip_build=$SKIP_BUILD modules=${TO_INSTALL[*]:-}"
if [ "$USE_GAUGE" = "1" ]; then gauge_start "Nimbus NAS Panel — $MODE_LABEL"; fi

# ══ Źródła ══════════════════════════════════════════════════════════════════════
step "Weryfikacja źródeł"
info "Katalog instalatora: $SCRIPT_DIR"
if [ "$SKIP_BUILD" = "0" ]; then
    [ -f "$SCRIPT_DIR/go.mod" ]               || die "Brak go.mod — uruchom install.sh z katalogu ze źródłami"
    [ -f "$SCRIPT_DIR/web/static/entry.jsx" ] || die "Brak entry.jsx — uszkodzony pakiet instalacyjny"
else
    [ -f "$SCRIPT_DIR/nimbus" ]               || die "Brak binarki 'nimbus' — użyj trybu Aktualizacja (z kompilacją)"
    [ -f "$SCRIPT_DIR/web/static/bundle.js" ] || die "Brak bundle.js — użyj trybu Aktualizacja (z kompilacją)"
    [ -f "$SCRIPT_DIR/nimbus-dl" ]            || warn "Brak binarki nimbus-dl — Download Center będzie niedostępny"
fi
ok "Źródła zweryfikowane"

# ══ System ══════════════════════════════════════════════════════════════════════
step "Sprawdzanie systemu"
if [ -f /etc/os-release ]; then . /etc/os-release; info "System: ${PRETTY_NAME:-nieznany}"; fi
ARCH=$(uname -m)
info "Architektura: $ARCH"
[ "$ARCH" = "x86_64" ] || [ "$ARCH" = "aarch64" ] || warn "Architektura $ARCH może nie być obsługiwana"
HAS_APT=0
if command -v apt-get &>/dev/null; then HAS_APT=1; else warn "apt-get niedostępny — zależności i moduły trzeba zainstalować ręcznie"; fi

if DL_STOP_OUTPUT=$(systemctl stop nimbus-dl 2>&1); then
    info "nimbus-dl zatrzymany na czas instalacji"
elif [ "$(systemctl show nimbus-dl.service --property=LoadState --value 2>/dev/null || true)" != "not-found" ]; then
    die "Nie można zatrzymać nimbus-dl: $DL_STOP_OUTPUT"
fi
ok "System gotowy"

# ══ Repozytoria ═════════════════════════════════════════════════════════════════
# >>> repozytoria
# Debian minimalny ma często tylko "main" (ZFS jest w contrib), po instalacji z
# płyty zostaje wpis cdrom: (apt czeka wtedy na płytę), a Ubuntu minimal/cloud
# bywa bez "universe" (docker.io, sshpass, novnc, aria2, targetcli-fb…).
# Uzupełniamy komponenty tylko we wpisach oficjalnych repozytoriów systemu
# (suite = nazwa wydania, komponent main). Kopia każdego zmienionego pliku: .nimbus-bak
APT_DIR=${APT_DIR:-/etc/apt}
REPOS_CHANGED=0
repo_wanted_components() {
    case "${ID:-}" in
        debian)
            local c="main contrib non-free"
            if [ -z "${VERSION_ID:-}" ] || [ "${VERSION_ID%%.*}" -ge 12 ] 2>/dev/null; then c+=" non-free-firmware"; fi
            echo "$c" ;;
        ubuntu) echo "main restricted universe multiverse" ;;
    esac
}
repo_fix_file() {   # $1 plik, $2 format (list|sources)
    local f="$1" tmp
    tmp=$(mktemp) || return 1
    if [ "$2" = "list" ]; then
        awk -v want="$WANT" -v code="$CODE" '
        function official(u) { return u ~ /debian|ubuntu/ && u !~ /launchpad|docker|proxmox|nvidia/ }
        /^[ \t]*deb(-src)?[ \t]+(\[[^]]*\][ \t]+)?cdrom:/ { print "# nimbus: wyłączone (płyta instalacyjna) # " $0; next }
        /^[ \t]*deb(-src)?[ \t]/ && $0 !~ /#/ {
            line = $0; sub(/^[ \t]+/, "", line)
            opts = ""; if (match(line, /\[[^]]*\]/)) { opts = substr(line, RSTART, RLENGTH); line = substr(line, 1, RSTART-1) substr(line, RSTART+RLENGTH) }
            n = split(line, f, /[ \t]+/)
            uri = f[2]; suite = f[3]
            if (official(uri) && (suite == code || suite ~ ("^" code "[-/](updates|security|backports)$"))) {
                delete have; for (j = 4; j <= n; j++) have[f[j]] = 1
                if (have["main"]) {
                    add = ""; m = split(want, w, " ")
                    for (k = 1; k <= m; k++) if (!have[w[k]]) add = add " " w[k]
                    if (add != "") { sub(/[ \t]+$/, "", $0); print $0 add; next }
                }
            }
        }
        { print }' "$f" > "$tmp"
    else
        awk -v want="$WANT" -v code="$CODE" '
        function official(u) { return u ~ /debian|ubuntu/ && u !~ /launchpad|docker|proxmox|nvidia/ }
        function flush(   i, ok, s, n, k, m, w, have, add, j, f) {
            if (cnt == 0) return
            if (uris ~ /^cdrom:/ && enabled) { buf[++cnt] = "Enabled: no"; enabled = 0 }
            ok = official(uris) && compline > 0 && enabled
            if (ok) {
                ok = 0; n = split(suites, s, /[ \t]+/)
                for (i = 1; i <= n; i++) if (s[i] == code || s[i] ~ ("^" code "-(updates|security|backports)$")) ok = 1
            }
            if (ok) {
                n = split(comps, f, /[ \t]+/); for (j = 1; j <= n; j++) have[f[j]] = 1
                if (have["main"]) {
                    add = ""; m = split(want, w, " ")
                    for (k = 1; k <= m; k++) if (!have[w[k]]) add = add " " w[k]
                    if (add != "") { sub(/[ \t]+$/, "", buf[compline]); buf[compline] = buf[compline] add }
                }
            }
            for (i = 1; i <= cnt; i++) print buf[i]
            cnt = 0; uris = ""; suites = ""; comps = ""; compline = 0; enabled = 1
        }
        BEGIN { enabled = 1 }
        /^[ \t]*$/ { flush(); print; next }
        {
            buf[++cnt] = $0
            if ($0 ~ /^URIs:/)       { uris = $0;   sub(/^URIs:[ \t]*/, "", uris) }
            if ($0 ~ /^Suites:/)     { suites = $0; sub(/^Suites:[ \t]*/, "", suites) }
            if ($0 ~ /^Components:/) { comps = $0;  sub(/^Components:[ \t]*/, "", comps); compline = cnt }
            if ($0 ~ /^Enabled:[ \t]*no/) enabled = 0
        }
        END { flush() }' "$f" > "$tmp"
    fi
    if ! cmp -s "$f" "$tmp"; then
        [ -e "$f.nimbus-bak" ] || cp -p "$f" "$f.nimbus-bak"
        cat "$tmp" > "$f"
        REPOS_CHANGED=1
        info "Repozytoria: uzupełniono $f (kopia: $f.nimbus-bak)"
    fi
    rm -f "$tmp"
}
repo_has_system_entry() {   # czy jest aktywny wpis głównego repozytorium wydania
    local f
    for f in "$APT_DIR/sources.list" "$APT_DIR"/sources.list.d/*.list; do
        [ -f "$f" ] || continue
        awk -v code="$CODE" '/^[ \t]*deb[ \t]/ && $0 !~ /cdrom:/ { line=$0; gsub(/\[[^]]*\]/, "", line); split(line, f, /[ \t]+/); if (f[1]=="") { u=f[3]; s=f[4] } else { u=f[2]; s=f[3] } if (u ~ /debian|ubuntu/ && s == code) found=1 } END { exit !found }' "$f" && return 0
    done
    for f in "$APT_DIR"/sources.list.d/*.sources; do
        [ -f "$f" ] || continue
        awk -v code="$CODE" 'BEGIN{RS=""} /URIs:[^\n]*(debian|ubuntu)/ && $0 !~ /Enabled:[ \t]*no/ && $0 !~ /URIs:[ \t]*cdrom:/ { if (match($0, /Suites:[^\n]*/)) { n=split(substr($0, RSTART+7, RLENGTH-7), s, /[ \t]+/); for (i=1;i<=n;i++) if (s[i]==code) found=1 } } END { exit !found }' "$f" && return 0
    done
    return 1
}
repo_write_default() {
    local f="$APT_DIR/sources.list.d/nimbus-system.sources" arch
    arch=$(dpkg --print-architecture 2>/dev/null || echo amd64)
    case "$ID" in
        debian)
            cat > "$f" <<SRC
# Dodane przez instalator Nimbus — brakowało głównego repozytorium systemu.
Types: deb
URIs: http://deb.debian.org/debian
Suites: $CODE $CODE-updates
Components: $WANT
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg

Types: deb
URIs: http://security.debian.org/debian-security
Suites: $CODE-security
Components: $WANT
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
SRC
            ;;
        ubuntu)
            local mirror=http://archive.ubuntu.com/ubuntu sec=http://security.ubuntu.com/ubuntu
            if [ "$arch" != "amd64" ] && [ "$arch" != "i386" ]; then mirror=http://ports.ubuntu.com/ubuntu-ports; sec=$mirror; fi
            cat > "$f" <<SRC
# Dodane przez instalator Nimbus — brakowało głównego repozytorium systemu.
Types: deb
URIs: $mirror
Suites: $CODE $CODE-updates $CODE-backports
Components: $WANT
Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg

Types: deb
URIs: $sec
Suites: $CODE-security
Components: $WANT
Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg
SRC
            ;;
    esac
    REPOS_CHANGED=1
    info "Repozytoria: dodano $f"
}
ensure_repos() {
    CODE=${VERSION_CODENAME:-${UBUNTU_CODENAME:-}}
    WANT=$(repo_wanted_components)
    if [ -z "$WANT" ] || [ -z "$CODE" ]; then
        info "Repozytoria: system ${ID:-nieznany} — pomijam (obsługiwane: Debian, Ubuntu)"; return 0
    fi
    local f
    [ -f "$APT_DIR/sources.list" ] && repo_fix_file "$APT_DIR/sources.list" list
    for f in "$APT_DIR"/sources.list.d/*.list; do [ -f "$f" ] && repo_fix_file "$f" list; done
    for f in "$APT_DIR"/sources.list.d/*.sources; do [ -f "$f" ] && repo_fix_file "$f" sources; done
    repo_has_system_entry || repo_write_default
    if [ "$REPOS_CHANGED" = "1" ]; then ok "Repozytoria uzupełnione: $WANT"; else ok "Repozytoria systemu kompletne ($WANT)"; fi
}
# <<< repozytoria
if [ "$HAS_APT" = "1" ] && [ "$NO_REPOS" = "0" ]; then
    step "Repozytoria pakietów"
    ensure_repos
fi

# ══ Zależności podstawowe ═══════════════════════════════════════════════════════
step "Zależności podstawowe"
APT_UPDATED=0
apt_update() {
    [ "$APT_UPDATED" = "1" ] && return 0
    run "Odświeżanie listy pakietów (apt update)" apt-get update -q || return 1
    APT_UPDATED=1
}
# Wynik najpierw do zmiennej: przy "set -o pipefail" "apt-cache … | grep -q" zwraca 141
# (grep kończy po pierwszym trafieniu, apt-cache dostaje SIGPIPE) i pakiet uchodzi za brakujący.
# LC_ALL=C, bo apt tłumaczy nazwę pola "Candidate".
pkg_policy()    { LC_ALL=C apt-cache policy "$1" 2>/dev/null || true; }
pkg_candidate() { [[ "$(pkg_policy "$1")" =~ Candidate:\ [^\(] ]]; }
resolve_pkgs() {   # rozwija "a|b" do pierwszego dostępnego pakietu
    local spec alt found out=()
    for spec in $1; do
        found=""
        IFS='|' read -ra alts <<<"$spec"
        for alt in "${alts[@]}"; do
            if pkg_candidate "$alt"; then found=$alt; break; fi
        done
        if [ -n "$found" ]; then out+=("$found"); else log "  brak pakietu w repozytorium: $spec"; fi
    done
    echo "${out[@]}"
}
if [ "$HAS_APT" = "1" ]; then
    # Tylko to, bez czego panel nie wystartuje (logowanie PAM, usługa dyskowa w Pythonie,
    # sieć, certyfikaty). Wszystko inne to moduły do zaznaczenia w menu.
    BASE_PKGS="python3 libpam0g curl gzip ca-certificates openssl iproute2 util-linux"
    [ "$SKIP_BUILD" = "0" ] && BASE_PKGS+=" build-essential libpam0g-dev make"
    MISSING=()
    pkg_installed() { [[ "$(dpkg-query -W -f='${Status}' "$1" 2>/dev/null || true)" == *"install ok installed"* ]]; }
    for spec in $BASE_PKGS; do
        have=0; IFS='|' read -ra alts <<<"$spec"
        for alt in "${alts[@]}"; do pkg_installed "$alt" && { have=1; break; }; done
        [ "$have" = "1" ] || MISSING+=("$spec")
    done
    if [ ${#MISSING[@]} -gt 0 ]; then
        apt_update || warn "apt update nie powiodło się — próbuję z lokalnej listy pakietów"
        # shellcheck disable=SC2207  # resolve_pkgs zwraca listę rozdzieloną spacjami
        RESOLVED=($(resolve_pkgs "${MISSING[*]}"))
        [ ${#RESOLVED[@]} -eq ${#MISSING[@]} ] || warn "Część pakietów bazowych nie jest dostępna w repozytorium — szczegóły w $LOG"
        if [ ${#RESOLVED[@]} -gt 0 ]; then
            must "Instalacja: ${RESOLVED[*]}" apt-get install -y -q "${RESOLVED[@]}"
        fi
    else
        ok "Wszystkie zależności podstawowe są już zainstalowane"
    fi
fi

# Wtyczka "docker compose" (v2) z oficjalnych wydań, gdy dystrybucja jej nie ma.
install_compose_plugin() {
    local arch dir=/usr/local/lib/docker/cli-plugins tmp url
    case "$(uname -m)" in x86_64) arch=x86_64 ;; aarch64) arch=aarch64 ;; *) warn "Docker Compose v2: brak wydania dla $(uname -m)"; return 1 ;; esac
    url="https://github.com/docker/compose/releases/latest/download/docker-compose-linux-$arch"
    tmp=$(mktemp -d) || return 1
    if run "Docker Compose v2 (oficjalne wydanie)" curl -fsSL -o "$tmp/docker-compose" "$url" &&
       curl -fsSL -o "$tmp/docker-compose.sha256" "$url.sha256" &&
       (cd "$tmp" && sed 's/ .*/  docker-compose/; s/\*//' docker-compose.sha256 | sha256sum -c --status); then
        mkdir -p "$dir" && install -m 755 "$tmp/docker-compose" "$dir/docker-compose"
        docker compose version >/dev/null 2>&1 && ok "Docker Compose v2 zainstalowany" || warn "Docker Compose v2: wtyczka nie działa"
    else
        warn "Docker Compose v2 nie został zainstalowany (pobieranie lub suma kontrolna) — stosy Compose nie będą działać"
    fi
    rm -rf "$tmp"
}

# ══ Moduły ══════════════════════════════════════════════════════════════════════
FAILED_COMPONENTS=()
if [ ${#TO_INSTALL[@]} -gt 0 ]; then
    step "Instalacja modułów (${#TO_INSTALL[@]})"
    if [ "$HAS_APT" = "1" ]; then
        apt_update || warn "apt update nie powiodło się — próbuję z lokalnej listy pakietów"
        if [[ " ${TO_INSTALL[*]} " == *" mail "* ]]; then
            echo "postfix postfix/main_mailer_type select Internet Site" | debconf-set-selections
            echo "postfix postfix/mailname string $(hostname -f 2>/dev/null || hostname)" | debconf-set-selections
        fi
        n=0
        for c in "${TO_INSTALL[@]}"; do
            n=$((n + 1))
            spec="${C_PKGS[$c]}"
            if [ "$c" = "zfs" ] && [ "${ID:-}" = "debian" ]; then
                # Debian nie ma modułu ZFS w jądrze — budowany przez DKMS z nagłówków.
                spec="linux-headers-$(uname -r)|linux-headers-$(dpkg --print-architecture 2>/dev/null || echo amd64) zfs-dkms zfsutils-linux"
            fi
            pkgs=$(resolve_pkgs "$spec")
            if [ "$c" = "docker" ] && [[ " $pkgs " == *" docker-compose "* ]] &&
               [[ "$(pkg_policy docker-compose)" =~ Candidate:\ 1\. ]]; then
                # Debian 12: docker-compose 1.x (Python) nie daje "docker compose",
                # którego używa panel — wtyczkę v2 doinstalujemy niżej.
                pkgs=$(echo " $pkgs " | sed 's/ docker-compose / /; s/^ *//; s/ *$//')
            fi
            if [ -z "$pkgs" ]; then
                echo -e "  ${RED}✗${NC}  [$n/${#TO_INSTALL[@]}] ${C_LABEL[$c]} — brak pakietów w repozytorium"
                if [ "$c" = "zfs" ] && [ "${ID:-}" = "debian" ]; then
                    warn "ZFS na Debianie jest w repozytorium 'contrib' — sprawdź źródła apt (instalator dodaje je sam, chyba że użyto --no-repos)"
                fi
                FAILED_COMPONENTS+=("$c"); continue
            fi
            # shellcheck disable=SC2086  # lista pakietów ma się rozdzielić
            if run "[$n/${#TO_INSTALL[@]}] ${C_LABEL[$c]}" apt-get install -y -q $pkgs; then
                case "$c" in
                    zfs|bcache)
                        if modprobe "$c" >>"$LOG" 2>&1; then
                            echo "$c" > "/etc/modules-load.d/nimbus-$c.conf"
                        else
                            warn "${C_LABEL[$c]}: pakiet zainstalowany, ale moduł jądra '$c' się nie załadował (sprawdź Secure Boot / nagłówki jądra)"
                        fi ;;
                esac
                if [ "$c" = "downloads" ] && ! command -v yt-dlp &>/dev/null; then
                    if run "      yt-dlp (oficjalne wydanie)" curl -fsSL -o /usr/local/bin/yt-dlp \
                        https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp; then
                        chmod 755 /usr/local/bin/yt-dlp
                    else
                        warn "yt-dlp nie został zainstalowany"
                    fi
                fi
            else
                FAILED_COMPONENTS+=("$c")
            fi
        done
    else
        FAILED_COMPONENTS=("${TO_INSTALL[@]}")
    fi
    if [ ${#FAILED_COMPONENTS[@]} -eq 0 ]; then
        ok "Moduły zainstalowane"
    else
        warn "Nie zainstalowano: $(for c in "${FAILED_COMPONENTS[@]}"; do printf '%s, ' "${C_LABEL[$c]}"; done | sed 's/, $//') — szczegóły w $LOG"
    fi
fi

# ══ Narzędzia i kompilacja ══════════════════════════════════════════════════════
go_ok() {
    command -v go &>/dev/null || return 1
    local v; v=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
    [ -n "$v" ] && [ "$(printf '%s\n%s\n' "$GO_MIN" "$v" | sort -V | head -1)" = "$GO_MIN" ]
}
install_go() {
    local GO_ARCH=amd64; [ "$ARCH" = "aarch64" ] && GO_ARCH=arm64
    must "Pobieranie Go $GO_VER" curl -fsSL "https://go.dev/dl/go${GO_VER}.linux-${GO_ARCH}.tar.gz" -o /tmp/go.tar.gz
    rm -rf /usr/local/go
    must "Rozpakowywanie Go" tar -C /usr/local -xzf /tmp/go.tar.gz
    rm -f /tmp/go.tar.gz
}
install_esbuild() {
    if command -v go &>/dev/null && run "esbuild $ESBUILD_VER (go install)" \
        env GOBIN=/usr/local/bin go install "github.com/evanw/esbuild/cmd/esbuild@v$ESBUILD_VER"; then
        return 0
    fi
    local ea=linux-x64; [ "$ARCH" = "aarch64" ] && ea=linux-arm64
    rm -rf /tmp/esbuild-pkg; mkdir -p /tmp/esbuild-pkg
    must "esbuild $ESBUILD_VER (pobieranie)" curl -fsSL \
        "https://registry.npmjs.org/@esbuild/$ea/-/$ea-$ESBUILD_VER.tgz" -o /tmp/esbuild-pkg/e.tgz
    tar -xzf /tmp/esbuild-pkg/e.tgz -C /tmp/esbuild-pkg
    install -m 755 /tmp/esbuild-pkg/package/bin/esbuild /usr/local/bin/esbuild
    rm -rf /tmp/esbuild-pkg
}
if [ "$SKIP_BUILD" = "0" ]; then
    step "Narzędzia kompilacji"
    export PATH="$PATH:/usr/local/go/bin:/usr/local/bin"
    if go_ok; then
        ok "Go: $(go env GOVERSION)"
    else
        install_go
        go_ok || die "Go $GO_MIN+ niedostępne"
        ok "Go $(go env GOVERSION) zainstalowane"
    fi
    if command -v esbuild &>/dev/null && [ "$(esbuild --version 2>/dev/null)" = "$ESBUILD_VER" ]; then
        ok "esbuild $ESBUILD_VER"
    else
        install_esbuild
        ok "esbuild $(esbuild --version) gotowy"
    fi

    step "Kompilacja Nimbus"
    cd "$SCRIPT_DIR"
    rm -f web/static/bundle.js web/static/bundle.js.gz
    must "Frontend (JSX → bundle.js)" make js
    must "Backend (nimbus)" make go
    if [ -d "$SCRIPT_DIR/cmd/nimbus-dl" ]; then
        must "Download Center (nimbus-dl)" go build -buildvcs=false -o "$SCRIPT_DIR/nimbus-dl" ./cmd/nimbus-dl
    else
        warn "Brak cmd/nimbus-dl — Download Center nie zostanie zbudowany"
    fi
fi

# ══ Kopia konfiguracji (aktualizacja) ═══════════════════════════════════════════
BACKUP_DIR=""
if [ "$MODE" != "install" ]; then
    step "Kopia konfiguracji"
    if [ -d "$CONFIG_DIR" ] || [ -d "$DATA_DIR" ]; then
        BACKUP_DIR="/var/backups/nimbus-$(date +%Y%m%d-%H%M%S)"
        mkdir -p "$BACKUP_DIR"
        if [ -d "$CONFIG_DIR" ]; then cp -a "$CONFIG_DIR" "$BACKUP_DIR/" || warn "Kopia $CONFIG_DIR niepełna"; fi
        # Bez pobranych plików — potrafią zajmować dziesiątki GB.
        if [ -d "$DATA_DIR" ]; then
            run "Archiwum danych $DATA_DIR (bez downloads)" tar -C "$(dirname "$DATA_DIR")" \
                --exclude="$(basename "$DATA_DIR")/downloads" \
                -czf "$BACKUP_DIR/nimbus-data.tar.gz" "$(basename "$DATA_DIR")" \
                || warn "Kopia $DATA_DIR niepełna (szczegóły w $LOG)"
        fi
        ok "Kopia: $BACKUP_DIR"
    else
        info "Brak konfiguracji do skopiowania"
    fi
fi

# ══ Katalogi ════════════════════════════════════════════════════════════════════
step "Tworzenie katalogów"
mkdir -p "$INSTALL_DIR" "$CONFIG_DIR" "$DATA_DIR" "$DATA_DIR/downloads" "$DATA_DIR/quarantine"
chmod 750 "$CONFIG_DIR"
chmod 755 "$DATA_DIR/downloads"
chmod 700 "$DATA_DIR/quarantine"
ok "Katalogi gotowe"

# ══ Pliki ═══════════════════════════════════════════════════════════════════════
step "Instalacja plików"
if systemctl is-active --quiet nimbus 2>/dev/null; then
    must "Zatrzymywanie usługi nimbus" systemctl stop nimbus
fi
install -m 750 -o root -g root "$SCRIPT_DIR/nimbus" "$NIMBUS_BIN"
ok "nimbus → $NIMBUS_BIN"
if [ -f "$SCRIPT_DIR/nimbus-dl" ]; then
    install -m 750 -o root -g root "$SCRIPT_DIR/nimbus-dl" "$NIMBUS_DL_BIN"
    ok "nimbus-dl → $NIMBUS_DL_BIN"
fi
rm -rf "$INSTALL_DIR/web.new"
cp -r "$SCRIPT_DIR/web" "$INSTALL_DIR/web.new"
# Nieaktualny plik .gz serwowałby stary frontend.
for gz in "$INSTALL_DIR/web.new/static/"*.gz; do
    [ -e "$gz" ] || continue
    src="${gz%.gz}"
    if [ -f "$src" ] && [ "$src" -nt "$gz" ]; then rm -f "$gz"; fi
done
rm -f "$INSTALL_DIR/web.new/static/live.jsx" "$INSTALL_DIR/web.new/static/live.go"
rm -rf "$INSTALL_DIR/web"
mv "$INSTALL_DIR/web.new" "$INSTALL_DIR/web"
chown -R root:root "$INSTALL_DIR/web"
ok "Interfejs web → $INSTALL_DIR/web"

# ══ Konfiguracja nowych modułów ═════════════════════════════════════════════════
if [ ${#TO_INSTALL[@]} -gt 0 ]; then
    step "Konfiguracja modułów"
    for c in "${TO_INSTALL[@]}"; do
        is_installed "$c" || continue
        case $c in
            docker)  run "Docker: uruchamianie usługi" systemctl enable --now docker || warn "Docker nie wystartował"
                     docker compose version >/dev/null 2>&1 || install_compose_plugin ;;
            kea)     # Pakiet startuje z przykładową konfiguracją — DHCP włącza się w panelu (Sieć → DHCP).
                     systemctl disable --now kea-dhcp4-server >>"$LOG" 2>&1 || true ;;
            kvm)     run "KVM: uruchamianie libvirtd" systemctl enable --now libvirtd || warn "libvirtd nie wystartował" ;;
            clamav)  mkdir -p /var/lib/clamav/quarantine
                     chown -R clamav:clamav /var/lib/clamav/quarantine 2>/dev/null || true
                     ok "ClamAV: katalog kwarantanny" ;;
            sensors) run "Czujniki: wykrywanie (sensors-detect)" sensors-detect --auto || warn "sensors-detect nie powiódł się" ;;
            *)       ok "${C_LABEL[$c]}: gotowe" ;;
        esac
    done
fi
# Reguły udev dla UPS (Cypress 0665) — także przy aktualizacji, jeśli NUT jest obecny.
if is_installed ups; then
    cat > /etc/udev/rules.d/90-nimbus-ups.rules << 'UDEV'
SUBSYSTEM=="usb", ATTR{idVendor}=="0665", MODE="0666", GROUP="nut"
KERNEL=="hidraw*", ATTRS{idVendor}=="0665", MODE="0666", GROUP="nut"
UDEV
    udevadm control --reload-rules 2>/dev/null || true
    udevadm trigger 2>/dev/null || true
fi

# ══ systemd ═════════════════════════════════════════════════════════════════════
step "Konfiguracja usług systemd"
must "Usługa operacji dyskowych (nimbus-disc-jobs)" bash "$SCRIPT_DIR/services/disc-jobs/install.sh"

DL_TOKEN_FILE="$CONFIG_DIR/dl-token"
if [ -s "$DL_TOKEN_FILE" ]; then
    info "Zachowuję istniejący token nimbus-dl"
else
    ( umask 077; tr -dc 'A-Za-z0-9' < /dev/urandom 2>/dev/null | head -c 48 > "$DL_TOKEN_FILE" ) || true
    [ -s "$DL_TOKEN_FILE" ] || tr -d '-' < /proc/sys/kernel/random/uuid > "$DL_TOKEN_FILE"
    chmod 600 "$DL_TOKEN_FILE"
    ok "Wygenerowano token nimbus-dl"
fi
chown root:root "$DL_TOKEN_FILE"

cat > /etc/systemd/system/nimbus.service << EOF
[Unit]
Description=Nimbus NAS Panel v$NIMBUS_VERSION
Documentation=https://github.com/gekomod/nimbus
After=network-online.target nimbus-disc-jobs.service
Wants=network-online.target nimbus-disc-jobs.service

[Service]
Type=simple
User=root
WorkingDirectory=$INSTALL_DIR
ExecStart=$NIMBUS_BIN -port $PORT -web $INSTALL_DIR/web/static
Restart=on-failure
RestartSec=5
StandardOutput=journal
StandardError=journal
SyslogIdentifier=nimbus
LimitNOFILE=65536
LimitNPROC=4096

[Install]
WantedBy=multi-user.target
EOF

if [ -f "$NIMBUS_DL_BIN" ]; then
    cat > /etc/systemd/system/nimbus-dl.service << EOF
[Unit]
Description=Nimbus Download Center daemon
Documentation=https://github.com/gekomod/nimbus
After=network-online.target nimbus.service

[Service]
Type=simple
User=root
Environment=NIMBUS_PORT=$PORT
ExecStart=$NIMBUS_DL_BIN \\
    -port 9797 \\
    -localhost \\
    -token $(cat "$DL_TOKEN_FILE") \\
    -state $DATA_DIR \\
    -config $CONFIG_DIR
Restart=on-failure
RestartSec=5
StandardOutput=journal
StandardError=journal
SyslogIdentifier=nimbus-dl
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
EOF
fi
systemctl daemon-reload
# Zapamiętaj katalog ze źródłami — panel aktualizuje się z niego (System → Aktualizacja panelu).
if [ -d "$SCRIPT_DIR/.git" ] && [ -f "$SCRIPT_DIR/cmd/nimbus/main.go" ]; then
    echo "$SCRIPT_DIR" > "$CONFIG_DIR/source-dir"
fi
systemctl enable nimbus >>"$LOG" 2>&1
if [ -f "$NIMBUS_DL_BIN" ]; then systemctl enable nimbus-dl >>"$LOG" 2>&1; fi
ok "Usługi skonfigurowane (port panelu: $PORT)"

# ══ Uprawnienia ═════════════════════════════════════════════════════════════════
step "Uprawnienia"
chown root:root "$NIMBUS_BIN"; chmod 750 "$NIMBUS_BIN"
if [ -f "$NIMBUS_DL_BIN" ]; then chown root:root "$NIMBUS_DL_BIN"; chmod 750 "$NIMBUS_DL_BIN"; fi
ok "Uprawnienia ustawione"

# ══ Start ═══════════════════════════════════════════════════════════════════════
step "Uruchamianie Nimbus"
wait_active() {  # wait_active usługa sekundy — czeka, aż usługa będzie aktywna przez 2 s z rzędu
    local i stable=0
    for ((i=0; i<$2*2; i++)); do
        if systemctl is-active --quiet "$1"; then stable=$((stable + 1)); [ $stable -ge 4 ] && return 0; else stable=0; fi
        sleep 0.5
    done
    return 1
}
systemctl start nimbus || true
if run "Start panelu" wait_active nimbus 15; then
    ok "Nimbus działa"
else
    journalctl -u nimbus -n 20 --no-pager || true
    die "Panel nie uruchomił się"
fi
if [ -f "$NIMBUS_DL_BIN" ]; then
    systemctl start nimbus-dl || true
    if run "Start Download Center" wait_active nimbus-dl 10; then
        ok "nimbus-dl działa (port 9797, tylko localhost)"
    else
        warn "nimbus-dl nie wystartował — journalctl -u nimbus-dl -n 20"
    fi
fi

# ══ Podsumowanie ════════════════════════════════════════════════════════════════
IP=$(ip -4 route get 1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src"){print $(i+1); exit}}' || true)
IP="${IP:-localhost}"
if [ "$PORT" = "80" ]; then URL="http://${IP}"; else URL="http://${IP}:${PORT}"; fi

if [ "$GAUGE" = "1" ]; then
    GAUGE_PCT=100; STEP_TITLE="Gotowe"; GAUGE_DETAIL="✓ $MODE_LABEL zakończona"
    gauge_redraw; sleep 1
    gauge_stop
    WARN_TXT=""
    if [ ${#WARNINGS[@]} -gt 0 ]; then
        WARN_TXT="\n\nOstrzeżenia (${#WARNINGS[@]}):"
        for w in "${WARNINGS[@]:0:5}"; do WARN_TXT+="\n • ${w:0:70}"; done
    fi
    whiptail --title "Nimbus — $MODE_LABEL zakończona" --ok-button "OK" --msgbox \
"Panel działa:  $URL

Konfiguracja:  $CONFIG_DIR/
Kopia:         ${BACKUP_DIR:-—}
Log:           $LOG$WARN_TXT

Pełne podsumowanie pojawi się w terminalu." 20 78 </dev/tty >/dev/tty 2>&1 || true
    clear
fi
echo ""
echo -e "${GREEN}$(draw_bar "$STEP_TOTAL" "$STEP_TOTAL")  Gotowe!${NC}"
echo ""
echo -e "${GREEN}╔══════════════════════════════════════════════════════════════${NC}"
echo -e "${GREEN}║  ${BOLD}$MODE_LABEL zakończona pomyślnie${NC}"
echo -e "${GREEN}╟──────────────────────────────────────────────────────────────${NC}"
printf "${GREEN}║${NC}  %s\n" "Panel:          $URL"
printf "${GREEN}║${NC}  %s\n" "Logi panelu:    journalctl -fu nimbus"
printf "${GREEN}║${NC}  %s\n" "Konfiguracja:   $CONFIG_DIR/"
printf "${GREEN}║${NC}  %s\n" "Dane:           $DATA_DIR/"
if [ -n "$BACKUP_DIR" ]; then printf "${GREEN}║${NC}  %s\n" "Kopia:          $BACKUP_DIR"; fi
printf "${GREEN}║${NC}  %s\n" "Log instalacji: $LOG"
echo -e "${GREEN}╚══════════════════════════════════════════════════════════════${NC}"

echo ""
echo -e "  ${BOLD}Moduły:${NC}"
for c in "${COMPONENTS[@]}"; do
    if is_installed "$c"; then echo -e "   ${GREEN}✓${NC} ${C_LABEL[$c]}"; else echo -e "   ${DIM}· ${C_LABEL[$c]}${NC}"; fi
done
echo -e "  ${DIM}Kolejne moduły: sudo bash install.sh --update --packages <id,…>  (lista: --list-packages)${NC}"

if [ ${#WARNINGS[@]} -gt 0 ]; then
    echo ""
    echo -e "  ${YELLOW}${BOLD}Ostrzeżenia (${#WARNINGS[@]}):${NC}"
    for w in "${WARNINGS[@]}"; do echo -e "   ${YELLOW}⚠${NC} $w"; done
fi

echo ""
if [ "$MODE" = "install" ]; then
    echo -e "  Zaloguj się kontem systemowym z grupy sudo, wheel, admin lub nimbus"
    echo -e "  ${DIM}(lista grup: zmienna NIMBUS_ADMIN_GROUPS w usłudze nimbus).${NC}"
    ADMIN_LINE=$(journalctl -u nimbus -n 50 --no-pager 2>/dev/null | grep -i "hasło\|password" | tail -1 || true)
    if [ -n "$ADMIN_LINE" ]; then echo -e "  ${YELLOW}Konto awaryjne:${NC} $ADMIN_LINE"; fi
else
    echo -e "  Jeśli nie widzisz zmian w panelu — odśwież stronę z pominięciem cache (Ctrl+Shift+R)."
fi
echo ""
