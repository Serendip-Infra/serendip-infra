import { useEffect, useState } from "react";
import { apiList } from "../api/client";
import type { GraphRef, Secret } from "../api/types";
import { usePermissions } from "../hooks/usePermissions";
import { action } from "../lib/permissions";
import { DeleteConfirm } from "./Delete";

/**
 * UnusedSecret offers to delete the secret of a variable that was just
 * removed, when nothing else the person can see uses it (spec 035 T055).
 * Otherwise it shows nothing, and is done.
 */
export function UnusedSecret({ secret, variable, app, onDone }: { secret: Secret; variable: string; app: string; onDone: () => void }) {
  const id = secret.metadata.id;
  const may = usePermissions({ kind: "Secret", id }).can(action("Secret", "delete"));
  const [free, setFree] = useState<boolean>();
  useEffect(() => {
    const ctl = new AbortController();
    apiList<GraphRef>(`/v1/graph/Secret/${encodeURIComponent(id)}/dependents`, ctl.signal)
      .then((uses) => setFree(uses.length === 0))
      .catch(() => !ctl.signal.aborted && setFree(false));
    return () => ctl.abort();
  }, [id]);
  const not = free === false || may === false;
  useEffect(() => {
    if (not) onDone();
  }, [not]);
  if (!free || !may) return null;
  return <DeleteConfirm target={{ kind: "Secret", id, name: secret.metadata.name }} cascade={false} warning={<p>{`${variable} is gone from ${app}. Nothing else you can see uses its secret.`}</p>} onDeleted={onDone} onCancel={onDone} />;
}
