import { apiFetch } from "../api/client";
import type { Application, Component, Project, Scope, Secret } from "../api/types";
import { usePoll } from "../hooks/usePoll";
import { AccessControl, type InitialPrincipal } from "./Access";

const paths: Record<string, string> = { Application: "applications", Component: "components", Project: "projects", Secret: "secrets" };

/**
 * AccessPage is /access?scope=…: the Access control page for "/" (from
 * Overview), a Project, an Application, a Component or a Secret, with the
 * resource's name and a way back to it. initial fills in the add form
 * (a deployment's "Assign it a role" link, spec 036).
 */
export function AccessPage({ scope, initial }: { scope: Scope; initial?: InitialPrincipal | undefined }) {
  const kind = scope.kind ?? "";
  const id = scope.id ?? "";
  const path = paths[kind] ?? "";
  const target = usePoll(
    (s) => (path ? apiFetch<Application | Component | Project | Secret>("GET", `/v1/${path}/${encodeURIComponent(id)}`, undefined, s) : Promise.resolve(undefined)),
    60_000,
    `access-target-${kind}-${id}`,
  );
  const name = target.data?.metadata.name;
  const common = { scope, initial, ...(name ? { name } : {}) };

  if (!kind) return <AccessControl scope={scope} initial={initial} crumbs={[{ label: "Overview", to: "/" }]} />;
  if (kind === "Application") {
    return (
      <AccessControl
        {...common}
        crumbs={[
          { label: "Applications", to: "/applications" },
          { label: name ?? "Application", to: `/applications/${encodeURIComponent(id)}` },
        ]}
      />
    );
  }
  if (kind === "Component") {
    const appId = target.data?.metadata.ownerRefs?.find((o) => o.kind === "Application")?.id;
    const crumbs = [{ label: "Applications", to: "/applications" }];
    if (appId) crumbs.push({ label: name ?? "Component", to: `/applications/${encodeURIComponent(appId)}/components/${encodeURIComponent(id)}` });
    return <AccessControl {...common} crumbs={crumbs} />;
  }
  if (kind === "Project") {
    return (
      <AccessControl
        {...common}
        crumbs={[
          { label: "Projects", to: "/projects" },
          { label: name ?? "Project", to: `/projects/${encodeURIComponent(id)}` },
        ]}
      />
    );
  }
  if (kind === "Secret") {
    return (
      <AccessControl
        {...common}
        crumbs={[
          { label: "Secrets", to: "/secrets" },
          { label: name ?? "Secret", to: `/secrets/${encodeURIComponent(id)}` },
        ]}
      />
    );
  }
  return <AccessControl scope={scope} initial={initial} name={`${kind} ${id}`} />;
}
