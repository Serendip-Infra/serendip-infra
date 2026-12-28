// Templates (spec 027 plan decision 12): the gallery, a template's page with
// its versions, and the create-from-template form with its preview. The
// server renders and checks everything; the form only gathers choices.
import { useMemo, useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, type NetworkError } from "../api/client";
import type { FieldError, ProjectOverview, Secret, Template, TemplateResult, TemplateUseRequest, TemplateVersion } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { Actions, More } from "../components/Menu";
import { FormFailure, RequestError } from "../components/RequestError";
import { SchemaForm } from "../components/SchemaForm";
import { PageHeader } from "../components/Shell";
import { Expand, say } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { applicationPath, componentPath, projectPath } from "../lib/addresses";
import { action } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { fromFormState, schemaFields, toFormState, type SchemaFormState } from "../lib/schemaForm";
import { useOptional } from "../hooks/useOptional";
import { availability } from "../lib/health";
import { previewItems, requiredCapability, sortErrors, splitParameters, templateTitle, templateRequest, type PreviewItem } from "../lib/template";
import { formatAge } from "../lib/time";
import { inEnv, useOverview } from "./app/data";
import { useApplicationChoice } from "./application/Choice";
import { UpdatedLine } from "./common";
import { useStart } from "./NewApp";
import { EditTemplate, NewTemplate, PublishVersion, useTemplatePlaces, versionsApi } from "./TemplateForms";
import { scrollable } from "../lib/scrollable";

export const templatesPath = "/templates";
const templatePath = (id: string) => `${templatesPath}/${encodeURIComponent(id)}`;
const crumbs = [{ label: "Templates", to: templatesPath }];

