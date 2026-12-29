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
const invitation = `邀请你参加「端到端测试」\n${base}/r/e2e`;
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
    // Tiles on other grid pages receive no video by design, so they count as having it.
    const videoTracks = videos.filter(
      (v) => (v.srcObject && v.videoWidth > 0) || v.closest(".grid > div[hidden]"),
    ).length;
    return { audioTracks: heard.filter(Boolean).length, tiles: videos.length, videoTracks };
  });
}

// Audio RTP packets a page has published.
function audioPacketsSent(page: Page): Promise<number> {
  return page.evaluate(async () => {
    let packets = 0;
    for (const pc of window.stoaConnections ?? []) {
      for (const report of (await pc.getStats()).values()) {
        if (report.type === "outbound-rtp" && report.kind === "audio") {
          packets += report.packetsSent;
        }
      }
    }
    return packets;
  });
}

// Video RTP packets a page has received.
function videoPacketsReceived(page: Page): Promise<number> {
  return page.evaluate(async () => {
    let packets = 0;
    for (const pc of window.stoaConnections ?? []) {
      for (const report of (await pc.getStats()).values()) {
        if (report.type === "inbound-rtp" && report.kind === "video") {
          packets += report.packetsReceived;
        }
      }
    }
    return packets;
  });
}

async function videoPacketRate(page: Page): Promise<number> {
  const before = await videoPacketsReceived(page);
  await sleep(2000);
  return ((await videoPacketsReceived(page)) - before) / 2;
}

// Bytes per second each of a page's camera encodings sends, by rid, measured over 2 s.
async function encodingRates(page: Page): Promise<Record<string, number>> {
  const sample = () =>
    page.evaluate(async () => {
      const out: Record<string, number> = {};
      for (const report of (await window.stoaConnections?.[0]?.getStats())?.values() ?? []) {
        if (report.type === "outbound-rtp" && report.kind === "video" && report.rid) {
          out[report.rid] = report.bytesSent;
        }
      }
      return out;
    });
  const before = await sample();
  await sleep(2000);
  const after = await sample();
  return Object.fromEntries(
    Object.entries(after).map(([rid, bytes]) => [rid, (bytes - (before[rid] ?? 0)) / 2]),
  );
}

// Audio RTP packets per second that a page publishes, measured over 2 s.
async function audioPacketRate(page: Page): Promise<number> {
  const before = await audioPacketsSent(page);
  await sleep(2000);
  return ((await audioPacketsSent(page)) - before) / 2;
}

// Decoded widths of the shared-screen tiles on a page.
function screenWidths(page: Page): Promise<Array<number>> {
  return page.evaluate(() =>
    [...document.querySelectorAll<HTMLVideoElement>(".tile.screen video")].map((v) => v.videoWidth),
  );
}

async function newPage(browser: Browser, name: string, scale = 1): Promise<Page> {
  const context = await browser.newContext({
    deviceScaleFactor: scale,
    permissions: ["camera", "microphone"],
  });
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
  await page.getByRole("button", { name: "邀请参会" }).click();
  const invite = page.getByRole("dialog", { name: "邀请参会" });
  const preview = await invite.getByLabel("会议邀请").inputValue();
  if (preview !== invitation) {
    throw new Error(
      `room invitation is ${JSON.stringify(preview)}, want ${JSON.stringify(invitation)}`,
    );
  }
  await page.keyboard.press("Escape");
  await invite.waitFor({ state: "detached" });
  await page.getByRole("button", { name: "加入会议" }).click();
  await page.locator(".meeting").waitFor();
  return page;
}

type JoinOptions = { camera?: boolean; origin?: string; scale?: number };

declare global {
  interface Window {
    stoaConnections?: Array<RTCPeerConnection>;
    stoaRestore?: Array<() => Promise<void>>;
  }
}

