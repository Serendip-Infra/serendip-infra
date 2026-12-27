import { useRef, useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../api/client";
import type { Environment, Project } from "../api/types";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { TextField } from "../components/Field";
import { Icon } from "../components/Icon";
import { FormFailure } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EnvironmentName, say } from "../components/Small";
import { usePoll } from "../hooks/usePoll";
import { projectPath } from "../lib/addresses";
import { pathsOf, saveOrder, type Order } from "../lib/promotion";
import { Link, navigate } from "../lib/router";
import { dnsLabelError } from "./common";

const last = "production";

/** The one called production is marked so. */
const specOf = (env: string) => (env === last ? { production: true } : {});

/** Each environment comes after the one before it. */
const inARow = (ids: string[]): Order => Object.fromEntries(ids.map((id, i) => [id, i === 0 ? [] : [ids[i - 1]!]]));

/**
 * NewProject makes a Project with the environments its apps move through
 * (spec 035, journey 1), then goes on to its first app. If a step fails,
 * what was made stays, and trying again carries on from there.
 */
export function NewProject() {
  const [name, setName] = useState("");
  const [envs, setEnvs] = useState(["development", last]);
  const [another, setAnother] = useState("");
  const [errors, setErrors] = useState<{ name?: string; envs?: string }>({});
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [project, setProject] = useState<string>();
  const made = useRef(new Map<string, string>());
  const others = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "new-project-others");

  /** The environments with what's typed added: before production, which stays the last one. */
  function added(): { envs: string[]; problem?: string } {
    const typed = another.trim();
    if (typed === "") return { envs };
    const problem = dnsLabelError(typed, "name") ?? (envs.includes(typed) ? `${typed} is already there.` : undefined);
    if (problem) return { envs, problem };
    return { envs: envs.at(-1) === last ? [...envs.slice(0, -1), typed, last] : [...envs, typed] };
  }
  function add() {
    const next = added();
    setErrors((e) => ({ ...(e.name ? { name: e.name } : {}), ...(next.problem ? { envs: next.problem } : {}) }));
    if (next.problem) return;
    setEnvs(next.envs);
    setAnother("");
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    const next = added();
    const nameError = project ? undefined : (dnsLabelError(name, "name") ?? (others.data?.some((p) => p.metadata.name === name) ? `There's already a project named ${name}.` : undefined));
    const envError = next.problem ?? (next.envs.length === 0 ? "Keep at least one environment." : undefined);
    setErrors({ ...(nameError ? { name: nameError } : {}), ...(envError ? { envs: envError } : {}) });
    if (nameError || envError) {
      document.getElementById(nameError ? "project-name" : "project-env")?.focus();
      return;
    }
    setEnvs(next.envs);
    setAnother("");
    setBusy(true);
    setFailure(undefined);
    try {
      const id = project ?? (await apiFetch<Project>("POST", "/v1/projects", { metadata: { name }, spec: {} })).metadata.id;
      setProject(id);
      for (const env of next.envs) {
        if (made.current.has(env)) continue;
        const created = await apiFetch<Environment>("POST", "/v1/environments", { metadata: { name: env, ownerRefs: [{ kind: "Project", id }] }, spec: specOf(env) });
        made.current.set(env, created.metadata.id);
      }
      if (next.envs.length > 1) await saveOrder(id, (paths) => pathsOf(inARow(next.envs.map((env) => made.current.get(env)!)), paths));
      say("Project created");
      navigate(projectPath(id, "applications/new"));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  const ids = envs.map((e) => `{id of ${e}}`);
  const requests: ApiRequest[] = [
    { method: "POST", path: "/v1/projects", body: { metadata: { name }, spec: {} } },
    ...envs.map((env): ApiRequest => ({ method: "POST", path: "/v1/environments", body: { metadata: { name: env, ownerRefs: [{ kind: "Project", id: "{id of the project}" }] }, spec: specOf(env) } })),
    ...(envs.length > 1 ? [{ method: "PUT" as const, path: "/v1/projects/{id of the project}", body: { metadata: { name, resourceVersion: 1 }, spec: { pipeline: { paths: pathsOf(inARow(ids), undefined) } } } }] : []),
  ];
  return (
    <>
      <PageHeader crumbs={[{ label: "Projects", to: "/projects" }]} title="New project" meta="A place for apps that belong together." />
      <form className="form" onSubmit={submit} noValidate>
        <TextField
          id="project-name"
          name="name"
          label="Name"
          hint="For example shop."
          value={name}
          onChange={(e) => setName(e.target.value)}
          disabled={project !== undefined}
          {...(errors.name ? { error: errors.name } : {})}
          required
        />
        <fieldset>
          <legend>Environments</legend>
          <div className="rows">
            <p className="field-hint">New versions move through them in this order.</p>
            <ol className="chips" aria-label="Environments, in order">
              {envs.map((env) => (
                <li className="chip" key={env}>
                  <EnvironmentName name={env} production={env === last} />
                  {!made.current.has(env) && (
                    <button type="button" aria-label={`Remove ${env}`} onClick={() => setEnvs(envs.filter((x) => x !== env))}>
                      <Icon name="close" size={14} />
                    </button>
                  )}
                </li>
              ))}
            </ol>
            <div className="form-row">
              <TextField
                id="project-env"
                label="Add another (optional)"
                placeholder="staging"
                value={another}
                onChange={(e) => setAnother(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key !== "Enter" || another.trim() === "") return;
                  e.preventDefault();
                  add();
                }}
                {...(errors.envs ? { error: errors.envs } : {})}
              />
              <button type="button" className="button" onClick={add} disabled={another.trim() === ""}>
                Add
              </button>
            </div>
          </div>
        </fieldset>
        {failure && project && (
          <p role="status">
            {name} was created, but it isn't finished. Try again, or <Link to={projectPath(project)}>open it</Link> as it is.
          </p>
        )}
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Creating…" : failure && project ? "Try again" : "Create project"}
          </button>
          <Link className="button" to="/projects">
            Cancel
          </Link>
        </div>
        <ApiEquivalent request={requests} />
      </form>
    </>
  );
}
