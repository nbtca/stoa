import { Icon, type IconName } from "./icon.tsx";
import styles from "./select.module.css";

/** A native select with an icon before it; label is its accessible name. */
export function Select({
  icon,
  label,
  onChange,
  options,
  value,
}: {
  icon: IconName;
  label: string;
  onChange: (value: string) => void;
  options: ReadonlyArray<{ value: string; label: string }>;
  value: string;
}) {
  return (
    <label className={styles.select}>
      <Icon name={icon} />
      <span className="visually-hidden">{label}</span>
      <select
        onChange={(event) => onChange((event.currentTarget as HTMLSelectElement).value)}
        value={value}
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
      <Icon name="chevronDown" />
    </label>
  );
}
