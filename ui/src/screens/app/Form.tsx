import { useEffect, useRef, useState, type FormEvent, type RefObject } from "react";
import { apiFetch, apiList, isShown, type ApiError, type NetworkError } from "../../api/client";
import type { Application, Component, Secret } from "../../api/types";
import { ApiEquivalent, type ApiRequest } from "../../components/ApiEquivalent";
import { SelectField, TextField } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { FormFailure, RequestError } from "../../components/RequestError";
import { Expand, say } from "../../components/Small";
import { LoadingState, Notice } from "../../components/States";
import { useOptional } from "../../hooks/useOptional";
import { usePoll } from "../../hooks/usePoll";
import { changeRepository, emptySource, fromSpec, isSSH, splitLink, takenBySpec, toSpec, validate, type ComponentFormState, type FormErrors, type SourceFields } from "../../lib/componentForm";
import { availability } from "../../lib/health";
import { ownerOf } from "../../lib/pipeline";
import { Link, navigate } from "../../lib/router";
import { defaultSecretFilesPath } from "../../lib/secretFiles";
import { putSpec } from "../../lib/specWrite";
import { SecretEnvEditor } from "../SecretEnv";
import { SecretFilesEditor } from "../SecretFiles";
import { VolumesEditor } from "../VolumeFields";
import { appPath } from "./data";

let rowKey = 1000;
const nextKey = () => rowKey++;

/** What waits under "Advanced": it opens by itself when it holds something, or something wrong. */
const isAdvanced = (key: string) => /^(path|dockerfile|secretFiles|volume)/.test(key);

export const emptyApp: ComponentFormState = { name: "", from: "image", image: "", source: emptySource, ports: [], env: [], secretEnv: [], secretFiles: [], secretFilesPath: "", volumes: [] };
export type Change = (patch: Partial<ComponentFormState>) => void;

/**
 * AppForm changes an app's configuration for every environment: its image
 * or source, ports and variables, and the rest under "Advanced". Its fields
 * are the ones a new app is made with (screens/NewApp.tsx).
 */
