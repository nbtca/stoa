import { useEffect, useState } from "preact/hooks";

// One AudioContext and one timer serve every tile, so the cost stays flat as people join.
let context: AudioContext | null = null;
type Watch = { analyser: AnalyserNode; set: (on: boolean) => void; quietSince: number };
const watched = new Map<MediaStream, Watch>();
let timer: ReturnType<typeof setInterval> | undefined;
// 2048 samples is 43 ms at 48 kHz, so a check every 50 ms sees nearly all the audio.
const samples = new Float32Array(2048);

// RMS of the waveform, from -1 to 1, above which audio counts as talking. Speech into a
// headset or laptop microphone is roughly 0.05 to 0.3, and room noise stays under 0.01.
const threshold = 0.02;
// Stay lit through the gaps between words.
const holdMs = 600;

function tick() {
  const now = performance.now();
  for (const entry of watched.values()) {
    entry.analyser.getFloatTimeDomainData(samples);
    let sum = 0;
    for (const x of samples) {
      sum += x * x;
    }
    if (Math.sqrt(sum / samples.length) > threshold) {
      entry.quietSince = now;
      entry.set(true);
    } else if (now - entry.quietSince > holdMs) {
      entry.set(false);
    }
  }
}

/** Whether stream's audio is loud enough to be someone talking. */
export function useSpeaking(stream: MediaStream | null): boolean {
  const [speaking, setSpeaking] = useState(false);
  const track = stream?.getAudioTracks()[0];
  useEffect(() => {
    if (!stream || !track) {
      setSpeaking(false);
      return undefined;
    }
    context ??= new AudioContext();
    const analyser = context.createAnalyser();
    analyser.fftSize = samples.length;
    // A stream of only the audio track, so the analyser follows it and not the video.
    const source = context.createMediaStreamSource(new MediaStream([track]));
    source.connect(analyser);
    const key = stream;
    watched.set(key, { analyser, set: setSpeaking, quietSince: 0 });
    timer ??= setInterval(tick, 50);
    return () => {
      source.disconnect();
      watched.delete(key);
      if (watched.size === 0) {
        clearInterval(timer);
        timer = undefined;
      }
    };
  }, [stream, track]);
  return speaking;
}
