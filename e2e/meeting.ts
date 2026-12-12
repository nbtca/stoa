// Starts the server with the built web client and a stand-in for m1ngsama ID. The room's
// owner signs in and creates a room, then guests join it from headless browsers with fake
// camera and microphone, and the test checks media, chat, screen sharing, moderation, and
// that every microphone was recorded.
// Run `go build -o bin/stoa ./cmd/stoa` and `vp run web#build` first.
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join as joinPath } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { type Browser, chromium, type Page } from "playwright";
import { startIssuer } from "./issuer.ts";
import { type Relay, startRelay } from "./relay.ts";

const peers = Number(process.env.PEERS ?? 3);
// Both on localhost, so the hand-off form post counts as same-site and the Lax state
// cookie used over plain HTTP still arrives.
const httpAddr = "localhost:18080";
const issuerAddr = "localhost:18081";
const relayAddr = "localhost:18082";
const base = `http://${httpAddr}`;
const data = mkdtempSync(joinPath(tmpdir(), "stoa-e2e-"));

const issuer = await startIssuer(issuerAddr);
const server = spawn(
  "bin/stoa",
  [
    "-http",
    httpAddr,
    "-ice-port",
    "17881",
    "-static",
    "apps/web/dist",
    "-origin",
    base,
    "-issuer",
    `http://${issuerAddr}`,
    "-data",
    data,
  ],
  {
    stdio: ["ignore", "inherit", "inherit"],
  },
);

async function waitForServer() {
  for (let i = 0; i < 50; i++) {
    try {
      const res = await fetch(base);
      if (res.ok) {
        return;
      }
    } catch {
      // The server is still starting.
    }
    await sleep(100);
  }
  throw new Error(`server did not answer at ${base}`);
}

async function waitFor(what: string, check: () => Promise<boolean>) {
  const deadline = Date.now() + 10_000;
  while (Date.now() < deadline) {
    if (await check()) {
      return;
    }
    await sleep(250);
  }
  throw new Error(`timed out waiting for ${what}`);
}

type Stats = { audioTracks: number; tiles: number; videoTracks: number };

// Counts remote tiles, those showing decoded video, and those playing sound. Chromium's
// fake microphone beeps once a second, so sound is sampled for 1.2 s.
async function stats(page: Page): Promise<Stats> {
  return page.evaluate(async () => {
    const videos = [...document.querySelectorAll<HTMLVideoElement>(".tile video")].slice(1);
    const context = new AudioContext();
    const heard = await Promise.all(
      videos.map(async (video) => {
        const stream = video.srcObject as MediaStream | null;
        if (!stream || stream.getAudioTracks().length === 0) {
          return false;
        }
        const analyser = context.createAnalyser();
        context.createMediaStreamSource(stream).connect(analyser);
        const samples = new Float32Array(analyser.fftSize);
        const deadline = performance.now() + 1200;
        while (performance.now() < deadline) {
          analyser.getFloatTimeDomainData(samples);
          if (samples.some((x) => Math.abs(x) > 0.01)) {
            return true;
          }
          await new Promise((resolve) => setTimeout(resolve, 20));
        }
        return false;
      }),
    );
    await context.close();
    const videoTracks = videos.filter((v) => v.srcObject && v.videoWidth > 0).length;
    return { audioTracks: heard.filter(Boolean).length, tiles: videos.length, videoTracks };
  });
}

// Decoded widths of the shared-screen tiles on a page.
function screenWidths(page: Page): Promise<Array<number>> {
  return page.evaluate(() =>
    [...document.querySelectorAll<HTMLVideoElement>(".tile.screen video")].map((v) => v.videoWidth),
  );
}

// Video RTP stats of one direction, for diagnosing a stalled stream.
function rtpStats(page: Page, type: string) {
  return page.evaluate(async (want) => {
    const rows = [];
    for (const pc of window.stoaConnections ?? []) {
      for (const e of (await pc.getStats()).values()) {
        if (e.type === want && e.kind === "video") {
          const {
            framesDropped,
            framesReceived,
            nackCount,
            packetsLost,
            framesDecoded,
            framesEncoded,
            keyFramesDecoded,
            keyFramesEncoded,
            packetsReceived,
            packetsSent,
            pliCount,
            rid,
            ssrc,
            frameWidth,
            qualityLimitationReason,
            active,
          } = e;
          rows.push({
            active,
            frameWidth,
            framesDecoded,
            framesDropped,
            framesEncoded,
            framesReceived,
            keyFramesDecoded,
            keyFramesEncoded,
            nackCount,
            packetsLost,
            packetsReceived,
            packetsSent,
            pliCount,
            qualityLimitationReason,
            rid,
            ssrc,
          });
        }
      }
    }
    return rows;
  }, type);
}

