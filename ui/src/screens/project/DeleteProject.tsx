import { useState } from "react";
import type { Project } from "../../api/types";
import { DeleteConfirm } from "../../components/Delete";
import { usePermissions } from "../../hooks/usePermissions";
import { action } from "../../lib/permissions";
import { navigate } from "../../lib/router";

/** Deleting a Project, from its Settings. */
export function useProjectDelete(project: Project | undefined) {
  const [asking, setAsking] = useState(false);
  const allowed = usePermissions(project ? { kind: "Project", id: project.metadata.id } : {}).can(action("Project", "delete"));
  const ask = () => setAsking(true);
  const dialog = project && asking && (
    <DeleteConfirm
      target={{ kind: "Project", id: project.metadata.id, name: project.metadata.name }}
      cascade
      onDeleted={(approval) => navigate(approval ? `/approvals/${encodeURIComponent(approval)}` : "/projects")}
      onCancel={() => setAsking(false)}
    />
  );
  return { dialog, ask, allowed };
}
