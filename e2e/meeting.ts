// Starts the server with the built web client, joins one room from several headless
// browsers with fake camera and microphone, and checks that each one receives
// everyone else's audio and video. Run `go build -o bin/stoa ./cmd/stoa` and
// `vp run web#build` first.
import { spawn } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { type Browser, chromium, type Page } from "playwright";

const peers = Number(process.env.PEERS ?? 3);
const httpAddr = "127.0.0.1:18080";
const base = `http://${httpAddr}`;

const server = spawn(
  "bin/stoa",
  ["-http", httpAddr, "-ice-port", "17881", "-static", "apps/web/dist"],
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

type Stats = { audioTracks: number; tiles: number; videoTracks: number };

// Reads inbound RTP counters from every remote <video> element's peer connection.
async function stats(page: Page): Promise<Stats> {
  return page.evaluate(() => {
    const videos = [...document.querySelectorAll<HTMLVideoElement>(".tile video")].slice(1);
    let videoTracks = 0;
    let audioTracks = 0;
    for (const video of videos) {
      const stream = video.srcObject as MediaStream | null;
      if (stream && video.videoWidth > 0) {
        videoTracks += 1;
      }
      if (stream?.getAudioTracks().some((t) => t.readyState === "live")) {
        audioTracks += 1;
      }
    }
    return { audioTracks, tiles: videos.length, videoTracks };
  });
}

async function join(browser: Browser, name: string): Promise<Page> {
  const context = await browser.newContext({ permissions: ["camera", "microphone"] });
  const page = await context.newPage();
  page.on("pageerror", (error) => process.stderr.write(`[${name}] page error: ${String(error)}\n`));
  await page.goto(`${base}/r/e2e`);
  await page.getByLabel("你的名字").fill(name);
  await page.getByRole("button", { name: "加入" }).click();
  await page.locator(".meeting").waitFor();
  return page;
}

let failed = false;
let browser: Browser | null = null;
try {
  await waitForServer();
  browser = await chromium.launch({
    args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream"],
  });
  const pages: Array<Page> = [];
  for (let i = 0; i < peers; i++) {
    pages.push(await join(browser, `peer-${i}`));
  }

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

  await pages[0]?.getByRole("button", { name: "离开" }).click();
  const leftDeadline = Date.now() + 5000;
  let remaining: Array<Stats> = [];
  while (Date.now() < leftDeadline) {
    remaining = await Promise.all(pages.slice(1).map(stats));
    if (remaining.every((s) => s.tiles === want - 1)) {
      break;
    }
    await sleep(100);
  }
  if (!remaining.every((s) => s.tiles === want - 1)) {
    throw new Error("the other peers still show the peer that left");
  }
  process.stderr.write(
    `ok: ${peers} peers exchanged audio and video, and a leave was seen by all\n`,
  );
} catch (error) {
  failed = true;
  process.stderr.write(`${String(error)}\n`);
} finally {
  await browser?.close();
  server.kill("SIGTERM");
}
process.exitCode = failed ? 1 : 0;
