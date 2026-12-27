import { useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../../api/client";
import type { Environment, Project } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { Dialog } from "../../components/Dialog";
import { SelectField, TextField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { FormFailure, RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { say } from "../../components/Small";
import { LoadingState } from "../../components/States";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { action } from "../../lib/permissions";
import { orderEnvironments } from "../../lib/pipeline";
import { orderOf, orderProblem, pathsOf, saveOrder, type Order } from "../../lib/promotion";
import { dnsLabelError } from "../common";
import { Budgets } from "../costs/Budgets";
import { useProjectDelete } from "./DeleteProject";

const enc = encodeURIComponent;

export function ProjectSettings({ id }: { id: string }) {
  const project = usePoll((s) => apiFetch<Project>("GET", `/v1/projects/${enc(id)}`, undefined, s), 15_000, `settings-project-${id}`);
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(id)}`, s), 15_000, `settings-envs-${id}`);
  const access = usePermissions({ kind: "Project", id });
  const canAdd = access.can(action("Environment", "write"));
  const canOrder = access.can(action("Project", "write"));
  const remove = useProjectDelete(project.data);
  const [adding, setAdding] = useState(false);

  const failed = (project.data === undefined && project.error) || (envs.data === undefined && envs.error);
  if (failed) return <RequestError error={failed} what="project's settings" />;
  if (!project.data || !envs.data) return <LoadingState what="the project's settings" />;
  const refresh = () => {
    project.refresh();
    envs.refresh();
  };
  return (
    <>
      <PageHeader title="Settings" />
      <section className="section" aria-labelledby="settings-envs">
        <div className="section-row">
          <h2 id="settings-envs" className="section-title">
            Environments
          </h2>
          <Guarded allowed={canAdd} label="Add environment" reason="Your roles here don't allow adding environments.">
            <button type="button" className={envs.data.length === 0 ? "button button--primary" : "button"} onClick={() => setAdding(true)}>
              Add environment
            </button>
          </Guarded>
        </div>
        {envs.data.length === 0 ? (
          <p className="field-hint">None yet. Start with one, such as development.</p>
        ) : (
          <OrderForm key={project.data.metadata.resourceVersion} project={project.data} envs={envs.data} canSave={canOrder === true} onSaved={refresh} />
        )}
      </section>
      {adding && <AddEnvironment project={project.data} envs={envs.data} canOrder={canOrder === true} onClose={() => setAdding(false)} onAdded={refresh} />}

      <Budgets projectId={id} />

      <section className="section" aria-labelledby="settings-delete">
        <h2 id="settings-delete" className="section-title">
          Delete
        </h2>
        <p className="field-hint">Everything in the project goes with it.</p>
        <div className="form-actions">
          <Guarded allowed={remove.allowed} label="Delete project" reason="Your roles here don't allow deleting this project.">
            <button type="button" className="button" onClick={remove.ask}>
              Delete project
            </button>
          </Guarded>
        </div>
      </section>
      {remove.dialog}
    </>
  );
}

function OrderForm({ project, envs, canSave, onSaved }: { project: Project; envs: Environment[]; canSave: boolean; onSaved: () => void }) {
  const before = orderOf(project.spec.pipeline, envs);
  const [changes, setChanges] = useState<Order>({});
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const order: Order = { ...before, ...changes };
  const nameOf = (id: string) => envs.find((e) => e.metadata.id === id)?.metadata.name ?? "another environment";
  const changed = Object.keys(changes).some((id) => changes[id]!.join() !== (before[id] ?? []).join());
  // With an order, an environment outside it gets nothing: the server refuses it.
  const ordered = Object.values(order).some((f) => f.length > 0);
  const outside = (id: string) => ordered && order[id]?.length === 0 && !Object.values(order).some((f) => f.includes(id));
  const problem = changed ? orderProblem(order, nameOf) : undefined;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setFailure(undefined);
    try {
      await saveOrder(project.metadata.id, (paths) => pathsOf(order, paths));
      say("Order saved");
      onSaved();
    } catch (err) {
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }

  return (
    <form className="form" onSubmit={submit} aria-label="Promotion order">
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Gets versions from</th>
            </tr>
          </thead>
          <tbody>
            {orderEnvironments(project.spec.pipeline, envs).map(({ env }) => {
              const id = env.metadata.id;
              const several = (before[id] ?? []).length > 1 ? before[id]! : undefined;
              const from = order[id] ?? [];
              return (
                <tr key={id}>
                  <td>{env.metadata.name}</td>
                  <td>
                    {canSave ? (
                      <select className="input" aria-label={`${env.metadata.name} gets versions from`} value={from.join(",")} disabled={busy} onChange={(e) => setChanges({ ...changes, [id]: e.target.value ? e.target.value.split(",") : [] })}>
                        <option value="">{outside(id) ? "Nothing yet" : "A new deploy"}</option>
                        {several && <option value={several.join(",")}>{several.map(nameOf).join(" or ")}</option>}
                        {envs.filter((o) => o.metadata.id !== id).map((o) => (
                          <option key={o.metadata.id} value={o.metadata.id}>
                            {o.metadata.name}
                          </option>
                        ))}
                      </select>
                    ) : (
                      from.map(nameOf).join(" or ") || (outside(id) ? "Nothing yet" : "A new deploy")
                    )}
                    {outside(id) && <p className="field-hint">Nothing can be deployed here until it's in the order.</p>}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {problem && (
        <p className="field-error" role="alert">
          {problem}
        </p>
      )}
      {failure && <FormFailure error={failure} />}
      {changed && (
        <>
          <div className="form-actions">
            <button className="button button--primary" type="submit" disabled={busy || problem !== undefined}>
              {busy ? "Saving…" : "Save order"}
            </button>
            <button type="button" className="button" disabled={busy} onClick={() => setChanges({})}>
              Undo
            </button>
          </div>
          <ApiEquivalent request={{ method: "PUT", path: `/v1/projects/${project.metadata.id}`, body: { metadata: project.metadata, spec: { ...project.spec, pipeline: { paths: pathsOf(order, project.spec.pipeline?.paths) } } } }} />
        </>
      )}
    </form>
  );
}

/**
 * AddEnvironment creates an Environment and, when it gets versions from
 * another, adds that step to the order (a second write: if it fails, the
 * Environment stays and the dialog says so).
 */
function AddEnvironment({ project, envs, canOrder, onClose, onAdded }: { project: Project; envs: Environment[]; canOrder: boolean; onClose: () => void; onAdded: () => void }) {
  const id = project.metadata.id;
  const ordered = (project.spec.pipeline?.paths ?? []).length > 0;
  // Never start an order that leaves another environment out of it.
  const last = !ordered && envs.length > 1 ? "" : orderEnvironments(project.spec.pipeline, envs).filter((e) => e.inPipeline).at(-1)?.env.metadata.id ?? "";
  const [name, setName] = useState("");
  const [from, setFrom] = useState(canOrder ? last : "");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [made, setMade] = useState(false);
  const nameError = touched ? dnsLabelError(name, "name") : undefined;
  const body = { metadata: { name, ownerRefs: [{ kind: "Project", id }] }, spec: {} };

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (dnsLabelError(name, "name")) return;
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
        {envs.length > 0 && canOrder && (
          <SelectField
            id="env-from"
            label="Gets versions from"
            {...(ordered && !from ? { hint: "Nothing can be deployed there until it's in the order." } : {})}
            value={from}
            onChange={(e) => setFrom(e.target.value)}
            disabled={made}
            options={[{ value: "", label: ordered ? "Nothing yet" : "A new deploy" }, ...envs.map((e) => ({ value: e.metadata.id, label: e.metadata.name }))]}
          />
        )}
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
