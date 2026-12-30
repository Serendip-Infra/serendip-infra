import { useState } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { Environment, Project } from "../../api/types";
import { Guarded } from "../../components/Guarded";
import { DeleteSection, NameForm } from "../../components/Settings";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { LoadingState } from "../../components/States";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { action } from "../../lib/permissions";
import { Budgets } from "../costs/Budgets";
import { dnsLabelError } from "../common";
import { AddEnvironment } from "./AddEnvironment";
import { DeleteEnvironment, useWhyNotDelete } from "./DeleteEnvironment";
import { useProjectDelete } from "./DeleteProject";
import { EditEnvironment, useWhyNotEdit } from "./EditEnvironment";
import { OrderForm } from "./Order";

const enc = encodeURIComponent;

export function ProjectSettings({ id }: { id: string }) {
  const project = usePoll((s) => apiFetch<Project>("GET", `/v1/projects/${enc(id)}`, undefined, s), 15_000, `settings-project-${id}`);
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(id)}`, s), 15_000, `settings-envs-${id}`);
  const all = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "overview-projects");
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
      <PageHeader title="Project settings" />
      <NameForm
        key={project.data.metadata.name}
        of={project.data}
        path={`/v1/projects/${enc(id)}`}
        problem={(name) => dnsLabelError(name, "name") ?? (all.data?.some((p) => p.metadata.id !== id && p.metadata.name === name) ? `There's already a project named ${name}.` : undefined)}
        hint="Nothing restarts. Its apps' addresses get the new name; the old ones keep working."
        allowed={canOrder}
        onSaved={refresh}
      />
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
          <OrderForm key={project.data.metadata.resourceVersion} project={project.data} envs={envs.data} canSave={canOrder === true} onSaved={refresh} actions={(env) => <RowActions env={env} project={project.data!} onEdit={setEditing} onDelete={setDeleting} />} />
        )}
      </section>
      {adding && <AddEnvironment project={project.data} envs={envs.data} canOrder={canOrder === true} onClose={() => setAdding(false)} onAdded={refresh} />}

      <Budgets projectId={id} />

      <DeleteSection what="project" allowed={remove.allowed} reason="Your roles here don't allow deleting this project." onAsk={remove.ask}>
        Everything in the project goes with it.
      </DeleteSection>
      {remove.dialog}
      {editing && <EditEnvironment env={editing} envs={envs.data} onSaved={refresh} onClose={() => setEditing(undefined)} />}
      {deleting && <DeleteEnvironment env={deleting} project={project.data} envs={envs.data} onCancel={() => setDeleting(undefined)} />}
    </>
  );
}

function RowActions({ env, project, onEdit, onDelete }: { env: Environment; project: Project; onEdit: (env: Environment) => void; onDelete: (env: Environment) => void }) {
  const notEdit = useWhyNotEdit(env);
  const notDelete = useWhyNotDelete(env, project);
  return (
    <>
      {env.spec.terminals && <span className="field-hint">Terminals allowed</span>}
      <button type="button" className="button button--quiet" aria-label={`Edit ${env.metadata.name}`} disabled={notEdit !== undefined} title={notEdit} onClick={() => onEdit(env)}>
        Edit
      </button>
      <button type="button" className="button button--quiet" aria-label={`Delete ${env.metadata.name}`} disabled={notDelete !== undefined} title={notDelete} onClick={() => onDelete(env)}>
        Delete
      </button>
    </>
  );
}
