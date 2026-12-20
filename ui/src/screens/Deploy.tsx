import { useEffect, useRef, useState, type FormEvent } from "react";
import { apiFetch, apiList, isShown, type ApiError, type NetworkError } from "../api/client";
import type { Application, Component, ConfigSchemas, Deployment, DeploymentOverrides, Environment, Project, Volume } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { KeyValueList, SafeLink } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { Icon } from "../components/Icon";
import { EnvironmentPipeline, type PipelineStage } from "../components/Pipeline";
import { FormFailure, RequestError } from "../components/RequestError";
import { SchemaForm } from "../components/SchemaForm";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { conditionKind, ReadyStatus, StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { action } from "../lib/permissions";
import { acceptsNewRelease, orderEnvironments, ownerOf, promotionTargets } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { fromFormState, schemaFields, toFormState, type SchemaFormState } from "../lib/schemaForm";
import { fromRows, listErrors, toRows, type SecretEnvRow } from "../lib/secretEnv";
import { defaultSecretFilesPath, fromFileRows, identityOn, mergeSecretFiles, mountPathError, toFileRows, type SecretFileRow } from "../lib/secretFiles";
import { putSpec } from "../lib/specWrite";
import { formatAge } from "../lib/time";
import { awaitingRestore, capital, fromSizeOverrides, sizeOverrideErrors, toSizeOverrides, type SizeOverrides } from "../lib/volumes";
import { SecretEnvDelivery, SecretEnvEditor } from "./SecretEnv";
import { IdentityState, SecretFilesDelivery, SecretFilesEditor } from "./SecretFiles";
import { VolumeSizesEditor, VolumeSummary } from "./VolumeFields";

const enc = encodeURIComponent;
export const compPath = (appId: string, id: string) => `/applications/${enc(appId)}/components/${enc(id)}`;
const configurePath = (appId: string, compId: string, depId: string) => `${compPath(appId, compId)}/deployments/${enc(depId)}/configure`;

/**
 * Where a workload's roles are assigned: its Project's access control,
 * with the add form filled in for the principal. A role there covers every
 * Secret in the Project; a Secret's own page assigns one Secret only.
 */
export const workloadAccessPath = (projectId: string, principalId: string) =>
  `/access?scope=${enc(`Project/${projectId}`)}&principalType=workload&principal=${enc(principalId)}`;

/** What one Environment runs, as the API reports it. */
export function runningRelease(d: Deployment): string | undefined {
  return d.status.release || undefined;
}

export interface DeployData {
  project: Project;
  envs: Environment[];
  /** This Component's Deployments, at most one per Environment. */
  deployments: Deployment[];
}

/** The Project, its Environments and this Component's Deployments, polled together. */
export function useDeployData(projectId: string | undefined, componentId: string) {
  return usePoll(
    async (s): Promise<DeployData | undefined> => {
      if (!projectId) return undefined;
      const [project, envs, all] = await Promise.all([
        apiFetch<Project>("GET", `/v1/projects/${enc(projectId)}`, undefined, s),
        apiList<Environment>(`/v1/environments?ownerId=${enc(projectId)}`, s),
        apiList<Deployment>("/v1/deployments", s),
      ]);
      return { project, envs, deployments: all.filter((d) => d.spec.component === componentId) };
    },
    5_000,
    `deploy-${projectId ?? ""}-${componentId}`,
  );
}

type Open =
  | { kind: "deploy"; env: string }
  | { kind: "promote"; env: string; d: Deployment; to: Environment }
  | { kind: "rollback"; env: string; d: Deployment; release: string }
  | { kind: "undeploy"; env: string; d: Deployment };

/**
 * DeployTab: the Project's environment pipeline for one Component (spec
 * 020), each Environment's release and state, and deploy, promote, roll
 * back and undeploy. The server enforces the pipeline; the console only
 * offers what it would accept.
 */
export function DeployTab({ app, comp }: { app: Application; comp: Component }) {
  const projectId = ownerOf(app.metadata, "Project");
  const data = useDeployData(projectId, comp.metadata.id);
  // An undeployed app's volumes stay, so they're shown without a Deployment too.
  const volumes = usePoll((s) => apiList<Volume>("/v1/volumes", s), 10_000, "deploy-volumes");
  const [open, setOpen] = useState<Open>();

  if (!projectId) {
    return (
      <EmptyState title="Not in a Project" action={<Link to="/projects">Go to projects</Link>}>
        This application isn't in a Project, so it has no Environments to deploy to. Applications created in a Project deploy through its pipeline.
      </EmptyState>
    );
  }
  if (data.error) return <RequestError error={data.error} what="environments" />;
  if (!data.data) return <LoadingState what="environments" />;
  const { project, envs, deployments } = data.data;
  if (envs.length === 0) return <EmptyState title="No environments yet">The Project has no Environments to deploy to.</EmptyState>;

  const pipeline = project.spec.pipeline;
  const names = new Map(envs.map((e) => [e.metadata.id, e.metadata.name]));
  const byEnv = new Map(deployments.map((d) => [ownerOf(d.metadata, "Environment") ?? "", d]));
  const done = () => {
    setOpen(undefined);
    data.refresh();
  };

  const stages: PipelineStage[] = orderEnvironments(pipeline, envs).map(({ env }) => {
    const id = env.metadata.id;
    const d = byEnv.get(id);
    return {
      id,
      name: env.metadata.name,
      status: d ? <ReadyStatus conditions={d.status.conditions} /> : <StatusText kind="unknown">Not deployed</StatusText>,
      promotesTo: promotionTargets(pipeline, id).map((t) => names.get(t) ?? t),
      body: (
        <EnvironmentStage
          app={app}
          comp={comp}
          env={env}
          d={d}
          envs={envs}
          project={project}
          volumes={(volumes.data ?? []).filter((v) => v.spec.component === comp.metadata.id && v.spec.environment === id)}
          open={open?.env === id ? open : undefined}
          setOpen={setOpen}
          onDone={done}
        />
      ),
    };
  });

  return (
    <section className="section" aria-labelledby="deploy-title">
      <h2 id="deploy-title" className="section-title">
        Environments
      </h2>
      {(pipeline?.paths?.length ?? 0) === 0 && <p className="field-hint">The Project has no pipeline, so each Environment is deployed on its own.</p>}
      <EnvironmentPipeline label={`Pipeline of ${project.metadata.name}`} stages={stages} />
      <ApiEquivalent request={{ method: "GET", path: `/v1/deployments` }} />
    </section>
  );
}

function EnvironmentStage({
  app,
  comp,
  env,
  d,
  envs,
  project,
  volumes,
  open,
  setOpen,
  onDone,
}: {
  app: Application;
  comp: Component;
  env: Environment;
  d: Deployment | undefined;
  envs: Environment[];
  project: Project;
  volumes: Volume[];
  open: Open | undefined;
  setOpen: (o: Open | undefined) => void;
  onDone: () => void;
}) {
  const id = env.metadata.id;
  const now = useNow();
  const access = usePermissions({ kind: "Environment", id });
  const canWrite = access.can(action("Deployment", "write"));
  const canDelete = access.can(action("Deployment", "delete"));
  const pipeline = project.spec.pipeline;
  const [rollTo, setRollTo] = useState("");

  const volumeItems = volumes.map((v): [string, React.ReactNode] => [`Volume ${v.spec.name ?? v.metadata.name}`, <VolumeSummary v={v} now={now} />]);

  if (!d) {
    // Data an earlier deployment left is attached again by the next one.
    const kept = volumeItems.length > 0 && (
      <>
        <KeyValueList items={volumeItems} />
        <p className="field-hint">{volumes.some(awaitingRestore) ? "A backup is restored into it once you deploy here." : "Its files are kept, unattached. Deploying here attaches them again."}</p>
      </>
    );
    const sources = (pipeline?.paths ?? []).filter((p) => p.to.includes(id)).map((p) => envs.find((e) => e.metadata.id === p.from)?.metadata.name ?? p.from);
    if (!acceptsNewRelease(pipeline, id)) return (
        <>
          {kept}
          <p className="field-hint">Nothing runs here yet. Promote a release from {sources.join(" or ")}.</p>
        </>
      );
    const body = { metadata: { name: comp.metadata.name, ownerRefs: [{ kind: "Environment", id }] }, spec: { component: comp.metadata.id } };
    const deploy = open?.kind === "deploy" ? (
      <ActionConfirm<Deployment>
        label={`Deploy to ${env.metadata.name}`}
        request={{ method: "POST", path: "/v1/deployments", body }}
        confirm="Deploy"
        busyLabel="Deploying…"
        onDone={onDone}
        onCancel={() => setOpen(undefined)}
      >
        <p>
          Deploy the latest release of {comp.metadata.name} to {env.metadata.name}?
        </p>
      </ActionConfirm>
    ) : canWrite ? (
      // Deploying creates a Deployment, so it's offered only to those who
      // may (ui/DESIGN.md "Permission-aware controls").
      <div className="form-actions">
        <button type="button" className="button button--primary" onClick={() => setOpen({ kind: "deploy", env: id })}>
          Deploy
        </button>
      </div>
    ) : (
      <p className="field-hint">Nothing runs here yet.</p>
    );
    return (
      <>
        {kept}
        {deploy}
      </>
    );
  }

  const running = runningRelease(d);
  const wanted = d.spec.release;
  const o = d.spec.overrides ?? {};
  const counts = [
    Object.keys(o.env ?? {}).length > 0 ? plural(Object.keys(o.env ?? {}).length, "variable") : "",
    (o.secretEnv?.length ?? 0) > 0 ? plural(o.secretEnv?.length ?? 0, "secret variable") : "",
    (o.secretFiles?.files?.length ?? 0) > 0 ? plural(o.secretFiles?.files?.length ?? 0, "secret file") : "",
    (o.volumes?.length ?? 0) > 0 ? plural(o.volumes?.length ?? 0, "volume size") : "",
    Object.keys(o.config ?? {}).length > 0 ? plural(Object.keys(o.config ?? {}).length, "setting") : "",
    Object.keys(o.traits ?? {}).length > 0 ? plural(Object.keys(o.traits ?? {}).length, "trait") : "",
  ].filter(Boolean);
  const history = d.status.history ?? [];
  // What the Deployment runs with: the Component's secret variables, each
  // replaced by an override of the same name (core/resource MergeSecretEnv).
  const secretVars = new Set([...(comp.spec.secretEnv ?? []), ...(o.secretEnv ?? [])].map((e) => e.env)).size;
  // ...and its secret files, merged the same way (MergeSecretFiles).
  const secretFiles = mergeSecretFiles(comp.spec.secretFiles, o.secretFiles).files.length;
  const volumesNotReady = d.status.conditions?.find((c) => c.type === "VolumesReady" && c.status !== "True");
  const changedAt = d.status.secretFiles?.valueChangedAt;

  return (
    <>
      <KeyValueList
        items={[
          [
            "Release",
            running ? (
              <span className="mono" translate="no">
                {running}
              </span>
            ) : (
              "None running yet"
            ),
          ],
          ...(wanted && wanted !== running
            ? [
                [
                  "Moving to",
                  <span className="mono" translate="no">
                    {wanted}
                  </span>,
                ] as [string, React.ReactNode],
              ]
            : []),
          ["Overrides", counts.length > 0 ? counts.join(", ") : "None"],
          ["Identity", <IdentityLine d={d} />],
          ...(secretVars > 0 ? [["Secret variables", <SecretEnvDelivery conditions={d.status.conditions} count={secretVars} />] as [string, React.ReactNode]] : []),
          ...(secretFiles > 0
            ? [
                [
                  "Secret files",
                  <>
                    <SecretFilesDelivery conditions={d.status.conditions} count={secretFiles} />
                    {changedAt && (
                      <span className="field-hint">
                        {" "}
                        Last value change: <time dateTime={changedAt}>{formatAge(changedAt, now)}</time>.
                      </span>
                    )}
                  </>,
                ] as [string, React.ReactNode],
              ]
            : []),
          ...volumeItems,
          ...(volumesNotReady ? [["Volumes", <StatusText kind={conditionKind(volumesNotReady)}>{capital(volumesNotReady.message || volumesNotReady.reason || "Not ready")}</StatusText>] as [string, React.ReactNode]] : []),
          ...(d.status.endpoints ?? []).map((e): [string, React.ReactNode] => [`Endpoint ${e.name}`, <SafeLink href={e.url} />]),
        ]}
      />

      {open?.kind === "promote" && (
        <ActionConfirm<Deployment>
          label={`Promote to ${open.to.metadata.name}`}
          request={{ method: "POST", path: `/v1/deployments/${d.metadata.id}/promote`, body: { to: open.to.metadata.id } }}
          confirm={`Promote to ${open.to.metadata.name}`}
          busyLabel="Promoting…"
          onDone={onDone}
          onCancel={() => setOpen(undefined)}
        >
          <p>
            Run release <span className="mono">{running}</span> in {open.to.metadata.name}? {open.to.metadata.name} keeps its own overrides.
          </p>
        </ActionConfirm>
      )}
      {open?.kind === "rollback" && (
        <ActionConfirm<Deployment>
          label={`Roll back ${env.metadata.name}`}
          request={{ method: "PUT", path: `/v1/deployments/${d.metadata.id}`, body: { ...d, spec: { ...d.spec, release: open.release } } }}
          confirm="Roll back"
          busyLabel="Rolling back…"
          onDone={onDone}
          onCancel={() => setOpen(undefined)}
        >
          <p>
            Run release <span className="mono">{open.release}</span> in {env.metadata.name} again? Its overrides stay as they are.
          </p>
        </ActionConfirm>
      )}
      {open?.kind === "undeploy" && (
        <DeleteConfirm
          target={{ kind: "Deployment", id: d.metadata.id, name: `${comp.metadata.name} in ${env.metadata.name}` }}
          cascade={false}
          noun="deployment"
          note={`${comp.metadata.name} stops running in ${env.metadata.name}. The component itself stays${volumes.length > 0 ? ", and so do its volumes there, with their files" : ""}.`}
          onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : onDone())}
          onCancel={() => setOpen(undefined)}
        />
      )}

      {!open && (
        <div className="rows">
          <div className="form-actions">
            {promotionTargets(pipeline, id).map((t) => {
              const to = envs.find((e) => e.metadata.id === t);
              return to ? <PromoteButton key={t} to={to} disabled={!running} onClick={() => setOpen({ kind: "promote", env: id, d, to })} /> : null;
            })}
            <Guarded allowed={canWrite} label="Configure" reason="Your roles here don't allow changing this deployment.">
              <Link className="button" to={configurePath(app.metadata.id, comp.metadata.id, d.metadata.id)}>
                Configure
              </Link>
            </Guarded>
            <Guarded allowed={false} label="Restart" reason="Restarting isn't available yet.">
              {null}
            </Guarded>
            <Guarded allowed={canDelete} label="Undeploy" reason="Your roles here don't allow undeploying.">
              <button type="button" className="button" onClick={() => setOpen({ kind: "undeploy", env: id, d })}>
                Undeploy
              </button>
            </Guarded>
          </div>
          {history.length > 0 && (
            <div className="row">
              <SelectField
                id={`rollback-${id}`}
                label="Roll back to"
                value={rollTo}
                onChange={(e) => setRollTo(e.target.value)}
                options={[{ value: "", label: "Choose a release" }, ...history.map((r) => ({ value: r, label: r }))]}
              />
              <Guarded allowed={canWrite} label="Roll back" reason="Your roles here don't allow changing this deployment.">
                <button type="button" className="button" disabled={rollTo === ""} onClick={() => setOpen({ kind: "rollback", env: id, d, release: rollTo })}>
                  Roll back
                </button>
              </Guarded>
            </div>
          )}
        </div>
      )}
    </>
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
        <>
          {" "}
          <span className="field-hint">
            Principal{" "}
            <span className="mono" translate="no">
              {principal}
            </span>
          </span>
        </>
      )}
    </>
  );
}

