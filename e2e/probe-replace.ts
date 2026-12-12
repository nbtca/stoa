// Scratch probe, run only in CI: does replaceTrack to each fake camera keep encoding?
import { createServer } from "node:http";
import { setTimeout as sleep } from "node:timers/promises";
import { chromium } from "playwright";

const http = createServer((_, res) => res.end("<html></html>"));
await new Promise<void>((resolve) => http.listen(18097, "localhost", resolve));
const browser = await chromium.launch({
  args: ["--use-fake-device-for-media-stream=device-count=2", "--use-fake-ui-for-media-stream"],
});
const page = await (await browser.newContext({ permissions: ["camera"] })).newPage();
await page.goto("http://localhost:18097/");
for (const [label, from, to, simulcast] of [
  ["0 to 1, simulcast", 0, 1, true],
  ["0 to 0 again, simulcast", 0, 0, true],
  ["1 to 0, simulcast", 1, 0, true],
  ["0 to 1, single", 0, 1, false],
] as const) {
  const result = await page.evaluate(
    async ({ from, to, simulcast }) => {
      const cams = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === "videoinput");
      const open = (i: number) =>
        navigator.mediaDevices.getUserMedia({ video: { deviceId: { exact: cams[i]?.deviceId } } });
      const a = new RTCPeerConnection();
      const b = new RTCPeerConnection();
      a.onicecandidate = (e) => e.candidate && void b.addIceCandidate(e.candidate);
      b.onicecandidate = (e) => e.candidate && void a.addIceCandidate(e.candidate);
      const first = (await open(from)).getVideoTracks()[0]!;
      const init: RTCRtpTransceiverInit = { direction: "sendonly" };
      if (simulcast) {
        init.sendEncodings = [{ rid: "l", scaleResolutionDownBy: 4 }, { rid: "h" }];
      }
      const { sender } = a.addTransceiver(first, init);
      if (simulcast) {
        // Without a simulcast-aware receiver only one layer is negotiated; enough to watch the encoder.
      }
      await a.setLocalDescription();
      await b.setRemoteDescription(a.localDescription!);
      await b.setLocalDescription();
      await a.setRemoteDescription(b.localDescription!);
      const encoded = async () => {
        let n = 0;
        for (const r of (await a.getStats()).values()) {
          if (r.type === "outbound-rtp") n += r.framesEncoded ?? 0;
        }
        return n;
      };
      await new Promise((r) => setTimeout(r, 3000));
      const before = await encoded();
      const second = (await open(to)).getVideoTracks()[0]!;
      await sender.replaceTrack(second);
      first.stop();
      await new Promise((r) => setTimeout(r, 1000));
      const at = await encoded();
      await new Promise((r) => setTimeout(r, 3000));
      const after = await encoded();
      a.close();
      b.close();
      second.stop();
      return { before, at, after, settings: second.getSettings().frameRate };
    },
    { from, to, simulcast },
  );
  console.log(label, JSON.stringify(result));
  await sleep(200);
}
await browser.close();
http.close();
