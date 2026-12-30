import { useState } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { CostAnswer, Environment, OverviewDeployment, Project, ProjectOverview, Volume } from "../../api/types";
import { Icon } from "../../components/Icon";
import { Actions, More } from "../../components/Menu";
import { Needs } from "../../components/Needs";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { EnvironmentName, Expand } from "../../components/Small";
import { EmptyState, LoadingState } from "../../components/States";
import { conditionKind, findCondition, ReadyStatus, statusIcon } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { componentPath, projectPath } from "../../lib/addresses";
import { cellState, projectNeeds } from "../../lib/attention";
import { money } from "../../lib/money";
import { accessPath, action } from "../../lib/permissions";
import { Link, navigate } from "../../lib/router";
import { formatAge } from "../../lib/time";
import { UpdatedLine } from "../common";
import { useAddEnvironment } from "./AddEnvironment";
import { DeleteEnvironment, useWhyNotDelete } from "./DeleteEnvironment";
import { EditEnvironment, useWhyNotEdit } from "./EditEnvironment";
import { scrollable } from "../../lib/scrollable";

const enc = encodeURIComponent;
const inEnv = (path: string, env: string) => `${path}?env=${enc(env)}`;
const version = (d: OverviewDeployment) => (d.version ? `v${d.version}` : "");

/**
 * A Project's Overview: every app against every environment, or with one
 * environment chosen, that environment's page (spec 035 item 32).
 */
export function ProjectOverviewPage({ id, env }: { id: string; env: string | undefined }) {
  const now = useNow();
  const data = usePoll((s) => apiFetch<ProjectOverview>("GET", `/v1/projects/${enc(id)}/overview`, undefined, s), 10_000, `overview-${id}`);
  // For its own state only. Someone with a role on one environment may not read it.
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "overview-projects");
  const access = usePermissions({ kind: "Project", id });
  const project = projects.data?.find((p) => p.metadata.id === id);
  const add = useAddEnvironment(id, data.refresh);

  if (data.data === undefined) return data.error ? <RequestError error={data.error} what="project" action={<Link to="/projects">All projects</Link>} /> : <LoadingState what="the project" />;
  const o = data.data;
  const envs = o.environments;
  const chosen = envs.find((e) => e.id === env);
  const name = o.name ?? "Shared with you";
  const ready = findCondition(project?.status.conditions, "Ready");
  const unwell = conditionKind(ready) === "error" || conditionKind(ready) === "warn";
  const newApp = access.can(action("Application", "write")) && (
    <Link className="button button--primary" to={projectPath(id, "applications/new")}>
      New app
    </Link>
  );
  const addEnv = add.allowed && (
    <button type="button" className="button button--primary" onClick={() => add.ask()}>
      Add environment
    </button>
  );
  return (
    <>
      <PageHeader
        title={chosen ? `${name}, ${chosen.name}` : name}
        status={unwell && <ReadyStatus conditions={project?.status.conditions} />}
        actions={<Actions main={envs.length > 0 && o.components.length > 0 && newApp} others={chosen && <EnvironmentMenu key={chosen.id} project={id} env={chosen.id} onSaved={data.refresh} />} />}
        meta={
          <>
            {unwell && ready?.message} {data.error && <UpdatedLine at={data.updatedAt} now={now} />}
          </>
        }
      />
      {add.dialog}
      <Needs items={projectNeeds(o, chosen?.id)} now={now} />
      {envs.length === 0 ? (
        <EmptyState title="No environments yet" action={addEnv || undefined}>
          Apps run in an environment, such as development or production.
        </EmptyState>
      ) : o.components.length === 0 ? (
        <EmptyState title="No apps yet" action={newApp || undefined} />
      ) : chosen ? (
        <EnvironmentView o={o} env={chosen} now={now} />
      ) : (
        <Board o={o} now={now} onAdd={add.allowed ? () => add.ask() : undefined} />
      )}
    </>
  );
}

