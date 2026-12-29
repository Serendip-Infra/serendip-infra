import { useState, type InputHTMLAttributes, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { Icon } from "./Icon";

type InputProps = Omit<InputHTMLAttributes<HTMLInputElement>, "id" | "className">;

/**
 * TextField ties a label, an optional hint and an optional error to one
 * input, so screen readers announce all three.
 */
export function TextField({
  id,
  label,
  hint,
  error,
  mono = false,
  ...input
}: InputProps & { id: string; label: string; hint?: string; error?: string; mono?: boolean }) {
  const described = [hint ? `${id}-hint` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <input
        id={id}
        className={mono ? "input input--mono" : "input"}
        aria-invalid={error ? true : undefined}
        aria-describedby={described}
        autoComplete="off"
        spellCheck={false}
        {...input}
      />
      {hint && (
        <span id={`${id}-hint`} className="field-hint">
          {hint}
        </span>
      )}
      {error && (
        <span id={`${id}-error`} className="field-error">
          {error}
        </span>
      )}
    </div>
  );
}

type SelectProps = Omit<SelectHTMLAttributes<HTMLSelectElement>, "id" | "className">;

/** SelectField is TextField for a fixed set of choices. */
export function SelectField({
  id,
  label,
  hint,
  error,
  options,
  ...select
}: SelectProps & { id: string; label: string; hint?: string; error?: string; options: Array<{ value: string; label: string }> }) {
  const described = [hint ? `${id}-hint` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <select id={id} className="input" aria-invalid={error ? true : undefined} aria-describedby={described} {...select}>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
      {hint && (
        <span id={`${id}-hint`} className="field-hint">
          {hint}
        </span>
      )}
      {error && (
        <span id={`${id}-error`} className="field-error">
          {error}
        </span>
      )}
    </div>
  );
}

type TextAreaProps = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "id" | "className">;

/**
 * TextAreaField is TextField for multi-line text: monospace text such as
 * JSON by default, or prose (comments, a postmortem) with prose set.
 * concealed shows what's typed as dots, until the eye in it is pressed.
 */
export function TextAreaField({ id, label, hint, error, prose = false, concealed = false, ...area }: TextAreaProps & { id: string; label: string; hint?: string; error?: string; prose?: boolean; concealed?: boolean }) {
  const described = [hint ? `${id}-hint` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  const [shown, setShown] = useState(false);
  const text = (
    <textarea id={id} className={`input input--area${prose ? "" : " input--mono"}${concealed && !shown ? " input--concealed" : ""}`} aria-invalid={error ? true : undefined} aria-describedby={described} spellCheck={prose} rows={3} {...area} />
  );
  const eye = `${shown ? "Hide" : "Show"} ${label.toLowerCase()}`;
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {concealed ? (
        <div className="with-eye">
          {text}
          <button type="button" className="icon-button" aria-label={eye} title={eye} onClick={() => setShown(!shown)}>
            <Icon name={shown ? "eyeOff" : "eye"} size={18} />
          </button>
        </div>
      ) : (
        text
      )}
      {hint && (
        <span id={`${id}-hint`} className="field-hint">
          {hint}
        </span>
      )}
      {error && (
        <span id={`${id}-error`} className="field-error">
          {error}
        </span>
      )}
    </div>
  );
}
