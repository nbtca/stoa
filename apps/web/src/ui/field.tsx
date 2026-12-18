import styles from "./field.module.css";

/** A labelled text input. prefix, if given, shows fixed text before what the person types. */
export function Field({
  autoComplete,
  label,
  maxLength,
  name,
  pattern,
  placeholder,
  prefix,
  required = false,
  title,
}: {
  autoComplete?: string;
  label: string;
  maxLength?: number;
  name: string;
  pattern?: string;
  placeholder?: string;
  prefix?: string;
  required?: boolean;
  title?: string;
}) {
  const input = (
    <input
      autoComplete={autoComplete}
      maxLength={maxLength}
      name={name}
      pattern={pattern}
      placeholder={placeholder}
      required={required}
      title={title}
    />
  );
  return (
    <label className={styles.field}>
      {label}
      {prefix === undefined ? (
        input
      ) : (
        <span className={styles.affix}>
          <span aria-hidden="true">{prefix}</span>
          {input}
        </span>
      )}
    </label>
  );
}
