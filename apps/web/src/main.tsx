import { type Signal, signal } from "@preact/signals";
import { type ComponentChildren, type RefObject, render } from "preact";
import { useCallback, useEffect, useRef } from "preact/hooks";
import {
  createRoom,
  deleteRecording,
  errorMessage,
  me as fetchMe,
  type Me,
  myRooms as fetchMyRooms,
  type RecordedMeeting,
  recordingURL,
  recordings as fetchRecordings,
  room as fetchRoom,
  type RoomInfo,
  setRecord,
  signIn,
  signOut,
} from "./api.ts";
import { Icon, type IconName } from "./icons.tsx";
import { type Layer, watchLayer } from "./media/layers.ts";
import { type ChatMessage, type Peer, Session, type ShareKind } from "./media/session.ts";
import { useSpeaking, useTalkingWhileMuted } from "./media/speaking.ts";
import "./styles/layers.css";
import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/ui.css";
import "./styles/features.css";

const session = signal<Session | null>(null);
const joinError = signal<string | null>(null);
const chatOpen = signal(false);
const peopleOpen = signal(false);
/** The grid page being shown, from 0. */
const gridPage = signal(0);
// LiveKit and Meet show about this many tiles a page; more makes faces too small to read.
const tilesPerPage = 9;
/** Milliseconds of sound from each remote person in the last 1.5 s, by peer id. */
const talked = new Map<string, number>();
// Someone on another page with this much sound in the last 1.5 s moves onto the page being
// viewed. Coughs, typing, and other short sounds reorder nothing.
const promoteMs = 1000;
/** Remote people in grid order, by id. People missing from it follow in joining order. */
const peerOrder = signal<ReadonlyArray<string>>([]);

/** ids in the order of order, followed by the ids that order lacks. */
function arrange(order: ReadonlyArray<string>, ids: ReadonlyArray<string>): Array<string> {
  const present = new Set(ids);
  const kept = order.filter((id) => present.has(id));
  const known = new Set(kept);
  return [...kept, ...ids.filter((id) => !known.has(id))];
}

/**
 * The grid order after one person talking on another page trades places with the quietest
 * remote person on page, the last of equals, or null if nobody moves. first is the grid
 * index of ids[0].
 */
function promote(ids: ReadonlyArray<string>, first: number, page: number): Array<string> | null {
  const start = page * tilesPerPage;
  const end = start + tilesPerPage;
  const from = ids.findIndex((id, i) => {
    const at = first + i;
    return (talked.get(id) ?? 0) >= promoteMs && (at < start || at >= end);
  });
  const speaker = ids[from];
  if (speaker === undefined) {
    return null;
  }
  let to = -1;
  let least = promoteMs;
  for (let at = Math.min(end, first + ids.length) - 1; at >= Math.max(start, first); at--) {
    const ms = talked.get(ids[at - first] ?? "") ?? 0;
    if (ms < least) {
      least = ms;
      to = at - first;
    }
  }
  const quiet = ids[to];
  if (quiet === undefined) {
    return null;
  }
  const next = [...ids];
  next[to] = speaker;
  next[from] = quiet;
  return next;
}
/** Chat messages from others that arrived while the chat was closed. */
const unread = signal(0);
/** The browser refused to play sound until the person interacts with the page. */
const audioBlocked = signal(false);

function unblockAudio() {
  for (const el of document.querySelectorAll<HTMLAudioElement>(".tile audio")) {
    void el.play().catch(() => undefined);
  }
  audioBlocked.value = false;
}

/** The tile shown large, by key, or null to follow screen shares. Only this viewer sees it. */
const pinned = signal<string | null>(null);

function togglePin(key: string) {
  pinned.value = pinned.value === key ? null : key;
}

/** A short confirmation, such as a copied link, cleared after a few seconds. */
const toast = signal<string | null>(null);
let toastTimer: ReturnType<typeof setTimeout> | undefined;

function showToast(text: string) {
  toast.value = text;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.value = null;
  }, 2500);
}

/** A question shown in the confirmation dialog, with the action to run if accepted. */
type Ask = { title: string; detail: string; action: string; run: () => void };
const asking = signal<Ask | null>(null);

function ask(question: Ask) {
  asking.value = question;
}

function ConfirmDialog() {
  const ref = useRef<HTMLDialogElement>(null);
  const question = asking.value;
  useEffect(() => {
    const el = ref.current;
    if (question && el && !el.open) {
      el.showModal();
    }
  }, [question]);
  if (!question) {
    return null;
  }
  const close = () => {
    ref.current?.close();
  };
  return (
    <dialog
      aria-labelledby="confirm-title"
      className="confirm"
      onClick={(event) => {
        // A click on the backdrop lands on the dialog itself.
        if (event.target === ref.current) {
          close();
        }
      }}
      onClose={() => {
        asking.value = null;
      }}
      ref={ref}
    >
      <h2 id="confirm-title">{question.title}</h2>
      <p>{question.detail}</p>
      <div className="actions">
        <button autoFocus className="secondary" onClick={close} type="button">
          取消
        </button>
        <button
          className="destructive"
          onClick={() => {
            close();
            question.run();
          }}
          type="button"
        >
          {question.action}
        </button>
      </div>
    </dialog>
  );
}

function copyLink() {
  const url = location.origin + location.pathname;
  navigator.clipboard.writeText(url).then(
    () => showToast("会议链接已复制"),
    () => showToast(`复制失败，请手动复制：${url}`),
  );
}

function togglePeople() {
  peopleOpen.value = !peopleOpen.value;
  if (peopleOpen.value) {
    chatOpen.value = false;
  }
}

