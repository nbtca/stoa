import type { ComponentChildren } from "preact";
import { useCallback, useEffect, useId, useRef } from "preact/hooks";
import { Button } from "./button.tsx";
import styles from "./dialog.module.css";

export function Dialog({
  actions,
  children,
  onClose,
  title,
}: {
  actions: (close: () => void) => ComponentChildren;
  children: ComponentChildren;
  onClose: () => void;
  title: string;
}) {
  const id = useId();
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (el && !el.open) {
      el.showModal();
    }
  }, []);
  const close = useCallback(() => ref.current?.close(), []);
  return (
    <dialog
      aria-labelledby={id}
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
      <h2 id={id}>{title}</h2>
      {children}
      <div className={styles.actions}>{actions(close)}</div>
    </dialog>
  );
}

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
  return (
    <Dialog
      actions={(close) => (
        <>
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
        </>
      )}
      onClose={onClose}
      title={title}
    >
      <p>{detail}</p>
    </Dialog>
  );
}
