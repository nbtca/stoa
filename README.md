# Stoa

Stoa is a self-hosted video meeting server and web client. The server is a single Go binary built on [pion/webrtc](https://github.com/pion/webrtc), and the client is a [Preact](https://preactjs.com) single-page app.

Stoa is at an early stage. Participants can join a room by name and exchange audio and video. Simulcast, bandwidth estimation, screen sharing, chat, sign-in, and recording come next; see [#8](https://github.com/m1ngsama/stoa/issues/8) for the design and plan.

## Requirements

- Go 1.27 or later
- [Vite+](https://viteplus.dev), which provides `vp` and installs the pinned Node.js and pnpm

## Build and run

```sh
vp install
vp run build:server
vp run web#build
bin/stoa -static apps/web/dist
```

Open <http://127.0.0.1:8080/r/demo> in two browser windows.

Browsers allow camera access only on `https://` pages and on `localhost`. In production, put Stoa behind a TLS reverse proxy and open UDP port 7881 for media.

## Server flags

| Flag         | Default          | Meaning                                                                         |
| ------------ | ---------------- | ------------------------------------------------------------------------------- |
| `-http`      | `127.0.0.1:8080` | Address for HTTP and WebSocket signalling                                       |
| `-ice-port`  | `7881`           | UDP port that carries all media                                                 |
| `-public-ip` | none             | Comma-separated public addresses to advertise when the server is behind 1:1 NAT |
| `-static`    | none             | Directory of the built web client to serve at `/`                               |
| `-debug`     | `false`          | Log debug messages                                                              |
| `-version`   |                  | Print the version and exit                                                      |

## Development

```sh
vp run dev             # web client on Vite's dev server, proxying /ws to 127.0.0.1:8080
go run ./cmd/stoa      # server, in another terminal
vp check               # format, lint, and type check the TypeScript
go test -race ./...    # Go unit tests
vp run e2e             # builds both, then joins one room from headless Chromium
```

Set `PEERS` to change how many browsers the end-to-end test starts. It defaults to 3.

## Layout

- `cmd/stoa` is the server entry point.
- `internal/sfu` holds rooms, participants, signalling, and media forwarding.
- `apps/web` is the web client.
- `e2e` holds the browser test.

## License

Not chosen yet.