/** What can be done with the environment that's shown. The project's settings list them all. */
function EnvironmentMenu({ project: id, env, onSaved }: { project: string; env: string; onSaved: () => void }) {
  const project = usePoll((s) => apiFetch<Project>("GET", `/v1/projects/${enc(id)}`, undefined, s).catch(() => undefined), 60_000, `settings-project-${id}`);
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(id)}`, s), 60_000, `settings-envs-${id}`);
  const [doing, setDoing] = useState<"edit" | "delete">();
  const it = envs.data?.find((e) => e.metadata.id === env);
  const notEdit = useWhyNotEdit(it);
  const notDelete = useWhyNotDelete(it, project.data);
  if (!it || !envs.data) return null;
  const saved = () => {
    envs.refresh();
    onSaved();
  };
  return (
    <>
      <More
        items={[
          { label: "Environment settings", onSelect: () => setDoing("edit"), reason: notEdit },
          { label: "Who has access", onSelect: () => navigate(accessPath({ kind: "Environment", id: env })) },
          { label: "Delete environment", danger: true, onSelect: () => setDoing("delete"), reason: notDelete },
        ]}
      />
      {doing === "edit" && <EditEnvironment env={it} envs={envs.data} onSaved={saved} onClose={() => setDoing(undefined)} />}
      {doing === "delete" && <DeleteEnvironment env={it} project={project.data} envs={envs.data} onCancel={() => setDoing(undefined)} />}
    </>
  );
}

export function Board({ o, now, onAdd }: { o: ProjectOverview; now: Date; /** Adds an environment. */ onAdd?: (() => void) | undefined }) {
  const at = new Map(o.deployments.map((d) => [`${d.component} ${d.environment}`, d]));
  const apps = [...o.components].sort((a, b) => a.name.localeCompare(b.name));
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table board">
        <caption className="visually-hidden">Which version of each app runs in each environment</caption>
        <thead>
          <tr>
            <th scope="col">App</th>
            {o.environments.map((e) => (
              <th scope="col" key={e.id}>
                <Link to={inEnv(projectPath(o.id), e.id)}>
                  <EnvironmentName {...e} />
                </Link>
              </th>
            ))}
            {onAdd && (
              <td className="board-add">
                <button type="button" className="icon-button" aria-label="Add environment" title="Add environment" onClick={onAdd}>
                  <Icon name="plus" size={18} />
                </button>
              </td>
            )}
          </tr>
        </thead>
        <tbody>
          {apps.map((c) => (
            <tr key={c.id}>
              <th scope="row">
                <Link to={componentPath(o.id, c.application, c.id)}>{c.name}</Link>
              </th>
              {o.environments.map((e) => {
                const d = at.get(`${c.id} ${e.id}`);
                if (!d)
                  return (
                    <td key={e.id}>
                      <Link className="board-cell board-cell--none" to={inEnv(componentPath(o.id, c.application, c.id), e.id)} aria-label={`${c.name} in ${e.name}: not deployed`}>
                        Not deployed
                      </Link>
                    </td>
                  );
                const { kind, word } = cellState(d);
                return (
                  <td key={e.id}>
                    <Link
                      className={`board-cell board-cell--${kind}`}
                      to={inEnv(componentPath(o.id, c.application, c.id), e.id)}
                      aria-label={`${c.name} in ${e.name}: ${d.version ? `version ${d.version}, ` : ""}${word}`}
                    >
                      <span className={`status status--${kind}`}>
                        <Icon name={statusIcon[kind]} className={kind === "progress" ? "spin" : undefined} />
                      </span>
                      <strong>{version(d) || word}</strong>
                      {d.releasedAt && <span className="field-hint">{formatAge(d.releasedAt, now)}</span>}
                    </Link>
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function EnvironmentView({ o, env, now }: { o: ProjectOverview; env: { id: string; name: string }; now: Date }) {
  const full = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(o.id)}`, s), 60_000, `env-list-${o.id}`);
  const volumes = usePoll((s) => apiList<Volume>(`/v1/volumes?ownerId=${enc(env.id)}`, s), 60_000, `env-volumes-${env.id}`);
  const costs = usePoll((s) => apiFetch<CostAnswer>("GET", `/v1/costs?scope=${enc(`Environment/${env.id}`)}`, undefined, s), 300_000, `env-costs-${env.id}`);
  const apps = o.deployments.flatMap((d) => {
    const c = d.environment === env.id && o.components.find((x) => x.id === d.component);
    return c ? [{ d, c }] : [];
  });
  apps.sort((a, b) => a.c.name.localeCompare(b.c.name));
  const resource = full.data?.find((e) => e.metadata.id === env.id);
  const protection = findCondition(resource?.status.conditions, "HighlyAvailable");
  const overrides = Object.entries(resource?.spec.capabilityOverrides ?? {});
  const cost = costs.data?.cost;
  return (
    <>
      {apps.length === 0 ? (
        <EmptyState
          title={`Nothing runs in ${env.name} yet`}
          action={
            <Link className="button" to={`${projectPath(o.id)}?env=`}>
              See all environments
            </Link>
          }
        >
          Open an app to deploy or promote it here.
        </EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <thead>
              <tr>
                <th scope="col">App</th>
                <th scope="col">Status</th>
                <th scope="col">Version</th>
                <th scope="col">Deployed</th>
              </tr>
            </thead>
            <tbody>
              {apps.map(({ d, c }) => {
                const { kind, word } = cellState(d);
                return (
                  <tr key={d.id}>
                    <td>
                      <Link to={inEnv(componentPath(o.id, c.application, c.id), env.id)}>{c.name}</Link>
                    </td>
                    <td>
                      <span className={`status status--${kind}`}>
                        <Icon name={statusIcon[kind]} className={kind === "progress" ? "spin" : undefined} />
                        {word[0]!.toUpperCase() + word.slice(1)}
                      </span>
                    </td>
                    <td>{version(d) || "—"}</td>
                    <td>{d.releasedAt ? <time dateTime={d.releasedAt}>{formatAge(d.releasedAt, now)}</time> : "—"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <dl className="facts">
        {resource?.status.availability && (
          <div>
            <dt>If a machine fails</dt>
            <dd>{resource.status.availability === "ha" ? "Keeps running" : "Stops: no protection"}</dd>
          </div>
        )}
        {volumes.data && (
          <div>
            <dt>Volumes</dt>
            <dd>{volumes.data.length || "None"}</dd>
          </div>
        )}
        {cost && (
          <div>
            <dt>Cost this month</dt>
            <dd>
              {cost.partial ? "At least " : ""}
              {money(cost.amount, costs.data?.currency)}
            </dd>
          </div>
        )}
      </dl>
      {(protection?.message || overrides.length > 0) && (
        <Expand title="Technical details">
          {protection?.message && <p>{protection.message}</p>}
          {overrides.length > 0 && (
            <dl className="kv">
              {overrides.map(([capability, provider]) => (
                <div className="kv-row" key={capability}>
                  <dt>{capability}</dt>
                  <dd>{provider}</dd>
                </div>
              ))}
            </dl>
          )}
        </Expand>
      )}
    </>
  );
}
