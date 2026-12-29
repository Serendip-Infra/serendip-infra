import { useEffect, useRef, useState, type ReactNode } from "react";
import { ApiError, apiFetch, isShown } from "../api/client";
import { usePermissions } from "../hooks/usePermissions";
import { askPassword, backFor, needsPassword } from "../lib/passwordAgain";
import { valueAt, valuePath } from "../lib/secretValue";
import { Icon } from "./Icon";

const readValue = "serendip/secrets/value/read";
/** How long a value stays on the screen. */
export const shownFor = 30_000;

/** Names the keys there are, for whoever may read them: the variable probably means one of those. */
function noSuchKey(asked: string, has: string[]): string {
  if (has.length === 0) return "It has no value yet.";
  const named = has.slice(0, 5).map((k) => `"${k}"`).join(", ");
  return `No key "${asked}" in this secret. It has ${named}${has.length > 5 ? " and more" : ""}.`;
}

/**
 * SecretPeek shows a saved secret's value for 30 seconds (spec 035 T054).
 * The server wants the person's password again first, and records each look
 * in Activity. The value is only ever in this component's state.
 */
export function SecretPeek({
  of,
  secret,
  itemKey,
  written,
  children,
}: {
  /** What it's called here, as in "DB_PASSWORD in production". */
  of: string;
  secret: string;
  itemKey: string;
  /** When its value was last saved: the one shown goes when that changes. */
  written: string | undefined;
  /** Said under the value, before what went wrong showing it. */
  children?: ReactNode;
}) {
  const may = usePermissions({ kind: "Secret", id: secret }).can(readValue, true);
  const [value, setValue] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [why, setWhy] = useState<string>();
  const alive = useRef(true);
  const which = JSON.stringify([secret, itemKey, of]);

  async function show(back: boolean) {
    setBusy(true);
    setWhy(undefined);
    try {
      const { data } = await apiFetch<{ data: Record<string, unknown> | null }>("GET", valuePath(secret));
      if (!alive.current) return;
      const got = valueAt(data ?? {}, itemKey);
      if (got === undefined) setWhy(noSuchKey(itemKey, Object.keys(data ?? {})));
      else setValue(typeof got === "string" ? got : JSON.stringify(got));
    } catch (err) {
      if (!alive.current) return;
      // The browser may come back to this page as it was left, so it isn't
      // left busy.
      if (needsPassword(err) && !back) askPassword(which);
      else if (isShown(err)) setWhy(err instanceof ApiError ? (err.detail ?? err.title) : err.message);
    }
    setBusy(false);
  }
  useEffect(() => {
    alive.current = true;
    if (backFor(which)) void show(true);
    return () => void (alive.current = false);
  }, [which]);
  useEffect(() => {
    if (value === undefined) return;
    const t = setTimeout(() => setValue(undefined), shownFor);
    return () => clearTimeout(t);
  }, [value]);
  useEffect(() => setValue(undefined), [written]);

  const label = `${value === undefined ? "Show" : "Hide"} the value of ${of}`;
  return (
    <>
      <span className="plain-value">
        {value === undefined ? (
          <span className="secret-dots" aria-hidden="true">
            ••••••••
          </span>
        ) : (
          <span className="mono" translate="no">
            {value}
          </span>
        )}
        {may && (
          <button type="button" className="icon-button" aria-label={label} title={value === undefined ? `${label}. It asks for your password.` : label} disabled={busy} onClick={() => (value === undefined ? void show(false) : setValue(undefined))}>
            <Icon name={value === undefined ? "eye" : "eyeOff"} size={18} />
          </button>
        )}
      </span>
      {children}
      {why && (
        <span className="field-error" role="alert">
          {why}
        </span>
      )}
    </>
  );
}
