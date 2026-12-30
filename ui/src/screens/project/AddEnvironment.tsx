import { useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../../api/client";
import type { Environment, Project } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { Dialog } from "../../components/Dialog";
import { SelectField, TextField } from "../../components/Field";
import { FormFailure } from "../../components/RequestError";
import { say } from "../../components/Small";
import { usePermissions } from "../../hooks/usePermissions";
import { action } from "../../lib/permissions";
import { orderEnvironments } from "../../lib/pipeline";
import { pathsOf, saveOrder } from "../../lib/promotion";
import { dnsLabelError } from "../common";

/**
 * Adding an environment from where one is missed: a Project's Overview, or
 * an app with nowhere to promote to. It reads the Project when asked.
 */
export function useAddEnvironment(id: string | undefined, onAdded: () => void) {
  const access = usePermissions({ kind: "Project", id: id ?? "" });
  const [read, setRead] = useState<{ project: Project; envs: Environment[]; why?: string | undefined }>();
  async function ask(why?: string) {
    if (!id) return;
    try {
      const [project, envs] = await Promise.all([apiFetch<Project>("GET", `/v1/projects/${encodeURIComponent(id)}`), apiList<Environment>(`/v1/environments?ownerId=${encodeURIComponent(id)}`)]);
      setRead({ project, envs, why });
    } catch (err) {
      if (!isShown(err)) throw err;
      say("The project couldn't be read. Try again.");
    }
  }
  return {
    allowed: id ? access.can(action("Environment", "write")) : false,
    ask: (why?: string) => void ask(why),
    dialog: read && <AddEnvironment {...read} canOrder={access.can(action("Project", "write")) === true} onClose={() => setRead(undefined)} onAdded={onAdded} />,
  };
}

/** What's wrong with an environment's name, others being the rest of the project's. */
export function environmentNameError(name: string, others: Environment[]): string | undefined {
  return dnsLabelError(name, "name") ?? (others.some((e) => e.metadata.name === name) ? `This project already has ${name}.` : undefined);
}

/** Whether an environment is production. It stands out, and its apps' addresses don't name it. */
export function ProductionBox({ checked, onChange, disabled }: { checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
  return (
    <label className="checkbox">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} disabled={disabled} />
      This is production: it stands out, and its apps' addresses leave its name out
    </label>
  );
}

/** An environment no other promotes to. */
const direct = "Nowhere, deploy to it directly";

/**
 * AddEnvironment creates an Environment and, when it gets versions from
 * another, adds that step to the order (a second write: if it fails, the
 * Environment stays and the dialog says so).
 */
export function AddEnvironment({ project, envs, canOrder, why, onClose, onAdded }: { project: Project; envs: Environment[]; canOrder: boolean; /** Why it's offered here. */ why?: string | undefined; onClose: () => void; onAdded: () => void }) {
  const id = project.metadata.id;
  const ordered = (project.spec.pipeline?.paths ?? []).length > 0;
  // Without an order, one started here would leave the others out of it: Settings does that.
  const last = !ordered && envs.length > 1 ? "" : orderEnvironments(project.spec.pipeline, envs).filter((e) => e.inPipeline).at(-1)?.env.metadata.id ?? "";
  const [name, setName] = useState("");
  const [chosen, setChosen] = useState<boolean>();
  const production = chosen ?? name === "production"; // shown, so the person can say otherwise
  const [from, setFrom] = useState(canOrder ? last : "");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [made, setMade] = useState(false);
  const nameError = touched ? environmentNameError(name, envs) : undefined;
  const body = { metadata: { name, ownerRefs: [{ kind: "Project", id }] }, spec: production ? { production } : {} };

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (environmentNameError(name, envs)) return;
    setBusy(true);
    setFailure(undefined);
    let created: Environment | undefined;
    try {
      created = await apiFetch<Environment>("POST", "/v1/environments", body);
      const to = created.metadata.id;
      if (from) await saveOrder(id, (paths) => pathsOf({ [to]: [from] }, paths));
      say(`${name} added`);
      onAdded();
      onClose();
    } catch (err) {
      if (created) {
        setMade(true);
        onAdded();
      }
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <Dialog title="Add environment" onClose={onClose} busy={busy}>
      <form className="form" onSubmit={submit} noValidate aria-label="Add environment">
        {why && <p>{why}</p>}
        <TextField
          id="env-name"
          name="name"
          label="Name"
          hint="For example development or production."
          value={name}
          onChange={(e) => setName(e.target.value)}
          onBlur={() => name && setTouched(true)}
          {...(nameError ? { error: nameError } : {})}
          disabled={made}
          required
        />
        {(ordered || envs.length === 1) && canOrder && (
          <SelectField
            id="env-from"
            label="Promote from"
            hint={from ? "Versions run there first." : "New versions go straight there."}
            value={from}
            onChange={(e) => setFrom(e.target.value)}
            disabled={made}
            options={[...(ordered ? [] : [{ value: "", label: direct }]), ...envs.map((e) => ({ value: e.metadata.id, label: e.metadata.name }))]}
          />
        )}
        <ProductionBox checked={production} onChange={setChosen} disabled={made} />
        {made && <p role="status">{name} was added, but the order wasn't changed. Set it in the list.</p>}
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button type="button" className="button" onClick={onClose} disabled={busy}>
            {made ? "Close" : "Cancel"}
          </button>
          {!made && (
            <button className="button button--primary" type="submit" disabled={busy}>
              {busy ? "Adding…" : "Add environment"}
            </button>
          )}
        </div>
        <ApiEquivalent request={{ method: "POST", path: "/v1/environments", body }} />
      </form>
    </Dialog>
  );
}
