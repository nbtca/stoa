import { type ReadonlySignal, signal } from "@preact/signals";
import { errorMessage } from "../api.ts";
import { Session, type ShareKind } from "../media/session.ts";
import { loadDevices, preferred, rememberInput } from "./devices.ts";
import { countUnread, resetPanels } from "./panels.ts";
import { loadRecordings } from "./room.ts";

const current = signal<Session | null>(null);
const joinProblem = signal<string | null>(null);
const ended = signal<string | null>(null);
const previewStream = signal<MediaStream | null>(null);
const previewProblem = signal<string | null>(null);
const mic = signal(localStorage.getItem("stoa.mic") !== "off");
const camera = signal(localStorage.getItem("stoa.camera") !== "off");
const kind = signal<ShareKind>("text");
const blocked = signal(false);
let previewOpening: Promise<void> | null = null;

export const session: ReadonlySignal<Session | null> = current;
export const joinError: ReadonlySignal<string | null> = joinProblem;
/** Shown on the room page after a session ends, such as being removed. */
export const endedReason: ReadonlySignal<string | null> = ended;
/** The camera and microphone shown in the lobby, handed to the meeting on joining. */
export const preview: ReadonlySignal<MediaStream | null> = previewStream;
export const previewNotice: ReadonlySignal<string | null> = previewProblem;
/** Whether to join with the microphone on, remembered between meetings. */
export const wantMic: ReadonlySignal<boolean> = mic;
/** Whether to join with the camera on, remembered between meetings. */
export const wantCamera: ReadonlySignal<boolean> = camera;
/** What I am about to share: text and documents, or video and animation. */
export const shareKind: ReadonlySignal<ShareKind> = kind;
/** The browser refused to play sound until the person interacts with the page. */
export const audioBlocked: ReadonlySignal<boolean> = blocked;

// Someone without a camera, or who refused one, still joins with what the browser allows.
async function openMedia(): Promise<MediaStream> {
  const audio = preferred("audioinput");
  const video = preferred("videoinput");
  for (const constraints of [{ audio, video }, { audio }, { video }]) {
    try {
      return await navigator.mediaDevices.getUserMedia(constraints);
    } catch {
      // Try with fewer devices.
    }
  }
  return new MediaStream();
}

function mediaNotice(stream: MediaStream): string | null {
  const audio = stream.getAudioTracks().length > 0;
  const video = stream.getVideoTracks().length > 0;
  if (!audio && !video) {
    return "无法使用摄像头和麦克风，你可以看和听，但别人看不到也听不到你";
  }
  if (!audio) {
    return "无法使用麦克风，别人听不到你";
  }
  return video ? null : "无法使用摄像头，别人只能听到你的声音";
}

/** Asks for the camera and microphone once, for the lobby preview. */
export function openPreview(): Promise<void> {
  if (previewStream.value) {
    return Promise.resolve();
  }
  previewOpening ??= openMedia()
    .then((stream) => {
      for (const track of stream.getTracks()) {
        track.enabled = track.kind === "audio" ? mic.value : camera.value;
      }
      previewStream.value = stream;
      previewProblem.value = mediaNotice(stream);
      void loadDevices();
    })
    .catch((error: unknown) => {
      previewProblem.value = errorMessage(error, "无法打开摄像头和麦克风");
    })
    .finally(() => {
      previewOpening = null;
    });
  return previewOpening;
}

export function setWant(media: "audio" | "video", on: boolean) {
  (media === "audio" ? mic : camera).value = on;
  localStorage.setItem(media === "audio" ? "stoa.mic" : "stoa.camera", on ? "on" : "off");
  for (const track of previewStream.value?.getTracks() ?? []) {
    if (track.kind === media) {
      track.enabled = on;
    }
  }
}

export async function choosePreviewDevice(device: "audioinput" | "videoinput", id: string) {
  const stream = previewStream.value;
  if (!stream) {
    return;
  }
  const media = device === "audioinput" ? "audio" : "video";
  const old = stream.getTracks().find((t) => t.kind === media);
  if (old?.getSettings().deviceId === id) {
    return;
  }
  try {
    const fresh = await navigator.mediaDevices.getUserMedia({
      [media]: { deviceId: { exact: id } },
    });
    const track = fresh.getTracks()[0];
    if (!track) {
      return;
    }
    track.enabled = media === "audio" ? mic.value : camera.value;
    if (old) {
      stream.removeTrack(old);
      old.stop();
    }
    stream.addTrack(track);
    rememberInput(device, id);
    previewStream.value = new MediaStream(stream.getTracks());
    previewProblem.value = mediaNotice(previewStream.value);
  } catch (error) {
    previewProblem.value = errorMessage(
      error,
      media === "audio" ? "无法使用这个麦克风" : "无法使用这个摄像头",
    );
  }
}

export function chooseShareKind(next: ShareKind) {
  kind.value = next;
}

export function setAudioBlocked(on: boolean) {
  blocked.value = on;
}

export async function join(room: string, name: string) {
  joinProblem.value = null;
  ended.value = null;
  await openPreview();
  const stream = previewStream.value ?? new MediaStream();
  previewStream.value = null;
  const next = new Session(room, name, stream);
  next.setMic(mic.value && stream.getAudioTracks().length > 0);
  next.setCamera(camera.value && stream.getVideoTracks().length > 0);
  next.notice.value = mediaNotice(stream);
  current.value = next;
  resetPanels();
  let seen = 0;
  next.chat.subscribe((messages) => {
    const last = messages.at(-1);
    if (last && last.seq >= seen) {
      seen = last.seq + 1;
      if (!last.mine) {
        countUnread();
      }
    }
  });
  next.state.subscribe((state) => {
    if (state === "closed" && current.value === next) {
      ended.value = next.error.value;
      leave();
    }
  });
}

export function leave() {
  current.value?.close();
  for (const track of current.value?.local.value.getTracks() ?? []) {
    track.stop();
  }
  current.value = null;
  void loadRecordings();
  resetPanels();
}
