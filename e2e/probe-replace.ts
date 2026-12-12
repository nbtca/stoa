// Scratch probe, run only in CI: which fake cameras deliver frames, alone and together?
import { createServer } from "node:http";
import { chromium } from "playwright";

const http = createServer((_, res) => res.end("<html></html>"));
await new Promise<void>((resolve) => http.listen(18097, "localhost", resolve));
for (const flag of ["device-count=2", "device-count=3"]) {
  const browser = await chromium.launch({
    args: [`--use-fake-device-for-media-stream=${flag}`, "--use-fake-ui-for-media-stream"],
  });
  const page = await (await browser.newContext({ permissions: ["camera"] })).newPage();
  await page.goto("http://localhost:18097/");
  const result = await page.evaluate(async () => {
    const cams = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === "videoinput");
    const frames = async (track: MediaStreamTrack) => {
      const video = document.createElement("video");
      video.muted = true;
      video.srcObject = new MediaStream([track]);
      await video.play();
      await new Promise((r) => setTimeout(r, 1500));
      return video.getVideoPlaybackQuality().totalVideoFrames;
    };
    const open = async (i: number) =>
      (await navigator.mediaDevices.getUserMedia({ video: { deviceId: { exact: cams[i]?.deviceId } } })).getVideoTracks()[0]!;
    const out: Record<string, unknown> = { cams: cams.map((c) => c.label) };
    for (let i = 0; i < cams.length; i++) {
      const t = await open(i);
      out[`alone ${i}`] = [await frames(t), t.getSettings().frameRate, t.readyState];
      t.stop();
    }
    const t0 = await open(0);
    const t1 = await open(1);
    out["together 0"] = await frames(t0);
    out["together 1"] = await frames(t1);
    t0.stop();
    t1.stop();
    return out;
  });
  console.log(flag, JSON.stringify(result));
  await browser.close();
}
http.close();
