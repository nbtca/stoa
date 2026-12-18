import type { RefObject } from "preact";
import { useEffect, useState } from "preact/hooks";

// One AudioContext and one timer serve every tile, so the cost stays flat as people join.
let context: AudioContext | null = null;
type Watch = {
  analyser: AnalyserNode;
  el: HTMLElement | null;
  level: number;
  set: (on: boolean) => void;
  talk: ((ms: number) => void) | undefined;
  quietSince: number;
  /** When each check within the last windowMs heard sound, and the milliseconds it counts. */
  heard: Array<[number, number]>;
  last: number;
};
const watched = new Map<MediaStream, Watch>();
let timer: ReturnType<typeof setInterval> | undefined;
// 2048 samples is 43 ms at 48 kHz, so a check every 50 ms sees nearly all the audio.
const samples = new Float32Array(2048);

// RMS of the waveform, from -1 to 1, above which audio counts as talking. Speech into a
// headset or laptop microphone is roughly 0.05 to 0.3, and room noise stays under 0.01.
const threshold = 0.02;
// Stay lit through the gaps between words.
const holdMs = 600;
// A late check counts no more than this much sound, so a busy page does not inflate it.
const maxTickMs = 100;
// onTalk reports the sound heard within this span.
const windowMs = 1500;

function tick() {
  const now = performance.now();
  for (const entry of watched.values()) {
    entry.analyser.getFloatTimeDomainData(samples);
    let sum = 0;
    for (const x of samples) {
      sum += x * x;
    }
    const rms = Math.sqrt(sum / samples.length);
    // Steps of a tenth, so a steady voice does not restyle the tile on every check.
    const level = rms > threshold ? Math.min(Math.round(rms * 40) / 10, 1) : 0;
    if (level !== entry.level) {
      entry.level = level;
      entry.el?.style.setProperty("--level", String(level));
    }
    if (rms > threshold) {
      entry.quietSince = now;
      entry.heard.push([now, Math.min(now - entry.last, maxTickMs)]);
      entry.set(true);
    } else if (now - entry.quietSince > holdMs) {
      entry.set(false);
    }
    entry.last = now;
    while (entry.heard.length > 0 && (entry.heard[0]?.[0] ?? now) <= now - windowMs) {
      entry.heard.shift();
    }
    let ms = 0;
    for (const [, heard] of entry.heard) {
      ms += heard;
    }
    entry.talk?.(ms);
  }
}

/**
 * Whether stream's audio is loud enough to be someone talking. onTalk, if given, is called
 * on each check with the milliseconds of sound in the last 1.5 s. Unlike how long a tile
 * stays lit, it does not count the gaps, so a beep or a cough each second stays far below
 * someone talking. If el is given, its --level CSS property follows the loudness, from 0 to 1.
 */
export function useSpeaking(
  stream: MediaStream | null,
  onTalk?: (ms: number) => void,
  el?: RefObject<HTMLElement | null>,
): boolean {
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
    const node = el?.current ?? null;
    watched.set(key, {
      analyser,
      el: node,
      level: 0,
      set: setSpeaking,
      talk: onTalk,
      quietSince: 0,
      heard: [],
      last: performance.now(),
    });
    timer ??= setInterval(tick, 50);
    return () => {
      source.disconnect();
      watched.delete(key);
      node?.style.removeProperty("--level");
      onTalk?.(0);
      if (watched.size === 0) {
        clearInterval(timer);
        timer = undefined;
      }
    };
  }, [stream, track, onTalk, el]);
  return speaking;
}

// Talking while muted is flagged only after this much speech within a short span, so a
// cough or a door does not trigger it.
const mutedTalkMs = 700;

/**
 * Whether someone talks into the microphone of stream while it is muted. It listens to an
 * enabled clone of the muted track, so nothing is sent; the clone stops when muted is false.
 */
export function useTalkingWhileMuted(stream: MediaStream | null, muted: boolean): boolean {
  const [talking, setTalking] = useState(false);
  const track = stream?.getAudioTracks()[0];
  useEffect(() => {
    if (!track || !muted) {
      setTalking(false);
      return undefined;
    }
    const clone = track.clone();
    clone.enabled = true;
    const probe = new MediaStream([clone]);
    let since = 0;
    let lastLoud = 0;
    context ??= new AudioContext();
    const analyser = context.createAnalyser();
    analyser.fftSize = samples.length;
    const source = context.createMediaStreamSource(probe);
    source.connect(analyser);
    const local = new Float32Array(samples.length);
    const id = setInterval(() => {
      analyser.getFloatTimeDomainData(local);
      let sum = 0;
      for (const x of local) {
        sum += x * x;
      }
      const now = performance.now();
      if (Math.sqrt(sum / local.length) > threshold) {
        since ||= now;
        lastLoud = now;
        if (now - since >= mutedTalkMs) {
          setTalking(true);
        }
      } else if (now - lastLoud > holdMs) {
        since = 0;
        setTalking(false);
      }
    }, 100);
    return () => {
      clearInterval(id);
      source.disconnect();
      clone.stop();
    };
  }, [track, muted]);
  return talking;
}
