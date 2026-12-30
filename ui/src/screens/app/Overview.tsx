import { useState, type ReactNode } from "react";
import { ApiError, apiFetch, apiList, isShown, NetworkError } from "../../api/client";
import type { ActivityList, Application, Component, DependenciesView, Incident, LogLine, OverviewDeployment, Deployment, ProjectOverview, RuntimeObject } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { ConditionsTable, KeyValueList, SafeLink } from "../../components/Data";
import { Guarded } from "../../components/Guarded";
import { Icon } from "../../components/Icon";
import { Actions, type MenuItem } from "../../components/Menu";
import { Needs } from "../../components/Needs";
import { ReconciliationPath } from "../../components/ReconciliationPath";
import { FormFailure, RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { EnvironmentName, Expand } from "../../components/Small";
import { EmptyState, LoadingState } from "../../components/States";
import { ReadyStatus, StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { useSession } from "../../hooks/useSession";
import { actorName, knownFrom, placeText, titleOf } from "../../lib/activity";
import { cellState, type Need } from "../../lib/attention";
import { incidentName, incidentsOf, isOpen } from "../../lib/incidents";
import { useImagePorts } from "../../lib/imagePorts";
import { action, readLogs, readRuntime } from "../../lib/permissions";
import { acceptsNewRelease, mayPromoteTo, promotionTargets } from "../../lib/pipeline";
import { Link } from "../../lib/router";
import { putSpec } from "../../lib/specWrite";
import { capital, goBackTo, problemOf, runningRef, versionWords, type Problem } from "../../lib/rollout";
import { buildFailed, componentStages, firstRunStages } from "../../lib/stages";
import { formatAge } from "../../lib/time";
import { UpdatedLine } from "../common";
import { useAddEnvironment } from "../project/AddEnvironment";
import { useOrderChange } from "../project/Order";
import { appPath, inEnv, useOverview, useProject } from "./data";
import { noEarlier, notLinked, PromoteButton, PromoteTo, useReleaseActions, type Named } from "./Releases";
import { useAppDelete } from "./Settings";
import { Running } from "./Stream";
import { scrollable } from "../../lib/scrollable";

/** An address as people say it: no scheme, and no lone slash. */
const addressText = (url: string) => url.replace(/^https?:\/\//, "").replace(/\/$/, "");

const enc = encodeURIComponent;

/**
 * An app's Overview (spec 035 item 37): in one environment, whether it runs,
 * what's wrong in a sentence, and the one thing to do next; without one
 * chosen, every environment at a glance.
 */
export function AppOverview({ project, app, comp, env: chosen, updatedAt }: { project: string | undefined; app: Application; comp: Component; env: string | undefined; updatedAt: Date | undefined }) {
  const now = useNow();
  const id = comp.metadata.id;
  const name = comp.metadata.name;
  const overview = useOverview(project);
  const pipeline = useProject(project)?.spec.pipeline;
  const act = useReleaseActions({ project: project ?? "", comp, overview: overview.data, refresh: overview.refresh });
  const remove = useAppDelete(project, app, comp);
  const o = overview.data;
  // With one environment there's nothing to choose between.
  const env = chosen ?? (o?.environments.length === 1 ? o.environments[0]!.id : undefined);
  const inHere = usePermissions(env ? { kind: "Environment", id: env } : { kind: "Component", id });
  const canUndeploy = inHere.can(action("Deployment", "delete"));
  const canWriteHere = inHere.can(action("Deployment", "write"));
  const here = o?.environments.find((e) => e.id === env);
  const cells = o?.deployments.filter((d) => d.component === id) ?? [];
  const cell = here && cells.find((d) => d.environment === here.id);
  const page = (section: string) => appPath(project, app.metadata.id, id, section);

  const ordered = (pipeline?.paths ?? []).length > 0;
  const order = useOrderChange(project, overview.refresh);
  const targets = (here ? mayPromoteTo(pipeline, here.id, o!.environments.map((e) => e.id)) : []).flatMap((t) => o!.environments.find((e) => e.id === t) ?? []);
  const has = (env: Named) => {
    const there = cells.find((d) => d.environment === env.id);
    return cell?.release !== undefined && (there?.rollingOut?.release ?? there?.release) === cell.release;
  };
  const before = (e: Named) => (o?.environments ?? []).filter((x) => promotionTargets(pipeline, x.id).includes(e.id));
  // Those the order keeps this one from, so nobody has to guess why there's no button.
  const elsewhere = (o?.environments ?? []).flatMap((to) => (to.id === here?.id || targets.includes(to) || before(to).length === 0 ? [] : [{ to, from: before(to) }]));
  const more: MenuItem[] = [
    ...(cell && here
      ? [
          ...targets.filter(has).map((t) => ({ label: `Promote to ${t.name}`, reason: "It already runs this version." })),
          ...(ordered && elsewhere.length > 0 && order.allowed ? [{ label: "Change the order", onSelect: () => order.ask(`Now only ${elsewhere.map(({ to, from }) => `${from.map((e) => e.name).join(" or ")} promotes to ${to.name}`).join(", and ")}.`) }] : []),
          ...elsewhere.map(({ to, from }) => ({ label: `Promote to ${to.name}`, reason: `The project's order lets only ${from.map((e) => e.name).join(" or ")} promote there.` })),
          {
            label: "Roll back",
            onSelect: () => act.open({ kind: "rollback" as const, d: cell, env: here }),
            reason: goBackTo(cell).length === 0 ? noEarlier : canWriteHere ? undefined : canWriteHere === false ? "Your roles here don't allow changing this deployment." : "Checking your access…",
          },
          { label: "Settings here", to: page(`deployments/${enc(cell.id)}/configure`) },
          { label: "Restart", reason: "Not available yet." },
          { label: `Remove from ${here.name}`, danger: true, onSelect: () => act.open({ kind: "undeploy" as const, d: cell, env: here, volumes: (comp.spec.volumes?.length ?? 0) > 0 }), reason: canUndeploy === false ? "Your roles here don't allow removing it." : undefined },
        ]
      : []),
    // In a Project that's under its Settings.
    ...(project ? [] : [{ label: "Delete app", danger: true, onSelect: remove.ask, reason: remove.allowed === true ? undefined : remove.allowed === false ? remove.reason : "Checking your access…" }]),
  ];
  const state = cell && cellState(cell);
  const failing = state?.kind === "error" || state?.kind === "warn";
  // One environment may lead to several: each that doesn't run this version yet.
  // Without an order none of them is the next step, so the button doesn't stand out.
  const pending = targets.filter((t) => !has(t));
  // Its only environment: there's nowhere to promote to until there's another.
  // Only for someone who may add one: others may just not see the rest.
  const alone = o?.environments.length === 1;
  const add = useAddEnvironment(project, overview.refresh);
  const main =
    cell && here && failing && goBackTo(cell).length > 0 ? (
      <RollBackButton env={here} label={`Roll back${goBackTo(cell)[0]!.version ? ` to version ${goBackTo(cell)[0]!.version}` : ""}`} onClick={() => act.open({ kind: "rollback", d: cell, env: here })} />
    ) : cell && here && pending.length > 0 && state?.kind === "ok" ? (
      <PromoteTo targets={pending} d={cell} main={ordered} onPick={(to) => act.open({ kind: "promote", from: cell, fromEnv: here, to })} />
    ) : cell && here && alone && state?.kind === "ok" && add.allowed ? (
      <button type="button" className="button button--primary" onClick={() => add.ask(`${here.name} is this project's only environment. Add another to promote ${name} to it.`)}>
        Promote
      </button>
    ) : undefined;

  return (
    <>
      <PageHeader
        title={name}
        {...(state ? { status: <span role="status"><StatusText kind={state.kind}>{capital(state.word)}</StatusText></span> } : !project ? { status: <ReadyStatus conditions={comp.status.conditions} /> } : {})}
        actions={
          <Actions
            main={main}
            others={
              cell && (
                <Link className="button" to={page("logs")}>
                  Logs
                </Link>
              )
            }
            more={more}
          />
        }
        meta={
          <>
            {here && (
              <>
                In <EnvironmentName {...here} />
              </>
            )}{" "}
            {overview.error && <UpdatedLine at={overview.updatedAt} now={now} />}
            {o && <LastChange o={o} id={id} to={page("activity")} now={now} />}
          </>
        }
      />
      {act.dialog}
      {add.dialog}
      {order.dialog}
      {remove.dialog}
      {!project ? (
        <EmptyState title="Not in a Project" action={<Link to="/projects">Go to projects</Link>}>
          This app has no environments to run in. Apps made in a Project do.
        </EmptyState>
      ) : !o ? (
        overview.error ? (
          <RequestError error={overview.error} what="environments" />
        ) : (
          <LoadingState what="where it runs" />
        )
      ) : (
        <>
          {cell && here ? <InEnvironment key={cell.id} project={project} d={cell} comp={comp} page={page} now={now} /> : (here || cells.length === 0) && <NotHere o={o} cells={cells} env={here} pipeline={pipeline} open={act.open} name={name} order={order} />}
          {cells.length > 0 && <Elsewhere o={o} cells={cells} except={here?.id} page={page("")} now={now} />}
          <OpenIncidents comp={comp} project={project} now={now} />
        </>
      )}
      <Connections project={project} appId={app.metadata.id} id={id} />
      <Expand title="Technical details">
        <ReconciliationPath label="How far it got" stages={componentStages(comp, app)} />
        {cell?.ready && <ConditionsTable conditions={[cell.ready]} now={now} />}
        <ConditionsTable conditions={comp.status.conditions} now={now} />
        <KeyValueList
          items={[
            ["Component", <Mono>{id}</Mono>],
            ...(cell ? [["Deployment", <Mono>{cell.id}</Mono>] as [string, ReactNode], ["Release", <Mono>{cell.release ?? "None yet"}</Mono>] as [string, ReactNode]] : []),
            ...(cell?.rollingOut ? [["Moving to", <Mono>{cell.rollingOut.release}</Mono>] as [string, ReactNode]] : []),
            ...(comp.metadata.relationships ?? []).map((r): [string, ReactNode] => [r.type, <Mono>{`${r.targetKind} ${r.targetId}`}</Mono>]),
          ]}
        />
        <p className="field-hint">
          <UpdatedLine at={updatedAt} now={now} />
        </p>
      </Expand>
      {cell && (
        <Expand lazy key={cell.id} title="What the platform runs">
          <Running id={cell.id} />
        </Expand>
      )}
      <ApiEquivalent request={{ method: "GET", path: cell ? `/v1/deployments/${cell.id}` : `/v1/components/${id}` }} />
    </>
  );
}

/** Who last changed the app or where it runs, and what they did: the way to "who did this?" (J4). Serendip's own work isn't a change someone made. */
function LastChange({ o, id, to, now }: { o: ProjectOverview; id: string; to: string; now: Date }) {
  const me = useSession().data?.actor;
  const last = usePoll((s) => apiFetch<ActivityList>("GET", `/v1/activity?scope=Component/${enc(id)}&limit=1`, undefined, s), 30_000, `app-last-change-${id}`);
  const e = last.data?.entries?.[0];
  if (!e) return null;
  const known = knownFrom([e], o);
  const place = placeText(e, known);
  return (
    <span>
      Last change: <Link to={`${to}?item=${enc(e.id)}`}>{titleOf(e, known)}</Link>
      {place && ` ${place.replace(/^In/, "in")}`}, by {actorName(e.actor, me).replace(/^You$/, "you")}, <time dateTime={e.at}>{formatAge(e.at, now)}</time>
    </span>
  );
}

const Mono = ({ children }: { children: string }) => (
  <span className="mono" translate="no">
    {children}
  </span>
);

function RollBackButton({ env, label, onClick }: { env: Named; label: string; onClick: () => void }) {
  const allowed = usePermissions({ kind: "Environment", id: env.id }).can(action("Deployment", "write"));
  return (
    <Guarded allowed={allowed} label={label} reason={`Your roles don't allow changing what runs in ${env.name}.`}>
      <button type="button" className="button button--primary" onClick={onClick}>
        {label}
      </button>
    </Guarded>
  );
}

/** One environment: the problem first, then the few facts. */
function InEnvironment({ project, d, comp, page, now }: { project: string | undefined; d: OverviewDeployment; comp: Component; page: (section: string) => string; now: Date }) {
  // Nothing of it ran here when this opened: its first way to running is
  // shown, to the end.
  const [first] = useState(!d.release);
  const access = usePermissions({ kind: "Deployment", id: d.id });
  const canRead = access.can(readRuntime);
  const objects = usePoll(
    (s) => (canRead ? apiFetch<{ objects: RuntimeObject[] }>("GET", `/v1/deployments/${enc(d.id)}/runtime`, undefined, s) : Promise.resolve(undefined)),
    10_000,
    `app-runtime-${d.id}-${canRead}`,
  );
  const pods = objects.data?.objects.filter((x) => x.kind === "Pod");
  const problem = problemOf(d, objects.data?.objects);
  const state = cellState(d);
  return (
    <>
      {first && <ReconciliationPath label="Getting it running" stages={firstRunStages(comp, d, problem !== undefined && !problem.noRoom)} />}
      {first && buildFailed(comp) && !problem && (
        <section className="problem" aria-label="What's wrong">
          <p className="problem-what">Its build failed.</p>
          <Link className="button" to={page("builds")}>
            See the build
          </Link>
        </section>
      )}
      {first && state.kind === "ok" && (
        <p role="status">
          {comp.metadata.name} is running. {(d.endpoints ?? []).length === 0 && "It has no address, because no port is open to your network."}
        </p>
      )}
      {problem && <ProblemBox d={d} problem={problem} first={first} fix={problem.port ? { to: page("configuration"), label: "Change the port" } : problem.image && !comp.spec.source ? { to: page("configuration"), label: "Change the image" } : undefined} canLogs={access.can(readLogs)} why={`${page("logs")}?why=1`} now={now}>{problem.port && <PortFix project={project} d={d} comp={comp} />}</ProblemBox>}
      {!first && !problem && state.kind === "progress" && d.rollingOut && (
        <p role="status">
          Moving to {versionWords(d.rollingOut)}.{runningRef(d) && state.word === "in progress" && ` ${capital(versionWords(runningRef(d)))} runs until it's ready.`}
        </p>
      )}
      <dl className="facts">
        <div>
          <dt>Version</dt>
          <dd>{d.version ?? (d.release ? "Not numbered" : "None yet")}</dd>
        </div>
        {d.releasedAt && (
          <div>
            <dt>Deployed</dt>
            <dd>
              <time dateTime={d.releasedAt}>{formatAge(d.releasedAt, now)}</time>
            </dd>
          </div>
        )}
        {pods && pods.length > 0 && (
          <div>
            <dt>Instances</dt>
            <dd>
              {pods.filter((p) => p.health === "Healthy").length} of {pods.length} ready
            </dd>
          </div>
        )}
        {(d.endpoints ?? []).map((e, i) => (
          <div key={e.name}>
            <dt>{i === 0 ? "Address" : `Address ${e.name}`}</dt>
            <dd>
              <SafeLink href={e.url}>
                {addressText(e.url)} <Icon name="external" size={14} />
              </SafeLink>
            </dd>
          </div>
        ))}
      </dl>
    </>
  );
}

/**
 * One press for the usual cause: the app's only open port isn't the one its
 * image says. Offered only where saving also deploys: a version that was
 * promoted here stays as it is.
 */
function PortFix({ project, d, comp }: { project: string | undefined; d: OverviewDeployment; comp: Component }) {
  const id = comp.metadata.id;
  const [state, setState] = useState<"asked" | "saving" | "saved" | "stale">("asked");
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const allowed = usePermissions({ kind: "Component", id }).can(action("Component", "write"));
  const said = useImagePorts(project, comp.spec.source ? undefined : comp.spec.image, 0);
  const deployment = usePoll((s) => apiFetch<Deployment>("GET", `/v1/deployments/${enc(d.id)}`, undefined, s), 30_000, `port-fix-${d.id}`);
  const right = comp.spec.source ? comp.status.imagePort : typeof said === "object" && said.ports.length === 1 ? said.ports[0] : undefined;
  const ports = comp.spec.ports ?? [];
  const open = ports.filter((p) => p.expose);
  if (state === "stale") return <p role="status">Someone changed this app meanwhile, so nothing was saved.</p>;
  if (state === "saved") return <p role="status">Changed. A new version is on its way.</p>;
  if (!right || !allowed || !deployment.data || deployment.data.spec.release || open.length !== 1 || !open[0]!.port || ports.some((p) => p.port === right)) return null;
  const from = open[0]!;
  async function change() {
    setState("saving");
    setFailure(undefined);
    try {
      const now = await apiFetch<Component>("GET", `/v1/components/${enc(id)}`);
      // Someone may have changed it since this page read it: then what the image said no longer holds.
      if (now.spec.image !== comp.spec.image || !now.spec.ports?.some((p) => p.name === from.name && p.port === from.port)) {
        setState("stale");
        return;
      }
      const spec: Component["spec"] = { ...now.spec, ports: (now.spec.ports ?? []).map((p) => (p.name === from.name && p.port === from.port ? { ...p, port: right! } : p)) };
      await putSpec(`/v1/components/${enc(id)}`, now, spec);
      setState("saved");
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setState("asked");
    }
  }
  return (
    <>
      {failure && <FormFailure error={failure} />}
      <p>
        {!comp.spec.source && `Its image says it listens on ${right}. `}This changes it wherever the newest version runs.
      </p>
      <button type="button" className="button button--primary" disabled={state === "saving"} onClick={() => void change()}>
        Use port {right}
      </button>
    </>
  );
}

/** What's wrong, in one sentence; its own last words when it crashed; and what still runs. */
function ProblemBox({ d, problem, first, fix, canLogs, why, now, children }: { /** Where the answer to "why" is. */ why: string; children?: ReactNode; d: OverviewDeployment; problem: Problem; /** No version ran here before. */ first: boolean; /** Where it's put right, when that's known. */ fix: { to: string; label: string } | undefined; canLogs: boolean | undefined; now: Date }) {
  const ask = problem.crashed && canLogs === true;
  const last = usePoll(
    (s) => (ask ? apiFetch<{ lines: LogLine[] }>("GET", `/v1/deployments/${enc(d.id)}/logs?tailLines=5&previous=true`, undefined, s) : Promise.resolve(undefined)),
    60_000,
    `app-last-words-${d.id}-${ask}`,
  );
  const line = last.data?.lines?.filter((l) => l.line.trim() !== "").at(-1)?.line;
  const since = (problem.port ? d.answering : d.ready)?.lastTransitionTime;
  return (
    <section className="problem" aria-label="What's wrong">
      <p className="problem-what">
        {d.rollingOut && !first && `${capital(versionWords(d.rollingOut))} ${problem.noRoom ? "hasn't started yet" : "didn't start"}. `}
        {problem.what}
      </p>
      {line && <code translate="no">{line}</code>}
      <p>
        {problem.meanwhile}
        {since && (
          <span className="field-hint">
            {problem.meanwhile && " "}
            {problem.noRoom ? "The wait started" : "Started"} <time dateTime={since}>{formatAge(since, now)}</time>.
          </span>
        )}
      </p>
      {children}
      {fix && (
        <Link className="button" to={fix.to}>
          {fix.label}
        </Link>
      )}
      {!problem.noRoom && canLogs === true && (
        <Link className="button" to={why}>
          Why did it fail?
        </Link>
      )}
    </section>
  );
}

/** Nothing of it runs here, or anywhere: how to change that. */
function NotHere({ o, cells, env, pipeline, open, name, order }: { order: ReturnType<typeof useOrderChange>; o: ProjectOverview; cells: OverviewDeployment[]; env: Named | undefined; pipeline: Parameters<typeof promotionTargets>[0]; open: ReturnType<typeof useReleaseActions>["open"]; name: string }) {
  const first = o.environments.find((e) => acceptsNewRelease(pipeline, e.id));
  const target = env && acceptsNewRelease(pipeline, env.id) ? env : env ? undefined : first;
  const canWrite = usePermissions({ kind: "Environment", id: (target ?? env ?? first)?.id ?? "" }).can(action("Deployment", "write"));
  // It comes along the order versions move in: from what runs just before.
  const from = env && o.environments.find((e) => promotionTargets(pipeline, e.id).includes(env.id));
  const canFrom = usePermissions({ kind: "Environment", id: from?.id ?? "" }).can(action("Deployment", "write"));
  if (o.environments.length === 0)
    return (
      <EmptyState title="No environments yet" action={<Link to={`/projects/${enc(o.id)}/settings`}>Add an environment</Link>}>
        Apps run in an environment, such as development or production.
      </EmptyState>
    );
  if (target)
    return (
      <EmptyState
        title={env ? `Not running in ${env.name} yet` : "Not running anywhere yet"}
        action={
          canWrite ? (
            <button type="button" className="button button--primary" onClick={() => open({ kind: "deploy", env: target })}>
              Deploy to {target.name}
            </button>
          ) : undefined
        }
      />
    );
  const source = from && cells.find((d) => d.environment === from.id);
  const why = from ? `${env!.name} gets versions from ${from.name}, and ${name} doesn't run there.` : notLinked(env!.name);
  const changeOrder = order.allowed && (
    <button type="button" className="button" onClick={() => order.ask(why)}>
      Change the order
    </button>
  );
  return (
    <EmptyState
      title={`Not running in ${env!.name} yet`}
      action={
        source && from ? (
          <PromoteButton to={env!} d={source} onClick={() => open({ kind: "promote", from: source, fromEnv: from, to: env! })} />
        ) : from ? (
          <div className="form-actions">
            {acceptsNewRelease(pipeline, from.id) && canFrom && (
              <button type="button" className="button button--primary" onClick={() => open({ kind: "deploy", env: from })}>
                Deploy to {from.name}
              </button>
            )}
            {cells.length > 0 && changeOrder}
          </div>
        ) : (
          changeOrder
        )
      }
    >
      {source ? "" : why}
    </EmptyState>
  );
}

function Elsewhere({ o, cells, except, page, now }: { o: ProjectOverview; cells: OverviewDeployment[]; except: string | undefined; page: string; now: Date }) {
  const envs = o.environments.filter((e) => e.id !== except);
  if (envs.length === 0) return null;
  const title = except ? "Other environments" : "Environments";
  return (
    <section className="section" aria-labelledby="app-envs">
      <h2 id="app-envs" className="section-title">
        {title}
      </h2>
      <div className="table-wrap" ref={scrollable}>
        <table className="table">
          <caption className="visually-hidden">{title}</caption>
          <thead className="visually-hidden">
            <tr>
              <th scope="col">Environment</th>
              <th scope="col">Status</th>
              <th scope="col">Version</th>
              <th scope="col">Deployed</th>
            </tr>
          </thead>
          <tbody>
            {envs.map((e) => {
              const d = cells.find((x) => x.environment === e.id);
              const s = d && cellState(d);
              return (
                <tr key={e.id}>
                  <td>
                    <Link to={inEnv(page, e.id)}>
                      <EnvironmentName {...e} />
                    </Link>
                  </td>
                  <td>{s ? <StatusText kind={s.kind}>{capital(s.word)}</StatusText> : <span className="field-hint">Not deployed</span>}</td>
                  <td>{d?.version ? `Version ${d.version}` : ""}</td>
                  <td>{d?.releasedAt && <time dateTime={d.releasedAt}>{formatAge(d.releasedAt, now)}</time>}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </section>
  );
}

/** The open incidents this app is part of. Closed ones are on the incident list. */
function OpenIncidents({ comp, project, now }: { comp: Component; project: string; now: Date }) {
  const path = `/v1/incidents?ownerId=${enc(project)}&limit=500`;
  const list = usePoll((s) => apiList<Incident>(path, s), 30_000, `app-incidents-${project}`);
  const items = incidentsOf(list.data ?? [], "Component", comp.metadata.id)
    .filter((i) => isOpen(i.spec.status))
    .map((i): Need => ({ key: i.metadata.id, kind: i.spec.severity === "high" ? "error" : "warn", title: i.spec.title, detail: incidentName(i), at: i.status.openedAt, to: `/incidents/${enc(i.metadata.id)}`, rank: 0 }));
  if (list.error) return <RequestError error={list.error} what="incidents" />;
  if (items.length === 0) return null;
  return (
    <section className="section" aria-labelledby="app-incidents">
      <h2 id="app-incidents" className="section-title">
        Open incidents
      </h2>
      <Needs items={items} now={now} atFirst={3} />
    </section>
  );
}

/** What it calls, and what calls it, in its Application: declared, not observed. Nothing when there's none. */
function Connections({ project, appId, id }: { project: string | undefined; appId: string; id: string }) {
  const deps = usePoll((s) => apiFetch<Partial<DependenciesView>>("GET", `/v1/components/${enc(id)}/dependencies`, undefined, s), 15_000, `deps-${id}`);
  const calls = deps.data?.calls ?? [];
  const calledBy = deps.data?.calledBy ?? [];
  const some = calls.length + calledBy.length > 0;
  const comps = usePoll((s) => (some ? apiList<Component>(`/v1/components?ownerId=${enc(appId)}`, s) : Promise.resolve([])), 30_000, `deps-comps-${appId}-${some}`);
  if (deps.error) return <RequestError error={deps.error} what="connections" />;
  if (!some) return null;
  const link = (cid: string) => <Link to={appPath(project, appId, cid)}>{comps.data?.find((c) => c.metadata.id === cid)?.metadata.name ?? cid}</Link>;
  return (
    <section className="section" aria-labelledby="app-connections">
      <h2 id="app-connections" className="section-title">
        Connections
      </h2>
      <ul className="plain-list">
        {calls.map((l) => (
          <li key={`to-${l.to}-${l.env}`}>
            Calls {link(l.to)} on port {l.port}, address in <Mono>{l.env}</Mono>
          </li>
        ))}
        {calledBy.map((l) => (
          <li key={`from-${l.from}-${l.env}`}>
            Called by {link(l.from)} on port {l.port}
          </li>
        ))}
      </ul>
      <p>
        <Link to={project ? `/projects/${enc(project)}/applications/${enc(appId)}/topology` : `/applications/${enc(appId)}/topology`}>See the topology</Link>
      </p>
    </section>
  );
}