/** Promoting needs deployments write at the target Environment, so it's checked there. */
function PromoteButton({ to, disabled, onClick }: { to: Environment; disabled: boolean; onClick: () => void }) {
  const allowed = usePermissions({ kind: "Environment", id: to.metadata.id }).can(action("Deployment", "write"));
  const label = `Promote to ${to.metadata.name}`;
  return (
    <Guarded allowed={allowed} label={label} reason={`Your roles don't allow deploying to ${to.metadata.name}.`}>
      <button type="button" className="button button--primary" disabled={disabled} title={disabled ? "Nothing runs here yet to promote." : undefined} onClick={onClick}>
        {label}
      </button>
    </Guarded>
  );
}

const plural = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;

let rowKey = 5000;
const nextKey = () => rowKey++;
const envNameRE = /^[A-Za-z_][A-Za-z0-9_]*$/;

interface EnvRow {
  key: number;
  name: string;
  value: string;
}

/** Stored keys a schema form doesn't describe are kept, not dropped on save. */
function keepUndescribed(stored: Record<string, unknown> | undefined, schema: ConfigSchemas["environment"], values: Record<string, unknown>) {
  const described = new Set(schemaFields(schema).map((f) => f.path.split(".")[0]));
  const out = { ...values };
  for (const [k, v] of Object.entries(stored ?? {})) if (!described.has(k) && !(k in out)) out[k] = v;
  return out;
}

