import { useState, type FormEvent } from "react";
import { apiFetch, ApiError, isShown, NetworkError } from "../../api/client";
import type { Environment } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { Dialog } from "../../components/Dialog";
import { TextField } from "../../components/Field";
import { FormFailure } from "../../components/RequestError";
import { say } from "../../components/Small";
import { usePermissions } from "../../hooks/usePermissions";
import { action, allowTerminals } from "../../lib/permissions";
import { environmentNameError, ProductionBox } from "./AddEnvironment";

/** Why env can't be changed here, or undefined when it can. */
export function useWhyNotEdit(env: Environment | undefined): string | undefined {
  const allowed = usePermissions(env ? { kind: "Environment", id: env.metadata.id } : {}).can(action("Environment", "write"));
  return allowed ? undefined : allowed === false ? "Your roles don't allow changing this environment." : "Checking your access…";
}

/**
 * An environment's name, whether it's production, and whether people may open
 * terminals in what runs there, which only an Owner allows. Everything refers to it
 * by its ID, so what runs in it isn't touched, and apps keep the web address
 * they were given.
 */
export function EditEnvironment({ env: opened, envs, onSaved, onClose }: { env: Environment; envs: Environment[]; onSaved: () => void; onClose: () => void }) {
  const [env] = useState(opened); // the version the person saw, whatever a poll brings
  const old = env.metadata.name;
  const path = `/v1/environments/${encodeURIComponent(env.metadata.id)}`;
  const [name, setName] = useState(old);
  const was = opened.spec.production === true;
  const [production, setProduction] = useState(was);
  const had = opened.spec.terminals === true;
  const [terminals, setTerminals] = useState(had);
  const mayAllow = usePermissions({ kind: "Environment", id: env.metadata.id }).can(allowTerminals);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const problem = environmentNameError(name, envs.filter((e) => e.metadata.id !== env.metadata.id));
  const changed = (e: Environment) => ({ ...e, metadata: { ...e.metadata, name }, spec: { ...e.spec, production, terminals } });

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (problem) return;
    if (name === old && production === was && terminals === had) return onClose();
    setBusy(true);
    setFailure(undefined);
    try {
      try {
        await apiFetch("PUT", path, changed(env));
      } catch (err) {
        // Its status may have moved on. Someone else's change stands.
        if (!(err instanceof ApiError) || err.status !== 409) throw err;
        const now = await apiFetch<Environment>("GET", path);
        if (now.metadata.name !== old || JSON.stringify(now.spec) !== JSON.stringify(env.spec)) throw err;
        await apiFetch("PUT", path, changed(now));
      }
      say(name === old ? `${name} saved` : `${old} is now ${name}`);
      onSaved();
      onClose();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <Dialog title={`Edit ${old}`} onClose={onClose} busy={busy}>
      <form className="form" onSubmit={submit} noValidate aria-label="Edit environment">
        <TextField
          id="env-rename"
          name="name"
          label="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          onBlur={() => setTouched(true)}
          {...(touched && problem ? { error: problem } : {})}
          disabled={busy}
          required
        />
        <ProductionBox checked={production} onChange={setProduction} disabled={busy} />
        <div className="field">
          <label className="checkbox">
            <input type="checkbox" checked={terminals} onChange={(e) => setTerminals(e.target.checked)} disabled={busy || (!had && mayAllow !== true)} aria-describedby="env-terminals-hint" />
            Allow terminals in its apps
          </label>
          <span id="env-terminals-hint" className="field-hint">
            {!had && mayAllow === false ? "Only an Owner can allow them." : had && !terminals ? "Open ones close within a minute." : "A terminal can read every secret given to an app. Only Owners and Terminal Users can open one."}
          </span>
        </div>
        <p className="field-hint">Nothing restarts. Its apps' addresses change with it; the old ones keep working.</p>
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button type="button" className="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
        <ApiEquivalent request={{ method: "PUT", path, body: changed(env) }} />
      </form>
    </Dialog>
  );
}
