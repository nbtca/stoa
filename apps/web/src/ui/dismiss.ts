import type { ReadonlySignal } from "@preact/signals";
import type { RefObject } from "preact";
import { useEffect } from "preact/hooks";

/** Calls close on Escape and on a press outside root, while open is true. */
export function useDismiss(
  open: ReadonlySignal<boolean>,
  close: () => void,
  root: RefObject<HTMLElement | null>,
) {
  const shown = open.value;
  useEffect(() => {
    if (!shown) {
      return undefined;
    }
    const onPointer = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) {
        close();
      }
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        close();
      }
    };
    addEventListener("pointerdown", onPointer);
    addEventListener("keydown", onKey);
    return () => {
      removeEventListener("pointerdown", onPointer);
      removeEventListener("keydown", onKey);
    };
  }, [shown, close, root]);
}
