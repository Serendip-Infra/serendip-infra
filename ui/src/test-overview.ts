// Builds GET /v1/projects/{id}/overview from the documents a test already
// has, the way the server does (api/project_overview.go).
import type { Application, Component, Deployment, Environment, OverviewDeployment, Project, ProjectOverview } from "./api/types";
import { findCondition } from "./components/Status";
import { orderEnvironments, ownerOf } from "./lib/pipeline";

type Doc = { metadata: unknown };

export function overviewOf(project: Doc, envs: Doc[], apps: Doc[], comps: Doc[], deployments: Doc[], numbers: Record<string, number> = {}): ProjectOverview {
  const p = project as Project;
  const ref = (release: string) => ({ release, ...(numbers[release] ? { version: numbers[release] } : {}) });
  return {
    id: p.metadata.id,
    name: p.metadata.name,
    environments: orderEnvironments(p.spec.pipeline, envs as Environment[]).map(({ env }) => ({ id: env.metadata.id, name: env.metadata.name })),
    applications: (apps as Application[]).map((a) => ({ id: a.metadata.id, name: a.metadata.name })),
    components: (comps as Component[]).map((c) => ({ id: c.metadata.id, name: c.metadata.name, application: ownerOf(c.metadata, "Application") ?? "" })),
    deployments: (deployments as Deployment[]).map((d): OverviewDeployment => {
      const asked = d.spec.release || d.status.rollingOut;
      return {
        id: d.metadata.id,
        name: d.metadata.name,
        component: d.spec.component,
        environment: ownerOf(d.metadata, "Environment") ?? "",
        ...(d.status.release ? ref(d.status.release) : {}),
        ...(asked && asked !== d.status.release ? { rollingOut: ref(asked) } : {}),
        history: (d.status.history ?? []).map(ref),
        ready: findCondition(d.status.conditions, "Ready") ?? null,
        ...(findCondition(d.status.conditions, "Answering") ? { answering: findCondition(d.status.conditions, "Answering")! } : {}),
        ...(d.status.endpoints ? { endpoints: d.status.endpoints } : {}),
      };
    }),
    attention: { firingAlerts: 0, openIncidents: 0, alerts: [], incidents: [] },
  };
}
