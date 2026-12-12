import { signal } from "@preact/signals";
import { render } from "preact";
import { useCallback, useEffect, useRef } from "preact/hooks";
import { type Layer, watchLayer } from "./layers.ts";
import { type ChatMessage, type Peer, Session } from "./session.ts";
import "./style.css";

const session = signal<Session | null>(null);
const localStream = signal<MediaStream | null>(null);
const joinError = signal<string | null>(null);
const chatOpen = signal(false);

function roomFromPath(): string {
  const match = /^\/r\/([a-z0-9][a-z0-9-]{0,62})$/.exec(location.pathname);
  return match?.[1] ?? "";
}

async function join(room: string, name: string) {
  joinError.value = null;
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true, video: true });
    localStream.value = stream;
    history.replaceState(null, "", `/r/${room}`);
    session.value = new Session(room, name, stream);
  } catch {
    joinError.value = "无法打开摄像头或麦克风，请在浏览器设置里允许访问后重试";
  }
}

function leave() {
  session.value?.close();
  for (const track of localStream.value?.getTracks() ?? []) {
    track.stop();
  }
  session.value = null;
  localStream.value = null;
  chatOpen.value = false;
}

function Video({
  muted,
  onLayer,
  stream,
}: {
  muted: boolean;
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
  return <video autoPlay muted={muted} playsInline ref={ref} />;
}

function Tile({
  hand,
  label,
  muted,
  onLayer,
  screen = false,
  stream,
}: {
  hand: boolean;
  label: string;
  muted: boolean;
  onLayer?: ((layer: Layer) => void) | undefined;
  screen?: boolean;
  stream: MediaStream | null;
}) {
  return (
    <figure className={screen ? "tile screen" : "tile"}>
      <Video muted={muted} onLayer={onLayer} stream={stream} />
      <figcaption>
        {hand && (
          <span aria-label="举手" className="hand" role="img">
            ✋
          </span>
        )}
        {label}
      </figcaption>
    </figure>
  );
}

function RemoteTile({ current, peer }: { current: Session; peer: Peer }) {
  const onLayer = useCallback((layer: Layer) => current.setLayer(peer, layer), [current, peer]);
  return (
    <Tile hand={peer.hand} label={peer.name} muted={false} onLayer={onLayer} stream={peer.stream} />
  );
}

function onSubmit(event: SubmitEvent) {
  event.preventDefault();
  const data = new FormData(event.currentTarget as HTMLFormElement);
  void join(String(data.get("room")), String(data.get("name")).trim());
}

function Lobby() {
  return (
    <main className="lobby">
      <h1>Stoa</h1>
      <form onSubmit={onSubmit}>
        <label>
          房间
          <input
            autoComplete="off"
            defaultValue={roomFromPath()}
            name="room"
            pattern="[a-z0-9][a-z0-9\-]{0,62}"
            required
            title="小写字母、数字或连字符"
          />
        </label>
        <label>
          你的名字
          <input maxLength={64} name="name" required />
        </label>
        <button type="submit">加入</button>
        {joinError.value && <p role="alert">{joinError.value}</p>}
      </form>
    </main>
  );
}

function ChatEntry({ message }: { message: ChatMessage }) {
  return (
    <li className={message.mine ? "mine" : undefined}>
      <span className="from">{message.mine ? "我" : message.name}</span>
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
    <aside aria-label="聊天" className="chat">
      <ol ref={list}>
        {messages.map((message) => (
          <ChatEntry key={message.seq} message={message} />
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
      </form>
    </aside>
  );
}

function shareScreen(current: Session) {
  current.shareScreen().catch((error: unknown) => {
    // NotAllowedError means the user closed the picker, which needs no message.
    if (!(error instanceof DOMException && error.name === "NotAllowedError")) {
      current.error.value = "无法共享屏幕";
    }
  });
}

function Meeting({ current }: { current: Session }) {
  const peers: Array<Peer> = [...current.peers.value.values()];
  const count = peers.length + 1;
  const screens = peers.filter((peer) => peer.screen);
  const columns = Math.ceil(Math.sqrt(count + screens.length + (current.screen.value ? 1 : 0)));
  const joined = current.state.value === "joined";
  const hand = current.hand.value;
  return (
    <main className={chatOpen.value ? "meeting with-chat" : "meeting"}>
      <section className="grid" style={{ "--columns": columns }}>
        {screens.map((peer) => (
          <Tile
            hand={false}
            key={`${peer.id}-screen`}
            label={`${peer.name} 的屏幕`}
            muted={false}
            screen
            stream={peer.screen}
          />
        ))}
        {current.screen.value && (
          <Tile hand={false} label="我的屏幕" muted screen stream={current.screen.value} />
        )}
        <Tile hand={hand} label="我" muted stream={localStream.value} />
        {peers.map((peer) => (
          <RemoteTile current={current} key={peer.id} peer={peer} />
        ))}
      </section>
      {chatOpen.value && <Chat current={current} />}
      <footer className="bar">
        {current.error.value && <p role="alert">{current.error.value}</p>}
        <span>{count} 人</span>
        <button
          aria-pressed={hand}
          className="secondary"
          disabled={!joined}
          onClick={() => current.setHand(!hand)}
          type="button"
        >
          {hand ? "放下手" : "举手"}
        </button>
        {"getDisplayMedia" in navigator.mediaDevices && (
          <button
            aria-pressed={current.screen.value !== null}
            className="secondary"
            disabled={!joined}
            onClick={() => (current.screen.value ? current.stopScreen() : shareScreen(current))}
            type="button"
          >
            {current.screen.value ? "停止共享" : "共享屏幕"}
          </button>
        )}
        <button
          aria-pressed={chatOpen.value}
          className="secondary"
          onClick={() => {
            chatOpen.value = !chatOpen.value;
          }}
          type="button"
        >
          聊天
        </button>
        <button className="leave" onClick={leave} type="button">
          离开
        </button>
      </footer>
    </main>
  );
}

function App() {
  const current = session.value;
  return current ? <Meeting current={current} /> : <Lobby />;
}

const root = document.getElementById("app");
if (root) {
  render(<App />, root);
}