export function TemplateGallery() {
  const list = usePoll((s) => apiList<Template>("/v1/templates", s), 60_000, "templates");
  const { places, may } = useTemplatePlaces();
  const [making, setMaking] = useState(false);
  return (
    <>
      <PageHeader
        title="Templates"
        meta="Start an app from a few answers."
        actions={
          <Guarded allowed={may} label="New template" reason="Your roles don't allow making a template.">
            <button type="button" className="button button--primary" onClick={() => setMaking(true)}>
              New template
            </button>
          </Guarded>
        }
      />
      {making && <NewTemplate places={places} onDone={(t) => navigate(templatePath(t.metadata.id))} onCancel={() => setMaking(false)} />}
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
  const { can } = usePermissions({ kind: "Template", id });
  const [open, setOpen] = useState<{ kind: "publish" | "edit" | "template" } | { kind: "version"; version: TemplateVersion }>();

  if (t.error) return <RequestError error={t.error} what="template" action={<Link to={templatesPath}>Back to templates</Link>} />;
  if (!t.data) return <LoadingState what="the template" />;
  const tpl = t.data;
  const refusal = (what: string, allowed: boolean | undefined) => (tpl.builtIn ? "It comes with Serendip, so it can't change." : allowed === undefined ? "Checking your access…" : allowed ? undefined : `Your roles don't allow ${what}.`);
  const mayPublish = can(action("TemplateVersion", "write"));
  const keepVersion = refusal("deleting a version", can(action("TemplateVersion", "delete")));
  const close = () => setOpen(undefined);
  // Newest first on the page; the API lists oldest first.
  const vs = [...(versions.data ?? [])].reverse();

  return (
    <>
      <PageHeader
        crumbs={crumbs}
        title={templateTitle(tpl)}
        actions={
          <Actions
            main={
              vs.length > 0 && (
                <Link className="button button--primary" to={`${templatePath(id)}/create`}>
                  Use template
                </Link>
              )
            }
            others={
              <Guarded allowed={tpl.builtIn ? false : versions.data ? mayPublish : undefined} label="Publish version" reason={refusal("publishing a version", mayPublish) ?? ""}>
                <button type="button" className="button" onClick={() => setOpen({ kind: "publish" })}>
                  Publish version
                </button>
              </Guarded>
            }
            more={[
              { label: "Edit template", onSelect: () => setOpen({ kind: "edit" }), reason: refusal("changing it", can(action("Template", "write"))) },
              { label: "Delete template", danger: true, onSelect: () => setOpen({ kind: "template" }), reason: refusal("deleting it", can(action("Template", "delete"))) },
            ]}
          />
        }
        meta={<UpdatedLine at={t.updatedAt} now={now} />}
      />
      {open?.kind === "publish" && (
        <PublishVersion
          template={tpl}
          versions={versions.data ?? []}
          onDone={() => {
            close();
            versions.refresh();
          }}
          onCancel={close}
        />
      )}
      {open?.kind === "edit" && (
        <EditTemplate
          template={tpl}
          onDone={() => {
            close();
            t.refresh();
          }}
          onCancel={close}
        />
      )}
      {open?.kind === "version" && (
        <DeleteConfirm
          target={{ kind: "TemplateVersion", id: open.version.metadata.id, name: open.version.spec.version }}
          path={`${versionsApi(id)}/${encodeURIComponent(open.version.spec.version)}`}
          cascade={false}
          noun="version"
          note="Apps made from it stay as they are."
          onDeleted={() => {
            say(`Version ${open.version.spec.version} deleted`);
            close();
            versions.refresh();
          }}
          onCancel={close}
        />
      )}
      {open?.kind === "template" && (
        <DeleteConfirm
          target={{ kind: "Template", id, name: tpl.metadata.name }}
          path={`/v1/templates/${encodeURIComponent(id)}?cascade=true`}
          cascade={true}
          noun="template"
          note="Apps made from it stay as they are."
          onDeleted={() => {
            say("Template deleted");
            navigate(templatesPath);
          }}
          onCancel={close}
        />
      )}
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
          <EmptyState title="No versions yet">Publish one, and people can start apps from it.</EmptyState>
        ) : (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Version</th>
                  <th scope="col">Parameters</th>
                  <th scope="col">Makes</th>
                  <th scope="col">Published</th>
                  {!tpl.builtIn && (
                    <th scope="col">
                      <span className="visually-hidden">Actions</span>
                    </th>
                  )}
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
                      {!tpl.builtIn && (
                        <td>
                          <More of={`version ${v.spec.version}`} items={[{ label: "Delete version", danger: true, onSelect: () => setOpen({ kind: "version", version: v }), reason: keepVersion }]} />
                        </td>
                      )}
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

/**
 * CreateFromTemplate asks a template's questions for an app in a Project
 * (spec 035, journey 1). What has a working default waits under "Advanced".
 */
export function CreateFromTemplate({ id, project, application, env }: { id: string; project: string; application?: string | undefined; env?: string | undefined }) {
  const t = useTemplate(id);
  const versions = useVersions(id);
  const overview = useOverview(project);
  if (t.error) return <RequestError error={t.error} what="template" action={<Link to={templatesPath}>Back to templates</Link>} />;
  if (versions.error) return <RequestError error={versions.error} what="template's versions" />;
  if (!overview.data && overview.error) return <RequestError error={overview.error} what="project" />;
  if (!t.data || !versions.data || !overview.data) return <LoadingState what="the template" />;
  if (versions.data.length === 0) {
    return (
      <EmptyState title="No versions yet" action={<Link to={templatePath(id)}>Back to the template</Link>}>
        This template has no published version to create from.
      </EmptyState>
    );
  }
  return <TemplateForm template={t.data} versions={versions.data} o={overview.data} fixed={application} env={env} />;
}

function TemplateForm({ template, versions: all, o, fixed, env }: { template: Template; versions: TemplateVersion[]; o: ProjectOverview; fixed: string | undefined; env: string | undefined }) {
  const id = template.metadata.id;
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "tpl-secrets");
  const choice = useApplicationChoice(o, fixed);
  const { starts, target, allowed } = useStart(o, env);
  const [asked, setAsked] = useState("");
  const [prefix, setPrefix] = useState("");
  const [where, setWhere] = useState<string>();
  const latest = all.find((v) => v.latest) ?? all[all.length - 1]!;
  const version = all.find((v) => v.spec.version === asked) ?? latest;
  const { plain, secrets: secretParams } = useMemo(() => splitParameters(version.spec.parameters), [version]);

  // Parameter fields start at their defaults, so what's sent is what's shown.
  const [params, setParams] = useState<{ version: string; state: SchemaFormState } | undefined>();
  const state = params && params.version === version.metadata.id ? params.state : defaultsState(plain);
  const [secretValues, setSecretValues] = useState<Record<string, string>>({});
  const [clientErrors, setClientErrors] = useState<Record<string, string>>({});
  const [appProblem, setAppProblem] = useState<string>();
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [preview, setPreview] = useState<PreviewItem[]>();
  const [busy, setBusy] = useState<"preview" | "create">();

  const values = fromFormState(plain, state).values;
  for (const p of secretParams) if (secretValues[p.name]) values[p.name] = secretValues[p.name];
  const environment = where ?? (allowed === false ? "" : (target?.id ?? ""));
  const body = templateRequest(
    { version: version.spec.version, project: o.id, target: choice.id ? "existing" : "new", applicationName: choice.name, application: choice.id ?? "", prefix, environment },
    values,
  );
  const server = failure instanceof ApiError ? sortErrors(failure.fieldErrors) : { params: {}, request: {}, other: [] as FieldError[] };
  const paramErrors = { ...server.params, ...clientErrors };
  const reqErrors = server.request;
  const advancedWrong = Boolean(reqErrors.version ?? reqErrors.prefix ?? reqErrors.environment);
  const place = o.name ?? "the project";

  async function send(e: FormEvent | undefined, create: boolean) {
    e?.preventDefault();
    const errs = { ...fromFormState(plain, state).errors };
    for (const p of secretParams) if (p.required && !secretValues[p.name]) errs[p.name] = `Choose ${p.label}.`;
    setClientErrors(errs);
    setAppProblem(choice.problem);
    if (Object.keys(errs).length > 0 || choice.problem) return;
    setBusy(create ? "create" : "preview");
    setFailure(undefined);
    try {
      const out = await apiFetch<TemplateResult>("POST", `/v1/templates/${encodeURIComponent(id)}/${create ? "create" : "preview"}`, body);
      if (create) {
        const app = out.application?.metadata.id ?? choice.id!;
        const only = out.components?.length === 1 ? out.components[0]!.metadata.id : undefined;
        say(only ? "App created" : "Apps created");
        const page = only ? componentPath(o.id, app, only) : applicationPath(o.id, app);
        navigate(only && environment ? inEnv(page, environment) : page);
        return;
      }
      setPreview(previewItems(out, (eid) => o.environments.find((x) => x.id === eid)?.name ?? eid));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setPreview(undefined);
    }
    setBusy(undefined);
  }

  const knownSecrets = secrets.data ?? [];
  const plainFailure = failure && !(failure instanceof ApiError && failure.fieldErrors.length > 0);
  const base = fixed ? applicationPath(o.id, fixed, "components/new") : projectPath(o.id, "applications/new");

  return (
    <>
      <PageHeader title={templateTitle(template)} meta={template.spec.description || `A new app in ${place}.`} />
      <form className="form" onSubmit={(e) => void send(e, true)} noValidate onChange={() => setPreview(undefined)}>
        <RequiresNotice requires={version.spec.body.requires ?? []} />
        {schemaFields(plain).length > 0 && <SchemaForm idPrefix="tpl-param" schema={plain} state={state} errors={paramErrors} onChange={(path, v) => setParams({ version: version.metadata.id, state: { ...state, [path]: v } })} />}
        {secretParams.map((p) => {
          const err = paramErrors[p.name];
          return (
            <SelectField
              key={p.name}
              id={`tpl-param-${p.name}`}
              label={p.required ? p.label : `${p.label} (optional)`}
              hint={[p.description, "You need permission to read its value."].filter(Boolean).join(" ")}
              value={secretValues[p.name] ?? ""}
              onChange={(e) => setSecretValues((s) => ({ ...s, [p.name]: e.target.value }))}
              options={[{ value: "", label: "None" }, ...knownSecrets.map((x) => ({ value: x.metadata.id, label: x.metadata.name }))]}
              {...(err ? { error: err } : {})}
            />
          );
        })}
        {secretParams.length > 0 && secrets.error && <p className="field-hint">The list of Secrets couldn't be read, so none can be chosen.</p>}
        {choice.field(reqErrors.application ?? reqErrors.applicationName ?? appProblem)}
        <Expand key={String(advancedWrong)} title="Advanced" open={advancedWrong}>
          {all.length > 1 && (
            <SelectField
              id="tpl-version"
              label="Version"
              value={version.spec.version}
              onChange={(e) => setAsked(e.target.value)}
              options={[...all].reverse().map((v) => ({ value: v.spec.version, label: v.latest ? `${v.spec.version} (latest)` : v.spec.version }))}
              {...(reqErrors.version ? { error: reqErrors.version } : {})}
            />
          )}
          <TextField id="tpl-prefix" label="Name prefix (optional)" hint="Goes before each app's name: shop- makes shop-web." mono value={prefix} onChange={(e) => setPrefix(e.target.value)} {...(reqErrors.prefix ? { error: reqErrors.prefix } : {})} />
          <SelectField
            id="tpl-env"
            label="Deploy to"
            value={environment}
            onChange={(e) => setWhere(e.target.value)}
            options={[...starts.map((x) => ({ value: x.id, label: x.name })), { value: "", label: "Don't deploy yet" }]}
            {...(reqErrors.environment ? { error: reqErrors.environment } : {})}
          />
        </Expand>

        {(server.other.length > 0 || reqErrors.project) && (
          <Notice tone="danger">
            <p>Serendip can't create this as it stands:</p>
            <ul>
              {reqErrors.project && <li>{reqErrors.project}</li>}
              {server.other.map((e, i) => (
                <li key={i}>
                  <span className="mono">{e.field}</span>: {e.detail}
                </li>
              ))}
            </ul>
          </Notice>
        )}
        {plainFailure && <FormFailure error={failure} />}

        {preview && (
          <section className="section" aria-labelledby="tpl-preview">
            <h2 id="tpl-preview" className="section-title">
              What this creates
            </h2>
            <div className="table-wrap" ref={scrollable}>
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
          <button className="button button--primary" type="submit" disabled={busy !== undefined}>
            {busy === "create" ? "Creating…" : environment ? "Create and deploy" : "Create app"}
          </button>
          <button className="button" type="button" disabled={busy !== undefined} onClick={() => void send(undefined, false)}>
            {busy === "preview" ? "Checking…" : "Preview"}
          </button>
          <Link className="button" to={base}>
            Back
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
      This template needs the {missing.join(", ")} package, which isn't ready here, so it can't be used yet. <Link to="/packages">See packages</Link>
    </Notice>
  );
}

/** Each parameter's default, as form text. */
function defaultsState(schema: Parameters<typeof toFormState>[0]): SchemaFormState {
  const defaults: Record<string, unknown> = {};
  for (const [name, s] of Object.entries(schema?.properties ?? {})) if (s.default !== undefined) defaults[name] = s.default;
  return toFormState(schema, defaults);
}
