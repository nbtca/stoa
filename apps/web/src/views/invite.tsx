import { useRef, useState } from "preact/hooks";
import { roomLink } from "../stores/room.ts";
import { Button } from "../ui/button.tsx";
import { Dialog } from "../ui/dialog.tsx";
import { Icon } from "../ui/icon.tsx";
import styles from "./invite.module.css";

export function InviteButton({ title }: { title: string }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button aria-haspopup="dialog" onClick={() => setOpen(true)} variant="link">
        <Icon name="link" />
        邀请参会
      </Button>
      {open && <Invite onClose={() => setOpen(false)} title={title} />}
    </>
  );
}

function Invite({ onClose, title }: { onClose: () => void; title: string }) {
  const text = `邀请你参加「${title}」\n${roomLink()}`;
  const field = useRef<HTMLTextAreaElement>(null);
  const [result, setResult] = useState<"copied" | "manual">();
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setResult("copied");
    } catch {
      field.current?.focus();
      field.current?.select();
      setResult("manual");
    }
  }
  return (
    <Dialog
      actions={(close) => (
        <>
          <Button onClick={close}>关闭</Button>
          <Button autoFocus onClick={() => void copy()} variant="primary">
            复制邀请
          </Button>
        </>
      )}
      onClose={onClose}
      title="邀请参会"
    >
      <textarea
        aria-label="会议邀请"
        className={styles.invite}
        readOnly
        ref={field}
        rows={4}
        value={text}
      />
      {result === "copied" && <p role="status">邀请已复制</p>}
      {result === "manual" && <p role="alert">无法访问剪贴板，请手动复制邀请。</p>}
    </Dialog>
  );
}
