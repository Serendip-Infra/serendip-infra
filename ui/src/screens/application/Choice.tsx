import { useState } from "react";
import type { ProjectOverview } from "../../api/types";
import { SelectField, TextField } from "../../components/Field";
import { usePermissions } from "../../hooks/usePermissions";
import { action } from "../../lib/permissions";
import { dnsLabelError } from "../common";

const makeNew = "new";

/**
 * Which Application (a "group" in the console) a new app goes in. A Project's first app makes one,
 * named after the Project, without asking. After that it goes in the first
 * one unless another, or a new one, is chosen. On an Application's own
 * page there's nothing to choose.
 */
export function useApplicationChoice(o: ProjectOverview, fixed: string | undefined) {
  const canAdd = usePermissions({ kind: "Project", id: o.id }).can(action("Application", "write")) !== false;
  const [picked, setPicked] = useState<string>();
  const [typed, setTyped] = useState("");
  const first = o.applications.length === 0;
  const value = fixed ?? picked ?? o.applications[0]?.id ?? makeNew;
  const id = value === makeNew ? undefined : value;
  const own = o.name && !dnsLabelError(o.name, "name") ? o.name : "apps";
  const name = first ? own : typed.trim();
  const problem = id || first ? undefined : (dnsLabelError(name, "name") ?? (o.applications.some((a) => a.name === name) ? `There's already a group named ${name} here.` : undefined));
  const field = (error: string | undefined) =>
    fixed || first ? null : (
      <>
        <SelectField
          id="app-in"
          label="Group"
          hint="Apps in the same group can call each other. One group is enough for most projects."
          value={value}
          onChange={(e) => setPicked(e.target.value)}
          options={[...o.applications.map((a) => ({ value: a.id, label: a.name })), ...(canAdd ? [{ value: makeNew, label: "A new group" }] : [])]}
          {...(error && id ? { error } : {})}
        />
        {!id && <TextField id="app-in-name" label="Group name" value={typed} onChange={(e) => setTyped(e.target.value)} {...(error ? { error } : {})} required />}
      </>
    );
  return {
    /** The one chosen; undefined for a new one, named name. */
    id,
    name,
    problem,
    field,
    /** It's made now, so trying again uses it. */
    use: setPicked,
  };
}
