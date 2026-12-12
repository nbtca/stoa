import { signal } from "@preact/signals";

import type { Layer } from "./layers.ts";

export type Peer = {
  id: string;
  name: string;
  hand: boolean;
  stream: MediaStream | null;
};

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

type ServerMessage =
  | {
      type: "joined";
      id: string;
      room: string;
      peers?: Array<{ id: string; name: string; hand?: boolean }>;
    }
  | { type: "peer-joined"; id: string; name: string }
  | { type: "peer-left"; id: string }
  | { type: "offer"; target: "sub"; sdp: string }
  | { type: "answer"; target: "pub"; sdp: string }
  | { type: "chat"; id: string; name: string; text: string }
  | { type: "hand"; id: string; hand: boolean }
  | { type: "error"; error: string };

export type SessionState = "connecting" | "joined" | "closed";

/** One meeting connection: a WebSocket for signalling, plus a publish and a subscribe peer connection. */
export class Session {
  readonly state = signal<SessionState>("connecting");
  readonly error = signal<string | null>(null);
  readonly peers = signal<ReadonlyMap<string, Peer>>(new Map());
  readonly chat = signal<ReadonlyArray<ChatMessage>>([]);
  readonly hand = signal(false);

  #id = "";
  #chatSeq = 0;

  #ws: WebSocket;
  #pub = new RTCPeerConnection();
  #sub = new RTCPeerConnection();

  constructor(room: string, name: string, local: MediaStream) {
    for (const track of local.getTracks()) {
      const init: RTCRtpTransceiverInit = { direction: "sendonly", streams: [local] };
      if (track.kind === "video" && simulcast) {
        init.sendEncodings = cameraEncodings;
      }
      this.#pub.addTransceiver(track, init);
    }
    this.#sub.ontrack = ({ streams }) => {
      const stream = streams[0];
      if (stream) {
        this.#updatePeer(stream.id, (peer) => ({ ...peer, stream }));
      }
    };
    for (const pc of [this.#pub, this.#sub]) {
      pc.onconnectionstatechange = () => {
        if (pc.connectionState === "failed") {
          this.#fail("媒体连接中断");
        }
      };
    }

    const url = new URL("/ws", location.href);
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    this.#ws = new WebSocket(url);
    this.#ws.onopen = () => this.#send({ type: "join", room, name });
    this.#ws.onmessage = (event) => {
      this.#handle(JSON.parse(String(event.data)) as ServerMessage).catch((error: unknown) =>
        this.#fail(String(error)),
      );
    };
    this.#ws.onclose = ({ reason }) => {
      if (this.state.value !== "closed") {
        this.#fail(reason ? `服务器结束了会话：${reason}` : "与服务器的连接已断开");
      }
    };
  }

  close() {
    this.state.value = "closed";
    this.#ws.close();
    this.#pub.close();
    this.#sub.close();
  }

  #fail(message: string) {
    this.error.value = message;
    this.close();
  }

  /** Asks the server for one simulcast layer of a peer's camera video. */
  setLayer(peer: Peer, layer: Layer) {
    const track = peer.stream?.getVideoTracks()[0];
    if (track && this.#ws.readyState === WebSocket.OPEN) {
      this.#send({ type: "layer", id: peer.id, track: track.id, layer });
    }
  }

  sendChat(text: string) {
    this.#send({ type: "chat", text });
  }

  setHand(raised: boolean) {
    this.#send({ type: "hand", hand: raised });
  }

  #send(message: Record<string, string | number | boolean>) {
    this.#ws.send(JSON.stringify(message));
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
        for (const { id, name, hand } of message.peers ?? []) {
          peers.set(id, { id, name, hand: hand ?? false, stream: null });
        }
        this.#id = message.id;
        this.peers.value = peers;
        this.state.value = "joined";
        const offer = await this.#pub.createOffer();
        await this.#pub.setLocalDescription(offer);
        this.#send({ type: "offer", target: "pub", sdp: offer.sdp ?? "" });
        break;
      }
      case "peer-joined":
        this.peers.value = new Map(this.peers.value).set(message.id, {
          id: message.id,
          name: message.name,
          hand: false,
          stream: null,
        });
        break;
      case "peer-left": {
        const peers = new Map(this.peers.value);
        peers.delete(message.id);
        this.peers.value = peers;
        break;
      }
      case "answer":
        await this.#pub.setRemoteDescription({ type: "answer", sdp: message.sdp });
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
