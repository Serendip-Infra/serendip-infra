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
import { environmentNameError } from "./AddEnvironment";

/** Why env can't be renamed here, or undefined when it can. */
export function useWhyNotRename(env: Environment | undefined): string | undefined {
  const allowed = usePermissions(env ? { kind: "Environment", id: env.metadata.id } : {}).can(action("Environment", "write"));
  return allowed ? undefined : allowed === false ? "Your roles don't allow renaming this environment." : "Checking your access…";
}

/** Renaming the environment a page shows, from its More menu. */
export function useEnvironmentRename(env: Environment | undefined, envs: Environment[], onRenamed: () => void) {
  const [asking, setAsking] = useState(false);
  const reason = useWhyNotRename(env);
  const items: MenuItem[] = env ? [{ label: `Rename ${env.metadata.name}`, onSelect: () => setAsking(true), reason }] : [];
  const dialog = env && asking && <RenameEnvironment env={env} envs={envs} onRenamed={onRenamed} onClose={() => setAsking(false)} />;
  return { items, dialog };
}

/**
 * Renames an environment. Everything refers to it by its ID, so what runs
 * in it isn't touched, and apps keep the web address they were given.
 */
export function RenameEnvironment({ env: opened, envs, onRenamed, onClose }: { env: Environment; envs: Environment[]; onRenamed: () => void; onClose: () => void }) {
  const [env] = useState(opened); // the version the person saw, whatever a poll brings
  const old = env.metadata.name;
  const path = `/v1/environments/${encodeURIComponent(env.metadata.id)}`;
  const [name, setName] = useState(old);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const problem = environmentNameError(name, envs.filter((e) => e.metadata.id !== env.metadata.id));
  const renamed = (e: Environment) => ({ ...e, metadata: { ...e.metadata, name } });

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (problem) return;
    if (name === old) return onClose();
    setBusy(true);
    setFailure(undefined);
    try {
      try {
        await apiFetch("PUT", path, renamed(env));
      } catch (err) {
        // Its status may have moved on. Someone else's rename or change stands.
        if (!(err instanceof ApiError) || err.status !== 409) throw err;
        const now = await apiFetch<Environment>("GET", path);
        if (now.metadata.name !== old || JSON.stringify(now.spec) !== JSON.stringify(env.spec)) throw err;
        await apiFetch("PUT", path, renamed(now));
      }
      say(`${old} is now ${name}`);
      onRenamed();
      onClose();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <Dialog title={`Rename ${old}`} onClose={onClose} busy={busy}>
      <form className="form" onSubmit={submit} noValidate aria-label="Rename environment">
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
        <p className="field-hint">Nothing restarts. Apps already in it keep their web address.</p>
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button type="button" className="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Renaming…" : "Rename"}
          </button>
        </div>
        <ApiEquivalent request={{ method: "PUT", path, body: renamed(env) }} />
      </form>
    </Dialog>
  );
}
