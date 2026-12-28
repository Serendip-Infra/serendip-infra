import { useState } from "react";
import { usualKey, strayEnds, valueRow, type RowErrors, type ValueRow } from "../lib/secretValue";
import { TextAreaField, TextField } from "./Field";
import { Icon } from "./Icon";

/**
 * SecretValueFields is where a Secret's value is typed (spec 035 T034): one
 * or more keys, each with its value, which may have several lines. What's
 * typed shows as dots until asked for. It's a textarea and not a password
 * field, since that takes one line only and offers to remember it.
 */
export function SecretValueFields({ rows, errors, onChange, disabled }: { rows: ValueRow[]; errors: Record<number, RowErrors>; onChange: (rows: ValueRow[]) => void; disabled: boolean }) {
  const [shown, setShown] = useState(false);
  const set = (rowKey: number, patch: Partial<ValueRow>) => onChange(rows.map((r) => (r.rowKey === rowKey ? { ...r, ...patch } : r)));
  return (
    <>
      {rows.map((r, i) => {
        const e = errors[r.rowKey];
        const stray = strayEnds(r.value);
        const nth = rows.length > 1 ? ` ${i + 1}` : "";
        return (
          <div className="rows" key={r.rowKey}>
            <TextField
              id={`sv-${r.rowKey}-key`}
              label={`Key${nth}`}
              mono
              {...(rows.length === 1 ? { hint: "Apps ask for the value by this name." } : {})}
              value={r.key}
              onChange={(ev) => set(r.rowKey, { key: ev.target.value })}
              {...(e?.key ? { error: e.key } : {})}
              disabled={disabled}
            />
            <TextAreaField
              id={`sv-${r.rowKey}-value`}
              label={`Value${nth}`}
              concealed={!shown}
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="off"
              value={r.value}
              onChange={(ev) => set(r.rowKey, { value: ev.target.value })}
              {...(stray ? { hint: stray } : {})}
              {...(e?.value ? { error: e.value } : {})}
              disabled={disabled}
            />
            {rows.length > 1 && (
              <div>
                <button type="button" className="button" aria-label={`Remove key ${r.key || i + 1} from this form`} onClick={() => onChange(rows.filter((x) => x.rowKey !== r.rowKey))} disabled={disabled}>
                  Remove
                </button>
              </div>
            )}
          </div>
        );
      })}
      <label className="checkbox">
        <input type="checkbox" checked={shown} onChange={(e) => setShown(e.target.checked)} />
        Show what I type
      </label>
      <div>
        <button type="button" className="button" onClick={() => onChange([...rows, valueRow(rows.length === 0 ? usualKey : "")])} disabled={disabled}>
          <Icon name="plus" /> Add another key
        </button>
      </div>
    </>
  );
}