async function join(
  browser: Browser,
  name: string,
  { camera = true, origin = base, scale = 1 }: JoinOptions = {},
): Promise<Page> {
  const page = await newPage(browser, name, scale);
  if (scale !== 1) {
    // Headless Chromium reports devicePixelContentBoxSize in CSS pixels even with an
    // emulated deviceScaleFactor, so scale it the way a real high-density screen does.
    await page.addInitScript(() => {
      const css = Object.getOwnPropertyDescriptor(ResizeObserverEntry.prototype, "contentBoxSize");
      Object.defineProperty(ResizeObserverEntry.prototype, "devicePixelContentBoxSize", {
        get(this: ResizeObserverEntry) {
          const boxes: ReadonlyArray<ResizeObserverSize> = css?.get?.call(this) ?? [];
          return boxes.map((box) => ({
            blockSize: box.blockSize * devicePixelRatio,
            inlineSize: box.inlineSize * devicePixelRatio,
          }));
        },
      });
    });
  }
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

function quietTile(page: Page) {
  return page.locator(".tile", { hasText: "quiet" });
}

// The quiet peer's row in the participant list, which shows everyone, also people on other
// grid pages whose tiles are hidden.
function quietRow(page: Page) {
  return page
    .getByRole("complementary", { name: "参会者" })
    .getByRole("listitem")
    .filter({ hasText: "quiet" });
}

let failed = false;
let browser: Browser | null = null;
let noUDP: Browser | null = null;
let relay: Relay | null = null;
const browserArgs = [
  "--autoplay-policy=no-user-gesture-required",
  // Three of each device, so the test can switch between them. The device test uses
  // fake_device_2 because Chromium on the GitHub Actions runner encodes no frames from
  // fake_device_1, though it plays in a video element.
  "--use-fake-device-for-media-stream=device-count=3",
  "--use-fake-ui-for-media-stream",
];
try {
  await waitForServer();
  browser = await chromium.launch({ args: browserArgs });
  const pages: Array<Page> = [await createAndJoin(browser, "peer-0")];
  for (let i = 1; i < peers; i++) {
    // The last peer views on a 2x screen, where tile sizes in CSS and device pixels differ.
    pages.push(await join(browser, `peer-${i}`, { scale: i === peers - 1 ? 2 : 1 }));
  }

  for (const page of pages) {
    await page.locator(".rec-badge").waitFor();
  }
  process.stderr.write("ok: every peer saw the recording notice and badge\n");

  // Each remote person's sound plays through its own audio element. A peer's audio track
  // often joins its stream after the video, so this fails if the element misses it.
  await waitFor("every remote audio element to play", async () => {
    const playing = await Promise.all(
      pages.map((page) =>
        page.evaluate(() => {
          const audio = [...document.querySelectorAll<HTMLAudioElement>(".tile audio")];
          return audio.length > 0 && audio.every((a) => !a.paused && a.srcObject !== null);
        }),
      ),
    );
    return playing.every(Boolean);
  });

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
    await muted.getByRole("button", { name: "关麦克风", exact: true }).click();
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
    // A disabled track sends silence. Without Opus DTX that is still 50 packets a second.
    const rate = await audioPacketRate(muted);
    if (rate > 15) {
      throw new Error(
        `a muted microphone sent ${rate.toFixed(1)} audio packets/s, want at most 15`,
      );
    }
    await muted.getByRole("button", { name: "开麦克风", exact: true }).click();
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
  // A wide tile must receive full size. Then, on the viewer's 2x screen, tiles narrower
  // than 480 CSS pixels must switch to the quarter-size layer even though they are wider
  // than 480 device pixels. Widening first makes sure the high layer is being sent, so the
  // server cannot fall back to the low layer on its own.
  const viewer = pages.at(-1);
  if (viewer) {
    // Only tiles on the shown grid page receive video.
    const widths = () =>
      viewer.evaluate(() =>
        [...document.querySelectorAll<HTMLVideoElement>(".grid > div:not([hidden]) .tile video")]
          .slice(1)
          .map((v) => v.videoWidth),
      );
    await viewer.setViewportSize({ width: 2400, height: 1600 });
    await waitFor("wide tiles to receive the high layer", async () =>
      (await widths()).every((w) => w === 640),
    );
    await viewer.setViewportSize({ width: 800, height: 600 });
    const cssWidths = await viewer.evaluate(() =>
      [...document.querySelectorAll(".grid > div:not([hidden]) .tile video")]
        .slice(1)
        .map((v) => v.clientWidth),
    );
    if (!cssWidths.every((w) => w > 240 && w <= 480)) {
      throw new Error(`small tiles are ${cssWidths.join(", ")} CSS pixels wide, want 241 to 480`);
    }
    await waitFor("small tiles to receive the low layer", async () =>
      (await widths()).every((w) => w === 160),
    );
    process.stderr.write(`ok: tiles switched from 640 to 160 pixels wide on a 2x screen\n`);

    // With every viewer's tiles small, nobody receives the high layer, so publishers stop
    // encoding it, and start again when a tile grows.
    for (const page of pages) {
      await page.setViewportSize({ width: 800, height: 600 });
    }
    const publisher = pages[0];
    if (publisher) {
      await waitFor("publishers to stop sending the unwatched high layer", async () => {
        const rates = await encodingRates(publisher);
        return (rates.h ?? 0) < 1000 && (rates.l ?? 0) > 5000;
      });
      await viewer.setViewportSize({ width: 2400, height: 1600 });
      await waitFor("the high layer to resume once a tile grows", async () => {
        const rates = await encodingRates(publisher);
        return (rates.h ?? 0) > 20_000;
      });
      for (const page of pages) {
        await page.setViewportSize({ width: 1280, height: 720 });
      }
      process.stderr.write("ok: the high layer stopped while nobody watched it, and resumed\n");
    }

    // A hidden tab receives no video, and gets it back within seconds of being shown.
    const shown = await videoPacketRate(viewer);
    const setHidden = (hidden: boolean) =>
      viewer.evaluate((h) => {
        Object.defineProperty(document, "visibilityState", {
          configurable: true,
          get: () => (h ? "hidden" : "visible"),
        });
        document.dispatchEvent(new Event("visibilitychange"));
      }, hidden);
    await setHidden(true);
    await sleep(500);
    const hidden = await videoPacketRate(viewer);
    if (shown < 20 || hidden > 1) {
      throw new Error(
        `video packets/s shown ${shown}, hidden ${hidden}: want video only while shown`,
      );
    }
    await setHidden(false);
    await waitFor("video to resume once the tab is shown", async () => {
      const decoded = await viewer.evaluate(() =>
        [...document.querySelectorAll<HTMLVideoElement>(".grid > div:not([hidden]) .tile video")]
          .slice(1)
          .map((v) => v.getVideoPlaybackQuality().totalVideoFrames),
      );
      await sleep(500);
      const later = await viewer.evaluate(() =>
        [...document.querySelectorAll<HTMLVideoElement>(".grid > div:not([hidden]) .tile video")]
          .slice(1)
          .map((v) => v.getVideoPlaybackQuality().totalVideoFrames),
      );
      return later.every((n, i) => n > (decoded[i] ?? 0));
    });
    process.stderr.write(
      `ok: a hidden tab received ${hidden} video packets/s instead of ${shown}, and resumed\n`,
    );

    // With more than a page of people, the grid pages; off-page tiles receive no video but
    // keep playing their audio.
    if (want + 1 > 9) {
      await viewer.setViewportSize({ width: 1280, height: 800 });
      await viewer.getByRole("navigation", { name: "翻页" }).waitFor();
      const offPage = () =>
        viewer.evaluate(() =>
          [...document.querySelectorAll<HTMLDivElement>(".grid > div[hidden]")].map((d) => ({
            frames: d.querySelector("video")?.getVideoPlaybackQuality().totalVideoFrames ?? 0,
            playing: !(d.querySelector("audio")?.paused ?? true),
          })),
        );
      const before = await offPage();
      await sleep(1500);
      const after = await offPage();
      const quiet = after.every((t, i) => t.playing && t.frames - (before[i]?.frames ?? 0) < 3);
      if (before.length === 0 || !quiet) {
        throw new Error(`off-page tiles ${JSON.stringify(after)}: want playing with no new frames`);
      }
      await viewer.getByRole("button", { name: "下一页" }).click();
      await viewer.getByText("2 / ").waitFor();
      await viewer.getByRole("button", { name: "上一页" }).click();
      process.stderr.write(
        `ok: the grid paged ${want + 1} tiles; ${after.length} off-page tiles kept audio without video\n`,
      );

      // Someone on another page who talks for a while trades places with a quiet person on
      // the page being viewed. The fake microphone only beeps, so that peer sends a tone.
      const names = (hidden: boolean) =>
        viewer.evaluate(
          (h) =>
            [...document.querySelectorAll<HTMLDivElement>(".grid > div")].flatMap((d) =>
              d.hidden === h ? [/peer-\d+/.exec(d.textContent ?? "")?.[0] ?? ""] : [],
            ),
          hidden,
        );
      const shown = await names(false);
      const [talker] = await names(true);
      const speaker = pages.find((_, i) => `peer-${i}` === talker);
      if (!talker || !speaker) {
        throw new Error(`no peer to talk on another page; page shows ${shown.join(", ")}`);
      }
      await speaker.evaluate(async () => {
        const context = new AudioContext();
        const tone = context.createOscillator();
        const out = context.createMediaStreamDestination();
        tone.connect(out);
        tone.start();
        const [track] = out.stream.getAudioTracks();
        const restore: Array<() => Promise<void>> = [];
        for (const pc of window.stoaConnections ?? []) {
          if (pc.connectionState === "closed") {
            continue;
          }
          for (const sender of pc.getSenders()) {
            const mic = sender.track;
            if (mic?.kind === "audio") {
              await sender.replaceTrack(track ?? null);
              restore.push(() => sender.replaceTrack(mic));
            }
          }
        }
        restore.push(async () => {
          tone.stop();
          await context.close();
        });
        window.stoaRestore = restore;
      });
      await waitFor(`${talker}, talking on another page, to move onto the page`, async () => {
        const now = await names(false);
        const changed = now.flatMap((n, i) => (n === shown[i] ? [] : [i]));
        return changed.length === 1 && now[changed[0] ?? -1] === talker;
      });
      await speaker.evaluate(async () => {
        for (const undo of window.stoaRestore ?? []) {
          await undo();
        }
      });
      process.stderr.write(`ok: ${talker}, talking on page 2, moved onto page 1\n`);
    }
  }

  const [sender, ...receivers] = pages;
  if (sender) {
    await sender.getByRole("button", { name: "聊天" }).click();
    const input = sender.getByLabel("聊天消息");
    await input.fill("大家好");
    await input.press("Enter");
    await sender.getByRole("button", { name: "举手" }).click();
    // The receivers have chat closed, so the message shows as unread in the button and title.
    for (const page of receivers) {
      await page.getByLabel("1 条未读").waitFor();
      if (!(await page.title()).startsWith("(1) ")) {
        throw new Error(
          `page title is ${JSON.stringify(await page.title())}, want the unread count first`,
        );
      }
      // C opens the chat and clears the count.
      await page.keyboard.press("c");
      await page.getByLabel("聊天消息").waitFor();
      if ((await page.getByLabel("1 条未读").count()) !== 0) {
        throw new Error("the unread count stayed after opening the chat");
      }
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

    // M toggles the microphone, but not while typing in the chat.
    await sender.getByLabel("聊天消息").press("m");
    await sender.getByRole("button", { name: "关麦克风", exact: true }).waitFor();
    await sender.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
    await sender.keyboard.press("m");
    await sender.getByRole("button", { name: "开麦克风", exact: true }).waitFor();
    await sender.keyboard.press("m");
    await sender.getByRole("button", { name: "关麦克风", exact: true }).waitFor();
    // The own camera tile is mirrored; tiles of others are not.
    const mirrored = await sender.evaluate(() =>
      [...document.querySelectorAll(".tile video")].map((v) => getComputedStyle(v).transform),
    );
    if (
      mirrored[0] !== "matrix(-1, 0, 0, 1, 0, 0)" ||
      mirrored.slice(1).some((t) => t !== "none")
    ) {
      throw new Error(
        `video transforms are ${JSON.stringify(mirrored)}, want only the first mirrored`,
      );
    }
    await sender.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    await sender.getByRole("button", { name: "复制链接" }).click();
    await sender.getByText("会议链接已复制").waitFor();
    const copied = await sender.evaluate(() => navigator.clipboard.readText());
    if (copied !== `${base}/r/e2e`) {
      throw new Error(`copied ${JSON.stringify(copied)}, want ${base}/r/e2e`);
    }
    process.stderr.write("ok: unread count, shortcuts, mirrored self view, and copied link work\n");

    for (let round = 1; round <= 2; round++) {
      await sender.getByRole("button", { name: "共享屏幕" }).click();
      await waitFor(`shared screen ${round} to play for every peer`, async () => {
        const widths = await Promise.all(receivers.map(screenWidths));
        return widths.every((w) => w.length === 1 && (w[0] ?? 0) > 0);
      });
      if (round === 1) {
        // The share fills the stage for the viewers, with faces in a strip beside it.
        for (const page of receivers) {
          if ((await page.locator(".stage .tile.screen").count()) !== 1) {
            throw new Error("a shared screen is not on the stage");
          }
        }
        // Pinning a face moves it to the stage, and unpinning brings the share back.
        const viewer = receivers[0];
        if (viewer) {
          await viewer.locator(".strip .tile", { hasText: "peer-0" }).hover();
          await viewer.getByRole("button", { name: "固定peer-0" }).click();
          await viewer.locator(".stage .tile", { hasText: "peer-0" }).waitFor();
          await viewer.getByRole("button", { name: "取消固定peer-0" }).click();
          await viewer.locator(".stage .tile.screen").waitFor();
        }
      }
      await sender.getByRole("button", { name: "停止共享" }).click();
      await waitFor(`stopped screen ${round} to leave every peer`, async () => {
        const widths = await Promise.all(receivers.map(screenWidths));
        return widths.every((w) => w.length === 0);
      });
    }
    process.stderr.write(
      "ok: a screen was shared and stopped twice, seen by every peer on the stage, and pinning works\n",
    );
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
    await camera.selectOption({ label: "fake_device_2" });
    await mic.selectOption({ label: "Fake Audio Input 2" });
    await waitFor("the local tile to show the chosen camera and microphone", async () => {
      const labels = await localLabels();
      return labels.includes("fake_device_2") && labels.includes("Fake Audio Input 2");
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
      await waitFor(
        "the switched camera's frames to keep arriving",
        async () => (await frames(viewer)) > start + 10,
      );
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
        const remote = [...document.querySelectorAll<HTMLAudioElement>(".tile audio")];
        return remote.length > 0 && remote.every((v) => v.sinkId !== "" && v.sinkId !== "default");
      }),
    );
    await switcher.getByRole("button", { name: "设备" }).click();
    process.stderr.write(
      `ok: a peer switched from ${JSON.stringify(before)} to another camera, microphone, and speaker\n`,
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

  // Turning both off in the lobby must keep them off on joining, show the others an
  // initial and a muted mark, and be remembered for the next meeting.
  for (const page of stay) {
    await page.keyboard.press("p");
  }
  const quiet = await newPage(browser, "quiet");
  // A steady tone instead of the fake microphone's short beeps, so talking while muted is
  // detected the way continuous speech would be.
  await quiet.addInitScript(() => {
    const open = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    navigator.mediaDevices.getUserMedia = async (constraints) => {
      const stream = await open(constraints);
      if (!constraints?.audio) {
        return stream;
      }
      const context = new AudioContext();
      const tone = context.createOscillator();
      const out = context.createMediaStreamDestination();
      tone.connect(out);
      tone.start();
      for (const track of stream.getAudioTracks()) {
        stream.removeTrack(track);
        track.stop();
      }
      const [audio] = out.stream.getAudioTracks();
      if (audio) {
        stream.addTrack(audio);
      }
      return stream;
    };
  });
  await quiet.goto(`${base}/r/e2e`);
  await quiet.locator(".preview video").waitFor();
  await quiet.getByRole("button", { name: "关摄像头", exact: true }).click();
  await quiet.getByRole("button", { name: "关麦克风", exact: true }).click();
  await quiet.getByLabel("你的名字").fill("quiet");
  await quiet.getByRole("button", { name: "加入会议" }).click();
  await quiet.getByRole("button", { name: "开摄像头", exact: true }).waitFor();
  await quiet.getByRole("button", { name: "开麦克风", exact: true }).waitFor();
  await waitFor("the others to show the quiet peer with an initial and a muted mark", async () => {
    const seen = await Promise.all(
      stay.map(
        async (page) =>
          (await quietTile(page).locator(".avatar").count()) === 1 &&
          (await quietRow(page).getByRole("img", { name: "麦克风已关闭" }).count()) === 1 &&
          (await quietRow(page).getByRole("img", { name: "摄像头已关闭" }).count()) === 1,
      ),
    );
    return seen.every(Boolean);
  });
  // Sound into the muted microphone brings up a warning whose button turns it on.
  await quiet.getByText("你的麦克风已关闭，别人听不到你").waitFor();
  await quiet.getByRole("button", { name: "打开麦克风" }).click();
  await quiet.getByRole("button", { name: "关麦克风", exact: true }).waitFor();
  await quiet
    .getByText("你的麦克风已关闭，别人听不到你")
    .waitFor({ state: "detached", timeout: 2000 });
  await waitFor("the others to drop the quiet peer's muted mark", async () => {
    const seen = await Promise.all(
      stay.map(
        async (page) =>
          (await quietRow(page).getByRole("img", { name: "麦克风已关闭" }).count()) === 0,
      ),
    );
    return seen.every(Boolean);
  });
  await quiet.getByRole("button", { name: "开摄像头", exact: true }).click();
  await waitFor("the others to show the quiet peer's video once the camera is on", async () => {
    const seen = await Promise.all(
      stay.map(async (page) => (await quietTile(page).locator(".avatar").count()) === 0),
    );
    return seen.every(Boolean);
  });
  for (const page of stay) {
    await page.keyboard.press("p");
  }
  await quiet.getByRole("button", { name: "离开" }).click();
  await quiet.reload();
  await quiet.locator(".preview").waitFor();
  await quiet.getByRole("button", { name: "开麦克风", exact: true }).waitFor();
  await quiet.close();
  process.stderr.write(
    "ok: a peer joined with camera and microphone off as chosen in the lobby, was warned when talking muted, and the others saw it\n",
  );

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
    // The moderator mutes from the participant list, which works without hovering, and
    // sees the guest's microphone marked off there afterwards.
    await moderator.keyboard.press("p");
    const people = moderator.getByRole("complementary", { name: "参会者" });
    await people.getByRole("button", { name: "邀请参会" }).click();
    const invite = moderator.getByRole("dialog", { name: "邀请参会" });
    await invite.getByRole("button", { name: "复制邀请" }).click();
    await invite.getByText("邀请已复制").waitFor();
    const copied = await moderator.evaluate(() => navigator.clipboard.readText());
    if (copied !== invitation) {
      throw new Error(
        `copied invitation is ${JSON.stringify(copied)}, want ${JSON.stringify(invitation)}`,
      );
    }
    await invite.getByRole("button", { name: "关闭" }).click();
    await invite.waitFor({ state: "detached" });
    process.stderr.write("ok: the copied meeting invitation matches the room preview\n");
    const guestRow = people.getByRole("listitem").filter({ hasText: "peer-1" });
    await guestRow.getByRole("button", { name: "静音" }).click();
    await guest.getByRole("button", { name: "开麦克风", exact: true }).waitFor();
    await guest.getByText("peer-0 关闭了你的麦克风").waitFor();
    await guestRow.getByRole("img", { name: "麦克风已关闭" }).waitFor();
    await moderator.keyboard.press("p");

    await guestTile.hover();
    await guestTile.getByRole("button", { name: "移出" }).click();
    await moderator.getByRole("dialog").getByRole("button", { name: "移出" }).click();
    await guest.getByText("主持人已将你移出会议").waitFor();
    process.stderr.write(
      "ok: the moderator muted a guest from the participant list and removed them\n",
    );

    // Cancelling the confirmation leaves the meeting running.
    const end = moderator.locator(".bar").getByRole("button", { name: "结束会议" });
    const confirmation = moderator.getByRole("dialog");
    await end.click();
    await confirmation.getByRole("button", { name: "取消" }).click();
    await confirmation.waitFor({ state: "detached" });
    if ((await moderator.locator(".meeting").count()) !== 1) {
      throw new Error("cancelling the end of the meeting left it");
    }
    await end.click();
    await confirmation.getByRole("button", { name: "结束会议" }).click();
    for (const page of others) {
      await page.getByText("主持人结束了会议").waitFor();
    }
    await moderator.getByRole("button", { name: "加入会议" }).waitFor();
    process.stderr.write("ok: the moderator ended the meeting for everyone\n");

    const files = moderator.locator(".recordings a[download]");
    // Chromium's fake screen capture has audio too, so each of the two shares is recorded, and
    // so are the microphones of the peers that joined without a camera, without UDP, and
    // with the microphone off, which still sends silence.
    const names = async () => (await files.allTextContents()).toSorted();
    const expected = [
      ...Array.from({ length: peers }, (_, i) => `peer-${i}`),
      "no-camera",
      "quiet",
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
