import { apiFetch, apiList } from "../../api/client";
import type { Deployment, Environment, Project, ProjectOverview } from "../../api/types";
import { useAfterWrites, usePoll } from "../../hooks/usePoll";
import { componentPath } from "../../lib/addresses";
import { ownerOf } from "../../lib/pipeline";

const enc = encodeURIComponent;

/** An app's address, without knowing its Project: the router finds it. */
export const compPath = (appId: string, id: string) => `/applications/${enc(appId)}/components/${enc(id)}`;

/** An app's address, or one of its sections. Without a Project it has only the old one. */
export function appPath(project: string | undefined, appId: string, id: string, section = ""): string {
  if (project) return componentPath(project, appId, id, section);
  return section ? `${compPath(appId, id)}/${section}` : compPath(appId, id);
}
export const inEnv = (path: string, env: string) => `${path}?env=${enc(env)}`;

/**
 * Where a workload's roles are assigned: its Project's access control,
 * with the add form filled in for the principal. A role there covers every
 * Secret in the Project; a Secret's own page assigns one Secret only.
 */
export const workloadAccessPath = (projectId: string, principalId: string) =>
  `/access?scope=${enc(`Project/${projectId}`)}&principalType=workload&principal=${enc(principalId)}`;

/** What runs where in the Project: the same answer the Project's own page polls. */
export function useOverview(project: string | undefined) {
  return usePoll(
    (s) => (project ? apiFetch<ProjectOverview>("GET", `/v1/projects/${enc(project)}/overview`, undefined, s) : Promise.resolve(undefined)),
    5_000,
    `app-overview-${project ?? ""}`,
  );
}

/** The Project itself, for the order versions move in. Someone with a role on one environment may not read it. */
export function useProject(project: string | undefined): Project | undefined {
  const list = usePoll((s) => (project ? apiList<Project>("/v1/projects", s) : Promise.resolve([])), 60_000, `app-projects-${project !== undefined}`);
  useAfterWrites(list);
  return list.data?.find((p) => p.metadata.id === project);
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

export const environmentOf = (d: Deployment) => ownerOf(d.metadata, "Environment") ?? "";
