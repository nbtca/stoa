# Deploy Stoa

Stoa serves the browser client and meeting API from one process. Put it behind an HTTPS reverse proxy and expose the media port directly. The examples below use `meet.example.com` and `203.0.113.10`. Replace both with your own values.

## Before you start

1. [Register sign-in](#register-sign-in) for hosts. Guests can join by link without an account.
2. **Configure HTTPS.** Forward HTTP and WebSocket requests to `127.0.0.1:8080`. Preserve the original `Host` header and allow WebSocket upgrades on `/ws`. Set `-origin` to the public URL without a trailing slash.
3. **Route media.** Allow inbound UDP and TCP on port 7881. Clients that cannot use UDP can fall back to TCP. Behind 1:1 NAT, forward both protocols and advertise the public address with `-public-ip`.

## Register sign-in

Choose one provider per installation. Register `https://meet.example.com/auth/callback` as the redirect URI and `https://meet.example.com/` as the post-logout redirect URI. Keep the trailing slash on the second URL.

- Stoa defaults to [m1ngsama ID](https://auth.m1ng.space/) with client ID `stoa`. A custom `-issuer` must implement the same [sign-in, key discovery and sign-out endpoints](../internal/auth/auth.go).
- For [NBTCA accounts](https://docs.nbtca.space/concepts/nbtca-account), register a dedicated public single-page application (SPA) in NBTCA's Logto tenant. Add `-nbtca-client-id=<app-id>` to the Compose `command` list or the systemd `ExecStart` line. Leave `-issuer` unset so Stoa uses `https://auth.app.nbtca.space`. Stoa requests only `openid profile` and exchanges the authorization code on the server using [PKCE](https://www.rfc-editor.org/rfc/rfc7636.html). No client secret is required.

Before switching providers, [back up the data directory](#data-and-recordings) and verify the owners of existing rooms. Stoa rejects sessions from the previous provider. Room links still work, but Stoa doesn't transfer moderation or recording access between accounts, even if their names or IDs match.

## Docker Compose

Start the service from the repository root.

```sh
export STOA_PUBLIC_IP=203.0.113.10
export STOA_ORIGIN=https://meet.example.com
docker compose -f deploy/compose.yaml up -d
```

The [Compose file](compose.yaml) uses the development image and a named volume at `/data`. To build the image locally, run `docker build -t ghcr.io/nbtca/stoa:edge .` before starting Compose.

<details>
<summary>Run the container directly</summary>

```sh
docker run -d --name stoa --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -p 7881:7881/tcp -p 7881:7881/udp \
  -v stoa-data:/data \
  ghcr.io/nbtca/stoa:edge \
  -public-ip 203.0.113.10 -origin https://meet.example.com
```

The image serves the client from `/web`. Append server flags after the image name to override defaults, including `-issuer` for a compatible identity service.

</details>

## Linux with systemd

Build the server and web client on the target Linux host using the [build commands](../README.md#try-it-locally). Stop after `vp run web#build`. For a first installation, run these commands from the repository root.

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin stoa
sudo install -m 755 bin/stoa /usr/local/bin/stoa
sudo mkdir -p /usr/local/share/stoa/web
sudo cp -r apps/web/dist/. /usr/local/share/stoa/web/
sudo install -D -m 644 deploy/stoa.env.example /etc/stoa/stoa.env
sudo install -m 644 deploy/stoa.service /etc/systemd/system/stoa.service
```

For a [tagged release](https://github.com/nbtca/stoa/releases), extract the Linux archive for your CPU architecture. Run the installation commands from the extracted directory using `stoa` and `web/.` in place of `bin/stoa` and `apps/web/dist/.`. The service and environment files are at the archive root.

Edit `/etc/stoa/stoa.env` to set `STOA_ORIGIN` and `STOA_PUBLIC_IP`. The [unit](stoa.service) stores data under `/var/lib/stoa/data` and sets a memory limit of `300M`.

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now stoa
```

## Verify the deployment

Open the public URL, sign in and create a room. Join from a second device on another network. Check audio in both directions, then share a screen. A working homepage alone does not test the media port.

### Check the Linux UDP buffers

All participants share one UDP socket. Stoa requests space for bursts of keyframes, audio and feedback. [Linux doubles socket buffer requests for bookkeeping](https://man7.org/linux/man-pages/man7/socket.7.html). If the kernel caps either request, Stoa logs the effective size at startup and continues serving meetings.

| Buffer  | Requested bytes | Expected readback | Host limit          | UDP error counter |
| ------- | --------------: | ----------------: | ------------------- | ----------------- |
| Receive |         4194304 |           8388608 | `net.core.rmem_max` | `RcvbufErrors`    |
| Send    |         1048576 |           2097152 | `net.core.wmem_max` | `SndbufErrors`    |

If the matching counter rises under load, check `sysctl net.core.rmem_max net.core.wmem_max` on the Linux host. If a limit falls below the requested size, consider raising it under your host's network policy. These limits affect other applications too. Keep larger values. Restart Stoa and [repeat the same load](../cmd/stoa-load/README.md). A `UDP send queue full` warning counts outgoing packets dropped before reaching the kernel.

## Data and recordings

Back up the entire data directory and restrict access to the backup. It contains `rooms.json`, the session signing key `session.key` and audio under `recordings/<room>/<meeting>/`. Losing the signing key signs everyone out.

Recording is a room setting. Changes take effect at the next meeting and apply to every subsequent meeting until disabled. The room owner can download and delete recordings. Stoa keeps them until the owner deletes them or deletes the room.

## Server flags

Run `bin/stoa -help` to check the flags for your build. These defaults apply to the standalone binary.

| Flag               | Default                   | Meaning                                                                         |
| ------------------ | ------------------------- | ------------------------------------------------------------------------------- |
| `-http`            | `127.0.0.1:8080`          | Address for HTTP and WebSocket signalling                                       |
| `-ice-port`        | `7881`                    | UDP port that carries all media, and TCP port for clients that cannot use UDP   |
| `-public-ip`       | none                      | Comma-separated public addresses to advertise when the server is behind 1:1 NAT |
| `-static`          | none                      | Directory of the built web client to serve at `/`                               |
| `-origin`          | `http://localhost:8080`   | Public origin people reach Stoa at                                              |
| `-issuer`          | `https://auth.m1ng.space` | Identity provider origin. See [Register sign-in](#register-sign-in) for NBTCA   |
| `-nbtca-client-id` | none                      | Public Logto application ID for NBTCA sign-in                                   |
| `-data`            | `data`                    | Directory for created rooms, the session key, and recordings                    |
| `-debug`           | `false`                   | Log debug messages                                                              |
| `-version`         |                           | Print the version and exit                                                      |
