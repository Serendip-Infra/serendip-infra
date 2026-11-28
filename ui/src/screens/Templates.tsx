// Templates (spec 027 plan decision 12): the gallery, a template's page with
// its versions, and the create-from-template form with its preview. The
// server renders and checks everything; the form only gathers choices.
import { useMemo, useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, type NetworkError } from "../api/client";
import type { Application, Environment, FieldError, Project, Secret, Template, TemplateResult, TemplateUseRequest, TemplateVersion } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { SelectField, TextField } from "../components/Field";
import { FormFailure, RequestError } from "../components/RequestError";
import { SchemaForm } from "../components/SchemaForm";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePoll, useNow } from "../hooks/usePoll";
import { Link, navigate } from "../lib/router";
import { fromFormState, schemaFields, toFormState, type SchemaFormState } from "../lib/schemaForm";
import { useOptional } from "../hooks/useOptional";
import { availability } from "../lib/health";
import { previewItems, requiredCapability, sortErrors, splitParameters, templateTitle, templateRequest, type PreviewItem, type UseForm } from "../lib/template";
import { formatAge } from "../lib/time";
import { dnsLabelError, UpdatedLine } from "./common";

export const templatesPath = "/applications/templates";
const templatePath = (id: string) => `${templatesPath}/${encodeURIComponent(id)}`;
const crumbs = [
  { label: "Applications", to: "/applications" },
  { label: "Templates", to: templatesPath },
];

