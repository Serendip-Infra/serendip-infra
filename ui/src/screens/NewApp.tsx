import { useEffect, useRef, useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../api/client";
import type { Application, Component, Deployment, Project, ProjectOverview, Template } from "../api/types";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { SelectField, TextField } from "../components/Field";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand, say } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { applicationPath, componentPath, projectPath } from "../lib/addresses";
import { toSpec, validate, type ComponentFormState, type FormErrors } from "../lib/componentForm";
import { suggestedPort, useImagePorts, usualPort, type ImagePorts } from "../lib/imagePorts";
import { action } from "../lib/permissions";
import { acceptsNewRelease } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { templateTitle } from "../lib/template";
import { inEnv, useOverview, useProject } from "./app/data";
import { emptyApp, FieldsWrong, FilesAndVolumes, HomePageField, ImageField, RepositoryField, SourceDetails, SourcePathFields, Variables, type Change } from "./app/Form";
import { useApplicationChoice } from "./application/Choice";

const suggested = (image: string) => String(usualPort(image) ?? "");

/** Where the port in the form comes from, or where to find it. */
function portHint(image: string, said: ImagePorts | "reading" | undefined, filled: boolean): string {
  if (!image.trim()) return "Filled in from the image.";
  const read = typeof said === "object" ? said : undefined;
  if (read && read.ports.length > 1) return `The image lists ${read.ports.slice(0, 4).join(", ")}.`;
  if (read && read.ports.length === 1) return `The image says ${read.ports[0]}.`;
  if (filled) return "The usual one for this image.";
  if (said === "reading") return "Reading the image…";
  if (read?.state === "read") return "The image doesn't say which port it listens on.";
  return read?.state === "unreadable" ? "Couldn't be read from the image, which may be private." : "The port the app listens on.";
}

type From = "image" | "source" | "website" | "template";
/** What's on the page without opening "Advanced". */
const upFront = new Set(["name", "image", "repository", "port-0-port"]);

/**
 * NewApp makes an app in a Project and deploys it, from one short form
 * (spec 035, journey 1): a name, an image or repository, and a port. It
 * starts where new versions do, and the app's own page shows how it goes.
 */
export function NewApp({ project, application, env }: { project: string; application?: string | undefined; env?: string | undefined }) {
  const overview = useOverview(project);
  if (!overview.data) return overview.error ? <RequestError error={overview.error} what="project" action={<Link to="/projects">All projects</Link>} /> : <LoadingState what="the project" />;
  return <Form o={overview.data} fixed={application} env={env} />;
}

/** The environments a new version can start in, the one looked at first. */
export function useStart(o: ProjectOverview, env: string | undefined) {
  const pipeline = useProject(o.id)?.spec.pipeline;
  const starts = o.environments.filter((e) => acceptsNewRelease(pipeline, e.id));
  const [picked, setPicked] = useState<string>();
  const target = starts.find((e) => e.id === (picked ?? env)) ?? starts[0];
  const allowed = usePermissions(target ? { kind: "Environment", id: target.id } : { kind: "Project", id: o.id }).can(action("Deployment", "write"));
  return { starts, target, allowed, pick: setPicked };
}

