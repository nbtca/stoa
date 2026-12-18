import { type ReadonlySignal, signal } from "@preact/signals";
import { errorMessage } from "../api.ts";
import type { Session } from "../media/session.ts";

const list = signal<ReadonlyArray<MediaDeviceInfo>>([]);
const output = signal(localStorage.getItem("stoa.audiooutput") ?? "");

export const devices: ReadonlySignal<ReadonlyArray<MediaDeviceInfo>> = list;
/** The chosen speaker, or "" for the system default. */
export const speaker: ReadonlySignal<string> = output;

export async function loadDevices() {
  list.value = await navigator.mediaDevices.enumerateDevices();
}

navigator.mediaDevices?.addEventListener("devicechange", () => void loadDevices());

export function chooseSpeaker(choice: string) {
  const id = choice === "default" ? "" : choice;
  output.value = id;
  localStorage.setItem("stoa.audiooutput", id);
}

/** The microphone or camera saved from an earlier choice, or any if none was saved. */
export function preferred(kind: "audioinput" | "videoinput"): MediaTrackConstraints | boolean {
  const id = localStorage.getItem(`stoa.${kind}`);
  return id ? { deviceId: { ideal: id } } : true;
}

export function rememberInput(kind: "audioinput" | "videoinput", id: string) {
  localStorage.setItem(`stoa.${kind}`, id);
}

/** Switches the meeting to another microphone or camera, and reports a failure on current. */
export function chooseInput(current: Session, kind: "audioinput" | "videoinput", id: string) {
  current
    .useDevice(kind === "audioinput" ? "audio" : "video", id)
    .then(() => rememberInput(kind, id))
    .catch((error: unknown) => {
      current.error.value = errorMessage(
        error,
        kind === "audioinput" ? "无法使用这个麦克风" : "无法使用这个摄像头",
      );
    });
}
