import { useState, type FormEvent } from "react";
import { apiFetch, ApiError, isShown, NetworkError } from "../../api/client";
import type { Environment } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { Dialog } from "../../components/Dialog";
import { TextField } from "../../components/Field";
import type { MenuItem } from "../../components/Menu";
import { FormFailure } from "../../components/RequestError";
import { say } from "../../components/Small";
import { usePermissions } from "../../hooks/usePermissions";
import { action } from "../../lib/permissions";
import { environmentNameError, ProductionBox } from "./AddEnvironment";

/** Why env can't be changed here, or undefined when it can. */
export function useWhyNotEdit(env: Environment | undefined): string | undefined {
  const allowed = usePermissions(env ? { kind: "Environment", id: env.metadata.id } : {}).can(action("Environment", "write"));
  return allowed ? undefined : allowed === false ? "Your roles don't allow changing this environment." : "Checking your access…";
}

/** Changing the environment a page shows, from its More menu. */
export function useEnvironmentEdit(env: Environment | undefined, envs: Environment[], onSaved: () => void) {
  const [asking, setAsking] = useState(false);
  const reason = useWhyNotEdit(env);
  const items: MenuItem[] = env ? [{ label: `Edit ${env.metadata.name}`, onSelect: () => setAsking(true), reason }] : [];
  const dialog = env && asking && <EditEnvironment env={env} envs={envs} onSaved={onSaved} onClose={() => setAsking(false)} />;
  return { items, dialog };
}

/**
 * An environment's name, and whether it's production. Everything refers to it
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
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const problem = environmentNameError(name, envs.filter((e) => e.metadata.id !== env.metadata.id));
  const changed = (e: Environment) => ({ ...e, metadata: { ...e.metadata, name }, spec: { ...e.spec, production } });

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (problem) return;
    if (name === old && production === was) return onClose();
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
        <p className="field-hint">Nothing restarts. Apps already in it keep their web address.</p>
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