function Form({ o, fixed, env }: { o: ProjectOverview; fixed: string | undefined; env: string | undefined }) {
  const [from, setFrom] = useState<From>("image");
  const [state, setState] = useState<ComponentFormState>({ ...emptyApp, ports: [{ key: 0, name: "http", port: "", expose: true }] });
  const [submitted, setSubmitted] = useState(false);
  const [advanced, setAdvanced] = useState(0);
  const [typed, setTyped] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [made, setMade] = useState<{ app: string; comp: string }>();
  const summary = useRef<HTMLDivElement>(null);
  const choice = useApplicationChoice(o, fixed);
  const { starts, target, allowed, pick } = useStart(o, env);

  const port = state.ports[0]!;
  const said = useImagePorts(o.id, from === "image" ? state.image : undefined);
  const fill = typed || from !== "image" || !said || said === "reading" ? undefined : suggestedPort(state.image, said);
  // The image's own word, unless a person has written a port.
  useEffect(() => {
    if (fill !== undefined) setState((s) => ({ ...s, ports: [{ ...s.ports[0]!, port: String(fill) }] }));
  }, [fill]);
  const waiting = said === "reading" && !typed && port.port === "";
  const app: ComponentFormState = { ...state, from: from === "template" ? "image" : from };
  const name = state.name.trim();
  const check = (): FormErrors => {
    const e = validate(app, { creating: true });
    if (!e.name && o.components.some((c) => c.name === name)) e.name = `There's already an app named ${name} here.`;
    if (choice.problem) e.application = choice.problem;
    return e;
  };
  const errors = submitted ? check() : {};
  const update: Change = (patch) => setState((s) => ({ ...s, ...patch }));
  // A known image fills its port in at once, until a person has written one. Any other's is read first.
  const start = (to: From) => {
    setFrom(to);
    // A website's port isn't asked for, so one typed before mustn't stay unseen.
    if (to === "website") setTyped(false);
    if (to === "website" || !typed) update({ ports: [{ ...port, port: to === "image" ? suggested(state.image) : "" }] });
  };
  const deploys = target !== undefined && allowed !== false;
  const place = o.name ?? "this project";

  const component = (appId: string) => ({ metadata: { name, ownerRefs: [{ kind: "Application", id: appId }] }, spec: toSpec(app) });
  const deployment = (comp: string, to: string) => ({ metadata: { name, ownerRefs: [{ kind: "Environment", id: to }] }, spec: { component: comp } });
  const newApplication = { metadata: { name: choice.name, ownerRefs: [{ kind: "Project", id: o.id }] }, spec: {} };
  const requests: ApiRequest[] = [
    ...(choice.id ? [] : [{ method: "POST" as const, path: "/v1/applications", body: newApplication }]),
    { method: "POST", path: "/v1/components", body: component(choice.id ?? "{id of the application}") },
    ...(deploys ? [{ method: "POST" as const, path: "/v1/deployments", body: deployment("{id of the app}", target.id) }] : []),
  ];

  async function deploy(appId: string, comp: string) {
    if (target && deploys) await apiFetch<Deployment>("POST", "/v1/deployments", deployment(comp, target.id));
    say(`${name} created`);
    const page = componentPath(o.id, appId, comp);
    navigate(target && deploys ? inEnv(page, target.id) : page);
  }
  async function send(work: () => Promise<void>) {
    setBusy(true);
    setFailure(undefined);
    try {
      await work();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    const wrong = Object.keys(check());
    if (wrong.length > 0) {
      if (wrong.some((k) => !upFront.has(k))) setAdvanced((n) => n + 1);
      requestAnimationFrame(() => summary.current?.focus());
      return;
    }
    void send(async () => {
      let appId = choice.id;
      if (!appId) {
        appId = (await apiFetch<Application>("POST", "/v1/applications", newApplication)).metadata.id;
        choice.use(appId);
      }
      const comp = (await apiFetch<Component>("POST", "/v1/components", component(appId))).metadata.id;
      setMade({ app: appId, comp });
      await deploy(appId, comp);
    });
  }

  if (made && failure)
    return (
      <>
        <PageHeader title={`${name} isn't deployed yet`} meta={`It was created in ${place}. Only the last step failed.`} />
        <FormFailure error={failure} />
        <div className="form-actions">
          <button type="button" className="button button--primary" disabled={busy} onClick={() => void send(() => deploy(made.app, made.comp))}>
            Deploy again
          </button>
          <Link className="button" to={componentPath(o.id, made.app, made.comp)}>
            Open {name}
          </Link>
        </div>
      </>
    );

  return (
    <>
      <PageHeader title="New app" meta={target && allowed !== false ? `It starts in ${target.name}.` : undefined} />
      {from !== "template" && o.environments.length === 0 && (
        <Notice>
          {place} has no environments, so the app is created but can't run yet. <Link to={projectPath(o.id, "settings")}>Add an environment</Link>
        </Notice>
      )}
      {from !== "template" && target && allowed === false && <Notice>Your roles don't allow deploying to {target.name}. The app is created, and someone who may can deploy it.</Notice>}
      <form className="form" onSubmit={submit} noValidate>
        <FieldsWrong ref={summary} errors={errors} />
        <SelectField
          id="app-from"
          label="Start from"
          value={from}
          onChange={(e) => start(e.target.value as From)}
          options={[
            { value: "image", label: "A container image" },
            { value: "source", label: "A Git repository" },
            { value: "website", label: "A plain website in Git" },
            { value: "template", label: "A template" },
          ]}
        />
        {from === "template" ? (
          <Templates base={fixed ? applicationPath(o.id, fixed, "components/new") : projectPath(o.id, "applications/new")} />
        ) : (
          <>
            <TextField id="comp-name" label="Name" hint="For example web." value={state.name} onChange={(e) => update({ name: e.target.value })} {...(errors.name ? { error: errors.name } : {})} required />
            {from === "image" ? <ImageField state={app} errors={errors} missing={typeof said === "object" && said.state === "notFound"} update={(p) => update(p.image !== undefined && !typed && p.image.trim() !== state.image.trim() ? { ...p, ports: [{ ...port, port: suggested(p.image) }] } : p)} /> : <RepositoryField state={app} errors={errors} update={update} />}
            {from === "website" && <HomePageField state={app} errors={errors} update={update} />}
            <div className="rows">
              {from !== "website" && <TextField
                id="app-port"
                label="Port"
                hint={from === "source" ? "Leave it empty to use the port its Dockerfile exposes." : portHint(state.image, said, !typed && port.port !== "")}
                inputMode="numeric"
                value={port.port}
                onChange={(e) => {
                  setTyped(e.target.value !== "");
                  update({ ports: [{ ...port, port: e.target.value }] });
                }}
                {...(errors["port-0-port"] ? { error: errors["port-0-port"] } : {})}
              />}
              <label className="checkbox">
                <input type="checkbox" checked={port.expose} onChange={(e) => update({ ports: [{ ...port, expose: e.target.checked }] })} />
                Open to the internet or your network
              </label>
            </div>
            {starts.length > 1 && <SelectField id="app-env" label="Deploy to" value={target!.id} onChange={(e) => pick(e.target.value)} options={starts.map((e) => ({ value: e.id, label: e.name }))} />}
            <Expand key={advanced} title="Advanced" open={advanced > 0}>
              {choice.field(errors.application)}
              {(from === "source" || from === "website") && (
                <>
                  <SourceDetails state={app} errors={errors} update={update} />
                  <SourcePathFields state={app} errors={errors} update={update} />
                </>
              )}
              <Variables state={app} errors={errors} update={update} projectId={o.id} />
              <FilesAndVolumes state={app} errors={errors} update={update} projectId={o.id} />
            </Expand>
            {failure && <FormFailure error={failure} />}
            <div className="form-actions">
              <button className="button button--primary" type="submit" disabled={busy || waiting}>
                {waiting ? "Reading the image…" : busy ? "Creating…" : deploys ? "Create and deploy" : "Create app"}
              </button>
              <Link className="button" to={fixed ? applicationPath(o.id, fixed) : projectPath(o.id)}>
                Cancel
              </Link>
            </div>
            <ApiEquivalent request={requests} />
          </>
        )}
      </form>
    </>
  );
}

/** The templates, offered where an app is made. */
function Templates({ base }: { base: string }) {
  const list = usePoll((s) => apiList<Template>("/v1/templates", s), 60_000, "templates");
  if (list.error) return <RequestError error={list.error} what="templates" />;
  if (!list.data) return <LoadingState what="templates" />;
  if (list.data.length === 0) return <EmptyState title="No templates">Start from an image or a repository instead.</EmptyState>;
  return (
    <ul className="plain-list" aria-label="Templates">
      {list.data.map((t) => (
        <li key={t.metadata.id} className="panel">
          <Link to={`${base}?template=${encodeURIComponent(t.metadata.id)}`}>{templateTitle(t)}</Link>
          {t.spec.description && <p className="field-hint">{t.spec.description}</p>}
        </li>
      ))}
    </ul>
  );
}

/** Everything is made inside a Project, so an address without one asks which first. */
export function PickProject({ title, to }: { title: string; to: (project: string) => string }) {
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 30_000, "pick-projects");
  const canCreate = usePermissions({}).can(action("Project", "write"));
  return (
    <>
      <PageHeader title={title} meta="Which project is it for?" />
      {projects.error ? (
        <RequestError error={projects.error} what="projects" />
      ) : !projects.data ? (
        <LoadingState what="projects" />
      ) : projects.data.length === 0 ? (
        <EmptyState
          title="No projects yet"
          action={
            canCreate && (
              <Link className="button button--primary" to="/projects/new">
                New project
              </Link>
            )
          }
        >
          Apps are made in a project.
        </EmptyState>
      ) : (
        <ul className="plain-list" aria-label="Projects">
          {projects.data.map((p) => (
            <li key={p.metadata.id} className="panel">
              <Link to={to(p.metadata.id)}>{p.metadata.name}</Link>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
