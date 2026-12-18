import type { ButtonHTMLAttributes, ComponentChildren } from "preact";
import styles from "./button.module.css";

export type ButtonVariant = "secondary" | "primary" | "destructive" | "link" | "danger-link";

function variantClass(variant: ButtonVariant, large: boolean): string | undefined {
  const names = {
    secondary: [],
    primary: [styles.primary],
    destructive: [styles.destructive],
    link: [styles.link],
    "danger-link": [styles.link, styles.danger],
  }[variant];
  return [...names, large ? styles.large : undefined].filter(Boolean).join(" ") || undefined;
}

/** A button of type="button" unless type says otherwise. */
export function Button({
  children,
  large = false,
  type = "button",
  variant = "secondary",
  ...rest
}: {
  children: ComponentChildren;
  large?: boolean;
  variant?: ButtonVariant;
} & Omit<ButtonHTMLAttributes<HTMLButtonElement>, "className" | "type"> & {
    type?: "button" | "submit";
  }) {
  return (
    // oxlint-disable-next-line react/button-has-type -- type is limited to button or submit above.
    <button className={variantClass(variant, large)} type={type} {...rest}>
      {children}
    </button>
  );
}

/** A small round button showing only an icon; label is its accessible name. */
export function IconButton({
  children,
  label,
  onClick,
}: {
  children: ComponentChildren;
  label: string;
  onClick: () => void;
}) {
  return (
    <button aria-label={label} className={styles.round} onClick={onClick} type="button">
      {children}
    </button>
  );
}

/** A link styled as a primary button. */
export function ButtonLink({ children, href }: { children: ComponentChildren; href: string }) {
  return (
    <a className={styles.anchor} href={href}>
      {children}
    </a>
  );
}