async function newPage(browser: Browser, name: string): Promise<Page> {
  const context = await browser.newContext({ permissions: ["camera", "microphone"] });
  await context.addCookies([
    { name: "who", value: encodeURIComponent(name), url: `http://${issuerAddr}` },
  ]);
  const page = await context.newPage();
  // Keeps each peer connection so the test can read its stats.
  await page.addInitScript(() => {
    const Original = RTCPeerConnection;
    const connections: Array<RTCPeerConnection> = [];
    Object.assign(window, { stoaConnections: connections });
    window.RTCPeerConnection = class extends Original {
      constructor(config?: RTCConfiguration) {
        super(config);
        connections.push(this);
      }
    };
  });
  page.on("pageerror", (error) => process.stderr.write(`[${name}] page error: ${String(error)}\n`));
  return page;
}

// Signs in as name, creates the recorded room "e2e", and joins it as its moderator.
async function createAndJoin(browser: Browser, name: string): Promise<Page> {
  const page = await newPage(browser, name);
  await page.goto(base);
  await page.getByRole("button", { name: "用 m1ngsama ID 登录" }).click();
  await page.getByText(`已登录为 ${name}`).waitFor();
  await page.getByLabel("会议名称").fill("端到端测试");
  await page.getByLabel("会议室地址").fill("e2e");
  await page.getByLabel("自动录音", { exact: false }).check();
  await page.getByRole("button", { name: "创建会议室" }).click();
  await page.getByRole("heading", { name: "端到端测试" }).waitFor();
  await page.getByRole("button", { name: "加入会议" }).click();
  await page.locator(".meeting").waitFor();
  return page;
}

type JoinOptions = { camera?: boolean; origin?: string };

declare global {
  interface Window {
    stoaConnections?: Array<RTCPeerConnection>;
  }
}

async function join(
  browser: Browser,
  name: string,
  { camera = true, origin = base }: JoinOptions = {},
): Promise<Page> {
  const page = await newPage(browser, name);
  if (!camera) {
    await page.addInitScript(() => {
      const open = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
      navigator.mediaDevices.getUserMedia = (constraints) =>
        constraints?.video
          ? Promise.reject(new DOMException("no camera", "NotFoundError"))
          : open(constraints);
    });
  }
  await page.goto(`${origin}/r/e2e`);
  await page.getByText("这个会议室会录音", { exact: false }).waitFor();
  await page.getByLabel("你的名字").fill(name);
  await page.getByRole("button", { name: "加入会议" }).click();
  await page.locator(".meeting").waitFor();
  return page;
}

