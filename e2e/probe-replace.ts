// Scratch probe, run only in CI: does WebRTC encode frames from each fake camera?
import { createServer } from "node:http";
import { chromium } from "playwright";

const http = createServer((_, res) => res.end("<html></html>"));
await new Promise<void>((resolve) => http.listen(18097, "localhost", resolve));
const browser = await chromium.launch({
  args: ["--use-fake-device-for-media-stream=device-count=3", "--use-fake-ui-for-media-stream"],
});
const page = await (await browser.newContext({ permissions: ["camera"] })).newPage();
await page.goto("http://localhost:18097/");
const result = await page.evaluate(async () => {
  const cams = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === "videoinput");
  const out: Record<string, unknown> = {};
  for (let i = 0; i < cams.length; i++) {
    const track = (await navigator.mediaDevices.getUserMedia({ video: { deviceId: { exact: cams[i]?.deviceId } } })).getVideoTracks()[0]!;
    const a = new RTCPeerConnection();
    const b = new RTCPeerConnection();
    a.onicecandidate = (e) => e.candidate && void b.addIceCandidate(e.candidate);
    b.onicecandidate = (e) => e.candidate && void a.addIceCandidate(e.candidate);
    a.addTransceiver(track, { direction: "sendonly" });
    await a.setLocalDescription();
    await b.setRemoteDescription(a.localDescription!);
    await b.setLocalDescription();
    await a.setRemoteDescription(b.localDescription!);
    await new Promise((r) => setTimeout(r, 2500));
    let encoded = 0;
    for (const r of (await a.getStats()).values()) {
      if (r.type === "outbound-rtp") encoded += r.framesEncoded ?? 0;
    }
    out[cams[i]?.label ?? String(i)] = encoded;
    a.close();
    b.close();
    track.stop();
  }
  return out;
});
console.log("encoded", JSON.stringify(result));
await browser.close();
http.close();
