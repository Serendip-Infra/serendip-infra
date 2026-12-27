import type { Environment, Project } from "../api/types";
import { projectPath, type Place } from "../lib/addresses";
import { withQuery } from "../lib/oldAddresses";
import { orderEnvironments } from "../lib/pipeline";
import { navigate } from "../lib/router";

/** Which Project: moving to another keeps the page, so the same question can be asked of both. */
export function ProjectSwitch({ place, projects }: { place: Place; projects: Project[] }) {
  if (!projects.some((p) => p.metadata.id === place.project)) return null;
  return (
    <select className="input" aria-label="Project" value={place.project} onChange={(e) => navigate(projectPath(e.target.value, place.section))}>
      {projects.map((p) => (
        <option key={p.metadata.id} value={p.metadata.id}>
          {p.metadata.name}
        </option>
      ))}
    </select>
  );
}

/**
 * Which of the Project's environments, or all of them (spec 035 item 32).
 * The choice is part of the address, so it lasts while moving around and in
 * a link someone else opens.
 */
export function EnvironmentSwitch({ path, query, project, envs }: { path: string; query: URLSearchParams; project: Project | undefined; envs: Environment[] }) {
  if (envs.length === 0) return null;
  function choose(env: string) {
    const q = new URLSearchParams(query);
    q.delete("item"); // the panel's row may not be in the other environment
    q.set("env", env);
    navigate(withQuery(path, q));
  }
  const production = envs.find((e) => e.metadata.id === query.get("env"))?.spec.production;
  return (
    <div className="field">
      <label htmlFor="env-switch">Environment</label>
      <select id="env-switch" className={production ? "input env-switch--production" : "input"} title={production ? "This is production" : undefined} value={query.get("env") ?? ""} onChange={(e) => choose(e.target.value)}>
        <option value="">All environments</option>
        {orderEnvironments(project?.spec.pipeline, envs).map(({ env }) => (
          <option key={env.metadata.id} value={env.metadata.id}>
            {env.metadata.name}
          </option>
        ))}
      </select>
    </div>
  );
}
