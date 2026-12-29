import { useId, type ReactNode } from "react";

/** Choice is one option as a card: a radio button or a checkbox, its name, and at most a line or two under it. */
export function Choice({
  type = "radio",
  name,
  checked,
  disabled = false,
  onChange,
  title,
  children,
}: {
  type?: "radio" | "checkbox";
  name?: string | undefined;
  checked: boolean;
  disabled?: boolean | undefined;
  onChange: (on: boolean) => void;
  title: string;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <label className="choice">
      <input type={type} name={name} checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} aria-labelledby={`${id}-t`} aria-describedby={children ? `${id}-d` : undefined} />
      <span className="choice-text">
        <span id={`${id}-t`} className="choice-title">
          {title}
        </span>
        {children && (
          <span id={`${id}-d`} className="field-hint">
            {children}
          </span>
        )}
      </span>
    </label>
  );
}
