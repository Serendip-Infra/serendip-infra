import { useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../../api/client";
import type { Environment, Project, PromotionPath } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { Guarded } from "../../components/Guarded";
import { SelectField } from "../../components/Field";
import { FormFailure, RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { EnvironmentName, say } from "../../components/Small";
import { LoadingState } from "../../components/States";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { action } from "../../lib/permissions";
import { orderEnvironments } from "../../lib/pipeline";
import { orderOf, orderProblem, pathsOf, routesOf, saveOrder, type Order } from "../../lib/promotion";
import { Budgets } from "../costs/Budgets";
import { AddEnvironment, direct } from "./AddEnvironment";
import { DeleteEnvironment, useWhyNotDelete } from "./DeleteEnvironment";
import { useProjectDelete } from "./DeleteProject";
import { EditEnvironment, useWhyNotEdit } from "./EditEnvironment";

const enc = encodeURIComponent;

export function ProjectSettings({ id }: { id: string }) {
  const project = usePoll((s) => apiFetch<Project>("GET", `/v1/projects/${enc(id)}`, undefined, s), 15_000, `settings-project-${id}`);
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(id)}`, s), 15_000, `settings-envs-${id}`);
  const access = usePermissions({ kind: "Project", id });
  const canAdd = access.can(action("Environment", "write"));
  const canOrder = access.can(action("Project", "write"));
  const remove = useProjectDelete(project.data);
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Environment>();
  const [editing, setEditing] = useState<Environment>();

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
          <OrderForm key={project.data.metadata.resourceVersion} project={project.data} envs={envs.data} canSave={canOrder === true} onSaved={refresh} onEdit={setEditing} onDelete={setDeleting} />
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
      {editing && <EditEnvironment env={editing} envs={envs.data} onSaved={refresh} onClose={() => setEditing(undefined)} />}
      {deleting && <DeleteEnvironment env={deleting} project={project.data} envs={envs.data} onCancel={() => setDeleting(undefined)} />}
    </>
  );
}

function OrderForm({ project, envs, canSave, onSaved, onEdit, onDelete }: { project: Project; envs: Environment[]; canSave: boolean; onSaved: () => void; onEdit: (env: Environment) => void; onDelete: (env: Environment) => void }) {
  const before = orderOf(project.spec.pipeline, envs);
  const [changes, setChanges] = useState<Order>({});
  const had = (project.spec.pipeline?.paths ?? []).length > 0;
  const [free, setFree] = useState(!had);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const order: Order = { ...before, ...changes };
  const nameOf = (id: string) => envs.find((e) => e.metadata.id === id)?.metadata.name ?? "another environment";
  const moved = Object.keys(changes).some((id) => changes[id]!.join() !== (before[id] ?? []).join());
  // With an order, an environment outside it gets nothing: the server refuses it.
  const ordered = Object.values(order).some((f) => f.length > 0);
  const outside = (id: string) => ordered && order[id]?.length === 0 && !Object.values(order).some((f) => f.includes(id));
  const changed = free ? had : moved || !had;
  const problem = !changed || free ? undefined : !ordered ? "Choose what at least one environment promotes from." : orderProblem(order, nameOf);
  const routes = free || orderProblem(order, nameOf) ? [] : routesOf(order);
  const paths = (now: PromotionPath[] | undefined) => (free ? [] : pathsOf(order, now));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setFailure(undefined);
    try {
      await saveOrder(project.metadata.id, paths);
      say("Order saved");
      onSaved();
    } catch (err) {
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }

  return (
    <form className="form" onSubmit={submit} aria-label="Promotion order">
      {canSave && envs.length > 1 && (
        <SelectField
          id="order-mode"
          label="Versions move"
          {...(free ? { hint: "Every environment also takes new versions directly, production too." } : {})}
          value={free ? "free" : "order"}
          onChange={(e) => setFree(e.target.value === "free")}
          disabled={busy}
          options={[
            { value: "order", label: "In an order" },
            { value: "free", label: "Between any environments" },
          ]}
        />
      )}
      {routes.length > 0 && (
        <ul className="plain-list" aria-label="How versions move">
          {routes.map((r) => (
            <li key={r.join()}>{r.map(nameOf).join(" → ")}</li>
          ))}
        </ul>
      )}
      {envs.length > 1 && <p className="field-hint">Promoting is up to you: open an app and press Promote.</p>}
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Name</th>
              {!free && <th scope="col">Promote from</th>}
              <th scope="col">
                <span className="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {orderEnvironments(project.spec.pipeline, envs).map(({ env }) => {
              const id = env.metadata.id;
              const several = (before[id] ?? []).length > 1 ? before[id]! : undefined;
              const from = order[id] ?? [];
              return (
                <tr key={id}>
                  <td>
                    <EnvironmentName name={env.metadata.name} production={env.spec.production} />
                  </td>
                  {!free && (<td>
                    {canSave ? (
                      <select className="input" aria-label={`Promote to ${env.metadata.name} from`} value={from.join(",")} disabled={busy} onChange={(e) => setChanges({ ...changes, [id]: e.target.value ? e.target.value.split(",") : [] })}>
                        <option value="">{outside(id) ? "Nowhere yet" : direct}</option>
                        {several && <option value={several.join(",")}>{several.map(nameOf).join(" or ")}</option>}
                        {envs.filter((o) => o.metadata.id !== id).map((o) => (
                          <option key={o.metadata.id} value={o.metadata.id}>
                            {o.metadata.name}
                          </option>
                        ))}
                      </select>
                    ) : (
                      from.map(nameOf).join(" or ") || (outside(id) ? "Nowhere yet" : direct)
                    )}
                    {outside(id) && <p className="field-hint">Choose one: until then, nothing can run here.</p>}
                  </td>)}
                  <td>
                    <RowActions env={env} project={project} onEdit={onEdit} onDelete={onDelete} />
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
            <button type="button" className="button" disabled={busy} onClick={() => {
                setChanges({});
                setFree(!had);
              }}>
              Undo
            </button>
          </div>
          <ApiEquivalent request={{ method: "PUT", path: `/v1/projects/${project.metadata.id}`, body: { metadata: project.metadata, spec: { ...project.spec, pipeline: { paths: paths(project.spec.pipeline?.paths) } } } }} />
        </>
      )}
    </form>
  );
}

function RowActions({ env, project, onEdit, onDelete }: { env: Environment; project: Project; onEdit: (env: Environment) => void; onDelete: (env: Environment) => void }) {
  const notEdit = useWhyNotEdit(env);
  const notDelete = useWhyNotDelete(env, project);
  return (
    <div className="form-actions">
      <button type="button" className="button" aria-label={`Edit ${env.metadata.name}`} disabled={notEdit !== undefined} title={notEdit} onClick={() => onEdit(env)}>
        Edit
      </button>
      <button type="button" className="button" aria-label={`Delete ${env.metadata.name}`} disabled={notDelete !== undefined} title={notDelete} onClick={() => onDelete(env)}>
        Delete
      </button>
    </div>
  );
}
