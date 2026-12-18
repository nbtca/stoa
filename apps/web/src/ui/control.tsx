import type { ComponentChildren } from "preact";
import styles from "./control.module.css";
import { Icon, type IconName } from "./icon.tsx";

/**
 * A round icon button. children is its accessible name; the tooltip shows hint, or children
 * when there is none, and the shortcut key. off shows it in the color of a device that is
 * turned off; pressed, if given, makes it a toggle button. The element also carries the
 * global classes control and control-tip, for layouts that place or resize it.
 */
export function Control({
  badge,
  children,
  disabled = false,
  hint,
  icon,
  off = false,
  onClick,
  pressed,
  shortcut,
}: {
  badge?: ComponentChildren;
  children: ComponentChildren;
  disabled?: boolean;
  hint?: string | undefined;
  icon: IconName;
  off?: boolean;
  onClick: () => void;
  pressed?: boolean;
  shortcut?: string;
}) {
  return (
    <button
      aria-pressed={pressed}
      className={`control ${styles.control}${off ? " off" : ""}`}
      disabled={disabled}
      onClick={onClick}
      type="button"
    >
      <Icon name={icon} />
      <span className="visually-hidden">{children}</span>
      <span aria-hidden="true" className={`control-tip ${styles.tip}`}>
        {hint ?? children}
        {shortcut && <kbd>{shortcut}</kbd>}
      </span>
      {badge}
    </button>
  );
}