/**
 * DeploymentConfigure edits one Environment's overrides (spec 020):
 * environment variables, and the per-environment configuration and trait
 * settings as forms generated from the platform's schemas. The server
 * checks every value against the same schemas.
 */
export function DeploymentConfigure({ appId, compId, id }: { appId: string; compId: string; id: string }) {
  const [d, setD] = useState<Deployment>();
  const [envName, setEnvName] = useState<string>();
  const [names, setNames] = useState<{ app?: string; comp?: string }>({});
  const [schemas, setSchemas] = useState<ConfigSchemas>();
  const [schemaError, setSchemaError] = useState<ApiError | NetworkError>();
  const [loadError, setLoadError] = useState<ApiError | NetworkError>();
  const [env, setEnv] = useState<EnvRow[]>([]);
  const [secretEnv, setSecretEnv] = useState<SecretEnvRow[]>([]);
  const [identity, setIdentity] = useState(false);
  const [files, setFiles] = useState<SecretFileRow[]>([]);
  const [filesPath, setFilesPath] = useState("");
  const [sizes, setSizes] = useState<SizeOverrides>({});
  const [compSpec, setCompSpec] = useState<Component["spec"]>();
  const [projectId, setProjectId] = useState<string>();
  const [config, setConfig] = useState<SchemaFormState>({});
  const [traits, setTraits] = useState<Record<string, SchemaFormState>>({});
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const summary = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const ctrl = new AbortController();
    (async () => {
      const dep = await apiFetch<Deployment>("GET", `/v1/deployments/${enc(id)}`, undefined, ctrl.signal);
      const envId = ownerOf(dep.metadata, "Environment");
      const [e, s, app, comp] = await Promise.all([
        envId ? apiFetch<Environment>("GET", `/v1/environments/${enc(envId)}`, undefined, ctrl.signal).catch(() => undefined) : undefined,
        apiFetch<ConfigSchemas>("GET", `/v1/components/${enc(dep.spec.component)}/schemas`, undefined, ctrl.signal).catch((err) => {
          if (isShown(err)) setSchemaError(err);
          return undefined;
        }),
        apiFetch<Application>("GET", `/v1/applications/${enc(appId)}`, undefined, ctrl.signal).catch(() => undefined),
        apiFetch<Component>("GET", `/v1/components/${enc(dep.spec.component)}`, undefined, ctrl.signal).catch(() => undefined),
      ]);
      setNames({ ...(app ? { app: app.metadata.name } : {}), ...(comp ? { comp: comp.metadata.name } : {}) });
      const o = dep.spec.overrides ?? {};
      setD(dep);
      setEnvName(e?.metadata.name);
      setSchemas(s);
      setEnv(Object.entries(o.env ?? {}).map(([name, value]) => ({ key: nextKey(), name, value })));
      setSecretEnv(toRows(o.secretEnv));
      setIdentity(identityOn(dep.spec));
      setFiles(toFileRows(o.secretFiles));
      setFilesPath(o.secretFiles?.mountPath ?? "");
      setSizes(toSizeOverrides(o.volumes));
      setCompSpec(comp?.spec);
      setProjectId(app ? ownerOf(app.metadata, "Project") : undefined);
      setConfig(toFormState(s?.environment, o.config));
      setTraits(Object.fromEntries(Object.entries(s?.traits ?? {}).map(([t, schema]) => [t, toFormState(schema, o.traits?.[t])])));
    })().catch((err) => isShown(err) && setLoadError(err));
    return () => ctrl.abort();
  }, [id, appId]);

  if (loadError) return <RequestError error={loadError} what="deployment" />;
  if (!d) return <LoadingState what="the deployment" />;

  const o = d.spec.overrides ?? {};
  const cfg = fromFormState(schemas?.environment, config);
  const traitResults = Object.fromEntries(Object.entries(schemas?.traits ?? {}).map(([t, schema]) => [t, fromFormState(schema, traits[t] ?? {})]));
  // core/resource ValidateDeploymentSecretEnv: an override's secret
  // variable may replace the Component's secret variable, but no plain or
  // dependency variable in either layer; a plain override may not shadow
  // the Component's secret variable. Without the Component, the server
  // checks alone.
  const compSecret = new Set((compSpec?.secretEnv ?? []).map((e) => e.env));
  const taken = new Map<string, string>();
  for (const k of Object.keys(compSpec?.env ?? {})) taken.set(k, "a plain variable of the component");
  for (const dep of compSpec?.dependencies ?? []) taken.set(dep.env, "a dependency's address variable");
  for (const r of env) if (r.name !== "") taken.set(r.name, "a plain variable for this environment");
  const envErrors: Record<string, string> = {};
  const seen = new Set<string>();
  env.forEach((r, i) => {
    if (!envNameRE.test(r.name)) envErrors[`env-${i}`] = "Letters, digits and underscores, not starting with a digit.";
    else if (seen.has(r.name)) envErrors[`env-${i}`] = "Already set above.";
    else if (compSecret.has(r.name)) envErrors[`env-${i}`] = "This is a secret variable of the component: override it under secret variables instead.";
    seen.add(r.name);
  });
  const secretErrors = listErrors(secretEnv, taken);
  const pathError = mountPathError(filesPath.trim());
  const sizeErrors = sizeOverrideErrors(sizes);
  const errors: Record<string, string> = {};
  if (submitted) {
    for (const [k, v] of Object.entries(sizeErrors)) errors[`volume-${k}`] = v;
    Object.assign(errors, envErrors);
    if (pathError) errors["secretFiles-path"] = pathError;
    for (const [k, v] of Object.entries(secretErrors)) errors[`secretEnv-${k}`] = v;
    for (const [p, e] of Object.entries(cfg.errors)) errors[`config.${p}`] = e;
    for (const [t, r] of Object.entries(traitResults)) for (const [p, e] of Object.entries(r.errors)) errors[`trait.${t}.${p}`] = e;
  }

  // Without the schemas, what's stored is sent back unchanged: the server
  // re-checks only configuration that changed.
  const overrides: DeploymentOverrides = {};
  if (env.length > 0) overrides.env = Object.fromEntries(env.map((r) => [r.name, r.value]));
  if (secretEnv.length > 0) overrides.secretEnv = fromRows(secretEnv);
  const secretFiles = fromFileRows(files, filesPath);
  if (secretFiles) overrides.secretFiles = secretFiles;
  const volumes = fromSizeOverrides(sizes);
  if (volumes.length > 0) overrides.volumes = volumes;
  const config_ = schemas ? keepUndescribed(o.config, schemas.environment, cfg.values) : o.config;
  if (config_ && Object.keys(config_).length > 0) overrides.config = config_;
  const traits_ = schemas
    ? Object.fromEntries(Object.entries(traitResults).flatMap(([t, r]) => (Object.keys(r.values).length > 0 ? [[t, r.values]] : [])))
    : o.traits;
  if (traits_ && Object.keys(traits_).length > 0) overrides.traits = traits_;
  // Turning the identity off says None; one never set stays unset.
  const wasOn = identityOn(d.spec);
  const spec: Deployment["spec"] = { ...d.spec, overrides };
  if (identity) spec.identity = { type: "SystemAssigned" };
  else if (d.spec.identity) spec.identity = { type: "None" };
  const opened = d;
  const request: ApiRequest = { method: "PUT", path: `/v1/deployments/${id}`, body: { ...d, spec } };
  const principal = d.status.identity?.principalId;
  const compFiles = compSpec?.secretFiles?.files ?? [];
  const compDir = compSpec?.secretFiles?.mountPath || defaultSecretFilesPath;
  const back = `${compPath(appId, compId)}?tab=deploy`;
  const where = envName ?? "this environment";

  async function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    const invalid =
      Object.keys(envErrors).length > 0 ||
      pathError !== undefined ||
      Object.keys(secretErrors).length > 0 ||
      Object.keys(sizeErrors).length > 0 ||
      Object.keys(cfg.errors).length > 0 ||
      Object.values(traitResults).some((r) => Object.keys(r.errors).length > 0);
    if (invalid) {
      requestAnimationFrame(() => summary.current?.focus());
      return;
    }
    setBusy(true);
    setFailure(undefined);
    try {
      // A status write during a rollout isn't someone else's change.
      await putSpec(request.path, opened, spec);
      navigate(back);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  const errorCount = Object.keys(errors).length;
  return (
    <>
      <PageHeader
        crumbs={[
          { label: "Applications", to: "/applications" },
          { label: names.app ?? "Application", to: `/applications/${enc(appId)}` },
          { label: names.comp ?? "Component", to: back },
        ]}
        title={`Configure ${where}`}
      />
      <form className="form" onSubmit={submit} noValidate>
        <p>
          These settings apply in {where} only. Promoting a release here keeps them, and promoting from here doesn't carry them on.
        </p>
        {errorCount > 0 && (
          <div ref={summary} tabIndex={-1}>
            <Notice tone="danger">
              {errorCount === 1 ? "One field needs attention." : `${errorCount} fields need attention.`} Nothing was sent.
            </Notice>
          </div>
        )}

        <fieldset>
          <legend>Identity</legend>
          <div className="field">
            <label className="checkbox">
              <input type="checkbox" checked={identity} onChange={(e) => setIdentity(e.target.checked)} aria-describedby="identity-hint" />
              Give this deployment its own identity
            </label>
            <span id="identity-hint" className="field-hint">
              A workload principal that role assignments can name, and short-lived credentials its pods use with the secrets store, renewed by the platform.
              Each environment's deployment has its own (Azure: a system-assigned managed identity). It can hold Secrets User or Secrets Officer only.
            </span>
          </div>
          {wasOn && identity && (
            <KeyValueList
              items={[
                [
                  "Principal ID",
                  principal ? (
                    <span className="mono" translate="no">
                      {principal}
                    </span>
                  ) : (
                    "Not set yet"
                  ),
                ],
                ["Status", <IdentityState conditions={d.status.conditions} />],
                [
                  "Access",
                  projectId && principal ? (
                    <Link to={workloadAccessPath(projectId, principal)}>Assign it a role in the Project</Link>
                  ) : (
                    "Assign roles on a Secret's page, as a workload."
                  ),
                ],
              ]}
            />
          )}
          {!wasOn && identity && <p className="field-hint">Its principal ID is made when you save, and shown here. Then give it a role on the Secrets it needs.</p>}
          {wasOn && !identity && (
            <Notice>
              Turning it off removes the identity, every role assignment it holds, and what it made in the cluster and the secrets store. Its pods roll once. Turning
              it on again makes a new principal ID.
            </Notice>
          )}
        </fieldset>

        <fieldset>
          <legend>Environment variables</legend>
          <p className="field-hint">Set or replace the component's own variables here. Values are stored and shown in plain text.</p>
          <div className="rows">
            {env.map((r, i) => (
              <div className="row" key={r.key}>
                <TextField
                  id={`ovr-${r.key}-name`}
                  label="Name"
                  mono
                  value={r.name}
                  onChange={(e) => setEnv(env.map((x) => (x.key === r.key ? { ...x, name: e.target.value } : x)))}
                  {...(errors[`env-${i}`] ? { error: errors[`env-${i}`] } : {})}
                />
                <TextField id={`ovr-${r.key}-value`} label="Value" mono value={r.value} onChange={(e) => setEnv(env.map((x) => (x.key === r.key ? { ...x, value: e.target.value } : x)))} />
                <button type="button" className="button" aria-label={`Remove variable ${r.name || i + 1} from this form`} onClick={() => setEnv(env.filter((x) => x.key !== r.key))}>
                  Remove
                </button>
              </div>
            ))}
            <div>
              <button type="button" className="button" onClick={() => setEnv([...env, { key: nextKey(), name: "", value: "" }])}>
                <Icon name="plus" /> Add variable
              </button>
            </div>
          </div>
        </fieldset>

        <SecretEnvEditor
          idPrefix="ovr-senv"
          legend={`Secret variables for ${where}`}
          hint={
            compSecret.size > 0
              ? `The component sets ${[...compSecret].join(", ")} in every environment. Add one of those names to replace its Secret or key in ${where} only, or a new name to add one.`
              : `Set variables from Secrets' values in ${where} only. Values are never shown.`
          }
          rows={secretEnv}
          onChange={setSecretEnv}
          taken={taken}
          projectId={projectId}
          listErrors={submitted ? secretErrors : {}}
        />

        <SecretFilesEditor
          idPrefix="ovr-sfile"
          legend={`Secret files for ${where}`}
          hint={
            compFiles.length > 0
              ? `The component mounts ${compFiles.map((f) => f.name).join(", ")} in every environment. Add one of those names to replace its Secret or key in ${where} only, or a new name to add one.${identity ? "" : " Files need this deployment's identity: turn it on above."}`
              : `Mount Secrets' keys as files in ${where} only. Values never pass through Serendip or the cluster's store.${identity ? "" : " Files need this deployment's identity: turn it on above."}`
          }
          rows={files}
          onChange={setFiles}
          mountPath={filesPath}
          onMountPath={setFilesPath}
          mountHint={`Where the files go. Empty keeps the component's, ${compDir}.`}
          mountError={errors["secretFiles-path"]}
          projectId={projectId}
        />

        <VolumeSizesEditor where={where} volumes={compSpec?.volumes ?? []} sizes={sizes} onChange={setSizes} errors={submitted ? sizeErrors : {}} />

        {schemaError ? (
          <Notice>
            <p>
              The platform's settings couldn't be read ({schemaError.message}), so only environment variables can be changed now. Other settings are kept as
              they are.
            </p>
          </Notice>
        ) : (
          <>
            <fieldset>
              <legend>Settings</legend>
              <SchemaForm
                idPrefix="cfg"
                schema={schemas?.environment}
                state={config}
                errors={Object.fromEntries(Object.entries(errors).flatMap(([k, v]) => (k.startsWith("config.") ? [[k.slice(7), v]] : [])))}
                onChange={(p, v) => setConfig({ ...config, [p]: v })}
              />
            </fieldset>
            {Object.entries(schemas?.traits ?? {}).map(([t, schema]) => (
              <fieldset key={t}>
                <legend>Trait {t}</legend>
                <SchemaForm
                  idPrefix={`trait-${t}`}
                  schema={schema}
                  state={traits[t] ?? {}}
                  errors={Object.fromEntries(Object.entries(errors).flatMap(([k, v]) => (k.startsWith(`trait.${t}.`) ? [[k.slice(t.length + 7), v]] : [])))}
                  onChange={(p, v) => setTraits({ ...traits, [t]: { ...(traits[t] ?? {}), [p]: v } })}
                />
              </fieldset>
            ))}
          </>
        )}

        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Saving…" : "Save changes"}
          </button>
          <Link className="button" to={back}>
            Cancel
          </Link>
        </div>
        <ApiEquivalent request={request} />
      </form>
    </>
  );
}
