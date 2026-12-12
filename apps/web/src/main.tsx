import { signal } from "@preact/signals";
import { render } from "preact";
import { useCallback, useEffect, useRef } from "preact/hooks";
import { type Layer, watchLayer } from "./layers.ts";
import { type Peer, Session } from "./session.ts";
import "./style.css";

const session = signal<Session | null>(null);
const localStream = signal<MediaStream | null>(null);
const joinError = signal<string | null>(null);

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
  label,
  muted,
  onLayer,
  stream,
}: {
  label: string;
  muted: boolean;
  onLayer?: ((layer: Layer) => void) | undefined;
  stream: MediaStream | null;
}) {
  return (
    <figure className="tile">
      <Video muted={muted} onLayer={onLayer} stream={stream} />
      <figcaption>{label}</figcaption>
    </figure>
  );
}

function RemoteTile({ current, peer }: { current: Session; peer: Peer }) {
  const onLayer = useCallback((layer: Layer) => current.setLayer(peer, layer), [current, peer]);
  return <Tile label={peer.name} muted={false} onLayer={onLayer} stream={peer.stream} />;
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

function Meeting({ current }: { current: Session }) {
  const peers: Array<Peer> = [...current.peers.value.values()];
  const count = peers.length + 1;
  const columns = Math.ceil(Math.sqrt(count));
  return (
    <main className="meeting">
      <section className="grid" style={{ "--columns": columns }}>
        <Tile label="我" muted stream={localStream.value} />
        {peers.map((peer) => (
          <RemoteTile current={current} key={peer.id} peer={peer} />
        ))}
      </section>
      <footer className="bar">
        {current.error.value && <p role="alert">{current.error.value}</p>}
        <span>{count} 人</span>
        <button onClick={leave} type="button">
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
