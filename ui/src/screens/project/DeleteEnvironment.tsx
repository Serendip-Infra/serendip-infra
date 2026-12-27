import { useState } from "react";
import type { Environment, Project } from "../../api/types";
import { DeleteConfirm } from "../../components/Delete";
import type { MenuItem } from "../../components/Menu";
import { usePermissions } from "../../hooks/usePermissions";
import { action } from "../../lib/permissions";
import { afterDelete } from "../../lib/pipeline";
import { navigate } from "../../lib/router";

const enc = encodeURIComponent;

/** Why env can't be deleted here, or undefined when it can. */
export function useWhyNotDelete(env: Environment | undefined, project: Project | undefined): string | undefined {
  const allowed = usePermissions(env ? { kind: "Environment", id: env.metadata.id } : {}).can(action("Environment", "delete"));
  if (allowed === undefined) return "Checking your access…";
  if (!allowed) return "Your roles don't allow deleting this environment.";
  if (env && afterDelete(project?.spec.pipeline, env.metadata.id) === "split") return "Several environments come right after it. First choose which one is next.";
  return undefined;
}

/**
 * Asks before deleting an environment. What runs in it goes too, and the
 * server joins the promotion order up around it. Kept outside any form:
 * Enter in its name field would send that form.
 */
export function DeleteEnvironment({ env, project, envs, onCancel }: { env: Environment; project: Project | undefined; envs: Environment[]; onCancel: () => void }) {
  return (
    <DeleteConfirm
      target={{ kind: "Environment", id: env.metadata.id, name: env.metadata.name }}
      cascade
      warning={project ? orderAfter(env.metadata.id, project, envs) : "How this changes the promotion order couldn't be read."}
      onDeleted={(approval) => navigate(approval ? `/approvals/${enc(approval)}` : `/projects/${enc(project?.metadata.id ?? "")}`)}
      onCancel={onCancel}
    />
  );
}

/** Deleting the environment a page shows, from its More menu. */
export function useEnvironmentDelete(env: Environment | undefined, project: Project | undefined, envs: Environment[]) {
  const [asking, setAsking] = useState(false);
  const reason = useWhyNotDelete(env, project);
  const items: MenuItem[] = env ? [{ label: `Delete ${env.metadata.name}`, danger: true, onSelect: () => setAsking(true), reason }] : [];
  const dialog = env && asking && <DeleteEnvironment env={env} project={project} envs={envs} onCancel={() => setAsking(false)} />;
  return { items, dialog };
}

/** What changes for the other environments. One the person can't see is "another environment". */
function orderAfter(id: string, project: Project, envs: Environment[]): string | undefined {
  const names = (ids: string[], or: string) => [...new Set(ids.map((x) => envs.find((e) => e.metadata.id === x)?.metadata.name ?? "another environment"))].join(` ${or} `);
  const after = afterDelete(project.spec.pipeline, id);
  if (after === "same" || after === "split") return undefined;
  if (after === "no order") return "No promotion order is left: new versions can then go straight to any environment.";
  if ("first" in after) return `New versions will then go straight to ${names([after.first], "and")}.`;
  return `${names(after.next, "and")} will then be promoted from ${names(after.from, "or")}.`;
}
