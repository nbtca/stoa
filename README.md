# Stoa

Stoa is a self-hosted video meeting server and web client. The server is a single Go binary built on [pion/webrtc](https://github.com/pion/webrtc), and the client is a [Preact](https://preactjs.com) single-page app.

Stoa is at an early stage. People who sign in through [m1ngsama ID](https://auth.m1ng.space) create rooms and moderate them. Anyone with a room's link can join as a guest. In a meeting, people exchange audio and video with simulcast, share a screen one person at a time, chat, and raise hands, and the room's creator can mute or remove people, stop a screen share, and end the meeting. A creator can turn on recording for a room. Every meeting in it is then recorded as audio only, one Ogg Opus file per microphone or shared screen, and everyone sees that before and while they take part. See [#8](https://github.com/nbtca/stoa/issues/8) for the design and plan.

## Requirements

- Go 1.27 or later
- FFmpeg, only to run the recording tests; they are skipped without it
- [Vite+](https://viteplus.dev), which provides `vp` and installs the pinned Node.js and pnpm

## Build and run

```sh
vp install
vp run build:server
vp run web#build
bin/stoa -static apps/web/dist
```

Open <http://localhost:8080>, sign in, and create a room. Signing in locally needs a local m1ngsama ID, because the production one accepts only `https://meet.m1ng.space` as Stoa's callback; pass its address with `-issuer`.

Browsers allow camera access only on `https://` pages and on `localhost`. In production, put Stoa behind a TLS reverse proxy, run it with `-origin https://meet.m1ng.space`, and open port 7881 for media over both UDP and TCP.

Stoa keeps created rooms in `rooms.json`, the key that signs session cookies in `session.key`, and recordings under `recordings/<room>/<meeting>/`, all in the `-data` directory. Back up that directory; losing `session.key` signs everyone out. Recordings stay until the room's creator deletes them, and an hour of one person speaking takes at most about 30 MB.

## Deploy

Each push to `main` publishes the image `ghcr.io/nbtca/stoa:edge`. A `v*` tag publishes `latest` and the version tags, and attaches Linux archives for amd64 and arm64 to the GitHub release. Each archive holds the binary, the web client, and a systemd unit.

Either way, put Stoa behind a TLS reverse proxy that forwards HTTP and WebSocket to it, and open port 7881 for UDP and TCP.

### Docker

The example uses the current development image. To build it from this checkout, run `docker build -t ghcr.io/nbtca/stoa:edge .` at the repository root. For production, pin a tested image by digest.

```sh
docker run -d --name stoa --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -p 7881:7881/tcp -p 7881:7881/udp \
  -v stoa-data:/data \
  ghcr.io/nbtca/stoa:edge \
  -public-ip 203.0.113.10 -origin https://meet.example.com
```

[`deploy/compose.yaml`](deploy/compose.yaml) does the same with Docker Compose; set `STOA_PUBLIC_IP` and `STOA_ORIGIN` before `docker compose up -d`. The image listens on `0.0.0.0:8080`, serves the web client from `/web`, and keeps its data in the `/data` volume. Flags after the image name are passed to the server.

### systemd

```sh
version=v1.2.3   # the release to install
tar -xzf "stoa-$version-linux-amd64.tar.gz" && cd "stoa-$version-linux-amd64"
sudo useradd --system --no-create-home --shell /usr/sbin/nologin stoa
sudo install -m 755 stoa /usr/local/bin/stoa
sudo mkdir -p /usr/local/share/stoa && sudo cp -r web /usr/local/share/stoa/
sudo install -D -m 644 stoa.env.example /etc/stoa/stoa.env   # then edit it
sudo install -m 644 stoa.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now stoa
```

The unit keeps data in `/var/lib/stoa/data` and limits the server to 300 MB of memory.

## Server flags

| Flag         | Default                   | Meaning                                                                         |
| ------------ | ------------------------- | ------------------------------------------------------------------------------- |
| `-http`      | `127.0.0.1:8080`          | Address for HTTP and WebSocket signalling                                       |
| `-ice-port`  | `7881`                    | UDP port that carries all media, and TCP port for clients that cannot use UDP   |
| `-public-ip` | none                      | Comma-separated public addresses to advertise when the server is behind 1:1 NAT |
| `-static`    | none                      | Directory of the built web client to serve at `/`                               |
| `-origin`    | `http://localhost:8080`   | Public origin people reach Stoa at                                              |
| `-issuer`    | `https://auth.m1ng.space` | m1ngsama ID origin that signs people in                                         |
| `-data`      | `data`                    | Directory for created rooms, the session key, and recordings                    |
| `-debug`     | `false`                   | Log debug messages                                                              |
| `-version`   |                           | Print the version and exit                                                      |

## Development

```sh
vp run dev             # web client on Vite's dev server, proxying /ws, /api, and /auth to 127.0.0.1:8080
go run ./cmd/stoa      # server, in another terminal
vp check               # format, lint, and type check the TypeScript
go test -race ./...    # Go unit tests
vp run e2e             # builds both, then signs in, creates a room, and joins it from headless Chromium
```

Set `PEERS` to change how many browsers the end-to-end test starts. It defaults to 3.

## Layout

- `cmd/stoa` is the server entry point.
- `internal/sfu` holds rooms, participants, signalling, and media forwarding.
- `internal/auth` signs people in through m1ngsama ID and keeps their session in a signed cookie.
- `internal/store` saves created rooms.
- `internal/record` writes recordings as Ogg Opus files and lists and deletes them.
- `internal/api` serves the HTTP endpoints for rooms.
- `apps/web` is the web client.
- `e2e` holds the browser test and a stand-in for m1ngsama ID that it signs in with.

## Contributing

Open an issue with steps to reproduce the problem, the browser and server versions, and what you expected to happen. Leave out room links, credentials, and recordings. For a pull request, include the checks you ran from [the project checklist](AGENTS.md#checks).

Report security vulnerabilities [privately](SECURITY.md).

## License

Stoa is available under the [MIT License](LICENSE). See the third-party notices for the [server](THIRD_PARTY_NOTICES.txt) and [web client](apps/web/public/THIRD_PARTY_NOTICES.txt).
