// Derives a Component's reconciliation path from its real Conditions and its
// Application's (core/reconcile/application.go). Nothing is inferred beyond
// what a Condition says; a stage with no Condition behind it yet is
// "pending", never "done".
import type { Application, Component, Condition, OverviewDeployment } from "../api/types";
import type { Stage, StageState } from "../components/ReconciliationPath";
import { conditionKind, findCondition } from "../components/Status";

function stateOf(c: Condition | undefined): StageState {
  switch (conditionKind(c)) {
    case "ok":
      return "done";
    case "progress":
      return "active";
    case "error":
      return "failed";
    default:
      return c ? "failed" : "pending";
  }
}

export function exposedPorts(c: Component) {
  return (c.spec.ports ?? []).filter((p) => p.expose);
}

export function componentStages(component: Component, app: Application | undefined): Stage[] {
  const stages: Stage[] = [{ label: "Saved", state: "done", detail: `Version ${component.metadata.resourceVersion}` }];

  const appReady = findCondition(app?.status.conditions, "Ready");
  stages.push({
    label: "Application ready",
    state: app ? stateOf(appReady) : "failed",
    detail: app ? (appReady?.reason ?? "Not reconciled yet") : "Owning application not found",
  });

  // Since spec 020 a Component runs nowhere by itself: it's Ready once its
  // current spec is a release. Running, health and endpoints belong to each
  // Deployment (the Deploy tab), so there's no "Reachable" stage here.
  const ready = findCondition(component.status.conditions, "Ready");
  const deployed = stateOf(ready);
  stages.push({
    label: "Released",
    // While the application isn't ready, the component's own state can only
    // be "waiting"; show that rather than a stale failure.
    state: stages[1]!.state === "done" ? deployed : deployed === "done" ? "done" : "pending",
    detail: ready?.reason ?? "Not reconciled yet",
  });

  return stages;
}

/** An app's first way to running in an environment, from what the platform says. */
export function firstRunStages(component: Component, d: OverviewDeployment, failed: boolean): Stage[] {
  const stages: Stage[] = [{ label: "Created", state: "done" }];
  const runs = conditionKind(d.ready ?? undefined) === "ok";
  let built = true;
  if (component.spec.source) {
    const c = findCondition(component.status.conditions, "Built");
    built = runs || c?.status === "True";
    stages.push({ label: "Building", state: built ? "done" : buildFailed(component) ? "failed" : "active" });
  }
  stages.push({ label: "Starting", state: runs ? "done" : !built ? "pending" : failed ? "failed" : "active" });
  stages.push({ label: "Running", state: runs ? "done" : "pending" });
  return stages;
}

/** Whether it has no image because its last build ended without one (core/reconcile/componentbuild.go). */
export const buildFailed = (component: Component) => {
  const c = findCondition(component.status.conditions, "Built");
  return c?.status === "False" && (c.message ?? "").startsWith("the last build, ");
};
