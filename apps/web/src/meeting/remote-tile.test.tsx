import { render } from "preact";
import { expect, it, vi } from "vite-plus/test";
import { userEvent } from "vite-plus/test/browser/context";
import { type Peer, Session } from "../media/session.ts";
import { RemoteTile } from "./remote-tile.tsx";

it("updates the priority of a visible camera without resizing its tile", async ({
  onTestFinished,
}) => {
  const root = document.createElement("div");
  root.style.cssText = "display: grid; width: 320px; height: 180px";
  document.body.append(root);
  onTestFinished(() => {
    render(null, root);
    root.remove();
  });
  // A user gesture lets Chromium run the audio analyzer.
  await userEvent.click(root);
  const context = new AudioContext();
  const tone = context.createOscillator();
  const audio = context.createMediaStreamDestination();
  tone.connect(audio);
  const stream = document.createElement("canvas").captureStream();
  stream.addTrack(audio.stream.getAudioTracks()[0]!);
  onTestFinished(async () => {
    for (const track of stream.getTracks()) {
      track.stop();
    }
    await context.close();
  });
  const messages: Array<unknown> = [];
  vi.stubGlobal(
    "WebSocket",
    class {
      static OPEN = 1;
      readyState = 1;
      close = vi.fn();
      send(data: string) {
        messages.push(JSON.parse(data));
      }
    },
  );
  onTestFinished(() => {
    vi.unstubAllGlobals();
  });
  const current = new Session("room", "viewer", new MediaStream());
  onTestFinished(() => current.close());
  const peer: Peer = {
    id: "a",
    name: "A",
    hand: false,
    verified: false,
    moderator: false,
    micOff: false,
    cameraOff: false,
    screen: null,
    stream,
  };
  current.peers.value = new Map([[peer.id, peer]]);
  const show = (pinned: boolean) =>
    render(<RemoteTile current={current} onPin={vi.fn()} peer={peer} pinned={pinned} />, root);
  const low = { type: "layer", id: peer.id, track: stream.getVideoTracks()[0]!.id, layer: 0 };
  const speaker = { ...low, priority: "speaker" };
  const pinned = { ...low, priority: "pinned" };

  show(false);
  await expect.poll(() => messages).toEqual([low]);
  root.querySelector("audio")!.muted = true;
  tone.start();
  await expect.poll(() => messages, { timeout: 3000 }).toEqual([low, speaker]);
  show(true);
  await expect.poll(() => messages).toEqual([low, speaker, pinned]);
  show(false);
  await expect.poll(() => messages).toEqual([low, speaker, pinned, speaker]);
  tone.stop();
  await expect
    .poll(() => messages, { timeout: 2000 })
    .toEqual([low, speaker, pinned, speaker, low]);
});