function toggleChat() {
  chatOpen.value = !chatOpen.value;
  if (chatOpen.value) {
    unread.value = 0;
    peopleOpen.value = false;
  }
}
const devicesOpen = signal(false);
/** What I am about to share: text and documents, or video and animation. */
const shareKind = signal<ShareKind>("text");
const devices = signal<ReadonlyArray<MediaDeviceInfo>>([]);
/** The chosen speaker, or "" for the system default. */
const speaker = signal(localStorage.getItem("stoa.audiooutput") ?? "");
/** undefined while loading, null for a guest. */
const me = signal<Me | null | undefined>(undefined);
/** The room at /r/<name>: undefined while loading, null if it does not exist. */
const currentRoom = signal<RoomInfo | null | undefined>(undefined);
const myRooms = signal<ReadonlyArray<RoomInfo>>([]);
/** The camera and microphone shown in the lobby, handed to the meeting on joining. */
const preview = signal<MediaStream | null>(null);
const previewNotice = signal<string | null>(null);
// Whether to join with the microphone and camera on, remembered between meetings.
const wantMic = signal(localStorage.getItem("stoa.mic") !== "off");
const wantCamera = signal(localStorage.getItem("stoa.camera") !== "off");
let previewOpening: Promise<void> | null = null;
/** Shown on the room page after a session ends, such as being removed. */
const endedReason = signal<string | null>(null);
/** The current room's recordings, loaded only for its owner. */
const roomRecordings = signal<ReadonlyArray<RecordedMeeting>>([]);
const ownerError = signal<string | null>(null);

function roomFromPath(): string | null {
  const match = /^\/r\/([a-z0-9][a-z0-9-]{0,62})$/.exec(location.pathname);
  return match?.[1] ?? null;
}

async function load() {
  me.value = await fetchMe().catch(() => null);
  const name = roomFromPath();
  if (name) {
    currentRoom.value = await fetchRoom(name).catch(() => null);
    await loadRecordings();
  } else if (me.value) {
    myRooms.value = await fetchMyRooms().catch(() => []);
  }
}

async function loadRecordings() {
  const room = currentRoom.value;
  if (!room?.mine) {
    return;
  }
  try {
    roomRecordings.value = await fetchRecordings(room.name);
  } catch (error) {
    ownerError.value = errorMessage(error, "暂时无法读取录音列表");
  }
}

function preferred(kind: "audioinput" | "videoinput"): MediaTrackConstraints | boolean {
  const id = localStorage.getItem(`stoa.${kind}`);
  return id ? { deviceId: { ideal: id } } : true;
}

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
function openPreview(): Promise<void> {
  if (preview.value) {
    return Promise.resolve();
  }
  previewOpening ??= openMedia()
    .then((stream) => {
      for (const track of stream.getTracks()) {
        track.enabled = track.kind === "audio" ? wantMic.value : wantCamera.value;
      }
      preview.value = stream;
      previewNotice.value = mediaNotice(stream);
      void loadDevices();
    })
    .finally(() => {
      previewOpening = null;
    });
  return previewOpening;
}

function setWant(kind: "audio" | "video", on: boolean) {
  (kind === "audio" ? wantMic : wantCamera).value = on;
  localStorage.setItem(kind === "audio" ? "stoa.mic" : "stoa.camera", on ? "on" : "off");
  for (const track of preview.value?.getTracks() ?? []) {
    if (track.kind === kind) {
      track.enabled = on;
    }
  }
}

async function choosePreviewDevice(kind: "audioinput" | "videoinput", id: string) {
  const stream = preview.value;
  if (!stream) {
    return;
  }
  const media = kind === "audioinput" ? "audio" : "video";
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
    track.enabled = media === "audio" ? wantMic.value : wantCamera.value;
    if (old) {
      stream.removeTrack(old);
      old.stop();
    }
    stream.addTrack(track);
    localStorage.setItem(`stoa.${kind}`, id);
    preview.value = new MediaStream(stream.getTracks());
    previewNotice.value = mediaNotice(preview.value);
  } catch (error) {
    previewNotice.value = errorMessage(
      error,
      media === "audio" ? "无法使用这个麦克风" : "无法使用这个摄像头",
    );
  }
}

async function join(room: string, name: string) {
  joinError.value = null;
  endedReason.value = null;
  await openPreview();
  const stream = preview.value ?? new MediaStream();
  preview.value = null;
  const current = new Session(room, name, stream);
  current.setMic(wantMic.value && stream.getAudioTracks().length > 0);
  current.setCamera(wantCamera.value && stream.getVideoTracks().length > 0);
  current.notice.value = mediaNotice(stream);
  session.value = current;
  unread.value = 0;
  let seen = 0;
  current.chat.subscribe((messages) => {
    const last = messages.at(-1);
    if (last && last.seq >= seen) {
      seen = last.seq + 1;
      if (!chatOpen.value && !last.mine) {
        unread.value++;
      }
    }
  });
  current.state.subscribe((state) => {
    if (state === "closed" && session.value === current) {
      endedReason.value = current.error.value;
      leave();
    }
  });
}

function leave() {
  session.value?.close();
  for (const track of session.value?.local.value.getTracks() ?? []) {
    track.stop();
  }
  session.value = null;
  void loadRecordings();
  chatOpen.value = false;
  peopleOpen.value = false;
  devicesOpen.value = false;
}

async function loadDevices() {
  devices.value = await navigator.mediaDevices.enumerateDevices();
}

navigator.mediaDevices?.addEventListener("devicechange", () => void loadDevices());

function chooseSpeaker(choice: string) {
  const id = choice === "default" ? "" : choice;
  speaker.value = id;
  localStorage.setItem("stoa.audiooutput", id);
}

function chooseInput(current: Session, kind: "audioinput" | "videoinput", id: string) {
  current
    .useDevice(kind === "audioinput" ? "audio" : "video", id)
    .then(() => localStorage.setItem(`stoa.${kind}`, id))
    .catch((error: unknown) => {
      current.error.value = errorMessage(
        error,
        kind === "audioinput" ? "无法使用这个麦克风" : "无法使用这个摄像头",
      );
    });
}

const deviceIcons: Record<MediaDeviceKind, IconName> = {
  audioinput: "mic",
  audiooutput: "speaker",
  videoinput: "camera",
};

