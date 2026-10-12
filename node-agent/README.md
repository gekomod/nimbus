# Nimbus Node Agent

Initial scaffold for the Debian 13 host agent. It exposes a small, read-only HTTP API for host identity, network interfaces, block-device inventory, and diagnostics. It binds to loopback by default; configure a protected private address only after adding TLS and provisioning a per-node credential.

## Build

```sh
cd node-agent
go build -o nimbus-node .
./nimbus-node -listen 127.0.0.1:8765
```

## API

- `GET /healthz`
- `GET /api/v1/inventory`
- `GET /api/v1/network`
- `GET /api/v1/storage`
- `GET /api/v1/diagnostics`

This first scaffold is deliberately read-only. Do not expose it directly to the internet. The next implementation stage should add mTLS or pinned node certificates, enrollment, audit logs, RBAC/capabilities, request IDs, and approval-gated write operations. Disk detach, RAID/controller changes, network changes, file deletion, and service restarts must never be arbitrary remote shell commands.
