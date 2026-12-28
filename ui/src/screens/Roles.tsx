// Roles on Access control (spec 035 T035): what each one allows, and making,
// changing and deleting custom ones. As in Azure, a role lists what it may do
// as actions, and says where it can be given, never the whole platform.
import { useEffect, useState } from "react";
import { apiFetch, apiList, isShown, type ApiError, type NetworkError } from "../api/client";
import type { Permission, PermissionsView, Project, RoleDefinition, Scope } from "../api/types";
import { DeleteConfirm } from "../components/Delete";
import { Dialog } from "../components/Dialog";
import { DialogForm } from "../components/DialogForm";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { More } from "../components/Menu";
import { RequestError } from "../components/RequestError";
import { say } from "../components/Small";
import { LoadingState, Notice } from "../components/States";
import type { Access } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { allows, deleteRoleDefinitions, sameScope, scopeParam, writeRoleDefinitions } from "../lib/permissions";
import { blockOf, blockText, noSuchAction, shortAction, withAction, type ActionInfo, type BlockText } from "../lib/roles";
import { capital } from "../lib/rollout";
import { placeWords, useScopeName } from "./Access";
import { Failure, useWrite } from "./common";

const rolesPath = "/v1/authorization/roleDefinitions";
const rolePath = (id: string) => `${rolesPath}/${encodeURIComponent(id)}`;

type Open = { kind: "new" } | { kind: "change"; id: string } | { kind: "delete"; role: RoleDefinition };

/** What each role allows, as Azure's Roles view, with the custom ones to change. */
export function Roles({ roles, scope, access }: { roles: { data: RoleDefinition[] | undefined; error: ApiError | NetworkError | undefined; refresh: () => void }; scope: Scope; access: Access }) {
  const [open, setOpen] = useState<Open>();
  const close = () => setOpen(undefined);
  const done = () => {
    close();
    roles.refresh();
  };
  if (roles.error) return <RequestError error={roles.error} what="roles" />;
  if (!roles.data) return <LoadingState what="roles" />;
  const all = roles.data;
  return (
    <div className="rows">
      <dl className="role-list">
        {all.map((r) => (
          <div key={r.metadata.id}>
            <dt className="card-head">
              <span>
                {r.spec.roleName}
                {!r.builtIn && <span className="field-hint"> Custom</span>}
              </span>
              {!r.builtIn && <CustomRoleMenu role={r} onOpen={setOpen} />}
            </dt>
            <dd>{r.spec.description ?? ""}</dd>
          </div>
        ))}
      </dl>
      <div>
        <Guarded allowed={access.can(writeRoleDefinitions)} label="New role" reason="Your roles here don't allow making a role.">
          <button type="button" className="button" onClick={() => setOpen({ kind: "new" })}>
            New role
          </button>
        </Guarded>
      </div>
      {open?.kind === "new" && <RoleForm all={all} here={scope} onDone={done} onCancel={close} />}
      {open?.kind === "change" && <ChangeRole id={open.id} all={all} here={scope} onDone={done} onCancel={close} />}
      {open?.kind === "delete" && (
        <DeleteConfirm
          target={{ kind: "RoleDefinition", id: open.role.metadata.id, name: open.role.spec.roleName }}
          path={rolePath(open.role.metadata.id)}
          cascade={false}
          noun="role"
          note="One that someone still has can't be deleted."
          onDeleted={() => {
            say(`${open.role.spec.roleName} deleted`);
            done();
          }}
          onCancel={close}
        />
      )}
    </div>
  );
}

/** A role is changed or deleted by someone who may do so everywhere it can be given. */
function CustomRoleMenu({ role, onOpen }: { role: RoleDefinition; onOpen: (o: Open) => void }) {
  const at = (role.spec.assignableScopes ?? []).map(scopeParam);
  const perms = usePoll((s) => Promise.all(at.map((p) => apiFetch<PermissionsView>("GET", `/v1/authorization/permissions?scope=${encodeURIComponent(p)}`, undefined, s))), 60_000, `perms-role-${at.join()}`);
  const refusal = (action: string, what: string) => (!perms.data ? "Checking your access…" : perms.data.every((p) => allows(p.permissions ?? [], action)) ? undefined : `Your roles don't allow ${what} it everywhere it can be given.`);
  return (
    <More
      of={role.spec.roleName}
      items={[
        { label: "Change role", onSelect: () => onOpen({ kind: "change", id: role.metadata.id }), reason: refusal(writeRoleDefinitions, "changing") },
        { label: "Delete role", danger: true, onSelect: () => onOpen({ kind: "delete", role }), reason: refusal(deleteRoleDefinitions, "deleting") },
      ]}
    />
  );
}

