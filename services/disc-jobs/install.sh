#!/usr/bin/env bash
set -e

echo "  → Instalacja nimbus-disc-jobs"

if [ "$(id -u)" != "0" ]; then
    echo "  ✗ Uruchom jako root" >&2
    exit 1
fi

DISC_SOURCE="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"

if ! command -v python3 >/dev/null 2>&1; then
    echo "  ✗ Brak python3" >&2
    exit 1
fi

if systemctl is-active --quiet nimbus-disc-jobs 2>/dev/null; then
    echo "  → Aktywne nimbus-disc-jobs — sprawdzam aktywne zadania"
    if ! python3 -c '
import http.client, json, socket, sys
sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
sock.settimeout(5)
sock.connect("/run/nimbus/disc-jobs.sock")
conn = http.client.HTTPConnection("localhost", timeout=5)
conn.sock = sock
conn.request("POST", "/drain")
resp = conn.getresponse()
data = json.load(resp)
if resp.status != 200:
    print("Nie można sprawdzić zadań: HTTP %s" % resp.status, file=sys.stderr)
    sys.exit(1)
if not data.get("drained"):
    print("Nie udało się przygotować usługi do aktualizacji", file=sys.stderr)
    sys.exit(1)
'; then
        echo "  ✗ Nie udało się przygotować nimbus-disc-jobs do aktualizacji" >&2
        exit 1
    fi
    echo "  ✓ Usługa przygotowana do aktualizacji"
else
    echo "  → nimbus-disc-jobs nie jest aktywny — instalacja od zera"
fi

echo "  → Kopiowanie plików"
install -d -m 0755 /etc/nimbus
install -m 0755 "$DISC_SOURCE/nimbus-disc-jobs" /usr/sbin/nimbus-disc-jobs
install -m 0644 "$DISC_SOURCE/nimbus-disc-jobs.service" /etc/systemd/system/nimbus-disc-jobs.service

echo "  → Przeładowanie systemd"
systemctl daemon-reload

echo "  → Włączenie nimbus-disc-jobs"
systemctl enable nimbus-disc-jobs

echo "  → Restart nimbus-disc-jobs"
systemctl restart nimbus-disc-jobs

echo "  ✓ nimbus-disc-jobs skonfigurowany"
