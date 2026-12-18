import type { Session } from "../media/session.ts";
import { useTalkingWhileMuted } from "../media/speaking.ts";
import { setAudioBlocked } from "../stores/meeting.ts";

export function unblockAudio() {
  for (const el of document.querySelectorAll<HTMLAudioElement>(".tile audio")) {
    void el.play().catch(() => undefined);
  }
  setAudioBlocked(false);
}

export function MutedTalkNotice({ current }: { current: Session }) {
  const muted = !current.mic.value && current.local.value.getAudioTracks().length > 0;
  const talking = useTalkingWhileMuted(current.local.value, muted);
  if (!talking) {
    return null;
  }
  return (
    <div className="muted-talk" role="alert">
      你的麦克风已关闭，别人听不到你
      <button onClick={() => current.setMic(true)} type="button">
        打开麦克风
      </button>
    </div>
  );
}

// Shown only when the address has ?stats: the numbers of the shared screen, for finding where
// it gets squeezed. Nothing is shown to people who do not ask for it.
const showStats = new URLSearchParams(location.search).has("stats");

export function StatsOverlay({ current }: { current: Session }) {
  const send = current.sendStats.value;
  const receive = current.receiveStats.value;
  if (!showStats || (!send && receive.length === 0)) {
    return null;
  }
  const lines = receive.map(
    (r) =>
      `接收 ${r.kbps} kbit/s ${r.width}x${r.height} ${r.fps} fps 丢包 ${r.lost} 抖动 ${r.jitterMs} ms 丢帧 ${r.framesDropped}`,
  );
  if (send) {
    lines.unshift(
      `发送 ${send.kbps}/${send.targetKbps} kbit/s ${send.width}x${send.height} ${send.fps} fps 限制 ${send.limit} RTT ${send.rttMs} ms`,
    );
  }
  return <pre className="stats">{lines.join("\n")}</pre>;
}
