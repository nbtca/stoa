import { type Signal, signal } from "@preact/signals";
import { withOpusParams } from "./sdp.ts";
import {
  type Counter,
  type ReceiveSample,
  receiveSamples,
  type SendSample,
  sendSample,
} from "./stats.ts";

import type { Layer } from "./layers.ts";

export type PeerInfo = {
  id: string;
  name: string;
  hand?: boolean;
  /** Signed in through this server's identity provider. */
  verified?: boolean;
  moderator?: boolean;
  micOff?: boolean;
  cameraOff?: boolean;
};

export type Peer = {
  id: string;
  name: string;
  hand: boolean;
  verified: boolean;
  moderator: boolean;
  micOff: boolean;
  cameraOff: boolean;
  stream: MediaStream | null;
  screen: MediaStream | null;
};

// The server sends a participant's screen tracks in a stream named after the participant with this suffix.
const screenSuffix = "-screen";

type Source = "camera" | "microphone" | "screen" | "screen-audio";

export type ChatMessage = {
  /** Increases with each message, for use as a list key. */
  seq: number;
  from: string;
  name: string;
  text: string;
  mine: boolean;
};

// Keeps memory bounded in long meetings.
const maxChatMessages = 500;

// Firefox needs a different simulcast setup (no rid without simulcast, no encoding.active),
// so it publishes a single encoding for now.
const simulcast = !/firefox/i.test(navigator.userAgent);

// Ordered low to high; the server maps rid "l" to layer 0 and "h" to layer 1.
const cameraEncodings: Array<RTCRtpEncodingParameters> = [
  { rid: "l", scaleResolutionDownBy: 4, maxBitrate: 150_000 },
  { rid: "h", maxBitrate: 1_200_000 },
];

// How often the stats of the shared screen are read.
const statsEvery = 5000;

/** What a shared screen shows, which decides what to give up when the network is short. */
export type ShareKind = "text" | "motion";

// The server lets one person share at a time, so a room has one screen stream and every
// viewer gets a copy of it. This caps the copy. The "detail" content hint makes Chrome keep
// the resolution and drop frames first, which suits text and documents, and 15 frames a
// second is enough for them. The "motion" hint keeps the frame rate and lowers the
// resolution instead, which suits video and animation.
const screenEncodings: Record<ShareKind, RTCRtpEncodingParameters> = {
  text: { maxBitrate: 3_000_000, maxFramerate: 15 },
  motion: { maxBitrate: 3_000_000, maxFramerate: 30 },
};
const screenHints = { text: "detail", motion: "motion" } as const;

type ServerMessage =
  | {
      type: "joined";
      id: string;
      room: string;
      self: PeerInfo;
      peers?: Array<PeerInfo>;
      recording?: boolean;
      resume: string;
    }
  | { type: "peer-joined"; id: string; name: string; peer: PeerInfo }
  | { type: "mute"; id: string; name: string }
  | { type: "share-denied"; name: string }
  | { type: "stop-share"; id: string; name: string }
  | { type: "peer-left"; id: string }
  | { type: "offer"; target: "sub"; sdp: string }
  | { type: "answer"; target: "pub"; sdp: string }
  | { type: "chat"; id: string; name: string; text: string }
  | { type: "hand"; id: string; hand: boolean }
  | { type: "state"; id: string; micOff: boolean; cameraOff: boolean }
  | { type: "layers"; track: string; layers: Array<boolean> }
  | { type: "error"; error: string };

type LayerRequest = {
  layer: Layer;
  priority: "pinned" | "speaker" | undefined;
};

type ClientMessage =
  | {
      type: "join";
      room: string;
      name: string;
      resume: string;
      micOff: boolean;
      cameraOff: boolean;
    }
  | { type: "state"; micOff: boolean; cameraOff: boolean }
  | { type: "offer"; target: "pub"; sdp: string; sources: Record<string, Source> }
  | { type: "answer"; target: "sub"; sdp: string }
  | ({ type: "layer"; id: string; track: string } & LayerRequest)
  | { type: "chat"; text: string }
  | { type: "hand"; hand: boolean }
  | { type: "mute"; id: string }
  | { type: "remove"; id: string }
  | { type: "stop-share" }
  | { type: "end" };

