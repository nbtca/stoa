<h1 align="center">
  <img src=".github/assets/stoa.webp" width="100%" alt="Stoa">
</h1>

<p align="center">
  <strong>Self-hosted video meetings in the browser.</strong><br>
  Send a room link. Guests can join without an account or an app.
</p>

<p align="center">
  <a href="https://meet.nbtca.space/">NBTCA instance</a> ·
  <a href="#try-it-locally">Try it locally</a> ·
  <a href="deploy/README.md">Deployment</a> ·
  <a href="https://github.com/nbtca/Roadmap/issues/117">Roadmap</a> ·
  <a href="https://github.com/nbtca/stoa/actions/workflows/ci.yml">CI</a>
</p>

Stoa brings group calls and technical talks to your own server. A single Go binary forwards media with [Pion WebRTC](https://github.com/pion/webrtc) and serves the [Preact](https://preactjs.com/) client. The interface is in Simplified Chinese.

Stoa is in **early development**. To create a room on [meet.nbtca.space](https://meet.nbtca.space/), sign in with your [NBTCA account](https://docs.nbtca.space/concepts/nbtca-account). Other installations use [m1ngsama ID](https://auth.m1ng.space/) by default.

## Inside a meeting

![A local Stoa meeting with four simulated participants, their cameras off and the chat panel open](.github/assets/meeting.webp)

- Share one screen at a time. Choose text mode for code and documents or motion mode for video.
- On a congested downlink, Stoa uses the viewer’s bandwidth feedback to lower camera quality. Screen shares, pinned cameras and speakers take priority.
- Pin a participant, raise your hand or ask a question in chat. Room owners can mute or remove participants, stop screen sharing and end the meeting.
- Enable audio recording for a room. Participants see a notice before joining and a badge during the call. Stoa saves a separate Ogg Opus file for each microphone and shared audio track. Video and screen images are never recorded.

## Try it locally

You can host a test meeting without a real account. Install [Go](https://go.dev/dl/) 1.27.5 or later and [Vite+](https://viteplus.dev/). Use Node.js 22.18 or later. Run these commands from the repository root.

**1. Build Stoa and start the test sign-in service.** Leave this terminal open.

```sh
vp install --frozen-lockfile
vp run build:server
vp run web#build
vp node --input-type=module -e 'import { startIssuer } from "./e2e/issuer.ts"; await startIssuer("localhost:18081")'
```

**2. Start the server in another terminal.** Use a fresh data directory to keep test rooms separate.

```sh
bin/stoa -static apps/web/dist -data "$(mktemp -d)" -issuer http://localhost:18081
```

**3. Join from two windows.** Open <http://localhost:8080> and select **用 m1ngsama ID 登录**. The test service signs you in as `owner`. Enter a meeting title and a room name such as `weekly`, then select **创建会议室**. Open the room link in a private window to join as a guest.

> [!WARNING]
> Keep the [test issuer](e2e/issuer.ts) on localhost. It accepts identities without verifying them. Stop both processes with Ctrl+C when you finish.

## Self-hosting

The [deployment guide](deploy/README.md) covers Docker Compose, systemd, networking and backups. [Register sign-in](deploy/README.md#register-sign-in) before hosting meetings. The test issuer is for local development only.

[Releases](https://github.com/nbtca/stoa/releases) include Linux archives, SHA-256 checksums and matching versioned images. See the [changelog](https://github.com/nbtca/stoa/blob/main/CHANGELOG.md) for upgrade notes and the [sizing measurements](https://github.com/nbtca/stoa/issues/9) for resource use.

The [image workflow](.github/workflows/release.yml) publishes `ghcr.io/nbtca/stoa:edge` for Linux amd64 and arm64 on pushes to `main`. Pin a tested digest for a repeatable deployment.

## Development

To run the browser test, stop the local sign-in service first. The test starts its own issuer on the same port. Install FFmpeg so the Go tests can decode the recorded audio.

```sh
vpx playwright install chromium
go test -race ./...
vp check
vp run web#test
vp run size
vp run e2e
vpx e2e/nbtca.ts
```

The [end-to-end test](e2e/meeting.ts) builds the server and client, then checks media, screen sharing, reconnection, moderation and recordings in Chromium. It starts with three participants. Set `PEERS` to change that number.

The [NBTCA test](e2e/nbtca.ts) uses the same build and a local Logto stand-in to check sign-in, room creation, sign-out and guest access.

For live client edits, restart the test issuer and run `vp run dev`. In a separate terminal, start the Go server with the origin printed by Vite, without the trailing slash.

```sh
go run ./cmd/stoa -data "$(mktemp -d)" -origin http://localhost:5173 -issuer http://localhost:18081
```

| Where to start                                                                         | What it does                                                              |
| -------------------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| [Server](cmd/stoa) · [Load generator](cmd/stoa-load)                                   | Start the meeting service or simulate participants.                       |
| [Media server](internal/sfu)                                                           | Forward audio and video, select simulcast layers and manage participants. |
| [Authentication](internal/auth) · [Room API](internal/api) · [Storage](internal/store) | Sign people in, check ownership and persist room settings.                |
| [Recorder](internal/record)                                                            | Write, list and delete audio tracks.                                      |
| [Web client](apps/web/src)                                                             | Manage the lobby, meeting controls and browser media sessions.            |

## Contributing

Read the [design discussion](https://github.com/nbtca/stoa/issues/8) or pick an [open issue](https://github.com/nbtca/stoa/issues).

For a bug report, include reproduction steps, expected behavior, browser and server versions. Omit room links, credentials and recordings. [Report vulnerabilities privately](SECURITY.md). For a pull request, include the results of the [project checks](AGENTS.md#checks).

## License

[MIT](LICENSE) · Third-party notices for the [server](THIRD_PARTY_NOTICES.txt) and [web client](apps/web/public/THIRD_PARTY_NOTICES.txt)