function DeviceSelect({
  kind,
  label,
  onChange,
  value,
}: {
  kind: MediaDeviceKind;
  label: string;
  onChange: (id: string) => void;
  value: string;
}) {
  const options = devices.value.filter((d) => d.kind === kind);
  if (options.length === 0) {
    return null;
  }
  return (
    <label className="device">
      <Icon name={deviceIcons[kind]} />
      <span className="visually-hidden">{label}</span>
      <select
        onChange={(event) => onChange((event.currentTarget as HTMLSelectElement).value)}
        value={value}
      >
        {options.map((d, i) => (
          <option key={d.deviceId} value={d.deviceId}>
            {d.label || `${label} ${i + 1}`}
          </option>
        ))}
      </select>
      <Icon name="chevronDown" />
    </label>
  );
}

function Devices({ current }: { current: Session }) {
  const stream = current.local.value;
  const mic = stream?.getAudioTracks()[0]?.getSettings().deviceId ?? "";
  const camera = stream?.getVideoTracks()[0]?.getSettings().deviceId ?? "";
  return (
    <section aria-label="设备" className="devices">
      <h2>设备</h2>
      {mic && (
        <DeviceSelect
          kind="audioinput"
          label="麦克风"
          onChange={(id) => chooseInput(current, "audioinput", id)}
          value={mic}
        />
      )}
      {camera && (
        <DeviceSelect
          kind="videoinput"
          label="摄像头"
          onChange={(id) => chooseInput(current, "videoinput", id)}
          value={camera}
        />
      )}
      {"setSinkId" in HTMLMediaElement.prototype && (
        <DeviceSelect
          kind="audiooutput"
          label="扬声器"
          onChange={chooseSpeaker}
          // The empty ID is the system default, which Chromium also lists as "default".
          value={speaker.value || "default"}
        />
      )}
    </section>
  );
}

function Video({
  hidden = false,
  onLayer,
  stream,
}: {
  hidden?: boolean;
  onLayer?: ((layer: Layer) => void) | undefined;
  stream: MediaStream | null;
}) {
  const ref = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    if (ref.current) {
      ref.current.srcObject = stream;
    }
  }, [stream]);
  useEffect(() => {
    const el = ref.current;
    return el && onLayer && stream ? watchLayer(el, onLayer) : undefined;
  }, [onLayer, stream]);
  // Sound plays through Audio, so hiding or pausing this element never silences anyone.
  return <video autoPlay hidden={hidden} muted playsInline ref={ref} />;
}

/** Plays the audio of a remote stream, on the chosen speaker. */
function Audio({ stream }: { stream: MediaStream | null }) {
  const ref = useRef<HTMLAudioElement>(null);
  const sink = speaker.value;
  useEffect(() => {
    const el = ref.current;
    if (!el || !stream) {
      return undefined;
    }
    // A peer's audio track often joins its stream after the video track, without the
    // stream object changing, so follow the stream instead of one track.
    let current: MediaStreamTrack | undefined;
    const attach = () => {
      const track = stream.getAudioTracks()[0];
      if (track === current) {
        return;
      }
      current = track;
      el.srcObject = track ? new MediaStream([track]) : null;
      if (track) {
        el.play().catch((error: unknown) => {
          if (error instanceof DOMException && error.name === "NotAllowedError") {
            audioBlocked.value = true;
          }
        });
      }
    };
    attach();
    stream.addEventListener("addtrack", attach);
    stream.addEventListener("removetrack", attach);
    return () => {
      stream.removeEventListener("addtrack", attach);
      stream.removeEventListener("removetrack", attach);
      el.srcObject = null;
    };
  }, [stream]);
  useEffect(() => {
    const el = ref.current;
    if (el && "setSinkId" in el && el.sinkId !== sink) {
      // A saved speaker that is no longer plugged in falls back to the default.
      el.setSinkId(sink).catch(() => chooseSpeaker(""));
    }
  }, [sink]);
  return <audio autoPlay ref={ref} />;
}

const graphemes = new Intl.Segmenter();

function initial(name: string): string {
  return graphemes.segment(name)[Symbol.iterator]().next().value?.segment ?? "";
}

/** A hue from 0 to 359 that stays the same for a name, for its avatar color. */
function hue(name: string): number {
  let h = 0;
  for (const c of name) {
    h = (h * 31 + (c.codePointAt(0) ?? 0)) % 360;
  }
  return h;
}

function Avatar({ name, label = initial(name) }: { name: string; label?: string }) {
  return (
    <span aria-hidden="true" className="initial" style={{ "--hue": hue(name) }}>
      {label}
    </span>
  );
}

function Tile({
  cameraOff = false,
  children,
  hand,
  label,
  micOff = false,
  mirror = false,
  onPin,
  pinned: isPinned = false,
  moderator = false,
  muted,
  onLayer,
  onTalk,
  screen = false,
  stream,
  verified = false,
}: {
  cameraOff?: boolean;
  children?: ComponentChildren;
  hand: boolean;
  label: string;
  micOff?: boolean;
  /** Shows the video flipped, as people expect to see themselves. Others see it unflipped. */
  mirror?: boolean;
  onPin?: () => void;
  pinned?: boolean;
  moderator?: boolean;
  muted: boolean;
  onLayer?: ((layer: Layer) => void) | undefined;
  /** Called with the milliseconds of sound since the person last went quiet. */
  onTalk?: ((ms: number) => void) | undefined;
  screen?: boolean;
  stream: MediaStream | null;
  verified?: boolean;
}) {
  const video = !cameraOff && (stream?.getVideoTracks().length ?? 0) > 0;
  const ref = useRef<HTMLElement>(null);
  const speaking = useSpeaking(screen || micOff ? null : stream, onTalk, ref);
  return (
    <figure
      ref={ref}
      className={`tile${screen ? " screen" : ""}${speaking ? " speaking" : ""}${mirror ? " mirror" : ""}${hand ? " raised" : ""}`}
    >
      <Video hidden={!video && !screen} onLayer={onLayer} stream={stream} />
      {!muted && <Audio stream={stream} />}
      {!video && !screen && (
        <span aria-hidden="true" className="avatar">
          <Avatar name={label} />
        </span>
      )}
      <figcaption>
        {hand && (
          <span aria-label="举手" className="hand" role="img">
            <Icon name="hand" />
          </span>
        )}
        {micOff && !screen && (
          <span aria-label="麦克风已关闭" className="mic-off" role="img" title="麦克风已关闭">
            <Icon name="micOff" />
          </span>
        )}
        {label}
        {moderator && <span className="badge">主持人</span>}
        {verified && !moderator && (
          <span className="badge" title="已通过 m1ngsama ID 登录">
            已验证
          </span>
        )}
      </figcaption>
      {onPin && (
        <button
          aria-label={isPinned ? `取消固定${label}` : `固定${label}`}
          aria-pressed={isPinned}
          className="pin"
          onClick={onPin}
          title={isPinned ? "取消固定" : "固定到大画面"}
          type="button"
        >
          <Icon name={isPinned ? "pinOff" : "pin"} />
        </button>
      )}
      {children}
    </figure>
  );
}

