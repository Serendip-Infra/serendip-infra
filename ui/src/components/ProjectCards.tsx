import type { Deployment, Environment, Project } from "../api/types";
import { projectPath } from "../lib/addresses";
import { environmentState } from "../lib/attention";
import { orderEnvironments, ownerOf } from "../lib/pipeline";
import { Link } from "../lib/router";
import { Icon } from "./Icon";
import { conditionKind, findCondition, ReadyStatus, statusIcon } from "./Status";

/**
 * ProjectCards shows each Project with its environments in the order
 * versions move, and whether each is well. deployments is undefined while
 * they can't be read: then no state is claimed.
 */
export function ProjectCards({ projects, envs, deployments }: { projects: Project[]; envs: Environment[]; deployments: Deployment[] | undefined }) {
  const known = new Set(projects.map((p) => p.metadata.id));
  // Someone whose role is on one environment can't read its Project.
  const partly = [...new Set(envs.map((e) => ownerOf(e.metadata, "Project")).filter((id): id is string => id !== undefined && !known.has(id)))];
  const all = [
    ...projects.map((p) => ({ id: p.metadata.id, name: p.metadata.name, project: p as Project | undefined })).sort((a, b) => a.name.localeCompare(b.name)),
    ...partly.map((id) => ({ id, name: "Shared with you", project: undefined })),
  ];
  return (
    <ul className="cards">
      {all.map(({ id, name, project }) => {
        const own = orderEnvironments(project?.spec.pipeline, envs.filter((e) => ownerOf(e.metadata, "Project") === id));
        const ready = conditionKind(findCondition(project?.status.conditions, "Ready"));
        return (
          <li key={id}>
            <Link className="card" to={projectPath(id)}>
              <span className="card-title">
                {name} {(ready === "error" || ready === "warn") && <ReadyStatus conditions={project?.status.conditions} />}
              </span>
              <span className="card-row">
                {own.length === 0 && <span className="field-hint">No environments yet</span>}
                {own.map(({ env }) => {
                  const s = deployments && environmentState(env.metadata.id, deployments);
                  return (
                    <span key={env.metadata.id} className={s ? `status status--${s.kind}` : "status status--unknown"}>
                      {s && s.word !== "nothing deployed" && <Icon name={statusIcon[s.kind]} />}
                      {env.metadata.name}
                      {s && <span className="visually-hidden">: {s.word}</span>}
                    </span>
                  );
                })}
              </span>
            </Link>
          </li>
        );
      })}
    </ul>
  );
}