let failed = false;
let browser: Browser | null = null;
let noUDP: Browser | null = null;
let relay: Relay | null = null;
const browserArgs = [
  "--autoplay-policy=no-user-gesture-required",
  // Two of each device, so the test can switch between them.
  "--use-fake-device-for-media-stream=device-count=2",
  "--use-fake-ui-for-media-stream",
];
try {
  await waitForServer();
  browser = await chromium.launch({ args: browserArgs });
  const pages: Array<Page> = [await createAndJoin(browser, "peer-0")];
  for (let i = 1; i < peers; i++) {
    pages.push(await join(browser, `peer-${i}`));
  }

  for (const page of pages) {
    await page.locator(".rec-badge").waitFor();
  }
  process.stderr.write("ok: every peer saw the recording notice and badge\n");

  // Chromium's fake microphone beeps briefly once a second, so each tile with sound
  // lights up for a moment at a time. Collect, per page, the names seen lit.
  const lit = pages.map(() => new Set<string>());
  await waitFor("each page to show every other peer speaking", async () => {
    await Promise.all(
      pages.map(async (page, i) => {
        for (const name of await page.locator(".tile.speaking figcaption").allTextContents()) {
          lit[i]?.add(name);
        }
      }),
    );
    return lit.every((names, i) =>
      pages.every((_, j) => j === i || [...names].some((n) => n.startsWith(`peer-${j}`))),
    );
  });
  const muted = pages[0];
  if (muted) {
    await muted.getByRole("button", { name: "关麦克风" }).click();
    await waitFor("the muted peer's tile to stay dark for the others for 1.5 s", async () => {
      const dark = await Promise.all(
        pages.slice(1).map(async (page) => {
          const tile = page.locator(".tile.speaking", { hasText: "peer-0" });
          for (let i = 0; i < 15; i++) {
            if ((await tile.count()) > 0) {
              return false;
            }
            await sleep(100);
          }
          return true;
        }),
      );
      return dark.every(Boolean);
    });
    await muted.getByRole("button", { name: "开麦克风" }).click();
  }
  process.stderr.write("ok: tiles light up while their audio plays, and not when muted\n");

  const want = peers - 1;
  const deadline = Date.now() + 15_000;
  let last: Array<Stats> = [];
  while (Date.now() < deadline) {
    last = await Promise.all(pages.map(stats));
    if (last.every((s) => s.tiles === want && s.videoTracks === want && s.audioTracks === want)) {
      break;
    }
    await sleep(250);
  }
  last.forEach((s, i) => {
    process.stderr.write(`peer-${i}: ${JSON.stringify(s)}\n`);
  });
  if (!last.every((s) => s.tiles === want && s.videoTracks === want && s.audioTracks === want)) {
    throw new Error(`expected every peer to receive video and audio from ${want} others`);
  }

  // Chromium's fake camera is 640x480 and the client sends it at full size and at a quarter.
  // Tiles narrower than 480 device pixels must receive the quarter-size layer, and a wider
  // tile must switch to full size.
  const viewer = pages.at(-1);
  if (viewer) {
    const widths = () =>
      viewer.evaluate(() =>
        [...document.querySelectorAll<HTMLVideoElement>(".tile video")]
          .slice(1)
          .map((v) => v.videoWidth),
      );
    await viewer.setViewportSize({ width: 800, height: 600 });
    await waitFor("small tiles to receive the low layer", async () =>
      (await widths()).every((w) => w === 160),
    );
    await viewer.setViewportSize({ width: 2400, height: 1600 });
    await waitFor("wide tiles to receive the high layer", async () =>
      (await widths()).every((w) => w === 640),
    );
    process.stderr.write(`ok: tiles switched from 160 to 640 pixels wide\n`);
  }

  const [sender, ...receivers] = pages;
  if (sender) {
    await sender.getByRole("button", { name: "聊天" }).click();
    const input = sender.getByLabel("聊天消息");
    await input.fill("大家好");
    await input.press("Enter");
    await sender.getByRole("button", { name: "举手" }).click();
    for (const page of receivers) {
      await page.getByRole("button", { name: "聊天" }).click();
    }
    await waitFor("chat and raised hand to reach every peer", async () => {
      const seen = await Promise.all(
        receivers.map((page) =>
          page.evaluate(
            () =>
              [...document.querySelectorAll(".chat li p")].some(
                (p) => p.textContent === "大家好",
              ) && document.querySelectorAll(".tile .hand").length === 1,
          ),
        ),
      );
      return seen.every(Boolean);
    });
    await sender.getByRole("button", { name: "放下手" }).click();
    await waitFor("lowered hand to reach every peer", async () => {
      const counts = await Promise.all(
        receivers.map((page) => page.locator(".tile .hand").count()),
      );
      return counts.every((n) => n === 0);
    });
    process.stderr.write("ok: chat and raised hand reached every peer\n");

    for (let round = 1; round <= 2; round++) {
      await sender.getByRole("button", { name: "共享屏幕" }).click();
      await waitFor(`shared screen ${round} to play for every peer`, async () => {
        const widths = await Promise.all(receivers.map(screenWidths));
        return widths.every((w) => w.length === 1 && (w[0] ?? 0) > 0);
      });
      await sender.getByRole("button", { name: "停止共享" }).click();
      await waitFor(`stopped screen ${round} to leave every peer`, async () => {
        const widths = await Promise.all(receivers.map(screenWidths));
        return widths.every((w) => w.length === 0);
      });
    }
    process.stderr.write("ok: a screen was shared and stopped twice, seen by every peer\n");
  }

  // The dropped peer loads the page and opens its WebSocket through a relay, so closing
  // the relay's connections drops its signalling the way a network change would. Browser
  // offline emulation leaves open WebSockets running.
  relay = await startRelay(relayAddr, httpAddr);
  const dropped = await join(browser, "dropped", { origin: `http://${relayAddr}` });
  await waitFor("the peer behind the relay to join", async () =>
    (await Promise.all(pages.map(stats))).every((s) => s.tiles === want + 1),
  );
  // Sampled throughout the reconnect: the rejoined session must never appear beside the old one.
  let mostTiles = 0;
  const sampler = setInterval(() => {
    void Promise.all(pages.map((page) => page.locator(".tile").count())).then((counts) => {
      mostTiles = Math.max(mostTiles, ...counts);
    });
  }, 50);
  relay.cut();
  await dropped.getByText("网络中断，正在重新连接").waitFor();
  await waitFor(
    "the reconnected peer to see and hear everyone, and be seen and heard once",
    async () => {
      const all = await Promise.all([...pages, dropped].map(stats));
      return all.every(
        (s) => s.tiles === want + 1 && s.videoTracks === want + 1 && s.audioTracks === want + 1,
      );
    },
  );
  clearInterval(sampler);
  // Each page shows its own tile plus one per other peer, the dropped one included.
  if (mostTiles > want + 2) {
    throw new Error(
      `a page showed ${mostTiles} tiles during the reconnect, want at most ${want + 2}`,
    );
  }
  if (relay.connections() < 2) {
    throw new Error("the dropped peer did not open a new connection through the relay");
  }
  await dropped.getByRole("button", { name: "离开" }).click();
  process.stderr.write(
    "ok: a peer that lost its connection rejoined by itself, without a duplicate\n",
  );

  const switcher = pages[1];
  if (switcher) {
    const openedFor = await switcher.evaluate(() => performance.now());
    const localLabels = () =>
      switcher.evaluate(() => {
        const video = document.querySelector<HTMLVideoElement>(".tile video");
        const stream = video?.srcObject as MediaStream | null;
        return (
          stream
            ?.getTracks()
            .map((t) => t.label)
            .toSorted() ?? []
        );
      });
    const before = await localLabels();
    await switcher.getByRole("button", { name: "设备" }).click();
    const camera = switcher.getByLabel("摄像头");
    const mic = switcher.getByLabel("麦克风");
    await camera.selectOption({ label: "fake_device_1" });
    await mic.selectOption({ label: "Fake Audio Input 2" });
    await waitFor("the local tile to show the second camera and microphone", async () => {
      const labels = await localLabels();
      return labels.includes("fake_device_1") && labels.includes("Fake Audio Input 2");
    });
    const others = pages.filter((page) => page !== switcher);
    await waitFor("the others to keep receiving the switched video and audio", async () => {
      const all = await Promise.all(others.map(stats));
      return all.every((s) => s.videoTracks === want && s.audioTracks === want);
    });
    // pages[i] joined as peer-i.
    const switcherName = "peer-1";
    const frames = (page: Page) =>
      page.evaluate((name) => {
        const tile = [...document.querySelectorAll(".tile")].find((t) =>
          t.querySelector("figcaption")?.textContent?.startsWith(name),
        );
        return tile?.querySelector("video")?.getVideoPlaybackQuality().totalVideoFrames ?? 0;
      }, switcherName);
    const viewer = others[0];
    if (viewer) {
      const start = await frames(viewer);
      try {
        await waitFor(
          "the switched camera's frames to keep arriving",
          async () => (await frames(viewer)) > start + 10,
        );
      } catch (error) {
        const tiles = await viewer.evaluate(() =>
          [...document.querySelectorAll<HTMLVideoElement>(".tile video")].map((v) => ({
            frames: v.getVideoPlaybackQuality().totalVideoFrames,
            name: v.parentElement?.querySelector("figcaption")?.textContent,
            width: v.videoWidth,
          })),
        );
        process.stderr.write(`frames from ${start}: ${JSON.stringify(tiles)}\n`);
        process.stderr.write(
          `viewer inbound: ${JSON.stringify(await rtpStats(viewer, "inbound-rtp"))}\n`,
        );
        process.stderr.write(
          `switcher outbound: ${JSON.stringify(await rtpStats(switcher, "outbound-rtp"))}\n`,
        );
        const local = await switcher.evaluate(() => {
          const video = document.querySelector<HTMLVideoElement>(".tile video");
          const stream = video?.srcObject as MediaStream | null;
          return {
            frames: video?.getVideoPlaybackQuality().totalVideoFrames,
            senders: (window.stoaConnections ?? []).flatMap((pc) =>
              pc.getSenders().map((sender) => {
                const track = sender.track;
                return track && { label: track.label, muted: track.muted, state: track.readyState };
              }),
            ),
            tracks: stream?.getTracks().map((t) => [t.label, t.muted, t.readyState]),
          };
        });
        process.stderr.write(`switcher local: ${JSON.stringify(local)}\n`);
        await sleep(2000);
        const localLater = await switcher.evaluate(
          () =>
            document.querySelector<HTMLVideoElement>(".tile video")?.getVideoPlaybackQuality()
              .totalVideoFrames,
        );
        process.stderr.write(`2 s later: switcher local frames ${localLater}\n`);
        const encoded = async () =>
          (await rtpStats(switcher, "outbound-rtp")).reduce(
            (n, r) => n + Number(r.framesEncoded ?? 0),
            0,
          );
        const stalledAt = await encoded();
        const waitStart = Date.now();
        while (Date.now() - waitStart < 60_000 && (await encoded()) === stalledAt) {
          await sleep(500);
        }
        process.stderr.write(
          `encoding ${(await encoded()) === stalledAt ? "never resumed" : "resumed"} after ${(Date.now() - waitStart) / 1000} s more; ` +
            `the first camera had been open about ${Math.round(openedFor / 1000)} s at the switch\n`,
        );
        process.stderr.write(
          `2 s later: viewer inbound ${JSON.stringify(await rtpStats(viewer, "inbound-rtp"))}\n` +
            `switcher outbound ${JSON.stringify(await rtpStats(switcher, "outbound-rtp"))}\n`,
        );
        throw error;
      }
    }
    const remembered = await switcher.evaluate(() => [
      localStorage.getItem("stoa.videoinput"),
      localStorage.getItem("stoa.audioinput"),
    ]);
    if (remembered.some((id) => !id)) {
      throw new Error(`device choice was not saved: ${JSON.stringify(remembered)}`);
    }
    await switcher.getByLabel("扬声器").selectOption({ label: "Fake Audio Output 1" });
    await waitFor("remote tiles to play through the chosen speaker", () =>
      switcher.evaluate(() => {
        const remote = [...document.querySelectorAll<HTMLVideoElement>(".tile video")].slice(1);
        return remote.length > 0 && remote.every((v) => v.sinkId !== "" && v.sinkId !== "default");
      }),
    );
    await switcher.getByRole("button", { name: "设备" }).click();
    process.stderr.write(
      `ok: a peer switched from ${JSON.stringify(before)} to the second camera, microphone, and speaker\n`,
    );
  }

  const leaver = pages.at(-1);
  const stay = pages.slice(0, -1);
  await leaver?.getByRole("button", { name: "离开" }).click();
  await waitFor("the other peers to drop the peer that left", async () => {
    const remaining = await Promise.all(stay.map(stats));
    return remaining.every((s) => s.tiles === want - 1);
  });
  process.stderr.write(
    `ok: ${peers} peers exchanged audio and video, and a leave was seen by all\n`,
  );

  const listener = await join(browser, "no-camera", { camera: false });
  await listener.getByText("无法使用摄像头，别人只能听到你的声音").waitFor();
  await waitFor(
    "the peer without a camera to be heard with an initial in place of video",
    async () => {
      const seen = await Promise.all(
        stay.map(async (page) => {
          const tile = page.locator(".tile", { hasText: "no-camera" });
          return (
            (await tile.locator(".avatar").count()) === 1 &&
            (await stats(page)).audioTracks === want
          );
        }),
      );
      return seen.every(Boolean);
    },
  );
  const heard = await stats(listener);
  if (heard.audioTracks !== want || heard.videoTracks !== want) {
    throw new Error(
      `the peer without a camera received ${JSON.stringify(heard)}, want ${want} of each`,
    );
  }
  await listener.getByRole("button", { name: "离开" }).click();
  process.stderr.write("ok: a peer without a camera joined, was heard, and received everyone\n");

  // Chromium with this policy sends no UDP at all, as behind a firewall that blocks it.
  noUDP = await chromium.launch({
    args: [...browserArgs, "--force-webrtc-ip-handling-policy=disable_non_proxied_udp"],
  });
  const blocked = await join(noUDP, "tcp-only");
  await waitFor(
    "the peer without UDP to see and hear everyone, and be seen and heard",
    async () => {
      const own = await stats(blocked);
      const seen = await Promise.all(
        stay.map(async (page) => {
          const s = await stats(page);
          return s.videoTracks === want && s.audioTracks === want;
        }),
      );
      return own.videoTracks === want && own.audioTracks === want && seen.every(Boolean);
    },
  );
  const transports = await blocked.evaluate(async () => {
    return Promise.all(
      (window.stoaConnections ?? []).map(async (pc) => {
        const report = await pc.getStats();
        for (const entry of report.values()) {
          if (entry.type === "candidate-pair" && entry.state === "succeeded" && entry.nominated) {
            return report.get(entry.localCandidateId)?.protocol;
          }
        }
        return "none";
      }),
    );
  });
  if (transports.length !== 2 || !transports.every((p) => p === "tcp")) {
    throw new Error(
      `the peer without UDP connected over ${JSON.stringify(transports)}, want tcp twice`,
    );
  }
  await blocked.getByRole("button", { name: "离开" }).click();
  process.stderr.write("ok: a peer that cannot use UDP exchanged audio and video over TCP\n");

  const [moderator, guest, ...others] = stay;
  if (moderator && guest) {
    const badges = await guest.locator(".tile .badge", { hasText: "主持人" }).count();
    if (badges !== 1) {
      throw new Error(`a guest sees ${badges} moderator badges, want 1`);
    }
    const guestTile = moderator.locator(".tile", { hasText: "peer-1" });
    await guestTile.hover();
    await guestTile.getByRole("button", { name: "静音" }).click();
    await guest.getByRole("button", { name: "开麦克风" }).waitFor();
    await guest.getByText("peer-0 关闭了你的麦克风").waitFor();

    moderator.once("dialog", (dialog) => void dialog.accept());
    await guestTile.hover();
    await guestTile.getByRole("button", { name: "移出" }).click();
    await guest.getByText("主持人已将你移出会议").waitFor();
    process.stderr.write("ok: the moderator muted and removed a guest\n");

    moderator.once("dialog", (dialog) => void dialog.accept());
    await moderator.getByRole("button", { name: "结束会议" }).click();
    for (const page of others) {
      await page.getByText("主持人结束了会议").waitFor();
    }
    await moderator.getByRole("button", { name: "加入会议" }).waitFor();
    process.stderr.write("ok: the moderator ended the meeting for everyone\n");

    const files = moderator.locator(".recordings a[download]");
    // Chromium's fake screen capture has audio too, so each of the two shares is recorded, and
    // so are the microphones of the peers that joined without a camera and without UDP.
    const names = async () => (await files.allTextContents()).toSorted();
    const expected = [
      ...Array.from({ length: peers }, (_, i) => `peer-${i}`),
      "no-camera",
      "tcp-only",
      // Each session of the peer that reconnected records its own file.
      "dropped",
      "dropped",
      "peer-0 的屏幕声音",
      "peer-0 的屏幕声音",
    ].toSorted();
    try {
      await waitFor(
        "the owner to see a recording per microphone and screen share",
        async () => JSON.stringify(await names()) === JSON.stringify(expected),
      );
    } catch (error) {
      process.stderr.write(`recordings listed: ${JSON.stringify(await names())}\n`);
      throw error;
    }
    const href = await files.first().getAttribute("href");
    const download = await moderator.request.get(`${base}${href ?? ""}`);
    const body = await download.body();
    if (!download.ok() || body.subarray(0, 4).toString() !== "OggS" || body.length < 4000) {
      throw new Error(
        `recording download: status ${download.status()}, ${body.length} bytes, starts with ${JSON.stringify(body.subarray(0, 4).toString())}`,
      );
    }
    const guestView = await guest.request.get(`${base}${href ?? ""}`);
    if (guestView.status() !== 401) {
      throw new Error(`a guest downloading a recording got status ${guestView.status()}`);
    }
    process.stderr.write(
      `ok: the owner sees ${expected.length} recordings and downloaded one of ${body.length} bytes\n`,
    );
  }
} catch (error) {
  failed = true;
  process.stderr.write(`${String(error)}\n`);
} finally {
  await browser?.close();
  await noUDP?.close();
  relay?.close();
  server.kill("SIGTERM");
  issuer.close();
  rmSync(data, { force: true, recursive: true });
}
process.exitCode = failed ? 1 : 0;