/** Reads the role as it is now, then opens the form on it. */
function ChangeRole({ id, ...rest }: { id: string; all: RoleDefinition[]; here: Scope; onDone: () => void; onCancel: () => void }) {
  const [role, setRole] = useState<RoleDefinition>();
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  useEffect(() => {
    const ctl = new AbortController();
    apiFetch<RoleDefinition>("GET", rolePath(id), undefined, ctl.signal).then(setRole, (err) => !ctl.signal.aborted && isShown(err) && setFailure(err));
    return () => ctl.abort();
  }, [id]);
  if (role) return <RoleForm role={role} {...rest} />;
  return (
    <Dialog title="Change role" onClose={rest.onCancel}>
      {failure ? <RequestError error={failure} what="the role" /> : <LoadingState what="the role" />}
      <div className="form-actions">
        <button type="button" className="button" onClick={rest.onCancel}>
          Cancel
        </button>
      </div>
    </Dialog>
  );
}

const emptyBlock: BlockText = { actions: "", notActions: "", dataActions: "", notDataActions: "" };

/** Makes a role, or changes one. The server checks every action and place. */
function RoleForm({ role, all, here, onDone, onCancel }: { role?: RoleDefinition; all: RoleDefinition[]; here: Scope; onDone: () => void; onCancel: () => void }) {
  const known = usePoll((s) => apiList<ActionInfo>("/v1/authorization/actions", s), 300_000, "role-actions");
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "role-projects");
  const [name, setName] = useState(role?.spec.roleName ?? "");
  const [description, setDescription] = useState(role?.spec.description ?? "");
  const [from, setFrom] = useState("");
  const [blocks, setBlocks] = useState<BlockText[]>(role ? role.spec.permissions.map(blockText) : [emptyBlock]);
  const [places, setPlaces] = useState<Scope[]>(role?.spec.assignableScopes ?? (here.kind ? [here] : []));
  const [touched, setTouched] = useState(false);
  const w = useWrite();

  // The Projects, and any other place it's for already.
  const offered: Scope[] = (projects.data ?? []).map((p) => ({ kind: "Project", id: p.metadata.id }));
  for (const s of [...(here.kind ? [here] : []), ...(role?.spec.assignableScopes ?? [])]) if (!offered.some((o) => sameScope(o, s))) offered.push(s);

  const permissions: Permission[] = blocks.map(blockOf);
  const spec = { ...role?.spec, roleName: name.trim(), description: description.trim(), permissions, assignableScopes: places };
  const body = { metadata: role?.metadata ?? {}, spec };
  const method = role ? "PUT" : "POST";
  const leftOut = new Set(all.filter((r) => r.builtIn).flatMap((r) => r.spec.permissions.flatMap((p) => p.notActions ?? [])));
  const path = role ? rolePath(role.metadata.id) : rolesPath;
  const nameError = touched && !name.trim() ? "Enter a name." : undefined;
  const placeError = touched && places.length === 0;
  const nothing = (p: Permission) => !p.actions && !p.dataActions;
  const change = (i: number, next: Partial<BlockText>) => setBlocks(blocks.map((b, n) => (n === i ? { ...b, ...next } : b)));

  function submit() {
    setTouched(true);
    if (!name.trim() || places.length === 0 || permissions.some(nothing)) return;
    void w.run<RoleDefinition>(method, path, body, () => {
      say(role ? `${name.trim()} changed` : `${name.trim()} made`);
      onDone();
    });
  }

  return (
    <DialogForm title={role ? `Change ${role.spec.roleName}` : "New role"} submit={role ? "Save role" : "Make role"} busyLabel="Saving…" busy={w.busy} failure={w.failure && <Failure error={w.failure} what="The role wasn't saved." />} request={{ method, path, body }} onSubmit={submit} onCancel={onCancel}>
      {role && <Notice>Everyone who has this role gets the change at once.</Notice>}
      <TextField id="role-name" label="Name" value={name} maxLength={128} onChange={(e) => setName(e.target.value)} {...(nameError ? { error: nameError } : {})} required />
      <TextField id="role-description" label="What it's for (optional)" value={description} maxLength={1024} onChange={(e) => setDescription(e.target.value)} />
      {!role && (
        <SelectField
          id="role-from"
          label="Start from"
          value={from}
          onChange={(e) => {
            setFrom(e.target.value);
            setBlocks(all.find((r) => r.metadata.id === e.target.value)?.spec.permissions.map(blockText) ?? [emptyBlock]);
          }}
          options={[{ value: "", label: "Nothing" }, ...all.map((r) => ({ value: r.metadata.id, label: r.spec.roleName }))]}
        />
      )}
      {blocks.map((b, i) => (
        <Block key={i} n={i} of={blocks.length} block={b} known={known.data ?? []} leftOut={leftOut} missing={touched && nothing(permissions[i]!)} onChange={(next) => change(i, next)} />
      ))}
      {known.error && <p className="field-hint">The list of actions couldn't be read. You can still type them.</p>}
      <fieldset>
        <legend>Where it can be given</legend>
        {offered.map((s) => (
          <div key={scopeParam(s)}>
            <label className="checkbox">
              <input type="checkbox" checked={places.some((p) => sameScope(p, s))} onChange={(e) => setPlaces(e.target.checked ? [...places, s] : places.filter((p) => !sameScope(p, s)))} />
              <PlaceName scope={s} name={s.kind === "Project" ? projects.data?.find((p) => p.metadata.id === s.id)?.metadata.name : undefined} />
            </label>
          </div>
        ))}
        {projects.error && <p className="field-hint">Your projects couldn't be read, so some may be missing.</p>}
        {placeError && <span className="field-error">Choose at least one.</span>}
      </fieldset>
    </DialogForm>
  );
}

function PlaceName({ scope, name }: { scope: Scope; name: string | undefined }) {
  const read = useScopeName(name === undefined ? scope : {});
  const known = name ?? read;
  return <>{known === undefined ? `${scope.kind} ${scope.id}` : capital(placeWords(scope, known))}</>;
}

/** One block of a role's permissions. What's taken away counts only within its own block, so several are never joined. */
function Block({ n, of, block, known, leftOut, missing, onChange }: { n: number; of: number; block: BlockText; known: ActionInfo[]; leftOut: ReadonlySet<string>; missing: boolean; onChange: (next: Partial<BlockText>) => void }) {
  const p = blockOf(block);
  const unknown = known.length > 0 ? noSuchAction(p, known, leftOut) : [];
  const chosen = new Set([...(p.actions ?? []), ...(p.dataActions ?? [])]);
  const id = (field: string) => `role-${field}-${n}`;
  return (
    <fieldset className="rows">
      <legend>{of > 1 ? `Permissions, part ${n + 1}` : "Permissions"}</legend>
      <SelectField
        id={id("add")}
        label="Add an action"
        value=""
        onChange={(e) => {
          const a = known.find((k) => k.name === e.target.value);
          if (a) onChange(withAction(block, a));
        }}
        options={[{ value: "", label: "Choose an action" }, ...known.filter((a) => !chosen.has(a.name)).map((a) => ({ value: a.name, label: `${shortAction(a.name)}${a.data ? " (the values)" : ""}` }))]}
      />
      <TextAreaField id={id("actions")} label="It may" hint="One action a line. One * stands for anything: */read." value={block.actions} onChange={(e) => onChange({ actions: e.target.value })} {...(missing ? { error: "Add at least one action." } : {})} />
      <TextAreaField id={id("not")} label="But not (optional)" value={block.notActions} onChange={(e) => onChange({ notActions: e.target.value })} />
      <TextAreaField id={id("data")} label="With secrets' values, it may (optional)" value={block.dataActions} onChange={(e) => onChange({ dataActions: e.target.value })} />
      {block.notDataActions && <TextAreaField id={id("notdata")} label="With secrets' values, but not" value={block.notDataActions} onChange={(e) => onChange({ notDataActions: e.target.value })} />}
      {unknown.length > 0 && (
        <Notice>
          No action is called <span className="mono">{unknown.join(", ")}</span>, so it does nothing.
        </Notice>
      )}
    </fieldset>
  );
}