// The server ends a session with these reasons; anything else is shown as it is.
const closeReasons = new Map([
  ["removed by the moderator", "主持人已将你移出会议"],
  ["the moderator ended the meeting", "主持人结束了会议"],
  ["this room does not exist", "这个会议室不存在"],
]);

function peer(info: PeerInfo): Peer {
  return {
    id: info.id,
    name: info.name,
    hand: info.hand ?? false,
    verified: info.verified ?? false,
    moderator: info.moderator ?? false,
    micOff: info.micOff ?? false,
    cameraOff: info.cameraOff ?? false,
    stream: null,
    screen: null,
  };
}

export type SessionState = "connecting" | "joined" | "reconnecting" | "closed";

// How long a session keeps trying to rejoin after its connection drops.
const reconnectFor = 60_000;

/** One meeting connection: a WebSocket for signalling, plus a publish and a subscribe peer connection. */
export class Session {
  readonly state = signal<SessionState>("connecting");
  readonly error = signal<string | null>(null);
  readonly peers = signal<ReadonlyMap<string, Peer>>(new Map());
  readonly chat = signal<ReadonlyArray<ChatMessage>>([]);
  readonly hand = signal(false);
  readonly screen = signal<MediaStream | null>(null);
  readonly self = signal<PeerInfo | null>(null);
  /** The server records this meeting's audio. */
  readonly recording = signal(false);
  readonly mic: Signal<boolean>;
  readonly camera: Signal<boolean>;
  /** A one-off message for the person, such as being muted by the moderator. */
  readonly notice = signal<string | null>(null);
  /** The camera and microphone being sent, replaced with a new stream when a device changes. */
  readonly local: Signal<MediaStream>;
  /** The encoder and uplink numbers of my shared screen, or null when I am not sharing. */
  readonly sendStats = signal<SendSample | null>(null);
  /** The numbers of every video stream I receive while someone shares a screen. */
  readonly receiveStats = signal<ReadonlyArray<ReceiveSample>>([]);

  #local: MediaStream;

  #id = "";
  #chatSeq = 0;

  #room: string;
  #name: string;
  #ws!: WebSocket;
  #pub!: RTCPeerConnection;
  #sub!: RTCPeerConnection;
  // Presented when rejoining after a lost connection, so the server drops the old session.
  #resume = "";
  // Events from connections replaced by a reconnect carry an older generation and are ignored.
  #generation = 0;
  #retries = 0;
  #retryTimer: ReturnType<typeof setTimeout> | undefined;
  #lostAt = 0;
  #sources = new Map<string, Source>();
  // The layer each peer's camera tile needs, kept until the peer's video track exists.
  #layers = new Map<string, LayerRequest>();
  #screenSenders: Array<RTCRtpSender> = [];
  // What the current share shows; a reconnect publishes the screen again the same way.
  #shareKind: ShareKind = "text";
  // Senders by the track ID the server knows them by: the track's ID when this connection
  // was made. Switching a device replaces the track but keeps that ID on the server.
  #senders = new Map<string, RTCRtpSender>();
  // One publisher offer is outstanding at a time; changes made meanwhile trigger one more.
  #offering = false;
  #reoffer = false;
  // Totals from the last stats reading, to turn byte counts into rates.
  #counters = new Map<string, Counter>();
  #statsTimer: ReturnType<typeof setInterval> | undefined;

