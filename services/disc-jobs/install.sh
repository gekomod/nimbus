#!/usr/bin/env bash
# Keep this installer POSIX-shell compatible as some upgrade paths invoke it via /bin/sh.
set -e
[ "$(id -u)" = 0 ] || { echo 'Uruchom jako root' >&2; exit 1; }
DISC_SOURCE="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
command -v python3 >/dev/null || { echo 'Zainstaluj python3 przed uruchomieniem instalatora' >&2; exit 1; }
# Refuse to kill an active mkfs during an ordinary upgrade.
if systemctl is-active --quiet nimbus-disc-jobs; then
    python3 -c 'import http.client,json,socket; c=http.client.HTTPConnection("localhost"); c.connect=lambda: None; s=socket.socket(socket.AF_UNIX,socket.SOCK_STREAM); s.settimeout(5); s.connect("/run/nimbus/disc-jobs.sock"); c.sock=s; c.request("POST","/drain"); r=c.getresponse(); d=json.load(r); raise SystemExit("Nie można sprawdzić zadań; aktualizacja usługi wstrzymana" if r.status != 200 else ("Nie udało się przygotować usługi do aktualizacji" if not d.get("drained") else ""))'
fi
install -d -m 0755 /etc/nimbus
install -m 0755 "$DISC_SOURCE/nimbus-disc-jobs" /usr/sbin/nimbus-disc-jobs
install -m 0644 "$DISC_SOURCE/nimbus-disc-jobs.service" /etc/systemd/system/nimbus-disc-jobs.service
systemctl daemon-reload
systemctl enable nimbus-disc-jobs
systemctl restart nimbus-disc-jobs
