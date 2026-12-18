import { useEffect, useRef } from "preact/hooks";
import { Button } from "./button.tsx";
import styles from "./dialog.module.css";

/**
 * A modal question with a cancel button, which has focus, and a red button named action.
 * onClose runs whenever the dialog closes: on cancel, Escape, a click on the backdrop, or
 * after onConfirm.
 */
export function ConfirmDialog({
  action,
  detail,
  onClose,
  onConfirm,
  title,
}: {
  action: string;
  detail: string;
  onClose: () => void;
  onConfirm: () => void;
  title: string;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) {
      el.showModal();
    }
  }, []);
  const close = () => ref.current?.close();
  return (
    <dialog
      aria-labelledby="confirm-title"
      className={styles.dialog}
      onClick={(event) => {
        // A click on the backdrop lands on the dialog itself.
        if (event.target === ref.current) {
          close();
        }
      }}
      onClose={onClose}
      ref={ref}
    >
      <h2 id="confirm-title">{title}</h2>
      <p>{detail}</p>
      <div className={styles.actions}>
        <Button autoFocus onClick={close}>
          取消
        </Button>
        <Button
          onClick={() => {
            close();
            onConfirm();
          }}
          variant="destructive"
        >
          {action}
        </Button>
      </div>
    </dialog>
  );
}
