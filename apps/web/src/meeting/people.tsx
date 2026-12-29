import type { Session } from "../media/session.ts";
import { togglePeople } from "../stores/panels.ts";
import { Avatar } from "../ui/avatar.tsx";
import { IconButton } from "../ui/button.tsx";
import { Icon } from "../ui/icon.tsx";
import { InviteButton } from "../views/invite.tsx";
import panel from "./panel.module.css";
import styles from "./people.module.css";
import { askRemove } from "./remote-tile.tsx";

export function People({ current, title }: { current: Session; title: string }) {
  const moderating = current.self.value?.moderator === true;
  const peers = [...current.peers.value.values()].toSorted(
    (a, b) => Number(b.hand) - Number(a.hand) || a.name.localeCompare(b.name, "zh-CN"),
  );
  const self = current.self.value;
  return (
    <aside aria-label="参会者" className={`${panel.panel} ${styles.people}`}>
      <header>
        <h2>参会者 · {peers.length + 1}</h2>
        <InviteButton title={title} />
        <IconButton label="关闭参会者" onClick={togglePeople}>
          <Icon name="close" />
        </IconButton>
      </header>
      <ul>
        <li>
          <Avatar label="我" name={self?.name ?? "我"} />
          <span className={styles.who}>
            我{self?.moderator && <span className="badge">主持人</span>}
          </span>
          <span className={styles.state}>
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
            <span className={styles.who}>
              {peer.name}
              {peer.moderator && <span className="badge">主持人</span>}
              {peer.verified && !peer.moderator && <span className="badge">已验证</span>}
            </span>
            <span className={styles.state}>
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
              <span className={styles.actions}>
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