  constructor(room: string, name: string, local: MediaStream) {
    this.#local = local;
    this.local = signal(local);
    this.#room = room;
    this.#name = name;
    this.mic = signal(local.getAudioTracks().length > 0);
    this.camera = signal(local.getVideoTracks().length > 0);
    for (const track of local.getTracks()) {
      this.#sources.set(track.id, track.kind === "video" ? "camera" : "microphone");
    }
    this.#connect();
    this.#statsTimer = setInterval(() => void this.#readStats(), statsEvery);
  }

  #connect() {
    const generation = ++this.#generation;
    const current = () => generation === this.#generation;
    this.#offering = false;
    this.#reoffer = false;
    this.#pub = new RTCPeerConnection();
    this.#sub = new RTCPeerConnection();
    this.#senders.clear();
    for (const track of this.#local.getTracks()) {
      const init: RTCRtpTransceiverInit = { direction: "sendonly", streams: [this.#local] };
      if (track.kind === "video" && simulcast) {
        init.sendEncodings = cameraEncodings;
      }
      this.#senders.set(track.id, this.#pub.addTransceiver(track, init).sender);
    }
    this.#screenSenders = [];
    const screen = this.screen.value;
    if (screen) {
      for (const track of screen.getTracks()) {
        this.#addScreenTrack(track, screen);
      }
    }
    this.#sub.ontrack = ({ streams }) => {
      const stream = streams[0];
      if (!stream || !current()) {
        return;
      }
      if (!stream.id.endsWith(screenSuffix)) {
        this.#updatePeer(stream.id, (peer) => ({ ...peer, stream }));
        this.#sendLayer(stream.id);
        return;
      }
      const id = stream.id.slice(0, -screenSuffix.length);
      stream.onremovetrack = () => {
        if (stream.getTracks().length === 0) {
          this.#updatePeer(id, (peer) =>
            peer.screen === stream ? { ...peer, screen: null } : peer,
          );
        }
      };
      this.#updatePeer(id, (peer) => ({ ...peer, screen: stream }));
    };
    for (const pc of [this.#pub, this.#sub]) {
      pc.onconnectionstatechange = () => {
        if (pc.connectionState === "failed" && current()) {
          this.#lost();
        }
      };
    }

    const url = new URL("/ws", location.href);
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    this.#ws = new WebSocket(url);
    this.#ws.onopen = () =>
      this.#send({
        type: "join",
        room: this.#room,
        name: this.#name,
        resume: this.#resume,
        micOff: !this.mic.value,
        cameraOff: !this.camera.value,
      });
    this.#ws.onmessage = (event) => {
      if (!current()) {
        return;
      }
      this.#handle(JSON.parse(String(event.data)) as ServerMessage).catch((error: unknown) =>
        this.#fail(String(error)),
      );
    };
    this.#ws.onclose = ({ reason }) => {
      if (!current() || this.state.value === "closed") {
        return;
      }
      const known = closeReasons.get(reason);
      if (known) {
        this.#fail(known);
      } else if (reason) {
        this.#fail(`服务器结束了会话：${reason}`);
      } else {
        this.#lost();
      }
    };
  }

  #disconnect() {
    this.#generation++;
    this.#ws.close();
    this.#pub.close();
    this.#sub.close();
  }

  // The connection dropped without the server ending the session, as when the network
  // changes. Rejoin with the resume secret, waiting longer after each failed attempt.
  #lost() {
    if (this.state.value === "closed") {
      return;
    }
    if (this.state.value !== "reconnecting") {
      this.#lostAt = Date.now();
      this.#retries = 0;
    }
    this.#disconnect();
    if (Date.now() - this.#lostAt > reconnectFor) {
      this.#fail("与服务器的连接已断开");
      return;
    }
    this.state.value = "reconnecting";
    const delay = Math.min(500 * 2 ** this.#retries++, 8000);
    this.#retryTimer = setTimeout(() => this.#connect(), delay);
  }

  close() {
    this.state.value = "closed";
    clearTimeout(this.#retryTimer);
    clearInterval(this.#statsTimer);
    for (const track of this.screen.value?.getTracks() ?? []) {
      track.stop();
    }
    this.screen.value = null;
    this.#disconnect();
  }

  // Reads how the shared screen is doing: the encoder and uplink numbers from whoever shares,
  // and the numbers of the received video from everyone else. Read-only, for finding where
  // the picture gets squeezed.
  async #readStats() {
    if (this.state.value !== "joined") {
      return;
    }
    const generation = this.#generation;
    try {
      const sender = this.#screenSenders.find((s) => s.track?.kind === "video");
      if (sender) {
        const sample = sendSample(await sender.getStats(), this.#counters);
        if (generation === this.#generation) {
          this.sendStats.value = sample ?? null;
        }
      } else {
        this.sendStats.value = null;
      }
      if ([...this.peers.value.values()].some((peer) => peer.screen)) {
        const samples = receiveSamples(await this.#sub.getStats(), this.#counters);
        if (generation === this.#generation) {
          this.receiveStats.value = samples;
        }
      } else {
        this.receiveStats.value = [];
      }
    } catch {
      // The connection closed while reading; the next interval reads the new one.
    }
  }

  #fail(message: string) {
    this.error.value = message;
    this.close();
  }

  /** Asks the server for one simulcast layer of a peer's camera video. */
  setLayer(id: string, request: LayerRequest) {
    this.#layers.set(id, request);
    this.#sendLayer(id);
  }

  #sendLayer(id: string) {
    const request = this.#layers.get(id);
    const track = this.peers.value.get(id)?.stream?.getVideoTracks()[0];
    if (request && track && this.#ws.readyState === WebSocket.OPEN) {
      this.#send({ type: "layer", id, track: track.id, ...request });
    }
  }

  /** Someone else who is sharing a screen. The server allows one at a time. */
  sharer(): Peer | undefined {
    for (const peer of this.peers.value.values()) {
      if (peer.screen) {
        return peer;
      }
    }
    return undefined;
  }

  /** Asks whoever is sharing a screen to stop. Only the moderator may. */
  stopShare() {
    this.#send({ type: "stop-share" });
  }

  /** Asks the browser for a screen, window, or tab and publishes it. Rejects if the user cancels. */
  async shareScreen(kind: ShareKind = "text") {
    if (this.screen.value) {
      return;
    }
    const other = this.sharer();
    if (other) {
      this.notice.value = `${other.name} 正在共享屏幕`;
      return;
    }
    const stream = await navigator.mediaDevices.getDisplayMedia({ audio: true, video: true });
    if (this.state.value !== "joined") {
      for (const track of stream.getTracks()) {
        track.stop();
      }
      return;
    }
    this.#shareKind = kind;
    this.screen.value = stream;
    for (const track of stream.getTracks()) {
      if (track.kind === "video") {
        track.contentHint = screenHints[kind];
      }
      this.#sources.set(track.id, track.kind === "video" ? "screen" : "screen-audio");
      this.#addScreenTrack(track, stream);
      // The browser's own "stop sharing" control ends the track.
      track.addEventListener("ended", () => this.stopScreen(), { once: true });
    }
    this.#offer();
  }

  #addScreenTrack(track: MediaStreamTrack, stream: MediaStream) {
    const init: RTCRtpTransceiverInit = { direction: "sendonly", streams: [stream] };
    if (track.kind === "video") {
      init.sendEncodings = [screenEncodings[this.#shareKind]];
    }
    const { sender } = this.#pub.addTransceiver(track, init);
    this.#screenSenders.push(sender);
  }

  stopScreen() {
    const stream = this.screen.value;
    if (!stream) {
      return;
    }
    this.screen.value = null;
    if (this.#pub.signalingState !== "closed") {
      for (const sender of this.#screenSenders) {
        this.#pub.removeTrack(sender);
      }
    }
    this.#screenSenders = [];
    for (const track of stream.getTracks()) {
      track.stop();
      this.#sources.delete(track.id);
    }
    this.#offer();
  }

  // The mids of the screen sound, which gets a higher bit rate than the microphone.
  #screenAudioMids(): Set<string> {
    const mids = new Set<string>();
    for (const transceiver of this.#pub.getTransceivers()) {
      if (
        transceiver.mid !== null &&
        transceiver.receiver.track.kind === "audio" &&
        this.#screenSenders.includes(transceiver.sender)
      ) {
        mids.add(transceiver.mid);
      }
    }
    return mids;
  }

  #offer() {
    // A reconnect publishes whatever is shared at that point.
    if (this.state.value !== "joined") {
      return;
    }
    if (this.#offering) {
      this.#reoffer = true;
      return;
    }
    this.#offering = true;
    this.#sendOffer().catch((error: unknown) => this.#fail(String(error)));
  }

  async #sendOffer() {
    const offer = await this.#pub.createOffer();
    await this.#pub.setLocalDescription(offer);
    this.#send({
      type: "offer",
      target: "pub",
      sdp: offer.sdp ?? "",
      sources: Object.fromEntries(this.#sources),
    });
  }

  /**
   * Switches the microphone or camera to another device without renegotiating, keeping it
   * on or off as it was. Rejects if the device cannot be opened, leaving the old one in use.
   */
  async useDevice(kind: "audio" | "video", deviceId: string) {
    const old =
      kind === "audio" ? this.#local.getAudioTracks()[0] : this.#local.getVideoTracks()[0];
    if (!old || old.getSettings().deviceId === deviceId) {
      return;
    }
    const stream = await navigator.mediaDevices.getUserMedia({
      [kind]: { deviceId: { exact: deviceId } },
    });
    const track = kind === "audio" ? stream.getAudioTracks()[0] : stream.getVideoTracks()[0];
    if (!track) {
      return;
    }
    track.enabled = old.enabled;
    const sender = this.#pub.getSenders().find((s) => s.track === old);
    await sender?.replaceTrack(track);
    this.#local.removeTrack(old);
    this.#local.addTrack(track);
    old.stop();
    // A new stream object, so the local video element picks up the new track.
    this.local.value = new MediaStream(this.#local.getTracks());
    // The offer names the sender's first track, which the server already knows; the map
    // needs the new ID only for a reconnect, and must not grow past the server's limit.
    const source = this.#sources.get(old.id);
    this.#sources.delete(old.id);
    if (source) {
      this.#sources.set(track.id, source);
    }
  }

  setMic(on: boolean) {
    for (const track of this.#local.getAudioTracks()) {
      track.enabled = on;
    }
    this.mic.value = on;
    if (on) {
      this.notice.value = null;
    }
    this.#sendState();
  }

  setCamera(on: boolean) {
    for (const track of this.#local.getVideoTracks()) {
      track.enabled = on;
    }
    this.camera.value = on;
    this.#sendState();
  }

  // Turns off simulcast encodings nobody receives, so the browser stops encoding and
  // uploading them. Chrome starts a reactivated encoding with a keyframe.
  async #setActiveLayers(trackId: string, layers: Array<boolean>) {
    const sender = this.#senders.get(trackId);
    if (!sender || !simulcast) {
      return;
    }
    const params = sender.getParameters();
    if (params.encodings.length !== layers.length) {
      return;
    }
    let changed = false;
    params.encodings.forEach((encoding, i) => {
      const active = layers[i] ?? true;
      if (encoding.active !== active) {
        encoding.active = active;
        changed = true;
      }
    });
    if (changed) {
      await sender.setParameters(params).catch(() => undefined);
    }
  }

  #sendState() {
    if (this.state.value === "joined") {
      this.#send({ type: "state", micOff: !this.mic.value, cameraOff: !this.camera.value });
    }
  }

  /** Moderator only: asks a participant to turn off their microphone. */
  mute(id: string) {
    this.#send({ type: "mute", id });
  }

  /** Moderator only: removes a participant from the meeting. */
  remove(id: string) {
    this.#send({ type: "remove", id });
  }

  /** Moderator only: ends the meeting for everyone. */
  end() {
    this.#send({ type: "end" });
  }

  sendChat(text: string) {
    this.#send({ type: "chat", text });
  }

  setHand(raised: boolean) {
    this.#send({ type: "hand", hand: raised });
  }

  // Messages sent while reconnecting are dropped; the controls that send them are disabled then.
  #send(message: ClientMessage) {
    if (this.#ws.readyState === WebSocket.OPEN) {
      this.#ws.send(JSON.stringify(message));
    }
  }

  #updatePeer(id: string, change: (peer: Peer) => Peer) {
    const peer = this.peers.value.get(id);
    if (peer) {
      this.peers.value = new Map(this.peers.value).set(id, change(peer));
    }
  }

  async #handle(message: ServerMessage) {
    switch (message.type) {
      case "joined": {
        const peers = new Map<string, Peer>();
        for (const info of message.peers ?? []) {
          peers.set(info.id, peer(info));
        }
        this.#id = message.id;
        this.#resume = message.resume;
        this.#retries = 0;
        this.self.value = message.self;
        this.recording.value = message.recording ?? false;
        this.peers.value = peers;
        this.state.value = "joined";
        if (this.#sources.size > 0) {
          this.#offer();
        }
        // A rejoin starts a new session, so the hand goes back up there.
        if (this.hand.value) {
          this.setHand(true);
        }
        break;
      }
      case "peer-joined":
        this.peers.value = new Map(this.peers.value).set(message.id, peer(message.peer));
        break;
      case "peer-left": {
        this.#layers.delete(message.id);
        const peers = new Map(this.peers.value);
        peers.delete(message.id);
        this.peers.value = peers;
        break;
      }
      case "answer":
        await this.#pub.setRemoteDescription({
          type: "answer",
          sdp: withOpusParams(message.sdp, this.#screenAudioMids()),
        });
        this.#offering = false;
        if (this.#reoffer) {
          this.#reoffer = false;
          this.#offer();
        }
        break;
      case "offer": {
        await this.#sub.setRemoteDescription({ type: "offer", sdp: message.sdp });
        const answer = await this.#sub.createAnswer();
        await this.#sub.setLocalDescription(answer);
        this.#send({ type: "answer", target: "sub", sdp: answer.sdp ?? "" });
        break;
      }
      case "chat": {
        const entry: ChatMessage = {
          seq: this.#chatSeq++,
          from: message.id,
          name: message.name,
          text: message.text,
          mine: message.id === this.#id,
        };
        this.chat.value = [...this.chat.value.slice(1 - maxChatMessages), entry];
        break;
      }
      case "mute":
        if (this.mic.value) {
          this.setMic(false);
          this.notice.value = `${message.name} 关闭了你的麦克风`;
        }
        break;
      case "share-denied":
        // The server did not take the offer: undo it and drop the screen.
        this.#offering = false;
        this.#reoffer = false;
        await this.#pub.setLocalDescription({ type: "rollback" });
        this.stopScreen();
        this.notice.value = `${message.name} 正在共享屏幕`;
        break;
      case "stop-share":
        if (this.screen.value) {
          this.stopScreen();
          this.notice.value = `${message.name} 停止了你的屏幕共享`;
        }
        break;
      case "layers":
        void this.#setActiveLayers(message.track, message.layers);
        break;
      case "state":
        this.#updatePeer(message.id, (peer) => ({
          ...peer,
          micOff: message.micOff,
          cameraOff: message.cameraOff,
        }));
        break;
      case "hand":
        if (message.id === this.#id) {
          this.hand.value = message.hand;
        } else {
          this.#updatePeer(message.id, (peer) => ({ ...peer, hand: message.hand }));
        }
        break;
      case "error":
        this.error.value = message.error;
        break;
    }
  }
}
