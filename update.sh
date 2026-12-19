#!/usr/bin/env bash
# ╔══════════════════════════════════════════════════════════════╗
# ║  Nimbus — Aktualizacja                                       ║
# ║  Użycie: sudo bash update.sh            (z kompilacją)       ║
# ║          sudo bash update.sh --quick    (gotowe pliki z ZIP) ║
# ║  Skrót do install.sh — te same etapy i pasek postępu.        ║
# ╚══════════════════════════════════════════════════════════════╝
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

MODE="--update"
ARGS=()
for a in "$@"; do
    case "$a" in
        --quick|--quick-update) MODE="--quick-update" ;;
        *) ARGS+=("$a") ;;
    esac
done
# Bez --quick: kompiluj, gdy są źródła; w paczce z gotowymi plikami — szybka aktualizacja.
if [ "$MODE" = "--update" ] && [ ! -f "$SCRIPT_DIR/go.mod" ]; then MODE="--quick-update"; fi

exec bash "$SCRIPT_DIR/install.sh" "$MODE" "${ARGS[@]}"
