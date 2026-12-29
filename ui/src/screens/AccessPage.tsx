import { apiList } from "../api/client";
import type { Environment, Scope } from "../api/types";
import { usePoll } from "../hooks/usePoll";
import { AccessControl, useScopeName, type InitialPrincipal } from "./Access";

/** What's reached from a list outside any Project, so the path back names it. */
const lists: Record<string, [string, string, string]> = { Secret: ["Secrets", "/secrets", "/secrets/"], BackupVault: ["Volumes", "/volumes", "/volumes/vaults/"], Volume: ["Volumes", "/volumes", "/volumes/"] };

/**
 * AccessPage is Access control for the platform, a Project, one of its
 * environments, an Application, an app, a Secret or a backup vault. initial
 * fills in the form (an app's "Give it a role" link, spec 036).
 */
export function AccessPage({ scope, initial }: { scope: Scope; initial?: InitialPrincipal | undefined }) {
  const name = useScopeName(scope);
  const project = scope.kind === "Project" ? scope.id! : undefined;
  const envs = usePoll((s) => (project ? apiList<Environment>(`/v1/environments?ownerId=${encodeURIComponent(project)}`, s) : Promise.resolve(undefined)), 60_000, `access-envs-${project ?? ""}`);
  const list = lists[scope.kind ?? ""];
  return (
    <AccessControl
      key={`${scope.kind ?? ""}/${scope.id ?? ""}`}
      scope={scope}
      name={name}
      envs={envs.data}
      envsUnread={envs.error !== undefined && !envs.data}
      initial={initial}
      {...(list
        ? {
            crumbs: [
              { label: list[0], to: list[1] },
              { label: name ?? scope.kind!, to: list[2] + encodeURIComponent(scope.id!) },
            ],
          }
        : {})}
    />
  );
}
