import "./tile.css";
import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { type Layer, watchLayer } from "../media/layers.ts";
import { useSpeaking } from "../media/speaking.ts";
import { chooseSpeaker, speaker } from "../stores/devices.ts";
import { setAudioBlocked } from "../stores/meeting.ts";
import { signInMethod } from "../stores/room.ts";
import { Avatar } from "../ui/avatar.tsx";
import { Icon } from "../ui/icon.tsx";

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
            setAudioBlocked(true);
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

export function Tile({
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
          <span className="badge" title={`已通过 ${signInMethod.value}`}>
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
