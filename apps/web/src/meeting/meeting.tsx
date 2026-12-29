import "./meeting.css";
import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { useTitle } from "../app/title.ts";
import type { Peer, Session } from "../media/session.ts";
import { ask } from "../stores/confirm.ts";
import {
  arrange,
  gridPage,
  peerOrder,
  promoteSpeaker,
  showPage,
  tilesPerPage,
} from "../stores/grid.ts";
import { audioBlocked, leave } from "../stores/meeting.ts";
import {
  chatOpen,
  peopleOpen,
  pinned,
  showToast,
  toast,
  toggleChat,
  togglePeople,
  togglePin,
  unread,
} from "../stores/panels.ts";
import { currentRoom, roomLink } from "../stores/room.ts";
import { Control } from "../ui/control.tsx";
import { Icon } from "../ui/icon.tsx";
import { Tile } from "../views/tile.tsx";
import { Chat } from "./chat.tsx";
import { DevicesControl } from "./devices.tsx";
import { MutedTalkNotice, StatsOverlay, unblockAudio } from "./notices.tsx";
import { People } from "./people.tsx";
import { RemoteTile } from "./remote-tile.tsx";
import { ShareControl } from "./share.tsx";

function copyLink() {
  const url = roomLink();
  navigator.clipboard.writeText(url).then(
    () => showToast("会议链接已复制"),
    () => showToast(`复制失败，请手动复制：${url}`),
  );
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
      if (target?.closest("dialog, input, textarea, select, [contenteditable]")) {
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

export function Meeting({ current }: { current: Session }) {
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
      promoteSpeaker(l.ids, l.first, l.page);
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
                onClick={() => showPage(page - 1)}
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
                onClick={() => showPage(page + 1)}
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
      {peopleOpen.value && <People current={current} title={title} />}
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
