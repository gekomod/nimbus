#!/bin/sh
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
VERSION="${VERSION:-0.1.0}"
ARCH="$(dpkg --print-architecture)"
PKG="nimbus-node-agent"
STAGE="$ROOT/build/${PKG}_${VERSION}_${ARCH}"
OUT="$ROOT/dist"

command -v go >/dev/null 2>&1 || { echo "Missing Go compiler (go)." >&2; exit 1; }
command -v dpkg-deb >/dev/null 2>&1 || { echo "Missing dpkg-deb (install dpkg-dev)." >&2; exit 1; }

rm -rf "$STAGE"
mkdir -p "$STAGE/DEBIAN" "$STAGE/usr/bin" "$STAGE/lib/systemd/system" "$STAGE/etc/default" "$OUT"

cd "$ROOT"
go mod tidy
CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOARCH)" go build -trimpath -ldflags="-s -w" -o "$STAGE/usr/bin/nimbus-node-agent" .

install -m 0644 "$ROOT/packaging/nimbus-node.service" "$STAGE/lib/systemd/system/nimbus-node.service"
install -m 0644 "$ROOT/packaging/nimbus-node.default" "$STAGE/etc/default/nimbus-node"
install -m 0755 "$ROOT/packaging/postinst" "$STAGE/DEBIAN/postinst"
install -m 0755 "$ROOT/packaging/prerm" "$STAGE/DEBIAN/prerm"
install -m 0755 "$ROOT/packaging/postrm" "$STAGE/DEBIAN/postrm"

cat > "$STAGE/DEBIAN/control" <<EOF
Package: nimbus-node-agent
Version: $VERSION
Section: admin
Priority: optional
Architecture: $ARCH
Maintainer: Nimbus Project
Depends: libc6, openssl, systemd, smartmontools, pciutils, util-linux, procps, coreutils, rsync
Description: Nimbus Debian host management agent
 Read-only HTTPS API for Nimbus host inventory, network, storage and diagnostics.
EOF

chmod 0755 "$STAGE/DEBIAN"
dpkg-deb --root-owner-group --build "$STAGE" "$OUT/${PKG}_${VERSION}_${ARCH}.deb"
echo "Package built: $OUT/${PKG}_${VERSION}_${ARCH}.deb"
