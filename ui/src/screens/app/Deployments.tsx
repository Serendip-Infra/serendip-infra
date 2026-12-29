import type { ReactNode } from "react";
import { apiList } from "../../api/client";
import type { Application, Component, Deployment, Environment, OverviewDeployment, Project, Volume } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { KeyValueList, SafeLink } from "../../components/Data";
import { Actions, type MenuItem } from "../../components/Menu";
import { EnvironmentPipeline, type PipelineStage } from "../../components/Pipeline";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { Expand } from "../../components/Small";
import { EmptyState, LoadingState } from "../../components/States";
import { conditionKind, findCondition, StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { projectPath } from "../../lib/addresses";
import { cellState } from "../../lib/attention";
import { action } from "../../lib/permissions";
import { acceptsNewRelease, mayPromoteTo, orderEnvironments, promotionTargets } from "../../lib/pipeline";
import { Link } from "../../lib/router";
import { capital, goBackTo, problemOf, versionWords } from "../../lib/rollout";
import { identityOn, mergeSecretFiles } from "../../lib/secretFiles";
import { formatAge } from "../../lib/time";
import { awaitingRestore } from "../../lib/volumes";
import { SecretEnvDelivery } from "../SecretEnv";
import { IdentityState, SecretFilesDelivery } from "../SecretFiles";
import { VolumeSummary } from "../VolumeFields";
import { appPath, environmentOf, inEnv, useDeployData, useOverview } from "./data";
import { useOrderChange } from "../project/Order";
import { noEarlier, notLinked, PromoteTo, useReleaseActions } from "./Releases";

type Row = [string, ReactNode];
const plural = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;

/**
 * An app's Deployments: every environment in the order versions move, what
 * each runs, and moving a version on or back (spec 020). What needs a
 * person is said at once; the rest waits in "Details".
 */
export function AppDeployments({ project, app, comp }: { project: string; app: Application; comp: Component }) {
  const data = useDeployData(project, comp.metadata.id);
  const overview = useOverview(project);
  // An app that's gone from an environment leaves its volumes, so they're shown without a Deployment too.
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 10_000, "deploy-volumes");
  const refresh = () => (data.refresh(), overview.refresh());
  const act = useReleaseActions({ project, comp, overview: overview.data, refresh });
  const order = useOrderChange(project, refresh);
  const header = <PageHeader title="Deployments" />;

  if (!data.data)
    return (
      <>
        {header}
        {data.error ? <RequestError error={data.error} what="environments" /> : <LoadingState what="environments" />}
      </>
    );
  const { project: p, envs, deployments } = data.data;
  if (envs.length === 0)
    return (
      <>
        {header}
        <EmptyState title="No environments yet" action={<Link to={projectPath(project, "settings")}>Add an environment</Link>}>
          Apps run in an environment, such as development or production.
        </EmptyState>
      </>
    );
  const names = new Map(envs.map((e) => [e.metadata.id, e.metadata.name]));
  const pipeline = p.spec.pipeline;
  const stages: PipelineStage[] = orderEnvironments(pipeline, envs).map(({ env }) => {
    const id = env.metadata.id;
    const d = deployments.find((x) => environmentOf(x) === id);
    const cell = d && (overview.data?.deployments.find((x) => x.id === d.metadata.id) ?? asCell(d));
    const state = cell && cellState(cell);
    const to = promotionTargets(pipeline, id).map((t) => names.get(t) ?? t);
    return {
      id,
      name: env.metadata.name,
      status: state ? <StatusText kind={state.kind}>{capital(state.word)}</StatusText> : <StatusText kind="unknown">Not deployed</StatusText>,
      ...(!d && to.length > 0 ? { note: `Then ${to.join(", ")}` } : {}),
      body: (
        <Stage
          app={app}
          comp={comp}
          env={env}
          d={d}
          cell={cell}
          envs={envs}
          project={p}
          runs={(e) => deployments.find((x) => environmentOf(x) === e)?.status.release}
          volumes={(volumes.data ?? []).filter((v) => v.spec.component === comp.metadata.id && v.spec.environment === id)}
          act={act}
          order={order}
        />
      ),
    };
  });
  return (
    <>
      {header}
      {act.dialog}
      {order.dialog}
      <EnvironmentPipeline label={`Pipeline of ${p.metadata.name}`} stages={stages} />
      <ApiEquivalent request={{ method: "GET", path: "/v1/deployments" }} />
    </>
  );
}

/** A Deployment as the overview gives it, until the overview has it. Only the numbers are missing. */
export function asCell(d: Deployment): OverviewDeployment {
  const asked = d.spec.release || d.status.rollingOut;
  const answering = findCondition(d.status.conditions, "Answering");
  return {
    id: d.metadata.id,
    name: d.metadata.name,
    component: d.spec.component,
    environment: environmentOf(d),
    ...(d.status.release ? { release: d.status.release } : {}),
    ...(asked && asked !== d.status.release ? { rollingOut: { release: asked } } : {}),
    history: (d.status.history ?? []).map((release) => ({ release })),
    ready: findCondition(d.status.conditions, "Ready") ?? null,
    ...(answering ? { answering } : {}),
    ...(d.status.endpoints ? { endpoints: d.status.endpoints } : {}),
  };
}

