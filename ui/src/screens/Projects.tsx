import { Suspense, useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../api/client";
import type { Application, Environment, Project, PromotionPath } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState } from "../components/States";
import { ReadyStatus } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll, type Poll } from "../hooks/usePoll";
import { Tabs } from "../components/Tabs";
import { accessPath, action } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { dnsLabelError, UpdatedLine } from "./common";
import { lazyNamed } from "../lib/lazy";

// The cost and delivery tabs load on demand (RP-164).
const ProjectCosts = lazyNamed(() => import("./Costs").then((m) => m.ProjectCosts));
const ProjectInsights = lazyNamed(() => import("./Insights").then((m) => m.ProjectInsights));

// Projects and their Environments (bug #401). A Project's Ready says its
// pipeline is in place on the platform; an Environment has no reconciler
// and no status, so none is shown for it (constitution 6).
// A Project is the
// subscription (ADR 0019), and an Environment the resource group a
// Component is deployed into; its pipeline is the order releases move
// through them. Before this, only the CLI and API could make either.

export const projectPath = (id: string) => `/projects/${encodeURIComponent(id)}`;

export function ProjectList() {
  const now = useNow();
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 15_000, "projects");
  // A Project has no owner, so creating one is decided at "/".
  const canCreate = usePermissions({}).can(action("Project", "write"));
  return (
    <>
      <PageHeader
        title="Projects"
        actions={
          canCreate && (
            <Link className="button button--primary" to="/projects/new">
              Create project
            </Link>
          )
        }
        meta={<UpdatedLine at={projects.updatedAt} now={now} />}
      />
      {projects.error ? (
        <RequestError error={projects.error} what="projects" />
      ) : !projects.data ? (
        <LoadingState what="projects" />
      ) : projects.data.length === 0 ? (
        <EmptyState title="No projects yet" action={canCreate ? <Link to="/projects/new">Create a project</Link> : undefined}>
          A project holds applications and the environments they deploy to, such as development and production. Create one before your first application.
        </EmptyState>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Status</th>
                <th scope="col">Created</th>
              </tr>
            </thead>
            <tbody>
              {projects.data.map((p) => (
                <tr key={p.metadata.id}>
                  <td>
                    <Link to={projectPath(p.metadata.id)}>{p.metadata.name}</Link>
                  </td>
                  <td>
                    <ReadyStatus conditions={p.status.conditions} />
                  </td>
                  <td>
                    <time dateTime={p.metadata.createdAt} title={p.metadata.createdAt}>
                      {formatAge(p.metadata.createdAt, now)}
                    </time>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

export function NewProject() {
  const [name, setName] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const nameError = touched ? dnsLabelError(name, "name") : undefined;
  const body = { metadata: { name }, spec: {} };

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (dnsLabelError(name, "name")) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const created = await apiFetch<Project>("POST", "/v1/projects", body);
      navigate(projectPath(created.metadata.id));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <>
      <PageHeader crumbs={[{ label: "Projects", to: "/projects" }]} title="Create project" />
      <form className="form" onSubmit={submit} noValidate>
        <TextField
          id="project-name"
          name="name"
          label="Name"
          hint="Lowercase letters, digits and hyphens, for example shop. Add its environments next."
          value={name}
          onChange={(e) => setName(e.target.value)}
          onBlur={() => setTouched(true)}
          {...(nameError ? { error: nameError } : {})}
          required
        />
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Creating…" : "Create project"}
          </button>
          <Link className="button" to="/projects">
            Cancel
          </Link>
        </div>
        <ApiEquivalent request={{ method: "POST", path: "/v1/projects", body }} />
      </form>
    </>
  );
}

/** withPromotion adds from → to to a pipeline's paths. */
export function withPromotion(paths: PromotionPath[] | undefined, from: string, to: string): PromotionPath[] {
  const out = (paths ?? []).map((p) => ({ from: p.from, to: [...p.to] }));
  const path = out.find((p) => p.from === from);
  if (path) {
    if (!path.to.includes(to)) path.to.push(to);
  } else {
    out.push({ from, to: [to] });
  }
  return out;
}

export function ProjectDetail({ id, tab = "overview" }: { id: string; tab?: string }) {
  const now = useNow();
  const project = usePoll((s) => apiFetch<Project>("GET", `/v1/projects/${encodeURIComponent(id)}`, undefined, s), 5_000, `project-${id}`);
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${encodeURIComponent(id)}`, s), 5_000, `project-envs-${id}`);
  const scope = { kind: "Project", id };
  const access = usePermissions(scope);
  const canAddEnv = access.can(action("Environment", "write"));
  const canDelete = access.can(action("Project", "delete"));
  const [deleting, setDeleting] = useState(false);

  if (project.error) return <RequestError error={project.error} what="project" action={<Link to="/projects">Back to projects</Link>} />;
  if (!project.data) return <LoadingState what="the project" />;
  const p = project.data;
  const nameOf = (envId: string) => envs.data?.find((e) => e.metadata.id === envId)?.metadata.name ?? envId;
  const promotesTo = (envId: string) => p.spec.pipeline?.paths?.find((path) => path.from === envId)?.to ?? [];

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Projects", to: "/projects" }]}
        title={p.metadata.name}
        status={
          <span role="status">
            <ReadyStatus conditions={p.status.conditions} />
          </span>
        }
        actions={
          <>
            <Link className="button" to={accessPath(scope)}>
              Access control (IAM)
            </Link>
            <Guarded allowed={canDelete} label="Delete project" reason="Your roles here don't allow deleting this project.">
              <button type="button" className="button" onClick={() => setDeleting(true)} disabled={deleting}>
                Delete project
              </button>
            </Guarded>
            <Link className="button button--primary" to="/applications/new">
              Create application
            </Link>
          </>
        }
        meta={<UpdatedLine at={project.updatedAt} now={now} />}
      />

      {deleting && (
        <DeleteConfirm
          target={{ kind: "Project", id, name: p.metadata.name }}
          cascade
          onDeleted={(approval) => navigate(approval ? `/approvals/${encodeURIComponent(approval)}` : "/projects")}
          onCancel={() => setDeleting(false)}
        />
      )}

      <Tabs
        label="Project sections"
        base={`/projects/${encodeURIComponent(id)}`}
        current={tab === "costs" || tab === "insights" ? tab : "overview"}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "costs", label: "Costs" },
          { id: "insights", label: "Insights" },
        ]}
      />
      {tab === "costs" ? (
        <Suspense fallback={<LoadingState what="costs" />}>
          <ProjectCosts id={id} />
        </Suspense>
      ) : tab === "insights" ? (
        <Suspense fallback={<LoadingState what="delivery insights" />}>
          <ProjectInsights id={id} />
        </Suspense>
      ) : (
        <ProjectOverview id={id} p={p} envs={envs} canAddEnv={canAddEnv} nameOf={nameOf} promotesTo={promotesTo} />
      )}
    </>
  );
}

function ProjectOverview({ id, p, envs, canAddEnv, nameOf, promotesTo }: { id: string; p: Project; envs: Poll<Environment[]>; canAddEnv: boolean | undefined; nameOf: (envId: string) => string; promotesTo: (envId: string) => string[] }) {
  const apps = usePoll((s) => apiList<Application>(`/v1/applications?ownerId=${encodeURIComponent(id)}`, s), 15_000, `project-apps-${id}`);
  return (
    <>
      <section className="section" aria-labelledby="project-envs">
        <h2 id="project-envs" className="section-title">
          Environments
        </h2>
        {envs.error ? (
          <RequestError error={envs.error} what="environments" />
        ) : !envs.data ? (
          <LoadingState what="environments" />
        ) : envs.data.length === 0 ? (
          <EmptyState title="No environments yet">Applications in this project deploy to its environments. Add the first one, such as development.</EmptyState>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Promotes to</th>
                </tr>
              </thead>
              <tbody>
                {envs.data.map((e) => (
                  <tr key={e.metadata.id}>
                    <td>{e.metadata.name}</td>
                    <td>{promotesTo(e.metadata.id).map(nameOf).join(", ") || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {canAddEnv && envs.data && <AddEnvironment project={p} envs={envs.data} />}
      </section>

      <section className="section" aria-labelledby="project-apps">
        <h2 id="project-apps" className="section-title">
          Applications
        </h2>
        {apps.error ? (
          <RequestError error={apps.error} what="applications" />
        ) : !apps.data ? (
          <LoadingState what="applications" />
        ) : apps.data.length === 0 ? (
          <EmptyState title="No applications yet">Create an application in this project to deploy along its pipeline.</EmptyState>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Status</th>
                </tr>
              </thead>
              <tbody>
                {apps.data.map((a) => (
                  <tr key={a.metadata.id}>
                    <td>
                      <Link to={`/applications/${encodeURIComponent(a.metadata.id)}`}>{a.metadata.name}</Link>
                    </td>
                    <td>
                      <ReadyStatus conditions={a.status.conditions} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </>
  );
}

/**
 * AddEnvironment creates an Environment in project and, when it's promoted
 * from another, adds that step to the project's pipeline (a second write:
 * if it fails, the Environment stays and the error says so).
 */
function AddEnvironment({ project, envs }: { project: Project; envs: Environment[] }) {
  const [name, setName] = useState("");
  const [from, setFrom] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [note, setNote] = useState("");
  const nameError = touched ? dnsLabelError(name, "name") : undefined;
  const body = { metadata: { name, ownerRefs: [{ kind: "Project", id: project.metadata.id }] }, spec: {} };

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (dnsLabelError(name, "name")) return;
    setBusy(true);
    setFailure(undefined);
    setNote("");
    let created: Environment;
    try {
      created = await apiFetch<Environment>("POST", "/v1/environments", body);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
      return;
    }
    if (from) {
      try {
        // Read it fresh: the version must be the current one.
        const current = await apiFetch<Project>("GET", `/v1/projects/${encodeURIComponent(project.metadata.id)}`);
        await apiFetch<Project>("PUT", `/v1/projects/${encodeURIComponent(project.metadata.id)}`, {
          metadata: current.metadata,
          spec: { ...current.spec, pipeline: { paths: withPromotion(current.spec.pipeline?.paths, from, created.metadata.id) } },
        });
      } catch (err) {
        if (isShown(err)) setFailure(err);
        setNote(`Environment ${name} was created, but the pipeline wasn't changed.`);
        setBusy(false);
        return;
      }
    }
    setName("");
    setFrom("");
    setTouched(false);
    setBusy(false);
  }

  return (
    <form className="form" onSubmit={submit} noValidate aria-label="Add environment">
      <h3 className="subsection-title">Add environment</h3>
      <TextField
        id="env-name"
        name="name"
        label="Name"
        hint="For example development, staging or production."
        value={name}
        onChange={(e) => setName(e.target.value)}
        onBlur={() => setTouched(true)}
        {...(nameError ? { error: nameError } : {})}
        required
      />
      {envs.length > 0 && (
        <SelectField
          id="env-from"
          label="Promoted from"
          hint="Releases reach it from this environment. None: a release can start here."
          value={from}
          onChange={(e) => setFrom(e.target.value)}
          options={[{ value: "", label: "None" }, ...envs.map((e) => ({ value: e.metadata.id, label: e.metadata.name }))]}
        />
      )}
      {note && <p role="status">{note}</p>}
      {failure && <FormFailure error={failure} />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={busy}>
          {busy ? "Adding…" : "Add environment"}
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: "/v1/environments", body }} />
    </form>
  );
}