function askRemove(current: Session, peer: Peer) {
  ask({
    title: `将 ${peer.name} 移出会议？`,
    detail: "对方会立即离开，之后仍可以用会议链接重新加入。",
    action: "移出",
    run: () => current.remove(peer.id),
  });
}

function RemoteTile({
  current,
  onPin,
  peer,
  pinned: isPinned,
}: {
  current: Session;
  onPin: () => void;
  peer: Peer;
  pinned: boolean;
}) {
  const onLayer = useCallback((layer: Layer) => current.setLayer(peer, layer), [current, peer]);
  const onTalk = useCallback(
    (ms: number) => {
      if (ms > 0) {
        talked.set(peer.id, ms);
      } else {
        talked.delete(peer.id);
      }
    },
    [peer.id],
  );
  const moderating = current.self.value?.moderator === true;
  return (
    <Tile
      cameraOff={peer.cameraOff}
      hand={peer.hand}
      label={peer.name}
      micOff={peer.micOff}
      moderator={peer.moderator}
      muted={false}
      onLayer={onLayer}
      onPin={onPin}
      onTalk={onTalk}
      pinned={isPinned}
      stream={peer.stream}
      verified={peer.verified}
    >
      {moderating && (
        <div className="moderate">
          <button disabled={peer.micOff} onClick={() => current.mute(peer.id)} type="button">
            静音
          </button>
          <button onClick={() => askRemove(current, peer)} type="button">
            移出
          </button>
        </div>
      )}
    </Tile>
  );
}

function SignedIn() {
  const person = me.value;
  if (person === undefined) {
    return null;
  }
  return person ? (
    <p className="account">
      已登录为 {person.name}
      <button className="link" onClick={() => void signOut()} type="button">
        退出登录
      </button>
    </p>
  ) : (
    <p className="account">
      <button className="link" onClick={() => signIn(location.pathname)} type="button">
        用 m1ngsama ID 登录
      </button>
    </p>
  );
}

const createError = signal<string | null>(null);

function onCreate(event: SubmitEvent) {
  event.preventDefault();
  const data = new FormData(event.currentTarget as HTMLFormElement);
  const name = String(data.get("name"));
  createError.value = null;
  createRoom(name, String(data.get("title")).trim(), data.get("record") === "on")
    .then(() => {
      location.href = `/r/${name}`;
    })
    .catch((error: unknown) => {
      createError.value = errorMessage(error, "暂时无法创建会议室");
    });
}

