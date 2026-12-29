// What the settings of a Project, a group and an app start and end with
// (spec 035 item 55): its name, and deleting it.
import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError, apiFetch, isShown, NetworkError } from "../api/client";
import { ApiEquivalent } from "./ApiEquivalent";
import { TextField } from "./Field";
import { Guarded } from "./Guarded";
import { FormFailure } from "./RequestError";
import { say } from "./Small";

interface Named {
  metadata: { id: string; name: string };
  spec: unknown;
}

/**
 * NameForm renames a resource in place. Everything refers to it by its ID,
 * so nothing it runs is touched. path is its address in the API, problem
 * what's wrong with a name, hint what a new name changes and what it doesn't.
 */
export function NameForm({ of, path, problem, hint, allowed, onSaved }: { of: Named; path: string; problem: (name: string) => string | undefined; hint: string; allowed: boolean | undefined; onSaved: () => void }) {
  const old = of.metadata.name;
  const [name, setName] = useState(old);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const changed = name !== old;
  const wrong = changed ? problem(name) : undefined;
  const named = (r: Named) => ({ ...r, metadata: { ...r.metadata, name } });

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!changed || wrong) return;
    setBusy(true);
    setFailure(undefined);
    try {
      // On what it is now: only its name is this form's to change. While it's
      // rolling out its status can move on in between, so once more then.
      for (let again = true; ; again = false)
        try {
          await apiFetch("PUT", path, named(await apiFetch<Named>("GET", path)));
          break;
        } catch (err) {
          if (!again || !(err instanceof ApiError) || err.status !== 409) throw err;
        }
      say(`${old} is now ${name}`);
      onSaved();
    } catch (err) {
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }

  return (
    <div className="section">
      <form className="form" onSubmit={submit} noValidate aria-label="Rename">
        <div className="form-row">
          <TextField id="settings-name" label="Name" value={name} onChange={(e) => setName(e.target.value)} readOnly={allowed !== true} disabled={busy} aria-invalid={wrong ? true : undefined} aria-describedby="settings-name-hint" />
          {allowed && (
            <button type="submit" className="button" disabled={busy || !changed || wrong !== undefined}>
              {busy ? "Saving…" : "Save name"}
            </button>
          )}
        </div>
        <p id="settings-name-hint" className={wrong ? "field-error" : "field-hint"}>
          {wrong ?? (allowed === false ? "Your roles here don't allow renaming it." : hint)}
        </p>
        {failure && <FormFailure error={failure} />}
        {changed && <ApiEquivalent request={{ method: "PUT", path, body: named(of) }} />}
      </form>
      <p className="field-hint">
        ID{" "}
        <span className="mono" translate="no">
          {of.metadata.id}
        </span>
      </p>
    </div>
  );
}

/** Deleting it: always the last thing in its settings. */
export function DeleteSection({ what, allowed, reason, onAsk, children }: { what: string; allowed: boolean | undefined; reason: string; onAsk: () => void; children: ReactNode }) {
  return (
    <section className="section danger-section" aria-labelledby="settings-delete">
      <div>
        <h2 id="settings-delete" className="section-title">
          Delete
        </h2>
        <p className="field-hint">{children}</p>
      </div>
      <Guarded allowed={allowed} label={`Delete ${what}`} reason={reason}>
        <button type="button" className="button button--danger" onClick={onAsk}>
          Delete {what}
        </button>
      </Guarded>
    </section>
  );
}