export function AppForm({ project, appId, id }: { project: string | undefined; appId: string; id: string }) {
  const [state, setState] = useState<ComponentFormState>(emptyApp);
  const [existing, setExisting] = useState<Component>();
  const [loadError, setLoadError] = useState<ApiError | NetworkError>();
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [advanced, setAdvanced] = useState(false);
  const errorSummary = useRef<HTMLDivElement>(null);
  const app = usePoll((s) => apiFetch<Application>("GET", `/v1/applications/${encodeURIComponent(appId)}`, undefined, s), 60_000, `form-app-${appId}`);

  useEffect(() => {
    const ctrl = new AbortController();
    apiFetch<Component>("GET", `/v1/components/${encodeURIComponent(id)}`, undefined, ctrl.signal)
      .then((c) => {
        setExisting(c);
        setState(fromSpec(c.metadata.name, c.spec));
        const s = c.spec;
        setAdvanced(Boolean(s.volumes?.length || s.secretFiles?.files?.length || s.source?.path || s.source?.dockerfile));
      })
      .catch((err) => isShown(err) && setLoadError(err));
    return () => ctrl.abort();
  }, [id]);

  // Dependencies have no field here (they're set through the API): kept as stored.
  const dependencies = existing?.spec.dependencies;
  const dependencyEnvs = (dependencies ?? []).map((d) => d.env);
  const errors: FormErrors = submitted ? validate(state, { creating: false, dependencyEnvs }) : {};
  const spec = { ...toSpec(state), ...(dependencies && dependencies.length > 0 ? { dependencies } : {}) };
  const request: ApiRequest = { method: "PUT", path: `/v1/components/${id}`, body: existing && { ...existing, spec } };

  if (loadError) return <RequestError error={loadError} what="app" />;
  if (!existing) return <LoadingState what="the configuration" />;

  const update: Change = (patch) => setState((s) => ({ ...s, ...patch }));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    const wrong = Object.keys(validate(state, { creating: false, dependencyEnvs }));
    if (wrong.length > 0 || !existing) {
      if (wrong.some(isAdvanced)) setAdvanced(true);
      requestAnimationFrame(() => errorSummary.current?.focus());
      return;
    }
    setBusy(true);
    setFailure(undefined);
    try {
      // An edit retries past a status-only change (lib/specWrite).
      await putSpec(request.path, existing, spec);
      say("Saved");
      navigate(appPath(project, appId, id));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  const projectId = app.data ? ownerOf(app.data.metadata, "Project") : undefined;
  return (
    <form className="form" onSubmit={submit} noValidate>
      <FieldsWrong ref={errorSummary} errors={errors} />
      <fieldset>
        <legend>Image</legend>
        <div className="rows">
          <label className="checkbox">
            <input type="radio" name="comp-from" checked={state.from === "image"} onChange={() => update({ from: "image" })} />
            A ready-made image
          </label>
          <label className="checkbox">
            <input type="radio" name="comp-from" checked={state.from === "source"} onChange={() => update({ from: "source" })} />
            Built from source in Git
          </label>
          <label className="checkbox">
            <input type="radio" name="comp-from" checked={state.from === "website"} onChange={() => update({ from: "website" })} />
            A plain website in Git
          </label>
          {state.from === "image" ? (
            <ImageField state={state} errors={errors} update={update} />
          ) : (
            <>
              <RepositoryField state={state} errors={errors} update={update} unchanged={sameSource(existing, state)} />
              {state.from === "website" && <HomePageField state={state} errors={errors} update={update} />}
              <SourceDetails state={state} errors={errors} update={update} />
            </>
          )}
        </div>
      </fieldset>

      <Ports state={state} errors={errors} update={update} />
      <Variables state={state} errors={errors} update={update} dependencyEnvs={dependencyEnvs} projectId={projectId} />

      <Expand title="Advanced" open={advanced}>
        {state.from !== "image" && <SourcePathFields state={state} errors={errors} update={update} />}
        <FilesAndVolumes state={state} errors={errors} update={update} projectId={projectId} />
      </Expand>

      {failure && <FormFailure error={failure} />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={busy}>
          {busy ? "Saving…" : "Save changes"}
        </button>
        <Link className="button" to={appPath(project, appId, id)}>
          Cancel
        </Link>
      </div>
      <ApiEquivalent request={request} />
    </form>
  );
}

/** How many fields are wrong, and that nothing was sent. It takes the focus. */
export function FieldsWrong({ ref, errors }: { ref: RefObject<HTMLDivElement | null>; errors: FormErrors }) {
  const n = Object.keys(errors).length;
  if (n === 0) return null;
  return (
    <div ref={ref} tabIndex={-1}>
      <Notice tone="danger">{n === 1 ? "One field needs attention." : `${n} fields need attention.`} Nothing was sent.</Notice>
    </div>
  );
}

interface Fields {
  state: ComponentFormState;
  errors: FormErrors;
  update: Change;
}
/** An error, only when there is one. */
const wrong = (message: string | undefined) => (message ? { error: message } : {});

export function ImageField({ state, errors, update, missing }: Fields & { /** Its registry has no such image. */ missing?: boolean }) {
  return <TextField id="comp-image" label="Image" hint="For example nginx:1.27." mono value={state.image} onChange={(e) => update({ image: e.target.value })} {...wrong(errors.image ?? (missing ? "Its registry has no such image or tag." : undefined))} required />;
}

export function Ports({ state, errors, update }: Fields) {
  return (
    <fieldset>
      <legend>Ports</legend>
      <div className="rows">
        {state.ports.length === 0 && <p className="field-hint">Add a port: an app can't run without one.</p>}
        {state.ports.map((p, i) => (
          <div className="row" key={p.key}>
            <TextField
              id={`port-${p.key}-name`}
              label="Port name"
              value={p.name}
              onChange={(e) => update({ ports: state.ports.map((x) => (x.key === p.key ? { ...x, name: e.target.value } : x)) })}
              {...(errors[`port-${i}-name`] ? { error: errors[`port-${i}-name`] } : {})}
            />
            <TextField
              id={`port-${p.key}-port`}
              label="Port"
              {...(state.from !== "image" && p.port.trim() === "" ? { hint: state.from === "website" ? "Empty: the port a website uses, 8080." : "Empty: the port its Dockerfile exposes." } : {})}
              inputMode="numeric"
              value={p.port}
              onChange={(e) => update({ ports: state.ports.map((x) => (x.key === p.key ? { ...x, port: e.target.value } : x)) })}
              {...(errors[`port-${i}-port`] ? { error: errors[`port-${i}-port`] } : {})}
            />
            <label className="checkbox">
              <input type="checkbox" checked={p.expose} onChange={(e) => update({ ports: state.ports.map((x) => (x.key === p.key ? { ...x, expose: e.target.checked } : x)) })} />
              Open to the internet or your network
            </label>
            <button type="button" className="button" aria-label={`Remove port ${p.name || i + 1} from this form`} onClick={() => update({ ports: state.ports.filter((x) => x.key !== p.key) })}>
              Remove
            </button>
          </div>
        ))}
        <div>
          <button type="button" className="button" onClick={() => update({ ports: [...state.ports, { key: nextKey(), name: "", port: "", expose: false }] })}>
            <Icon name="plus" /> Add port
          </button>
        </div>
      </div>
    </fieldset>
  );
}

/** Plain and secret variables. */
export function Variables({ state, errors, update, dependencyEnvs = [], projectId }: Fields & { dependencyEnvs?: string[]; projectId: string | undefined }) {
  return (
    <>
      <fieldset>
        <legend>Environment variables</legend>
        <p className="field-hint">Shown in plain text. Put passwords under secret variables.</p>
        <div className="rows">
          {state.env.map((v, i) => (
            <div className="row" key={v.key}>
              <TextField
                id={`env-${v.key}-name`}
                label="Name"
                mono
                value={v.name}
                onChange={(e) => update({ env: state.env.map((x) => (x.key === v.key ? { ...x, name: e.target.value } : x)) })}
                {...(errors[`env-${i}-name`] ? { error: errors[`env-${i}-name`] } : {})}
              />
              <TextField id={`env-${v.key}-value`} label="Value" mono value={v.value} onChange={(e) => update({ env: state.env.map((x) => (x.key === v.key ? { ...x, value: e.target.value } : x)) })} />
              <button type="button" className="button" aria-label={`Remove variable ${v.name || i + 1} from this form`} onClick={() => update({ env: state.env.filter((x) => x.key !== v.key) })}>
                Remove
              </button>
            </div>
          ))}
          <div>
            <button type="button" className="button" onClick={() => update({ env: [...state.env, { key: nextKey(), name: "", value: "" }] })}>
              <Icon name="plus" /> Add variable
            </button>
          </div>
        </div>
      </fieldset>

      <SecretEnvEditor
        idPrefix="comp-senv"
        legend="Secret variables"
        hint="Each takes one key of a Secret. The value is never shown."
        rows={state.secretEnv}
        onChange={(secretEnv) => update({ secretEnv })}
        taken={takenBySpec(state, dependencyEnvs)}
        projectId={projectId}
        listErrors={Object.fromEntries(Object.entries(errors).flatMap(([k, v]) => (k.startsWith("secretEnv-") && v ? [[k.slice(10), v]] : [])))}
      />
    </>
  );
}

/** Seldom needed: secrets as files, and storage. */
export function FilesAndVolumes({ state, errors, update, projectId }: Fields & { projectId: string | undefined }) {
  return (
    <>
      <SecretFilesEditor
        idPrefix="comp-sfile"
        legend="Secret files"
        hint="Each puts one key of a Secret in a file. The app needs the Secrets User role on it."
        rows={state.secretFiles}
        onChange={(secretFiles) => update({ secretFiles })}
        mountPath={state.secretFilesPath}
        onMountPath={(secretFilesPath) => update({ secretFilesPath })}
        mountHint={`Where the files go. Empty means ${defaultSecretFilesPath}.`}
        mountError={errors["secretFiles-path"]}
        projectId={projectId}
      />

      <VolumesEditor
        rows={state.volumes}
        onChange={(volumes) => update({ volumes })}
        errors={Object.fromEntries(Object.entries(errors).flatMap(([k, v]) => (k.startsWith("volume-") && v ? [[k.slice(7), v]] : [])))}
      />
      {errors["volume-ports"] && <p className="field-error">{errors["volume-ports"]}</p>}
    </>
  );
}

/** Whether the form's source is the one stored: the server doesn't recheck it then. */
function sameSource(c: Component | undefined, { source: f, from }: ComponentFormState): boolean {
  const s = c?.spec.source;
  if (!s) return false;
  return (
    s.repository === f.repository.trim() &&
    (s.branch ?? "") === f.branch.trim() &&
    (s.path ?? "") === f.path.trim() &&
    (from === "website" ? s.homePage === (f.homePage.trim() || "index.html") : !s.homePage && (s.dockerfile ?? "") === f.dockerfile.trim()) &&
    (s.credentialSecret ?? "") === f.credentialSecret &&
    Boolean(s.autoBuild) === f.autoBuild
  );
}

/**
 * The Git repository an app is built from (spec 022). A new or changed
 * source needs the builds package ready; the server refuses it otherwise,
 * so the form says so first.
 */
export function RepositoryField({ state, errors, update, unchanged = false }: Fields & { unchanged?: boolean }) {
  const opt = useOptional("build");
  const pkg = availability(opt.readiness);
  const { branch, path } = state.source;
  // What belonged to the repository that was here before.
  const [dropped, setDropped] = useState<SourceFields>();
  const from = [...(path.trim() ? [`the folder ${path.trim()}`] : []), ...(branch.trim() ? [`branch ${branch.trim()}`] : [])];
  return (
    <>
      {opt.loaded && pkg !== "ready" && !unchanged && (
        <Notice>
          Building needs the {opt.packageName} package, which {pkg === "installing" ? "is still installing" : pkg === "notReady" ? "isn't ready" : "isn't installed"}. <Link to="/packages">See packages</Link>
        </Notice>
      )}
      <TextField
        id="src-repository"
        label="Repository"
        hint={
          from.length > 0
            ? `Builds ${from.join(", ")}.`
            : "For example https://github.com/org/app. A link to a folder in it works too."
        }
        mono
        value={state.source.repository}
        onChange={(e) => {
          const next = changeRepository(state.source, e.target.value, dropped);
          setDropped(next.dropped);
          update({ source: next.source });
        }}
        onBlur={() => update({ source: splitLink(state.source) })}
        {...wrong(errors.repository)}
        required
      />
      {dropped && !branch && !path && !state.source.dockerfile && !state.source.homePage && (
        <p className="field-hint" role="status">
          Cleared, as it was the other repository's: {[dropped.path && `folder ${dropped.path}`, dropped.branch && `branch ${dropped.branch}`, dropped.dockerfile, dropped.homePage && `home page ${dropped.homePage}`].filter(Boolean).join(", ")}.{" "}
          <button
            type="button"
            className="link-button"
            onClick={() => {
              setDropped(undefined);
              update({ source: { ...state.source, branch: dropped.branch, path: dropped.path, dockerfile: dropped.dockerfile, homePage: dropped.homePage } });
            }}
          >
            Put it back
          </button>
        </p>
      )}
    </>
  );
}

/** The page a plain website opens with. Everything beside it is served too, so that's said. */
export function HomePageField({ state, errors, update }: Fields) {
  return (
    <TextField
      id="src-home"
      label="Home page (optional)"
      hint="Empty: index.html. Every file in the folder can be opened, except hidden ones."
      mono
      value={state.source.homePage}
      onChange={(e) => update({ source: { ...state.source, homePage: e.target.value } })}
      {...wrong(errors.homePage)}
    />
  );
}

/** The branch, a private repository's credential, and building each new commit. */
export function SourceDetails({ state, errors, update }: Fields) {
  const { source } = state;
  const onChange = (patch: Partial<SourceFields>) => update({ source: { ...source, ...patch } });
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "source-secrets");
  const known = secrets.data ?? [];
  // A Secret named already but not listed (not readable, or deleted) stays
  // selectable, so saving the form doesn't silently drop it.
  const options = [
    { value: "", label: "None: a public repository" },
    ...known.map((x) => ({ value: x.metadata.id, label: x.metadata.name })),
    ...(source.credentialSecret && !known.some((x) => x.metadata.id === source.credentialSecret) ? [{ value: source.credentialSecret, label: `Secret ${source.credentialSecret}` }] : []),
  ];
  return (
    <>
      <TextField id="src-branch" label="Branch (optional)" hint="Defaults to main." mono value={source.branch} onChange={(e) => onChange({ branch: e.target.value })} {...(errors.branch ? { error: errors.branch } : {})} />
      <SelectField
        id="src-credential"
        label="Credential"
        hint="For a private repository: a Secret with its login. You need permission to read its value."
        value={source.credentialSecret}
        onChange={(e) => onChange({ credentialSecret: e.target.value })}
        options={options}
      />
      {secrets.error && <p className="field-hint">The list of Secrets couldn't be read.</p>}
      <label className="checkbox">
        <input type="checkbox" checked={source.autoBuild} onChange={(e) => onChange({ autoBuild: e.target.checked })} />
        Build each new commit
      </label>
      <p className="field-hint">
        {source.autoBuild && isSSH(source.repository)
          ? "New commits can't be seen on an SSH URL. Use the https:// one, or start builds yourself."
          : "Checked every 5 minutes. No webhook needed."}
      </p>
    </>
  );
}

/** Where in the repository to build: seldom needed. */
export function SourcePathFields({ state, errors, update }: Fields) {
  const { source } = state;
  const onChange = (patch: Partial<SourceFields>) => update({ source: { ...source, ...patch } });
  return (
    <>
      <TextField
        id="src-path"
        label="Path (optional)"
        hint="The folder to build, inside the repository. Defaults to its root."
        mono
        value={source.path}
        onChange={(e) => onChange({ path: e.target.value })}
        {...(errors.path ? { error: errors.path } : {})}
      />
      {state.from === "source" && <TextField
        id="src-dockerfile"
        label="Dockerfile (optional)"
        hint="Relative to the path. Defaults to Dockerfile."
        mono
        value={source.dockerfile}
        onChange={(e) => onChange({ dockerfile: e.target.value })}
        {...(errors.dockerfile ? { error: errors.dockerfile } : {})}
      />}
    </>
  );
}
