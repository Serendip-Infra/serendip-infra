import { useEffect, useRef, useState, type FormEvent } from "react";
import { apiFetch, isShown, type ApiError, type NetworkError } from "../../api/client";
import type { Application, Component, ConfigSchemas, Deployment, DeploymentOverrides, Environment } from "../../api/types";
import { ApiEquivalent, type ApiRequest } from "../../components/ApiEquivalent";
import { KeyValueList } from "../../components/Data";
import { TextField } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { FormFailure, RequestError } from "../../components/RequestError";
import { SchemaForm } from "../../components/SchemaForm";
import { Expand, say } from "../../components/Small";
import { LoadingState, Notice } from "../../components/States";
import { ownerOf } from "../../lib/pipeline";
import { Link, navigate } from "../../lib/router";
import { fromFormState, schemaFields, toFormState, type SchemaFormState } from "../../lib/schemaForm";
import { fromRows, listErrors, toRows, type SecretEnvRow } from "../../lib/secretEnv";
import { defaultSecretFilesPath, fromFileRows, identityOn, mountPathError, toFileRows, type SecretFileRow } from "../../lib/secretFiles";
import { putSpec } from "../../lib/specWrite";
import { fromSizeOverrides, sizeOverrideErrors, toSizeOverrides, type SizeOverrides } from "../../lib/volumes";
import { SecretEnvEditor } from "../SecretEnv";
import { IdentityState, SecretFilesEditor } from "../SecretFiles";
import { VolumeSizesEditor } from "../VolumeFields";
import { appPath, workloadAccessPath } from "./data";

const enc = encodeURIComponent;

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
 * EnvironmentForm edits what's different in one environment (spec 020):
 * variables and the platform's settings, and the rest under "Advanced", as
 * forms generated from the platform's schemas. The server checks every
 * value against the same schemas.
 */
export function EnvironmentForm({ project, appId, compId, id }: { project: string | undefined; appId: string; compId: string; id: string }) {
  const [d, setD] = useState<Deployment>();
  const [envName, setEnvName] = useState<string>();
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
  const [advanced, setAdvanced] = useState(false);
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
      setAdvanced(identityOn(dep.spec) || Boolean(o.secretFiles?.files?.length || o.volumes?.length || Object.keys(o.traits ?? {}).length));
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
  const back = appPath(project, appId, compId, "deployments");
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
      if (pathError || Object.keys(sizeErrors).length > 0 || Object.values(traitResults).some((r) => Object.keys(r.errors).length > 0)) setAdvanced(true);
      requestAnimationFrame(() => summary.current?.focus());
      return;
    }
    setBusy(true);
    setFailure(undefined);
    try {
      // A status write during a rollout isn't someone else's change.
      await putSpec(request.path, opened, spec);
      say("Saved");
      navigate(back);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  const errorCount = Object.keys(errors).length;
  return (
    <>
      <form className="form" onSubmit={submit} noValidate>
        <p>Only in {where}. Promoting a version here keeps these settings.</p>
        {errorCount > 0 && (
          <div ref={summary} tabIndex={-1}>
            <Notice tone="danger">
              {errorCount === 1 ? "One field needs attention." : `${errorCount} fields need attention.`} Nothing was sent.
            </Notice>
          </div>
        )}

        <fieldset>
          <legend>Environment variables</legend>
          <p className="field-hint">Added to the app's own, or replacing them. Shown in plain text.</p>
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
              ? `Everywhere it has ${[...compSecret].join(", ")}. Use the same name to replace one here.`
              : "Each takes one key of a Secret. The value is never shown."
          }
          rows={secretEnv}
          onChange={setSecretEnv}
          taken={taken}
          projectId={projectId}
          listErrors={submitted ? secretErrors : {}}
        />

        {schemaError ? (
          <Notice>
            <p>
              The platform's settings couldn't be read ({schemaError.message}). They're kept as they are.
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
          </>
        )}

        <Expand title="Advanced" open={advanced}>
          <fieldset>
            <legend>Identity</legend>
            <div className="field">
              <label className="checkbox">
                <input type="checkbox" checked={identity} onChange={(e) => setIdentity(e.target.checked)} aria-describedby="identity-hint" />
                Give it its own identity here
              </label>
              <span id="identity-hint" className="field-hint">
                So it can be given roles, such as Secrets User on a Secret.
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
                      "Give it a role on a secret's Access control page."
                    ),
                  ],
                ]}
              />
            )}
            {!wasOn && identity && <p className="field-hint">Its principal ID is made when you save. Then give it a role on the Secrets it needs.</p>}
            {wasOn && !identity && (
              <Notice>
                Turning it off removes the identity, every role assignment it holds, and its access to the secrets store. The app restarts once. Turning it on again
                makes a new identity.
              </Notice>
            )}
          </fieldset>
          <SecretFilesEditor
            idPrefix="ovr-sfile"
            legend={`Secret files for ${where}`}
            hint={
              compFiles.length > 0
                ? `Everywhere it has ${compFiles.map((f) => f.name).join(", ")}. Use the same name to replace one here.${identity ? "" : " Files need its own identity: turn it on above."}`
                : `Each puts one key of a Secret in a file.${identity ? "" : " Files need its own identity: turn it on above."}`
            }
            rows={files}
            onChange={setFiles}
            mountPath={filesPath}
            onMountPath={setFilesPath}
            mountHint={`Where the files go. Empty means ${compDir}.`}
            mountError={errors["secretFiles-path"]}
            projectId={projectId}
          />

          <VolumeSizesEditor where={where} volumes={compSpec?.volumes ?? []} sizes={sizes} onChange={setSizes} errors={submitted ? sizeErrors : {}} />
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
        </Expand>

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
