# Nimbus Node Agent

A separate Go process for Debian 13, packaged as a `.deb` and managed by systemd. It provides an authenticated HTTPS API for host inventory, network interfaces, block devices, ZFS status, SMART discovery, controllers and basic diagnostics, plus direct HTTP upload of completed qBittorrent files to their final Radarr movie directories.

## Build a Debian package

On Debian 13, install the build tools:

```sh
sudo apt update
sudo apt install -y golang-go dpkg-dev
```

Clone the feature branch and build:

```sh
git clone -b feature/nimbus-node-agent https://github.com/gekomod/nimbus.git
cd nimbus/node-agent
./build-deb.sh
```

The package is written to `dist/nimbus-node-agent_0.1.0_amd64.deb` (architecture suffix depends on the build host).

Install it:

```sh
sudo apt install ./dist/nimbus-node-agent_0.1.0_$(dpkg --print-architecture).deb
```

The package automatically installs and enables `nimbus-node.service`, generates a random bearer token and a self-signed TLS certificate on first install, then starts the service. It binds to `0.0.0.0:8765` by default (all IPv4 interfaces). Edit `/etc/default/nimbus-node` to change `LISTEN_ADDR`, then run `sudo systemctl restart nimbus-node`.

## Check status and logs

```sh
systemctl status nimbus-node --no-pager
journalctl -u nimbus-node -f
```

## Connect securely

The agent requires HTTPS and a bearer token for every API endpoint except `/healthz`. Retrieve the token and certificate through a trusted, administrator-only channel; do not paste the token into tickets or chat.

```sh
sudo cat /etc/nimbus-node/token
sudo cat /etc/nimbus-node/tls.crt
```

For a quick local test on the agent host (using the installed certificate and token):

```sh
TOKEN="$(sudo cat /etc/nimbus-node/token)"
curl --cacert /etc/nimbus-node/tls.crt -H "Authorization: Bearer $TOKEN" https://127.0.0.1:8765/api/v1/inventory
curl --cacert /etc/nimbus-node/tls.crt https://127.0.0.1:8765/healthz
```

Copy `tls.crt` to the Nimbus server using a secure channel and configure the Nimbus HTTP client to trust it. If the server IP changes after installation, regenerate the certificate so its Subject Alternative Name contains the new destination IP. The certificate is self-signed; clients must explicitly trust it. The bearer token is a per-host secret.

Because the listener binds to all interfaces, configure the host/network firewall to allow TCP/8765 only from the Nimbus server and trusted administration networks. **Binding to `0.0.0.0` does not mean the service should be exposed to the public internet.** The API is read-only at this stage; do not add arbitrary remote shell execution. Disk detach, RAID/controller changes, network changes, file deletion and service restarts require explicit, audited, capability-limited operations in a later stage.

## API

- `GET /healthz` (no bearer token; still HTTPS)
- `GET /api/v1/inventory`
- `GET /api/v1/network`
- `GET /api/v1/storage`
- `GET /api/v1/diagnostics`

## Uninstall

```sh
sudo apt remove nimbus-node-agent
```

A normal removal keeps `/etc/nimbus-node` and the token/certificate. To remove them too:

```sh
sudo apt purge nimbus-node-agent
```


## Direct qBittorrent-to-Radarr upload

The agent sends an explicit list of completed regular files from `/root/Downloads` over authenticated HTTP directly to the Nimbus upload endpoint. Nimbus resolves the final movie directory from Radarr's movie record (for example `/dysk9/Filmy/Film (2013)`), creates that directory when it is missing, writes each file through a temporary file in that same directory, and atomically renames it into place. There is no rsync daemon, staging directory, or second copy step. The agent does not accept shell commands or arbitrary absolute destination paths. Transfers are asynchronous, limited to 100 regular files per job and two concurrent jobs. Symlinks, path traversal, directories and non-regular files are rejected. The source files are retained until the Nimbus pipeline confirms the import.

Configure the agent's `/etc/default/nimbus-node` with the qBittorrent source directory:

```sh
NIMBUS_TRANSFER_SOURCE_ROOT=/root/Downloads
```

The Node Agent API remains authenticated HTTPS on port 8765. The file payload itself is sent over the existing Nimbus HTTP endpoint on port 80; do not change this to HTTPS or expose the agent API publicly without its token and certificate fingerprint.

The Nimbus receiver verifies the transfer token, writes the upload into the exact Radarr movie directory, and returns success only after the file is committed. The Node Agent retries transient HTTP 429/502/503/504 and network errors. Nimbus then verifies SHA-256 at the final destination before requesting a movie refresh from Radarr. Source torrents/files are not deleted by the agent. Transfer job state is persisted atomically in `/var/lib/nimbus-node/transfers.json` (directory mode 0700, file mode 0600). Set `NIMBUS_TRANSFER_STATE_FILE` in `/etc/default/nimbus-node` to use another location. Completed jobs and progress are restored after restart.
