import { useCallback, useEffect, useState } from "preact/hooks";
import type { Layer } from "../media/layers.ts";
import type { Peer, Session } from "../media/session.ts";
import { ask } from "../stores/confirm.ts";
import { promoteMs, setTalked } from "../stores/grid.ts";
import { Tile } from "../views/tile.tsx";

export function askRemove(current: Session, peer: Peer) {
  ask({
    title: `将 ${peer.name} 移出会议？`,
    detail: "对方会立即离开，之后仍可以用会议链接重新加入。",
    action: "移出",
    run: () => current.remove(peer.id),
  });
}

export function RemoteTile({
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
  const [layer, setLayer] = useState<Layer>();
  const [speaker, setSpeaker] = useState(false);
  const onTalk = useCallback(
    (ms: number) => {
      setTalked(peer.id, ms);
      setSpeaker(ms >= promoteMs);
    },
    [peer.id],
  );
  const priority = layer === -1 ? undefined : isPinned ? "pinned" : speaker ? "speaker" : undefined;
  useEffect(() => {
    if (layer !== undefined) {
      current.setLayer(peer.id, { layer, priority });
    }
  }, [current, peer.id, layer, priority]);
  const moderating = current.self.value?.moderator === true;
  return (
    <Tile
      cameraOff={peer.cameraOff}
      hand={peer.hand}
      label={peer.name}
      micOff={peer.micOff}
      moderator={peer.moderator}
      muted={false}
      onLayer={setLayer}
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
