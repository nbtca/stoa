import { useRef } from "preact/hooks";
import type { Session, ShareKind } from "../media/session.ts";
import { chooseShareKind, shareKind } from "../stores/meeting.ts";
import { setShareMenuOpen, shareMenuOpen } from "../stores/panels.ts";
import { Control } from "../ui/control.tsx";
import { useDismiss } from "../ui/dismiss.ts";
import { Icon } from "../ui/icon.tsx";

function shareScreen(current: Session) {
  current.shareScreen(shareKind.value).catch((error: unknown) => {
    // NotAllowedError means the user closed the picker, which needs no message.
    if (!(error instanceof DOMException && error.name === "NotAllowedError")) {
      current.error.value = "无法共享屏幕";
    }
  });
}

const shareKinds: ReadonlyArray<{ kind: ShareKind; name: string; detail: string }> = [
  { kind: "text", name: "文字和文档", detail: "字迹清晰，适合代码、表格和幻灯片" },
  { kind: "motion", name: "视频和动画", detail: "画面流畅，适合播放视频和演示操作" },
];

const closeShareMenu = () => setShareMenuOpen(false);

export function ShareControl({ current }: { current: Session }) {
  const root = useRef<HTMLDivElement>(null);
  useDismiss(shareMenuOpen, closeShareMenu, root);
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
          onClick={() => setShareMenuOpen(!shareMenuOpen.value)}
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
                  chooseShareKind(k.kind);
                  closeShareMenu();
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