function Stage({
  app,
  comp,
  env,
  d,
  cell,
  envs,
  project,
  runs,
  volumes,
  act,
  order,
}: {
  order: ReturnType<typeof useOrderChange>;
  app: Application;
  comp: Component;
  env: Environment;
  d: Deployment | undefined;
  cell: OverviewDeployment | undefined;
  envs: Environment[];
  project: Project;
  /** The release an environment runs, if any. */
  runs: (env: string) => string | undefined;
  volumes: Volume[];
  act: ReturnType<typeof useReleaseActions>;
}) {
  const now = useNow();
  const id = env.metadata.id;
  const here = { id, name: env.metadata.name };
  const access = usePermissions({ kind: "Environment", id });
  const canWrite = access.can(action("Deployment", "write"));
  const canDelete = access.can(action("Deployment", "delete"));
  const pipeline = project.spec.pipeline;
  const volumeRows = volumes.map((v): Row => [`Volume ${v.spec.name ?? v.metadata.name}`, <VolumeSummary v={v} now={now} />]);

  if (!d || !cell) {
    // Files an earlier deployment left are attached again by the next one.
    const kept = volumeRows.length > 0 && (
      <>
        <KeyValueList items={volumeRows} />
        <p className="field-hint">{volumes.some(awaitingRestore) ? "A backup is restored into it once you deploy here." : "Its files are kept. Deploying here attaches them again."}</p>
      </>
    );
    const sources = (pipeline?.paths ?? []).filter((p) => p.to.includes(id)).map((p) => envs.find((e) => e.metadata.id === p.from)?.metadata.name ?? p.from);
    return (
      <>
        {kept}
        {!acceptsNewRelease(pipeline, id) && sources.length === 0 ? (
          <>
            <p className="field-hint">{notLinked(env.metadata.name)}</p>
            {order.allowed && (
              <div className="form-actions">
                <button type="button" className="button" onClick={() => order.ask(notLinked(env.metadata.name))}>
                  Change the order
                </button>
              </div>
            )}
          </>
        ) : !acceptsNewRelease(pipeline, id) ? (
          <p className="field-hint">Nothing runs here yet. Promote a version from {sources.join(" or ")}.</p>
        ) : canWrite ? (
          <div className="form-actions">
            <button type="button" className="button button--primary" onClick={() => act.open({ kind: "deploy", env: here })}>
              Deploy
            </button>
          </div>
        ) : (
          <p className="field-hint">Nothing runs here yet.</p>
        )}
      </>
    );
  }

  const o = d.spec.overrides ?? {};
  const own = [
    [Object.keys(o.env ?? {}).length, "variable"],
    [o.secretEnv?.length ?? 0, "secret variable"],
    [o.secretFiles?.files?.length ?? 0, "secret file"],
    [o.volumes?.length ?? 0, "volume size"],
    [Object.keys(o.config ?? {}).length, "setting"],
    [Object.keys(o.traits ?? {}).length, "trait"],
  ].flatMap(([n, noun]) => (n ? [plural(n as number, noun as string)] : []));
  // What it runs with: the app's secret variables, each replaced by one of
  // the same name here (core/resource MergeSecretEnv), and its secret files,
  // merged the same way (MergeSecretFiles).
  const secretVars = new Set([...(comp.spec.secretEnv ?? []), ...(o.secretEnv ?? [])].map((e) => e.env)).size;
  const secretFiles = mergeSecretFiles(comp.spec.secretFiles, o.secretFiles).files.length;
  const changedAt = d.status.secretFiles?.valueChangedAt;
  const conditions = d.status.conditions;
  const failed = (type: string) => {
    const c = findCondition(conditions, type);
    return c !== undefined && conditionKind(c) !== "ok" && conditionKind(c) !== "progress";
  };
  const volumesNotReady = conditions?.find((c) => c.type === "VolumesReady" && c.status !== "True");
  // Each of these is a problem to see at once, or a detail to look up.
  const parts: Array<{ bad: boolean; row: Row }> = [
    { bad: identityOn(d.spec) && failed("IdentityReady"), row: ["Identity", <IdentityLine d={d} />] },
    ...(secretVars > 0 ? [{ bad: failed("SecretEnvDelivered"), row: ["Secret variables", <SecretEnvDelivery conditions={conditions} count={secretVars} />] as Row }] : []),
    ...(secretFiles > 0
      ? [
          {
            bad: failed("SecretFilesDelivered"),
            row: [
              "Secret files",
              <>
                <SecretFilesDelivery conditions={conditions} count={secretFiles} />
                {changedAt && (
                  <span className="field-hint">
                    {" "}
                    Last value change: <time dateTime={changedAt}>{formatAge(changedAt, now)}</time>.
                  </span>
                )}
              </>,
            ] as Row,
          },
        ]
      : []),
    ...(volumesNotReady ? [{ bad: true, row: ["Volumes", <StatusText kind={conditionKind(volumesNotReady)}>{capital(volumesNotReady.message || volumesNotReady.reason || "Not ready")}</StatusText>] as Row }] : []),
  ];
  const bad = parts.filter((x) => x.bad).map((x) => x.row);
  const fine = parts.filter((x) => !x.bad).map((x) => x.row);
  const problem = problemOf(cell, undefined);
  const page = inEnv(appPath(project.metadata.id, app.metadata.id, comp.metadata.id), id);
  const noWrite = canWrite === false ? "Your roles here don't allow changing this deployment." : undefined;
  const back = goBackTo(cell);
  // Pinned where new versions would otherwise come in by themselves.
  const pinned = Boolean(d.spec.release) && acceptsNewRelease(pipeline, id);
  const more: MenuItem[] = [
    { label: "Settings here", to: appPath(project.metadata.id, app.metadata.id, comp.metadata.id, `deployments/${encodeURIComponent(d.metadata.id)}/configure`), reason: noWrite },
    { label: "Roll back", onSelect: () => act.open({ kind: "rollback", d: cell, env: here }), reason: back.length === 0 ? noEarlier : noWrite },
    ...(pinned ? [{ label: "Run the newest version", onSelect: () => act.open({ kind: "latest", d: cell, env: here }), reason: noWrite }] : []),
    { label: "Restart", reason: "Not available yet." },
    { label: `Remove from ${env.metadata.name}`, danger: true, onSelect: () => act.open({ kind: "undeploy", d: cell, env: here, volumes: volumes.length > 0 }), reason: canDelete === false ? "Your roles here don't allow removing it." : undefined },
  ];
  return (
    <>
      <VersionLine d={cell} now={now} />
      {problem && (
        <p>
          <Link to={page}>See what's wrong</Link>
        </p>
      )}
      {pinned && <p className="field-hint">Stays on this version. New ones don't come in by themselves.</p>}
      {bad.length > 0 && <KeyValueList items={bad} />}
      <div className="form-actions">
        <Actions
          main={
            <PromoteTo
              // What already runs there has nowhere to go.
              targets={mayPromoteTo(pipeline, id, envs.map((e) => e.metadata.id)).flatMap((t) => {
                const to = envs.find((e) => e.metadata.id === t);
                return to && (!cell.release || runs(t) !== cell.release) ? [{ id: t, name: to.metadata.name, production: to.spec.production }] : [];
              })}
              d={cell}
              main={false}
              onPick={(to) => act.open({ kind: "promote", from: cell, fromEnv: here, to })}
            />
          }
          more={more}
        />
      </div>
      <Expand title="Details">
        <KeyValueList
          items={[
            ["Release", <Mono>{cell.release ?? "None yet"}</Mono>],
            ...(cell.rollingOut ? [["Moving to", <Mono>{cell.rollingOut.release}</Mono>] as Row] : []),
            ["Settings of its own", own.length > 0 ? own.join(", ") : "None"],
            ...fine,
            ...volumeRows,
            ...(d.status.endpoints ?? []).map((e): Row => [`Address ${e.name}`, <SafeLink href={e.url} />]),
          ]}
        />
      </Expand>
    </>
  );
}

const Mono = ({ children }: { children: string }) => (
  <span className="mono" translate="no">
    {children}
  </span>
);

/** "Version 12, deployed 3 days ago", and the one on its way. */
export function VersionLine({ d, now }: { d: OverviewDeployment; now: Date }) {
  return (
    <p>
      {d.release ? <strong>{d.version ? `Version ${d.version}` : "Running"}</strong> : "Nothing has run here yet"}
      {d.release && d.releasedAt && (
        <span className="field-hint">
          {" "}
          deployed <time dateTime={d.releasedAt}>{formatAge(d.releasedAt, now)}</time>
        </span>
      )}
      {d.rollingOut && <span className="field-hint">{`, moving to ${versionWords(d.rollingOut)}`}</span>}
    </p>
  );
}

/**
 * IdentityLine: whether the Deployment has its own identity, and whether it
 * works (IdentityReady). A turned-off identity keeps its principal ID until
 * its clean-up is done, and says so.
 */
function IdentityLine({ d }: { d: Deployment }) {
  const principal = d.status.identity?.principalId;
  if (!identityOn(d.spec)) return <>{principal ? "Off, being removed" : "Off"}</>;
  return (
    <>
      <IdentityState conditions={d.status.conditions} />
      {principal && (
        <span className="field-hint">
          {" "}
          Principal <Mono>{principal}</Mono>
        </span>
      )}
    </>
  );
}

