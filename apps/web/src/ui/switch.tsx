import styles from "./switch.module.css";

/**
 * A checkbox drawn as an on/off switch, with a label and an optional line of detail. Pass
 * checked and onChange to control it, or name to submit it with a form.
 */
export function Switch({
  checked,
  detail,
  label,
  name,
  onChange,
}: {
  checked?: boolean;
  detail?: string;
  label: string;
  name?: string;
  onChange?: () => void;
}) {
  return (
    <label className={styles.row}>
      <span>
        {label}
        {detail && <span className="meta">{detail}</span>}
      </span>
      <input
        checked={checked}
        className={styles.switch}
        name={name}
        onChange={onChange}
        role="switch"
        type="checkbox"
      />
    </label>
  );
}