function Home() {
  const person = me.value;
  return (
    <main className="lobby home">
      <header className="hero">
        <h1 className="brand">Stoa</h1>
        <p className="tagline">在浏览器里开视频会议。参会的人打开链接就能加入，不用装任何软件。</p>
        <SignedIn />
      </header>
      {person === null && (
        <p className="card meta">登录后可以创建会议室。参加别人的会议只需打开对方发来的链接。</p>
      )}
      {person && (
        <>
          <form className="card" onSubmit={onCreate}>
            <h2>新建会议室</h2>
            <label className="field">
              会议名称
              <input maxLength={100} name="title" placeholder="例如：产品周会" required />
            </label>
            <label className="field">
              会议室地址
              <span className="affix">
                <span aria-hidden="true">{location.host}/r/</span>
                <input
                  autoComplete="off"
                  name="name"
                  pattern="[a-z0-9][a-z0-9\-]{0,62}"
                  placeholder="weekly"
                  required
                  title="小写字母、数字或连字符"
                />
              </span>
            </label>
            <label className="switch-row">
              <span>
                自动录音
                <span className="meta">每场会议的音频保存在服务器上</span>
              </span>
              <input className="switch" name="record" role="switch" type="checkbox" />
            </label>
            <button className="primary large" type="submit">
              创建会议室
            </button>
            {createError.value && <p role="alert">{createError.value}</p>}
          </form>
          {myRooms.value.length > 0 && (
            <section aria-label="我的会议室" className="rooms card">
              <h2>我的会议室</h2>
              <ul>
                {myRooms.value.map((r) => (
                  <li key={r.name}>
                    <a href={`/r/${r.name}`}>
                      <span className="title">{r.title}</span>
                      <span className="meta">
                        /r/{r.name}
                        {r.record && <span className="tag">录音</span>}
                      </span>
                      <Icon name="chevronRight" />
                    </a>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </>
      )}
    </main>
  );
}

function onJoin(event: SubmitEvent) {
  event.preventDefault();
  const room = currentRoom.value;
  if (!room) {
    return;
  }
  const data = new FormData(event.currentTarget as HTMLFormElement);
  const name = me.value?.name ?? String(data.get("name")).trim();
  void join(room.name, name);
}

function Preview() {
  useEffect(() => {
    openPreview().catch((error: unknown) => {
      previewNotice.value = errorMessage(error, "无法打开摄像头和麦克风");
    });
  }, []);
  const stream = preview.value;
  const camera = wantCamera.value;
  const hasMic = (stream?.getAudioTracks().length ?? 0) > 0;
  const hasCamera = (stream?.getVideoTracks().length ?? 0) > 0;
  const mic = stream?.getAudioTracks()[0]?.getSettings().deviceId ?? "";
  const cam = stream?.getVideoTracks()[0]?.getSettings().deviceId ?? "";
  return (
    <section aria-label="会前检查" className="preview">
      <div className="preview-stage">
        <Tile
          cameraOff={!camera}
          hand={false}
          label={me.value?.name ?? "我"}
          micOff={!wantMic.value}
          mirror
          muted
          stream={stream}
        />
        {stream === null && !previewNotice.value && (
          <p className="preview-wait" role="status">
            正在打开摄像头和麦克风……
          </p>
        )}
        <div className="preview-controls">
          <Control
            disabled={!hasMic}
            icon={wantMic.value && hasMic ? "mic" : "micOff"}
            off={!wantMic.value || !hasMic}
            onClick={() => setWant("audio", !wantMic.value)}
            pressed={hasMic && !wantMic.value}
          >
            {wantMic.value && hasMic ? "关麦克风" : "开麦克风"}
          </Control>
          <Control
            disabled={!hasCamera}
            icon={camera && hasCamera ? "camera" : "cameraOff"}
            off={!camera || !hasCamera}
            onClick={() => setWant("video", !camera)}
            pressed={hasCamera && !camera}
          >
            {camera && hasCamera ? "关摄像头" : "开摄像头"}
          </Control>
        </div>
      </div>
      <div className="preview-devices">
        {hasMic && (
          <DeviceSelect
            kind="audioinput"
            label="麦克风"
            onChange={(id) => void choosePreviewDevice("audioinput", id)}
            value={mic}
          />
        )}
        {hasCamera && (
          <DeviceSelect
            kind="videoinput"
            label="摄像头"
            onChange={(id) => void choosePreviewDevice("videoinput", id)}
            value={cam}
          />
        )}
        {"setSinkId" in HTMLMediaElement.prototype && (
          <DeviceSelect
            kind="audiooutput"
            label="扬声器"
            onChange={chooseSpeaker}
            value={speaker.value || "default"}
          />
        )}
      </div>
      {previewNotice.value && <p role="status">{previewNotice.value}</p>}
      {hasMic && wantMic.value && <p className="hint">说句话，画面边缘亮起绿光说明麦克风正常</p>}
    </section>
  );
}

function RoomLobby() {
  const room = currentRoom.value;
  useTitle(room ? `${room.title} · Stoa` : "Stoa");
  if (room === undefined) {
    return null;
  }
  if (room === null) {
    return (
      <main className="lobby">
        <div className="empty card">
          <h1>这个会议室不存在</h1>
          <p className="meta">请检查链接是否完整，或者联系发起会议的人。</p>
          <a className="button" href="/">
            返回首页
          </a>
        </div>
      </main>
    );
  }
  const person = me.value;
  return (
    <main className="lobby room">
      <div className="join">
        <Preview />
        <div className="join-side">
          <div className="heading">
            <h1>{room.title}</h1>
            <p className="meta">由 {room.ownerName} 发起</p>
          </div>
          {room.record && (
            <p className="recording-note">
              <span className="rec-dot" />
              这个会议室会录音，加入后你的声音会被录下并保存在服务器上
            </p>
          )}
          {endedReason.value && <p role="alert">{endedReason.value}</p>}
          <form className="card" onSubmit={onJoin}>
            {person ? (
              <p className="as">
                <Avatar name={person.name} />
                将以 {person.name} 的身份加入
              </p>
            ) : (
              <label className="field">
                你的名字
                <input autoComplete="name" maxLength={64} name="name" required />
              </label>
            )}
            <button className="primary large" type="submit">
              加入会议
            </button>
            {joinError.value && <p role="alert">{joinError.value}</p>}
          </form>
          <SignedIn />
        </div>
      </div>
      {room.mine && <OwnerPanel room={room} />}
    </main>
  );
}

function toggleRecord(room: RoomInfo) {
  ownerError.value = null;
  setRecord(room.name, !room.record)
    .then(() => {
      currentRoom.value = { ...room, record: !room.record };
    })
    .catch((error: unknown) => {
      ownerError.value = errorMessage(error, "暂时无法修改录制设置");
    });
}

function removeRecording(room: RoomInfo, meeting: RecordedMeeting) {
  ask({
    title: "删除这场会议的全部录音？",
    detail: "删除后无法恢复。",
    action: "删除",
    run: () => deleteRecordingNow(room, meeting),
  });
}

function deleteRecordingNow(room: RoomInfo, meeting: RecordedMeeting) {
  ownerError.value = null;
  deleteRecording(room.name, meeting.id)
    .then(() => {
      roomRecordings.value = roomRecordings.value.filter((m) => m.id !== meeting.id);
    })
    .catch((error: unknown) => {
      ownerError.value = errorMessage(error, "暂时无法删除录音");
    });
}

const dateTime = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short" });
const sizeUnits = (["kilobyte", "megabyte", "gigabyte"] as const).map(
  (unit) => new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1, style: "unit", unit }),
);

function fileSize(bytes: number): string {
  const exponent = Math.min(Math.max(Math.floor(Math.log10(bytes) / 3), 1), 3);
  return sizeUnits[exponent - 1]?.format(bytes / 1000 ** exponent) ?? "";
}

function OwnerPanel({ room }: { room: RoomInfo }) {
  return (
    <section aria-label="会议室设置" className="owner card">
      <h2>会议室设置</h2>
      <label className="switch-row">
        <span>
          自动录音
          <span className="meta">修改从下一场会议开始生效</span>
        </span>
        <input
          checked={room.record}
          className="switch"
          onChange={() => toggleRecord(room)}
          role="switch"
          type="checkbox"
        />
      </label>
      {ownerError.value && <p role="alert">{ownerError.value}</p>}
      <h2>录音</h2>
      {roomRecordings.value.length === 0 ? (
        <p className="hint">还没有录音。</p>
      ) : (
        <ul className="recordings">
          {roomRecordings.value.map((m) => (
            <li key={m.id}>
              <div className="meeting-head">
                <span>{dateTime.format(new Date(m.start))}</span>
                <button
                  className="plain danger"
                  onClick={() => removeRecording(room, m)}
                  type="button"
                >
                  删除
                </button>
              </div>
              <ul>
                {m.files.map((f) => (
                  <li key={f.name}>
                    <a download href={recordingURL(room.name, m.id, f.name)}>
                      {f.person}
                      {f.source === "screen-audio" ? " 的屏幕声音" : ""}
                    </a>
                    <span>{fileSize(f.size)}</span>
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function ChatEntry({ message, follows }: { message: ChatMessage; follows: boolean }) {
  return (
    <li className={`${message.mine ? "mine" : ""}${follows ? " follows" : ""}`}>
      {!follows && <span className="from">{message.mine ? "我" : message.name}</span>}
      <p>{message.text}</p>
    </li>
  );
}

function Chat({ current }: { current: Session }) {
  const list = useRef<HTMLOListElement>(null);
  const messages = current.chat.value;
  useEffect(() => {
    list.current?.lastElementChild?.scrollIntoView({ block: "end" });
  }, [messages]);
  const send = useCallback(
    (event: SubmitEvent) => {
      event.preventDefault();
      const form = event.currentTarget as HTMLFormElement;
      const input = form.elements.namedItem("text") as HTMLInputElement;
      const text = input.value.trim();
      if (text) {
        current.sendChat(text);
        form.reset();
      }
    },
    [current],
  );
  return (
    <aside aria-label="聊天" className="chat panel">
      <header>
        <h2>聊天</h2>
        <button aria-label="关闭聊天" className="icon-button" onClick={toggleChat} type="button">
          <Icon name="close" />
        </button>
      </header>
      <ol ref={list}>
        {messages.length === 0 && <li className="empty">还没有消息。消息只发给这场会议里的人。</li>}
        {messages.map((message, i) => (
          <ChatEntry
            follows={messages[i - 1]?.from === message.from}
            key={message.seq}
            message={message}
          />
        ))}
      </ol>
      <form onSubmit={send}>
        <input
          aria-label="聊天消息"
          autoComplete="off"
          disabled={current.state.value !== "joined"}
          maxLength={2000}
          name="text"
          placeholder="发送消息"
        />
        <button aria-label="发送" className="send" type="submit">
          <Icon name="send" />
        </button>
      </form>
    </aside>
  );
}

function shareScreen(current: Session) {
  current.shareScreen(shareKind.value).catch((error: unknown) => {
    // NotAllowedError means the user closed the picker, which needs no message.
    if (!(error instanceof DOMException && error.name === "NotAllowedError")) {
      current.error.value = "无法共享屏幕";
    }
  });
}

// Single keys act only when no text field or other control has focus, so typing in chat
// and pressing Space on a focused button keep working.
function useShortcuts(current: Session) {
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.ctrlKey || event.metaKey || event.altKey || event.repeat) {
        return;
      }
      const target = event.target as HTMLElement | null;
      if (target?.closest("input, textarea, select, [contenteditable]")) {
        return;
      }
      switch (event.key.toLowerCase()) {
        case "m":
          if (current.local.value.getAudioTracks().length > 0) {
            current.setMic(!current.mic.value);
          }
          break;
        case "v":
          if (current.local.value.getVideoTracks().length > 0) {
            current.setCamera(!current.camera.value);
          }
          break;
        case "h":
          if (current.state.value === "joined") {
            current.setHand(!current.hand.value);
          }
          break;
        case "c":
          toggleChat();
          break;
        case "p":
          togglePeople();
          break;
        default:
          return;
      }
      event.preventDefault();
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [current]);
}

function useTitle(text: string) {
  useEffect(() => {
    document.title = text;
  }, [text]);
}

function People({ current }: { current: Session }) {
  const moderating = current.self.value?.moderator === true;
  const peers = [...current.peers.value.values()].toSorted(
    (a, b) => Number(b.hand) - Number(a.hand) || a.name.localeCompare(b.name, "zh-CN"),
  );
  const self = current.self.value;
  return (
    <aside aria-label="参会者" className="people panel">
      <header>
        <h2>参会者 · {peers.length + 1}</h2>
        <button
          aria-label="关闭参会者"
          className="icon-button"
          onClick={togglePeople}
          type="button"
        >
          <Icon name="close" />
        </button>
      </header>
      <ul>
        <li>
          <Avatar label="我" name={self?.name ?? "我"} />
          <span className="who">我{self?.moderator && <span className="badge">主持人</span>}</span>
          <span className="state">
            {current.hand.value && (
              <span aria-label="举手" className="hand" role="img">
                <Icon name="hand" />
              </span>
            )}
            {!current.mic.value && (
              <span aria-label="麦克风已关闭" role="img">
                <Icon name="micOff" />
              </span>
            )}
          </span>
        </li>
        {peers.map((peer) => (
          <li key={peer.id}>
            <Avatar name={peer.name} />
            <span className="who">
              {peer.name}
              {peer.moderator && <span className="badge">主持人</span>}
              {peer.verified && !peer.moderator && <span className="badge">已验证</span>}
            </span>
            <span className="state">
              {peer.hand && (
                <span aria-label="举手" className="hand" role="img">
                  <Icon name="hand" />
                </span>
              )}
              {peer.micOff && (
                <span aria-label="麦克风已关闭" role="img">
                  <Icon name="micOff" />
                </span>
              )}
              {peer.cameraOff && (
                <span aria-label="摄像头已关闭" role="img">
                  <Icon name="cameraOff" />
                </span>
              )}
            </span>
            {moderating && (
              <span className="actions">
                <button disabled={peer.micOff} onClick={() => current.mute(peer.id)} type="button">
                  静音
                </button>
                <button onClick={() => askRemove(current, peer)} type="button">
                  移出
                </button>
              </span>
            )}
          </li>
        ))}
      </ul>
    </aside>
  );
}

function MutedTalkNotice({ current }: { current: Session }) {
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

function StatsOverlay({ current }: { current: Session }) {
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

/**
 * A round icon button. children is its accessible name; the tooltip shows hint, or children
 * when there is none, and the shortcut key. off shows it in the color of a device that is
 * turned off; pressed, if given, makes it a toggle button.
 */
function Control({
  badge,
  children,
  disabled = false,
  hint,
  icon,
  off = false,
  onClick,
  pressed,
  shortcut,
}: {
  badge?: ComponentChildren;
  children: ComponentChildren;
  disabled?: boolean;
  hint?: string | undefined;
  icon: IconName;
  off?: boolean;
  onClick: () => void;
  pressed?: boolean;
  shortcut?: string;
}) {
  return (
    <button
      aria-pressed={pressed}
      className={off ? "control off" : "control"}
      disabled={disabled}
      onClick={onClick}
      type="button"
    >
      <Icon name={icon} />
      <span className="visually-hidden">{children}</span>
      <span aria-hidden="true" className="tip">
        {hint ?? children}
        {shortcut && <kbd>{shortcut}</kbd>}
      </span>
      {badge}
    </button>
  );
}

/** Closes a menu or panel on Escape and on a press outside root, which holds its toggle. */
function useDismiss(open: Signal<boolean>, root: RefObject<HTMLElement | null>) {
  const shown = open.value;
  useEffect(() => {
    if (!shown) {
      return undefined;
    }
    const onPointer = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) {
        open.value = false;
      }
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        open.value = false;
      }
    };
    addEventListener("pointerdown", onPointer);
    addEventListener("keydown", onKey);
    return () => {
      removeEventListener("pointerdown", onPointer);
      removeEventListener("keydown", onKey);
    };
  }, [shown, open, root]);
}

const shareMenuOpen = signal(false);

const shareKinds: ReadonlyArray<{ kind: ShareKind; name: string; detail: string }> = [
  { kind: "text", name: "文字和文档", detail: "字迹清晰，适合代码、表格和幻灯片" },
  { kind: "motion", name: "视频和动画", detail: "画面流畅，适合播放视频和演示操作" },
];

function ShareControl({ current }: { current: Session }) {
  const root = useRef<HTMLDivElement>(null);
  useDismiss(shareMenuOpen, root);
  const joined = current.state.value === "joined";
  const sharing = current.screen.value !== null;
  const other = current.sharer();
  return (
    <div className="split" ref={root}>
      <Control
        disabled={!joined || (!sharing && other !== undefined)}
        hint={other && !sharing ? `${other.name} 正在共享屏幕` : undefined}
        icon={sharing ? "screenStop" : "screen"}
        onClick={() => (sharing ? current.stopScreen() : shareScreen(current))}
        pressed={sharing}
      >
        {sharing ? "停止共享" : "共享屏幕"}
      </Control>
      {!sharing && (
        <button
          aria-expanded={shareMenuOpen.value}
          aria-label="选择共享内容"
          className="split-toggle"
          disabled={!joined || other !== undefined}
          onClick={() => (shareMenuOpen.value = !shareMenuOpen.value)}
          type="button"
        >
          <Icon name="chevronDown" />
        </button>
      )}
      {shareMenuOpen.value && !sharing && (
        <div aria-label="共享内容" className="menu" role="radiogroup">
          {shareKinds.map((k) => (
            <label key={k.kind}>
              <input
                checked={shareKind.value === k.kind}
                name="share-kind"
                onChange={() => {
                  shareKind.value = k.kind;
                  shareMenuOpen.value = false;
                }}
                type="radio"
              />
              <span>
                {k.name}
                <span className="meta">{k.detail}</span>
              </span>
              <Icon name="check" />
            </label>
          ))}
        </div>
      )}
    </div>
  );
}

function DevicesControl({ current }: { current: Session }) {
  const root = useRef<HTMLDivElement>(null);
  useDismiss(devicesOpen, root);
  return (
    <div className="anchor" ref={root}>
      <Control
        icon="settings"
        onClick={() => {
          devicesOpen.value = !devicesOpen.value;
          if (devicesOpen.value) {
            void loadDevices();
          }
        }}
        pressed={devicesOpen.value}
      >
        设备
      </Control>
      {devicesOpen.value && <Devices current={current} />}
    </div>
  );
}

function Meeting({ current }: { current: Session }) {
  useShortcuts(current);
  const title = currentRoom.value?.title ?? "会议";
  useTitle(`${unread.value > 0 ? `(${unread.value}) ` : ""}${title} · Stoa`);
  const peers: Array<Peer> = [...current.peers.value.values()];
  const count = peers.length + 1;
  // Tiles in display order: screen shares first, then me, then everyone else.
  const tiles: Array<{ key: string; node: ComponentChildren }> = [];
  for (const peer of peers) {
    if (peer.screen) {
      tiles.push({
        key: `${peer.id}-screen`,
        node: (
          <Tile
            hand={false}
            label={`${peer.name} 的屏幕`}
            muted={false}
            onPin={() => togglePin(`${peer.id}-screen`)}
            pinned={pinned.value === `${peer.id}-screen`}
            screen
            stream={peer.screen}
          />
        ),
      });
    }
  }
  if (current.screen.value) {
    tiles.push({
      key: "me-screen",
      node: <Tile hand={false} label="我的屏幕" muted screen stream={current.screen.value} />,
    });
  }
  tiles.push({
    key: "me",
    node: (
      <Tile
        cameraOff={!current.camera.value}
        hand={current.hand.value}
        label="我"
        micOff={!current.mic.value}
        mirror
        moderator={current.self.value?.moderator ?? false}
        muted
        stream={current.local.value}
        verified={current.self.value?.verified ?? false}
      />
    ),
  });
  const first = tiles.length;
  const ids = arrange(
    peerOrder.value,
    peers.map((p) => p.id),
  );
  const byId = new Map(peers.map((p) => [p.id, p]));
  for (const id of ids) {
    const peer = byId.get(id);
    if (!peer) {
      continue;
    }
    tiles.push({
      key: peer.id,
      node: (
        <RemoteTile
          current={current}
          onPin={() => togglePin(peer.id)}
          peer={peer}
          pinned={pinned.value === peer.id}
        />
      ),
    });
  }
  // A pinned tile takes the stage; otherwise someone else's screen share does. My own
  // share stays small, since I can already see my screen.
  const stageKey =
    tiles.find((t) => t.key === pinned.value)?.key ??
    tiles.find((t) => t.key.endsWith("-screen") && t.key !== "me-screen")?.key;
  const stage = tiles.find((t) => t.key === stageKey);
  const rest = tiles.filter((t) => t !== stage);
  const pages = Math.max(1, Math.ceil(tiles.length / tilesPerPage));
  const page = Math.min(gridPage.value, pages - 1);
  const onPage = (i: number) => Math.floor(i / tilesPerPage) === page;
  const columns = Math.ceil(Math.sqrt(Math.min(tiles.length, tilesPerPage)));
  const paged = !stage && pages > 1;
  const layoutRef = useRef({ first, ids, page });
  useEffect(() => {
    layoutRef.current = { first, ids, page };
  });
  useEffect(() => {
    if (!paged) {
      return undefined;
    }
    const timer = setInterval(() => {
      const l = layoutRef.current;
      const next = promote(l.ids, l.first, l.page);
      if (next) {
        peerOrder.value = next;
      }
    }, 250);
    return () => clearInterval(timer);
  }, [paged]);
  const joined = current.state.value === "joined";
  const hand = current.hand.value;
  const self = current.self.value;
  const hasMic = current.local.value.getAudioTracks().length > 0;
  const hasCamera = current.local.value.getVideoTracks().length > 0;
  return (
    <main className={chatOpen.value || peopleOpen.value ? "meeting with-chat" : "meeting"}>
      {stage ? (
        <section className="focus">
          <div className="stage" key={stage.key}>
            {stage.node}
          </div>
          <div className="strip">
            {rest.map((t) => (
              <div key={t.key}>{t.node}</div>
            ))}
          </div>
        </section>
      ) : (
        <section className="grid" style={{ "--columns": columns }}>
          {/* Tiles on other pages stay mounted, hidden, so their audio keeps playing;
              being hidden pauses their video. */}
          {tiles.map((t, i) => (
            <div hidden={!onPage(i)} key={t.key}>
              {t.node}
            </div>
          ))}
          {pages > 1 && (
            <nav aria-label="翻页" className="pager">
              <button
                aria-label="上一页"
                disabled={page === 0}
                onClick={() => (gridPage.value = page - 1)}
                type="button"
              >
                <Icon name="chevronLeft" />
              </button>
              <span>
                {page + 1} / {pages}
              </span>
              <button
                aria-label="下一页"
                disabled={page === pages - 1}
                onClick={() => (gridPage.value = page + 1)}
                type="button"
              >
                <Icon name="chevronRight" />
              </button>
            </nav>
          )}
        </section>
      )}
      <MutedTalkNotice current={current} />
      {audioBlocked.value && (
        <div className="muted-talk" role="alert">
          浏览器暂停了声音
          <button onClick={unblockAudio} type="button">
            播放声音
          </button>
        </div>
      )}
      <StatsOverlay current={current} />
      {chatOpen.value && <Chat current={current} />}
      {peopleOpen.value && <People current={current} />}
      <div className="banners">
        {current.error.value && <p role="alert">{current.error.value}</p>}
        {current.state.value === "reconnecting" ? (
          <p role="status">网络中断，正在重新连接……</p>
        ) : (
          current.notice.value && <p role="status">{current.notice.value}</p>
        )}
      </div>
      {toast.value && (
        <p className="toast" role="status">
          <Icon name="check" />
          {toast.value}
        </p>
      )}
      <footer className="bar">
        <div className="bar-info">
          <span className="room-title">{title}</span>
          {current.recording.value && (
            <span className="rec-badge" title="这场会议的音频正在录制">
              <span className="rec-dot" />
              录音中
            </span>
          )}
        </div>
        <div className="bar-main">
          <Control
            disabled={!hasMic}
            icon={current.mic.value ? "mic" : "micOff"}
            off={!current.mic.value}
            onClick={() => current.setMic(!current.mic.value)}
            pressed={hasMic && !current.mic.value}
            shortcut="M"
          >
            {current.mic.value ? "关麦克风" : "开麦克风"}
          </Control>
          <Control
            disabled={!hasCamera}
            icon={current.camera.value ? "camera" : "cameraOff"}
            off={!current.camera.value}
            onClick={() => current.setCamera(!current.camera.value)}
            pressed={hasCamera && !current.camera.value}
            shortcut="V"
          >
            {current.camera.value ? "关摄像头" : "开摄像头"}
          </Control>
          {"getDisplayMedia" in navigator.mediaDevices && <ShareControl current={current} />}
          <Control
            disabled={!joined}
            icon="hand"
            onClick={() => current.setHand(!hand)}
            pressed={hand}
            shortcut="H"
          >
            {hand ? "放下手" : "举手"}
          </Control>
          {self?.moderator && current.sharer() && (
            <Control icon="screenStop" onClick={() => current.stopShare()}>
              停止 {current.sharer()?.name} 的共享
            </Control>
          )}
          <button className="leave" onClick={leave} type="button">
            <Icon name="leave" />
            <span className="visually-hidden">离开</span>
          </button>
        </div>
        <div className="bar-side">
          <Control
            badge={
              peers.some((peer) => peer.hand) && (
                <span aria-label="有人举手" className="unread hand-badge" role="img">
                  <Icon name="hand" />
                </span>
              )
            }
            hint="参会者"
            icon="people"
            onClick={togglePeople}
            pressed={peopleOpen.value}
            shortcut="P"
          >
            {count} 人
          </Control>
          <Control
            badge={
              unread.value > 0 && (
                <span aria-label={`${unread.value} 条未读`} className="unread">
                  {unread.value > 99 ? "99+" : unread.value}
                </span>
              )
            }
            icon="chat"
            onClick={toggleChat}
            pressed={chatOpen.value}
            shortcut="C"
          >
            聊天
          </Control>
          <DevicesControl current={current} />
          <Control icon="link" onClick={copyLink}>
            复制链接
          </Control>
          {self?.moderator && (
            <button
              className="end"
              disabled={!joined}
              onClick={() =>
                ask({
                  title: "为所有人结束会议？",
                  detail: "所有参会者都会立即离开。",
                  action: "结束会议",
                  run: () => current.end(),
                })
              }
              type="button"
            >
              结束会议
            </button>
          )}
        </div>
      </footer>
    </main>
  );
}

function Page() {
  const current = session.value;
  if (current) {
    return <Meeting current={current} />;
  }
  return roomFromPath() ? <RoomLobby /> : <Home />;
}

function App() {
  return (
    <>
      <Page />
      <ConfirmDialog />
    </>
  );
}

const root = document.getElementById("app");
if (root) {
  render(<App />, root);
  await load();
}
