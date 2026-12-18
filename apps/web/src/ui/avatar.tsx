import styles from "./avatar.module.css";

const graphemes = new Intl.Segmenter();

/** The first character a person sees in name, which may be several code points. */
function initial(name: string): string {
  return graphemes.segment(name)[Symbol.iterator]().next().value?.segment ?? "";
}

/** A hue from 0 to 359 that stays the same for a name, for its avatar color. */
function hue(name: string): number {
  let h = 0;
  for (const c of name) {
    h = (h * 31 + (c.codePointAt(0) ?? 0)) % 360;
  }
  return h;
}

/**
 * A colored circle with the first character of name, or label instead. It carries the global
 * class avatar-circle, for layouts that resize it.
 */
export function Avatar({ name, label = initial(name) }: { name: string; label?: string }) {
  return (
    <span
      aria-hidden="true"
      className={`avatar-circle ${styles.avatar}`}
      style={{ "--hue": hue(name) }}
    >
      {label}
    </span>
  );
}
