# Stoa

Stoa is a self-hosted video meeting server and web client. The server is a single Go binary built on [pion/webrtc](https://github.com/pion/webrtc), and the client is a [Preact](https://preactjs.com) single-page app.

Stoa is at an early stage. People who sign in through [m1ngsama ID](https://auth.m1ng.space) create rooms and moderate them. Anyone with a room's link can join as a guest. In a meeting, people exchange audio and video with simulcast, share screens, chat, and raise hands, and the room's creator can mute or remove people and end the meeting. Recording comes next; see [#8](https://github.com/m1ngsama/stoa/issues/8) for the design and plan.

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

Open <http://localhost:8080>, sign in, and create a room. Signing in locally needs a local m1ngsama ID, because the production one accepts only `https://meet.m1ng.space` as Stoa's callback; pass its address with `-issuer`.

Browsers allow camera access only on `https://` pages and on `localhost`. In production, put Stoa behind a TLS reverse proxy, run it with `-origin https://meet.m1ng.space`, and open UDP port 7881 for media.

Stoa keeps created rooms in `rooms.json` and the key that signs session cookies in `session.key`, both in the `-data` directory. Back up that directory; losing `session.key` signs everyone out.

## Server flags

| Flag         | Default                   | Meaning                                                                         |
| ------------ | ------------------------- | ------------------------------------------------------------------------------- |
| `-http`      | `127.0.0.1:8080`          | Address for HTTP and WebSocket signalling                                       |
| `-ice-port`  | `7881`                    | UDP port that carries all media                                                 |
| `-public-ip` | none                      | Comma-separated public addresses to advertise when the server is behind 1:1 NAT |
| `-static`    | none                      | Directory of the built web client to serve at `/`                               |
| `-origin`    | `http://localhost:8080`   | Public origin people reach Stoa at                                              |
| `-issuer`    | `https://auth.m1ng.space` | m1ngsama ID origin that signs people in                                         |
| `-data`      | `data`                    | Directory for created rooms and the session key                                 |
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
- `internal/api` serves the HTTP endpoints for rooms.
- `apps/web` is the web client.
- `e2e` holds the browser test and a stand-in for m1ngsama ID that it signs in with.

## License

Not chosen yet.
