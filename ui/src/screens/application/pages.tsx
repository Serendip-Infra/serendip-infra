import { useState, type ReactNode } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { Application, Component, Project, ProjectOverview } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../../components/Data";
import { DeleteConfirm } from "../../components/Delete";
import { Actions } from "../../components/Menu";
import { Needs } from "../../components/Needs";
import { RequestError } from "../../components/RequestError";
import { DeleteSection, NameForm } from "../../components/Settings";
import { PageHeader } from "../../components/Shell";
import { Expand } from "../../components/Small";
import { EmptyState, LoadingState } from "../../components/States";
import { ReadyStatus, StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { applicationPath, componentPath, projectPath } from "../../lib/addresses";
import { cellState, projectNeeds } from "../../lib/attention";
import { action } from "../../lib/permissions";
import { ownerOf } from "../../lib/pipeline";
import { Link, navigate } from "../../lib/router";
import { provenance } from "../../lib/template";
import { formatAge } from "../../lib/time";
import { useOverview } from "../app/data";
import { dnsLabelError, UpdatedLine } from "../common";
import { Board } from "../project/Overview";
import { scrollable } from "../../lib/scrollable";

const enc = encodeURIComponent;

/** The part of a Project's overview that is one Application's. */
function only(o: ProjectOverview, id: string): ProjectOverview {
  const components = o.components.filter((c) => c.application === id);
  const own = new Set(components.map((c) => c.id));
  // An Incident is the Project's, so its alerts speak for themselves here.
  const alerts = o.attention.alerts.filter((a) => a.component && own.has(a.component)).map(({ incident: _incident, ...a }) => a);
  return {
    ...o,
    applications: o.applications.filter((a) => a.id === id),
    components,
    deployments: o.deployments.filter((d) => own.has(d.component)),
    attention: { firingAlerts: alerts.length, openIncidents: 0, alerts, incidents: [] },
  };
}

/** An Application's overview. It groups the apps that work together, inside one Project. */
export function ApplicationPage({ project, id }: { project: string | undefined; id: string }) {
  return (
    <InApplication project={project} id={id}>
      {(app, updatedAt, inProject) => <Overview project={inProject} app={app} updatedAt={updatedAt} />}
    </InApplication>
  );
}

/**
 * What every page of an Application starts with: the Application itself. Its
 * sections (Logs, Alerts, Delivery, Costs) are files of their own, loaded
 * with this one in a single step: a lazy part inside a lazy page would make
 * the first visit wait twice.
 */
export function InApplication({ project, id, children }: { project: string | undefined; id: string; children: (app: Application, updatedAt: Date | undefined, project: string, refresh: () => void) => ReactNode }) {
  const app = usePoll((s) => apiFetch<Application>("GET", `/v1/applications/${enc(id)}`, undefined, s), 15_000, `app-${id}`);
  if (app.error) return <RequestError error={app.error} what="group" action={<Link to={project ? projectPath(project) : "/projects"}>{project ? "Back to the project" : "All projects"}</Link>} />;
  if (!app.data) return <LoadingState what="the group" />;
  if (!project) return <WithoutProject app={app.data} />;
  return <>{children(app.data, app.updatedAt, project, app.refresh)}</>;
}

/** The apps in an Application. */
export const useApps = (id: string) => usePoll((s) => apiList<Component>(`/v1/components?ownerId=${enc(id)}`, s), 30_000, `app-comps-${id}`).data;

/** A group's settings: its name, and deleting it. */
export function GroupSettings({ project, id }: { project: string; id: string }) {
  return (
    <InApplication project={project} id={id}>
      {(app, _updatedAt, inProject, refresh) => <Settings project={inProject} app={app} onSaved={refresh} />}
    </InApplication>
  );
}

function Settings({ project, app, onSaved }: { project: string; app: Application; onSaved: () => void }) {
  const id = app.metadata.id;
  const overview = useOverview(project);
  const canWrite = usePermissions({ kind: "Application", id }).can(action("Application", "write"));
  const remove = useDelete(app, projectPath(project));
  const others = overview.data?.applications.filter((a) => a.id !== id) ?? [];
  return (
    <>
      <PageHeader title="Group settings" />
      <NameForm
        key={app.metadata.name}
        of={app}
        path={`/v1/applications/${enc(id)}`}
        problem={(name) => dnsLabelError(name, "name") ?? (others.some((a) => a.name === name) ? `This project already has a group named ${name}.` : undefined)}
        hint="Nothing restarts, and web addresses stay the same."
        allowed={canWrite}
        onSaved={() => {
          onSaved();
          overview.refresh();
        }}
      />
      <DeleteSection what="group" allowed={remove.allowed} reason={noDelete} onAsk={remove.ask}>
        Its apps go with it.
      </DeleteSection>
      {remove.dialog}
    </>
  );
}

const noDelete = "Your roles here don't allow deleting this group.";

function useDelete(app: Application, after: string) {
  const id = app.metadata.id;
  // Deleting an application takes everything it owns with it, so the
  // server also checks delete on each of those; this is only the first gate.
  const allowed = usePermissions({ kind: "Application", id }).can(action("Application", "delete"));
  const [asking, setAsking] = useState(false);
  return {
    allowed,
    ask: () => setAsking(true),
    more: [{ label: "Delete group", danger: true, onSelect: () => setAsking(true), reason: allowed === true ? undefined : allowed === false ? noDelete : "Checking your access…" }],
    dialog: asking && (
      <DeleteConfirm target={{ kind: "Application", id, name: app.metadata.name }} cascade onDeleted={(approval) => navigate(approval ? `/approvals/${enc(approval)}` : after)} onCancel={() => setAsking(false)} />
    ),
  };
}

function Overview({ project, app, updatedAt }: { project: string; app: Application; updatedAt: Date | undefined }) {
  const now = useNow();
  const id = app.metadata.id;
  const overview = useOverview(project);
  const canCreate = usePermissions({ kind: "Application", id }).can(action("Component", "write"));
  const o = overview.data && only(overview.data, id);
  const newApp = canCreate && (
    <Link className="button button--primary" to={applicationPath(project, id, "components/new")}>
      New app
    </Link>
  );
  return (
    <>
      <PageHeader title={app.metadata.name} actions={o && o.components.length > 0 && newApp} meta={app.spec.createdFrom && <Link to={`/templates/${enc(app.spec.createdFrom.template)}`}>{provenance(app.spec.createdFrom)}</Link>} />
      {!o ? (
        overview.error ? (
          <RequestError error={overview.error} what="apps" />
        ) : (
          <LoadingState what="the apps" />
        )
      ) : o.components.length === 0 ? (
        <EmptyState title="No apps yet" action={newApp || undefined} />
      ) : (
        <>
          <Needs items={projectNeeds(o)} now={now} />
          <Board o={o} now={now} />
        </>
      )}
      <Expand title="Technical details">
        <ConditionsTable conditions={app.status.conditions} now={now} />
        <KeyValueList
          items={[
            [
              "Application (its name in the API)",
              <span className="mono" translate="no">
                {id}
              </span>,
            ],
          ]}
        />
        <p className="field-hint">
          <UpdatedLine at={updatedAt} now={now} />
        </p>
      </Expand>
      <ApiEquivalent request={{ method: "GET", path: `/v1/applications/${id}` }} />
    </>
  );
}

/** One made through the API before every Application had a Project: it runs nowhere, so there's little to it. */
function WithoutProject({ app }: { app: Application }) {
  const id = app.metadata.id;
  const comps = usePoll((s) => apiList<Component>(`/v1/components?ownerId=${enc(id)}`, s), 30_000, `app-comps-${id}`);
  const remove = useDelete(app, "/applications");
  return (
    <>
      <PageHeader crumbs={[{ label: "App groups", to: "/applications" }]} title={app.metadata.name} status={<ReadyStatus conditions={app.status.conditions} />} actions={<Actions more={remove.more} />} />
      {remove.dialog}
      <EmptyState title="Not in a project" action={<Link to="/projects">Go to projects</Link>}>
        It has no environments, so its apps can't run. Make them again in a project.
      </EmptyState>
      {comps.error && <RequestError error={comps.error} what="apps" />}
      {(comps.data?.length ?? 0) > 0 && (
        <ul className="plain-list" aria-label="Apps">
          {comps.data!.map((c) => (
            <li key={c.metadata.id}>
              <Link to={`/applications/${enc(id)}/components/${enc(c.metadata.id)}`}>{c.metadata.name}</Link>
            </li>
          ))}
        </ul>
      )}
      <ApiEquivalent request={{ method: "GET", path: `/v1/applications/${id}` }} />
    </>
  );
}

/**
 * A Project's apps in one list. Which group an app is in shows only when
 * there's more than one: groups decide which apps can call each other.
 */
export function ProjectApplications({ project }: { project: string }) {
  const overview = useOverview(project);
  const canCreate = usePermissions({ kind: "Project", id: project }).can(action("Application", "write"));
  const o = overview.data;
  if (!o) return overview.error ? <RequestError error={overview.error} what="apps" /> : <LoadingState what="the apps" />;
  const newApp = canCreate && (
    <Link className="button button--primary" to={projectPath(project, "applications/new")}>
      New app
    </Link>
  );
  const grouped = o.applications.length > 1;
  const apps = [...o.components].sort((a, b) => a.name.localeCompare(b.name));
  const empty = grouped ? o.applications.filter((a) => !apps.some((c) => c.application === a.id)) : [];
  const groupOf = (id: string) => o.applications.find((a) => a.id === id);
  return (
    <>
      <PageHeader title="Apps" actions={(apps.length > 0 && newApp) || undefined} />
      {apps.length === 0 ? (
        <EmptyState title="No apps yet" action={newApp || undefined} />
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <thead>
              <tr>
                <th scope="col">App</th>
                <th scope="col">Runs in</th>
                {grouped && <th scope="col">Group</th>}
              </tr>
            </thead>
            <tbody>
              {apps.map((c) => {
                const group = groupOf(c.application);
                const runs = o.environments.flatMap((e) => {
                  const d = o.deployments.find((x) => x.component === c.id && x.environment === e.id);
                  return d ? [{ e, s: cellState(d) }] : [];
                });
                return (
                  <tr key={c.id}>
                    <td>
                      <Link to={componentPath(project, c.application, c.id)}>{c.name}</Link>
                    </td>
                    <td>
                      {runs.length === 0 ? (
                        <span className="field-hint">Not deployed</span>
                      ) : (
                        <span className="page-title-row">
                          {runs.map(({ e, s }) => (
                            <StatusText key={e.id} kind={s.kind}>
                              {s.kind === "ok" ? e.name : `${e.name}, ${s.word}`}
                            </StatusText>
                          ))}
                        </span>
                      )}
                    </td>
                    {grouped && <td>{group && <Link to={applicationPath(project, group.id)}>{group.name}</Link>}</td>}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {empty.length > 0 && (
        <p>
          Groups without apps:{" "}
          {empty.map((a, i) => (
            <span key={a.id}>
              {i > 0 && ", "}
              <Link to={applicationPath(project, a.id)}>{a.name}</Link>
            </span>
          ))}
        </p>
      )}
      {apps.length > 0 && (
        <p className="field-hint">
          {grouped ? "Apps in the same group can call each other." : <Link to={applicationPath(project, o.applications[0]!.id, "topology")}>See how they call each other</Link>}
        </p>
      )}
      <ApiEquivalent request={{ method: "GET", path: `/v1/projects/${project}/overview` }} />
    </>
  );
}

/** Every Application the caller can read, in any Project or none. */
export function ApplicationList() {
  const now = useNow();
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 15_000, "applications");
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "applications-projects");
  const canCreate = usePermissions({}).can(action("Application", "write"));
  const newApp = canCreate && (
    <Link className="button button--primary" to="/applications/new">
      New app
    </Link>
  );
  return (
    <>
      <PageHeader title="App groups" actions={apps.data && apps.data.length > 0 && newApp} />
      {apps.error ? (
        <RequestError error={apps.error} what="groups" />
      ) : !apps.data ? (
        <LoadingState what="groups" />
      ) : apps.data.length === 0 ? (
        <EmptyState title="No apps yet" action={newApp || undefined} />
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Group</th>
                <th scope="col">Project</th>
                <th scope="col">Created</th>
              </tr>
            </thead>
            <tbody>
              {apps.data.map((a) => {
                const project = ownerOf(a.metadata, "Project");
                return (
                  <tr key={a.metadata.id}>
                    <td>
                      <Link to={project ? applicationPath(project, a.metadata.id) : `/applications/${enc(a.metadata.id)}`}>{a.metadata.name}</Link>
                    </td>
                    <td>{project ? <Link to={projectPath(project)}>{projects.data?.find((p) => p.metadata.id === project)?.metadata.name ?? project}</Link> : "None"}</td>
                    <td>
                      <time dateTime={a.metadata.createdAt}>{formatAge(a.metadata.createdAt, now)}</time>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
