# Nimbus Node Agent

A separate Go process for Debian 13, packaged as a `.deb` and managed by systemd. This initial version provides an authenticated HTTPS API with read-only inventory and a restricted rsync transfer operation for host inventory, network interfaces, block devices, ZFS status, SMART discovery, controllers and basic diagnostics.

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


## Restricted qBittorrent file transfer

The agent can transfer an explicit list of completed files from `/root/Downloads` to a preconfigured rsync daemon module on the Nimbus server. It does not accept shell commands or arbitrary source/destination paths. Transfers are asynchronous, limited to 100 regular files per job and two concurrent jobs. Symlinks, path traversal, directories and non-regular files are rejected. The agent never deletes source files.

Install rsync on both hosts. Configure the Nimbus server's rsync daemon with a dedicated write-only staging module (for example `/srv/nimbus-staging`), a dedicated transfer account/password, and network access limited to the agent host. Do not expose the rsync daemon to the internet. Configure the agent's `/etc/default/nimbus-node`:

```sh
NIMBUS_RSYNC_DEST=rsync://nimbus-transfer@192.168.31.170:873/nimbus-staging
NIMBUS_RSYNC_PASSWORD_FILE=/etc/nimbus-node/rsync.pass
NIMBUS_RSYNC_SOURCE_ROOT=/root/Downloads
```

The password file must be owned by root and mode 0600. The rsync module must be configured to write only into the staging directory; use a dedicated rsync account and disable module deletion. Restart the agent after configuration.

Start a transfer with authenticated HTTPS:

```sh
curl --cacert tls.crt -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"id":"torrent-0123456789","files":["Release/Film.mkv","Release/Film.pl.srt"]}' \
  https://192.168.31.213:8765/api/v1/transfers
```

Poll `GET /api/v1/transfers/{id}` until status is `done` or `error`. The endpoint only reports transfer completion; Nimbus must still verify SHA-256 and import into Radarr. Source torrents/files are not removed. Transfer job state is persisted atomically in `/var/lib/nimbus-node/transfers.json` (directory mode 0700, file mode 0600). Set `NIMBUS_TRANSFER_STATE_FILE` in `/etc/default/nimbus-node` to use another location. Completed jobs and progress are restored after restart. Jobs that were `running` or `cleaning` are marked `interrupted` because the rsync process cannot survive an Agent restart. Partial destination files are retained; resubmit the same transfer ID to resume that job's staging directory with rsync `--partial --append-verify`. Progress is checkpointed at most every five seconds, with state also saved at job transitions.