export function TemplateGallery() {
  const now = useNow();
  const list = usePoll((s) => apiList<Template>("/v1/templates", s), 60_000, "templates");
  return (
    <>
      <PageHeader crumbs={[{ label: "Applications", to: "/applications" }]} title="Templates" meta={<UpdatedLine at={list.updatedAt} now={now} />} />
      <p>A template creates an Application and its Components in one step, from a few parameters. Each resource is checked as if you made it by hand.</p>
      {list.error ? (
        <RequestError error={list.error} what="templates" />
      ) : !list.data ? (
        <LoadingState what="templates" />
      ) : list.data.length === 0 ? (
        <EmptyState title="No templates">There are no templates you can read.</EmptyState>
      ) : (
        <ul className="plain-list">
          {list.data.map((t) => (
            <li key={t.metadata.id} className="panel">
              <h2 className="subsection-title">
                <Link to={templatePath(t.metadata.id)}>{templateTitle(t)}</Link>
              </h2>
              <p className="field-hint">
                <span className="mono" translate="no">
                  {t.metadata.name}
                </span>
                {t.builtIn ? ", built in" : ""}
              </p>
              {t.spec.description && <p>{t.spec.description}</p>}
            </li>
          ))}
        </ul>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/templates" }} />
    </>
  );
}

const useTemplate = (id: string) => usePoll((s) => apiFetch<Template>("GET", `/v1/templates/${encodeURIComponent(id)}`, undefined, s), 60_000, `template-${id}`);
const useVersions = (id: string) => usePoll((s) => apiList<TemplateVersion>(`/v1/templates/${encodeURIComponent(id)}/versions`, s), 60_000, `template-versions-${id}`);

/** A parameter's one-line description on the template page. */
function parameterLine(name: string, s: { type?: string | string[]; default?: unknown; description?: string; "x-serendip-ref"?: string }, required: boolean): string {
  const type = s["x-serendip-ref"] === "Secret" ? "a Secret" : Array.isArray(s.type) ? s.type.join(" or ") : (s.type ?? "any");
  const parts = [`${name}: ${type}`, required ? "required" : s.default !== undefined ? `default ${JSON.stringify(s.default)}` : "optional"];
  return parts.join(", ") + (s.description ? `. ${s.description}` : "");
}

export function TemplateDetail({ id }: { id: string }) {
  const now = useNow();
  const t = useTemplate(id);
  const versions = useVersions(id);

  if (t.error) return <RequestError error={t.error} what="template" action={<Link to={templatesPath}>Back to templates</Link>} />;
  if (!t.data) return <LoadingState what="the template" />;
  const tpl = t.data;
  // Newest first on the page; the API lists oldest first.
  const vs = [...(versions.data ?? [])].reverse();

  return (
    <>
      <PageHeader
        crumbs={crumbs}
        title={templateTitle(tpl)}
        actions={
          vs.length > 0 && (
            <Link className="button button--primary" to={`${templatePath(id)}/create`}>
              Create from template
            </Link>
          )
        }
        meta={<UpdatedLine at={t.updatedAt} now={now} />}
      />
      <KeyValueList
        items={[
          ["Name", <span className="mono" translate="no">{tpl.metadata.name}</span>],
          ["Description", tpl.spec.description || "None"],
          ["Scope", tpl.builtIn ? "Built in: anyone signed in can read it" : tpl.metadata.ownerRefs?.[0] ? `${tpl.metadata.ownerRefs[0].kind} ${tpl.metadata.ownerRefs[0].id}` : "Platform-wide"],
        ]}
      />

      <section className="section" aria-labelledby="tpl-versions">
        <h2 id="tpl-versions" className="section-title">
          Versions
        </h2>
        {versions.error ? (
          <RequestError error={versions.error} what="versions" />
        ) : !versions.data ? (
          <LoadingState what="versions" />
        ) : vs.length === 0 ? (
          <EmptyState title="No versions yet">A template is used through a published version. Publish one through the API or the CLI.</EmptyState>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Version</th>
                  <th scope="col">Parameters</th>
                  <th scope="col">Makes</th>
                  <th scope="col">Published</th>
                </tr>
              </thead>
              <tbody>
                {vs.map((v) => {
                  const props = Object.entries(v.spec.parameters?.properties ?? {});
                  const required = new Set(v.spec.parameters?.required ?? []);
                  const comps = v.spec.body.components.map((c) => String(c.name ?? "?"));
                  return (
                    <tr key={v.metadata.id}>
                      <td>
                        <span className="mono" translate="no">
                          {v.spec.version}
                        </span>
                        {v.latest ? " (latest)" : ""}
                      </td>
                      <td>
                        {props.length === 0 ? (
                          "None"
                        ) : (
                          <ul className="plain-list">
                            {props.map(([name, s]) => (
                              <li key={name}>{parameterLine(name, s, required.has(name))}</li>
                            ))}
                          </ul>
                        )}
                      </td>
                      <td>
                        {comps.length === 1 ? "1 Component" : `${comps.length} Components`}: <span className="mono">{comps.join(", ")}</span>
                        {v.spec.body.requires?.length ? `. Needs the ${v.spec.body.requires.join(", ")} package.` : ""}
                      </td>
                      <td>
                        {v.builtIn ? (
                          "With Serendip"
                        ) : (
                          <time dateTime={v.metadata.createdAt} title={v.metadata.createdAt}>
                            {formatAge(v.metadata.createdAt, now)}
                          </time>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <ApiEquivalent request={{ method: "GET", path: `/v1/templates/${id}/versions` }} />
    </>
  );
}

const emptyForm: UseForm = { version: "", project: "", target: "new", applicationName: "", application: "", prefix: "", environment: "" };

export function CreateFromTemplate({ id }: { id: string }) {
  const t = useTemplate(id);
  const versions = useVersions(id);
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "tpl-projects");
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "tpl-secrets");
  const [form, setForm] = useState<UseForm>(emptyForm);
  const apps = usePoll(
    (s) => apiList<Application>(form.project ? `/v1/applications?ownerId=${encodeURIComponent(form.project)}` : "/v1/applications", s),
    60_000,
    `tpl-apps-${form.project}`,
  );
  const envs = usePoll(
    (s) => (form.project ? apiList<Environment>(`/v1/environments?ownerId=${encodeURIComponent(form.project)}`, s) : Promise.resolve<Environment[]>([])),
    60_000,
    `tpl-envs-${form.project}`,
  );

  const all = versions.data ?? [];
  const latest = all.find((v) => v.latest) ?? all[all.length - 1];
  const version = (form.version ? all.find((v) => v.spec.version === form.version) : undefined) ?? latest;
  const { plain, secrets: secretParams } = useMemo(() => splitParameters(version?.spec.parameters), [version]);

  // Parameter fields start at their defaults, so what's sent is what's shown.
  const [params, setParams] = useState<{ version: string; state: SchemaFormState } | undefined>();
  const state = params && params.version === version?.metadata.id ? params.state : defaultsState(plain);
  const [secretValues, setSecretValues] = useState<Record<string, string>>({});
  const [clientErrors, setClientErrors] = useState<Record<string, string>>({});
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [preview, setPreview] = useState<PreviewItem[]>();
  const [busy, setBusy] = useState<"preview" | "create">();

  const values = fromFormState(plain, state).values;
  for (const p of secretParams) if (secretValues[p.name]) values[p.name] = secretValues[p.name];
  const body = templateRequest({ ...form, version: version?.spec.version ?? "" }, values);
  const server = failure instanceof ApiError ? sortErrors(failure.fieldErrors) : { params: {}, request: {}, other: [] as FieldError[] };
  const paramErrors = { ...server.params, ...clientErrors };
  const reqErrors = server.request;

  function update(patch: Partial<UseForm>) {
    setForm((f) => ({ ...f, ...patch }));
    setPreview(undefined);
  }

  function localErrors(): Record<string, string> {
    const errs = { ...fromFormState(plain, state).errors };
    for (const p of secretParams) if (p.required && !secretValues[p.name]) errs[p.name] = `Choose ${p.label}.`;
    return errs;
  }

  async function send(e: FormEvent | undefined, create: boolean) {
    e?.preventDefault();
    const errs = localErrors();
    if (form.target === "new" && form.applicationName && dnsLabelError(form.applicationName, "name")) errs["#applicationName"] = dnsLabelError(form.applicationName, "name")!;
    setClientErrors(errs);
    if (Object.keys(errs).length > 0) return;
    setBusy(create ? "create" : "preview");
    setFailure(undefined);
    try {
      const out = await apiFetch<TemplateResult>("POST", `/v1/templates/${encodeURIComponent(id)}/${create ? "create" : "preview"}`, body);
      if (create) {
        const app = out.application?.metadata.id ?? body.application;
        navigate(app ? `/applications/${encodeURIComponent(app)}` : "/applications");
        return;
      }
      const envName = (eid: string) => envs.data?.find((x) => x.metadata.id === eid)?.metadata.name ?? eid;
      setPreview(previewItems(out, envName));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setPreview(undefined);
    }
    setBusy(undefined);
  }

  if (t.error) return <RequestError error={t.error} what="template" action={<Link to={templatesPath}>Back to templates</Link>} />;
  if (versions.error) return <RequestError error={versions.error} what="the template's versions" />;
  if (!t.data || !versions.data) return <LoadingState what="the template" />;
  if (!version) {
    return (
      <EmptyState title="No versions yet" action={<Link to={templatePath(id)}>Back to the template</Link>}>
        This template has no published version to create from.
      </EmptyState>
    );
  }

  const knownSecrets = secrets.data ?? [];
  const appError = reqErrors.application ?? (form.target === "new" ? clientErrors["#applicationName"] : undefined);
  const requires = version.spec.body.requires ?? [];
  const plainFailure = failure && !(failure instanceof ApiError && failure.fieldErrors.length > 0);

  return (
    <>
      <PageHeader crumbs={[...crumbs, { label: templateTitle(t.data), to: templatePath(id) }]} title={`Create from ${templateTitle(t.data)}`} />
      <form className="form" onSubmit={(e) => void send(e, true)} noValidate>
        <RequiresNotice requires={requires} />
        {all.length > 1 && (
          <SelectField
            id="tpl-version"
            label="Version"
            value={version.spec.version}
            onChange={(e) => update({ version: e.target.value })}
            options={[...all].reverse().map((v) => ({ value: v.spec.version, label: v.latest ? `${v.spec.version} (latest)` : v.spec.version }))}
            {...(reqErrors.version ? { error: reqErrors.version } : {})}
          />
        )}
        <SelectField
          id="tpl-project"
          label="Project"
          hint="A new application goes in this Project, and deploys to its Environments."
          value={form.project}
          onChange={(e) => update({ project: e.target.value, application: "", environment: "" })}
          options={[{ value: "", label: "Choose a Project" }, ...(projects.data ?? []).map((p) => ({ value: p.metadata.id, label: p.metadata.name }))]}
          {...(reqErrors.project ? { error: reqErrors.project } : {})}
        />
        <fieldset>
          <legend>Application</legend>
          <div className="rows">
            <label className="checkbox">
              <input type="radio" name="tpl-target" checked={form.target === "new"} onChange={() => update({ target: "new" })} />
              A new application
            </label>
            <label className="checkbox">
              <input type="radio" name="tpl-target" checked={form.target === "existing"} onChange={() => update({ target: "existing" })} />
              Add to an existing application
            </label>
            {form.target === "new" ? (
              <TextField
                id="tpl-app-name"
                label="Application name"
                hint="Lowercase letters, digits and hyphens, for example storefront."
                value={form.applicationName}
                onChange={(e) => update({ applicationName: e.target.value })}
                {...(appError ? { error: appError } : {})}
                required
              />
            ) : (
              <SelectField
                id="tpl-app"
                label="Application"
                value={form.application}
                onChange={(e) => update({ application: e.target.value })}
                options={[{ value: "", label: "Choose an application" }, ...(apps.data ?? []).map((a) => ({ value: a.metadata.id, label: a.metadata.name }))]}
                {...(appError ? { error: appError } : {})}
              />
            )}
          </div>
        </fieldset>
        <TextField
          id="tpl-prefix"
          label="Name prefix (optional)"
          hint="Goes before each Component's name, for example shop- for shop-web."
          mono
          value={form.prefix}
          onChange={(e) => update({ prefix: e.target.value })}
          {...(reqErrors.prefix ? { error: reqErrors.prefix } : {})}
        />
        {form.project && (
          <SelectField
            id="tpl-env"
            label="Deploy to (optional)"
            hint="Deploys each new Component there with its latest release. Only the pipeline's first Environment takes a new release."
            value={form.environment}
            onChange={(e) => update({ environment: e.target.value })}
            options={[{ value: "", label: "Don't deploy yet" }, ...(envs.data ?? []).map((x) => ({ value: x.metadata.id, label: x.metadata.name }))]}
            {...(reqErrors.environment ? { error: reqErrors.environment } : {})}
          />
        )}
        <fieldset>
          <legend>Parameters</legend>
          <div className="rows">
            {schemaFields(plain).length === 0 && secretParams.length === 0 && <p className="field-hint">This version takes no parameters.</p>}
            {schemaFields(plain).length > 0 ? (
              <SchemaForm
                idPrefix="tpl-param"
                schema={plain}
                state={state}
                errors={paramErrors}
                onChange={(path, v) => {
                  setParams({ version: version.metadata.id, state: { ...state, [path]: v } });
                  setPreview(undefined);
                }}
              />
            ) : null}
            {secretParams.map((p) => {
              const chosen = secretValues[p.name] ?? "";
              const err = paramErrors[p.name];
              return (
                <SelectField
                  key={p.name}
                  id={`tpl-param-${p.name}`}
                  label={p.required ? p.label : `${p.label} (optional)`}
                  hint={[p.description, "Naming a Secret needs permission to read its value."].filter(Boolean).join(" ")}
                  value={chosen}
                  onChange={(e) => {
                    setSecretValues((s) => ({ ...s, [p.name]: e.target.value }));
                    setPreview(undefined);
                  }}
                  options={[{ value: "", label: "None" }, ...knownSecrets.map((x) => ({ value: x.metadata.id, label: x.metadata.name }))]}
                  {...(err ? { error: err } : {})}
                />
              );
            })}
            {secretParams.length > 0 && secrets.error && <p className="field-hint">The list of Secrets couldn't be read, so none can be chosen.</p>}
          </div>
        </fieldset>

        {server.other.length > 0 && (
          <Notice tone="danger">
            <p>Serendip can't create this as it stands:</p>
            <ul>
              {server.other.map((e, i) => (
                <li key={i}>
                  <span className="mono">{e.field}</span>: {e.detail}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {plainFailure && (failure instanceof ApiError && (failure.status === 409 || failure.status === 403) ? <Notice tone="danger">{failure.detail ?? failure.title}</Notice> : <FormFailure error={failure} />)}

        {preview && (
          <section className="section" aria-labelledby="tpl-preview">
            <h2 id="tpl-preview" className="section-title">
              What this creates
            </h2>
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Kind</th>
                    <th scope="col">Name</th>
                    <th scope="col">Details</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.map((p) => (
                    <tr key={p.key}>
                      <td>{p.kind}</td>
                      <td className="mono" translate="no">
                        {p.name}
                      </td>
                      <td>{p.detail}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        )}

        <div className="form-actions">
          <button className="button" type="button" disabled={busy !== undefined} onClick={() => void send(undefined, false)}>
            {busy === "preview" ? "Checking…" : "Preview"}
          </button>
          <button className="button button--primary" type="submit" disabled={busy !== undefined}>
            {busy === "create" ? "Creating…" : "Create"}
          </button>
          <Link className="button" to={templatePath(id)}>
            Cancel
          </Link>
        </div>
        <ApiEquivalent request={{ method: "POST", path: `/v1/templates/${id}/create`, body: body satisfies TemplateUseRequest }} />
      </form>
    </>
  );
}

/**
 * RequiresNotice says, before anything is sent, which package the template
 * needs and isn't ready. The server refuses it with 409 either way.
 */
function RequiresNotice({ requires }: { requires: string[] }) {
  const build = useOptional("build");
  const missing = requires.filter((p) => {
    const cap = requiredCapability[p];
    if (cap !== "build") return true; // a package the console doesn't know: say it's needed
    return build.loaded && availability(build.readiness) !== "ready";
  });
  if (missing.length === 0) return null;
  return (
    <Notice>
      This template needs the {missing.join(", ")} package, which isn't ready here. Serendip refuses to create from it until it is. <Link to="/packages">See packages</Link>
    </Notice>
  );
}

/** Each parameter's default, as form text. */
function defaultsState(schema: Parameters<typeof toFormState>[0]): SchemaFormState {
  const defaults: Record<string, unknown> = {};
  for (const [name, s] of Object.entries(schema?.properties ?? {})) if (s.default !== undefined) defaults[name] = s.default;
  return toFormState(schema, defaults);
}
