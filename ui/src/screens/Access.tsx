import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../api/client";
import { share } from "../api/shared";
import type { DirectoryItem, DirectoryView, Environment, GroupsView, KnownPrincipal, PrincipalRef, PrincipalType, RoleAssignment, RoleDefinition, Scope } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { Dialog } from "../components/Dialog";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand, Initials, say } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { useSession } from "../hooks/useSession";
import { accessPath, action, assignRoles, removeRoles, scopeParam } from "../lib/permissions";
import { capital } from "../lib/rollout";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { Roles } from "./Roles";
import { scrollable } from "../lib/scrollable";

// Access control (spec 017, laid out anew in spec 035 T015). The page always
// says where its roles apply; one given higher up says where, and links there,
// because that's where it's removed.

// The types a role can be assigned to here. A node's one role comes with
// its join (spec 031), so it isn't offered.
const principalTypes: Array<{ value: PrincipalType; label: string }> = [
  { value: "person", label: "Person" },
  { value: "group", label: "Group" },
  { value: "apiKey", label: "API key" },
  { value: "agent", label: "AI agent" },
  { value: "workload", label: "App (its own identity)" },
];

const typeLabels: Record<string, string> = { person: "Person", group: "Group", apiKey: "API key", agent: "AI agent", workload: "App", node: "Machine" };

/** A principal to fill the add form with, from a link (a deployment's "Assign it a role"). */
export interface InitialPrincipal {
  type: PrincipalType;
  id: string;
}

/** A principal as the pickers know it: from the directory or from sign-ins. */
type Candidate = DirectoryItem;

/**
 * useDirectory searches the identity provider's people or groups as the
 * user types (spec 018), a moment after they stop. Other principal types
 * have no directory: undefined. A failed search (403 for callers who can't
 * assign anywhere) is undefined too; the known principals still suggest.
 */
function useDirectory(type: PrincipalType | undefined, query: string): DirectoryView | undefined {
  const [view, setView] = useState<DirectoryView>();
  useEffect(() => {
    if (type !== "person" && type !== "group") {
      setView(undefined);
      return;
    }
    const ctl = new AbortController();
    share(ctl.signal, 2_000); // two pickers on one page ask the same
    const timer = setTimeout(() => {
      apiFetch<DirectoryView>("GET", `/v1/authorization/directory?type=${type}&q=${encodeURIComponent(query.trim().slice(0, 100))}`, undefined, ctl.signal)
        .then((v) => setView(Array.isArray(v?.items) ? v : undefined))
        .catch(() => setView(undefined));
    }, 250);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [type, query]);
  return view;
}

/** candidates merges a directory answer with the principals seen sign in, for one type. */
function candidates(type: PrincipalType, known: KnownPrincipal[], dir: DirectoryView | undefined): Candidate[] {
  const out: Candidate[] = (dir?.items ?? []).filter((c) => c.type === type);
  for (const p of known) {
    if (p.type === type && !out.some((c) => c.id === p.id)) out.push(p.displayName ? { type: p.type, id: p.id, displayName: p.displayName } : { type: p.type, id: p.id });
  }
  return out;
}

/** DirectoryNote says where suggestions come from, when that matters. */
function DirectoryNote({ dir }: { dir: DirectoryView | undefined }) {
  if (!dir) return null;
  if (dir.source === "signedIn") {
    return <p className="field-hint">The identity provider can't be reached, so only people and groups who have signed in are suggested.</p>;
  }
  return dir.truncated ? <p className="field-hint">More match: type more of the name.</p> : null;
}

const typeLabel = (t: string) => typeLabels[t] ?? t;

const nouns: Record<string, string> = { Application: "application", Component: "app", Secret: "secret", BackupVault: "backup vault", Volume: "volume", Node: "machine" };

/** Where a role applies, in words: "the whole project shop", "development", "secret db-password". */
export function placeWords(s: Scope, name: string | undefined): string {
  if (!s.kind) return "the whole platform";
  const n = name ?? "";
  if (s.kind === "Project") return `the whole project ${n}`.trim();
  if (s.kind === "Environment") return n || "one environment";
  return `${nouns[s.kind] ?? s.kind.toLowerCase()} ${n}`.trim();
}

/** The name of what a scope names, once read; undefined while it isn't, or if it may not be. */
export function useScopeName(s: Scope): string | undefined {
  const path = s.kind && s.id ? `/v1/${action(s.kind, "read").split("/")[1]}/${encodeURIComponent(s.id)}` : undefined;
  return usePoll((sig) => (path ? apiFetch<{ metadata: { name: string } }>("GET", path, undefined, sig) : Promise.resolve(undefined)), 60_000, `scope-name-${path ?? ""}`).data?.metadata?.name;
}

/** Where an inherited role was given, as a link to it: it's changed there. */
function GivenAt({ scope }: { scope: Scope }) {
  const name = useScopeName(scope);
  return <Link to={accessPath(scope)}>{capital(placeWords(scope, name))}</Link>;
}

/** Someone's name, with their kind under it, and their identifier when the name alone doesn't tell them apart. */
function Who({ type, id, name, shared, note }: { type: string; id: string; name: string | undefined; shared: boolean; note?: ReactNode }) {
  return (
    <span className="who">
      <Initials name={name ?? id} kind={type === "person" ? "person" : type === "agent" ? "agent" : "other"} />
      <span>
        {name ?? <span className="mono">{id}</span>}
        <span className="cell-detail">
          {typeLabel(type)}
          {name && shared && (
            <>
              , <span className="mono">{id}</span>
            </>
          )}
          {note}
        </span>
      </span>
    </span>
  );
}

/** The signed-in person's name, as the server records it. */
const useMyName = () => useSession().data?.actor?.replace(/^person:/, "");

/**
 * AccessControl is Azure's IAM page for one scope: who has which role here
 * and where it was given, giving access, and checking what someone can do.
 * envs are a Project's environments: access can be given in only one, and
 * what was given in one is listed with the Project's own (Azure's page lists
 * only what applies to all of it, which reads as "no access").
 */
export function AccessControl({ scope, name, envs, envsUnread = false, crumbs, initial }: { scope: Scope; name?: string | undefined; envs?: Environment[] | undefined; /** The environments couldn't be read. */ envsUnread?: boolean; crumbs?: Array<{ label: string; to: string }>; initial?: InitialPrincipal | undefined }) {
  const param = scopeParam(scope);
  const assignments = usePoll((s) => apiList<RoleAssignment>(`/v1/authorization/roleAssignments?scope=${encodeURIComponent(param)}`, s), 15_000, `assignments-${param}`);
  const inside = usePoll(
    async (s) => {
      if (scope.kind !== "Project" || !envs) return undefined;
      const each = await Promise.all(envs.map((e) => apiList<RoleAssignment>(`/v1/authorization/roleAssignments?scope=${encodeURIComponent(scopeParam({ kind: "Environment", id: e.metadata.id }))}`, s)));
      return each.flat().filter((a) => !a.inherited);
    },
    15_000,
    `assignments-inside-${param}-${(envs ?? []).map((e) => e.metadata.id).join()}`,
  );
  const insideState = scope.kind !== "Project" || inside.data ? undefined : inside.error || envsUnread ? "unread" : "loading";
  const refresh = () => {
    assignments.refresh();
    inside.refresh();
  };
  const roles = usePoll((s) => apiList<RoleDefinition>("/v1/authorization/roleDefinitions", s), 60_000, "role-definitions");
  const access = usePermissions(scope);
  const canAssign = access.can(assignRoles);
  const canRemove = access.can(removeRoles);
  // Only for callers who can assign somewhere; others get 403 and see
  // subjects instead of names.
  const principals = usePoll((s) => apiList<KnownPrincipal>("/v1/authorization/principals", s), 60_000, "principals");
  const roleName = (id: string) => roles.data?.find((r) => r.metadata.id === id)?.spec.roleName ?? id;
  const who = (type: string, id: string) => principals.data?.find((p) => p.type === type && p.id === id)?.displayName;
  const [removing, setRemoving] = useState<RoleAssignment>();
  const [open, setOpen] = useState<"give" | "check" | undefined>(initial ? "give" : undefined);
  const place = placeWords(scope, name);
  // What can be changed here first, then what comes from above.
  const own = assignments.data ?? [];
  const list = [...own.filter((a) => !a.inherited), ...(inside.data ?? []), ...own.filter((a) => a.inherited)];
  /** The one environment of this Project a role was given in. */
  const onlyIn = (a: RoleAssignment) => (scope.kind === "Project" && a.spec.scope.kind === "Environment" ? (envs?.find((e) => e.metadata.id === a.spec.scope.id)?.metadata.name ?? "one environment") : undefined);
  const here = list.some((a) => !a.inherited);
  const shared = (p: PrincipalRef) => principals.data?.some((x) => x.type === p.type && x.id !== p.id && x.displayName === who(p.type, p.id)) ?? false;

  return (
    <>
      <PageHeader
        {...(crumbs ? { crumbs } : {})}
        title="Access control"
        meta={`Roles here apply to ${place}${scope.kind === "Secret" ? "" : " and everything in it"}.`}
        actions={
          <>
            <Guarded allowed={canAssign} label="Give access" reason="Your roles here don't allow giving access.">
              <button type="button" className="button button--primary" onClick={() => setOpen("give")}>
                Give access
              </button>
            </Guarded>
            <button type="button" className="button" onClick={() => setOpen("check")}>
              Check access
            </button>
          </>
        }
      />

      {open === "give" && canAssign && <GiveAccess scope={scope} name={name} envs={envs} roles={roles.data ?? []} principals={principals.data ?? []} initial={initial} onClose={() => setOpen(undefined)} onAdded={refresh} />}
      {open === "check" && <CheckAccess place={place} assignments={list} onlyIn={onlyIn} inside={insideState} roles={roles.data ?? []} principals={principals.data ?? []} onClose={() => setOpen(undefined)} />}
      {removing && (
        <RemoveAssignment
          assignment={removing}
          role={roleName(removing.spec.roleDefinitionId)}
          who={who(removing.spec.principal.type, removing.spec.principal.id) ?? removing.spec.principal.id}
          place={onlyIn(removing) ?? place}
          onDone={() => {
            setRemoving(undefined);
            refresh();
          }}
          onClose={() => setRemoving(undefined)}
        />
      )}

      <section className="section" aria-label="Who has access">
        {assignments.error ? (
          <RequestError error={assignments.error} what="who has access" />
        ) : !assignments.data ? (
          <LoadingState what="who has access" />
        ) : list.length === 0 && !insideState ? (
          <EmptyState title="Nobody has a role here yet">Owners of the whole platform can still act here.</EmptyState>
        ) : (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Who</th>
                  <th scope="col">Role</th>
                  <th scope="col">Given at</th>
                  {canRemove && here && (
                    <th scope="col">
                      <span className="visually-hidden">Remove</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.map((a) => {
                  const p = a.spec.principal;
                  const display = who(p.type, p.id);
                  return (
                    <tr key={a.metadata.id}>
                      <td>
                        <Who type={p.type} id={p.id} name={display} shared={shared(p)} note={p.sponsor && `. ${who(p.sponsor.type, p.sponsor.id) ?? p.sponsor.id} answers for it`} />
                      </td>
                      <td>
                        {roleName(a.spec.roleDefinitionId)}
                        {a.spec.description && <span className="cell-detail">{a.spec.description}</span>}
                        {p.type === "group" && a.status?.conditions?.some((c) => c.type === "PrincipalFound" && c.status === "False") && <span className="cell-detail">No such group, so this reaches nobody. Remove it, or use the right group.</span>}
                      </td>
                      <td>
                        {a.inherited ? <GivenAt scope={a.spec.scope} /> : onlyIn(a) ? `Only ${onlyIn(a)}` : capital(place)}
                      </td>
                      {canRemove && here && (
                        <td>
                          {/* As in Azure, an inherited one is removed where it was made. */}
                          {!a.inherited && (
                            <button type="button" className="link-button" onClick={() => setRemoving(a)} aria-label={`Remove ${roleName(a.spec.roleDefinitionId)} from ${display ?? p.id}${onlyIn(a) ? ` in ${onlyIn(a)}` : ""}`}>
                              Remove
                            </button>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {list.some((a) => a.inherited) && <p className="field-hint">A role given higher up is changed or removed there.</p>}
        {insideState === "unread" && <p className="field-hint">Roles given in one environment couldn't be read, so they aren't listed.</p>}
      </section>

      <div>
        <Expand title="Roles, and what each allows">
          <Roles roles={roles} scope={scope} access={access} />
        </Expand>
        <ApiEquivalent request={{ method: "GET", path: `/v1/authorization/roleAssignments?scope=${encodeURIComponent(param)}` }} />
      </div>
    </>
  );
}

/**
 * RemoveAssignment asks before taking a role away, and shows the request.
 * The server refuses to remove the last Owner of the whole platform (409).
 */
export function RemoveAssignment({ assignment, role, who, place, onDone, onClose }: { assignment: RoleAssignment; role: string; who: string; place: string; onDone: () => void; onClose: () => void }) {
  const me = useMyName();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const path = `/v1/authorization/roleAssignments/${encodeURIComponent(assignment.metadata.id)}`;
  const last = failure instanceof ApiError && failure.status === 409;

  async function remove() {
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<void>("DELETE", path);
      say(`${who} is no longer ${role} in ${place}`);
      onDone();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <Dialog title={`Remove ${role} from ${who}?`} onClose={onClose} busy={busy}>
      <p>
        They lose it in {place}
        {assignment.spec.scope.kind === "Secret" ? "" : " and everything in it"}, unless another role gives it.
      </p>
      {assignment.spec.principal.type === "person" && who === me && <Notice>This is your own access. Someone else has to give it back.</Notice>}
      {failure &&
        (last ? (
          <Notice tone="danger">
            <p>{/last Owner/.test(failure.detail ?? "") ? "This is the last Owner of the whole platform. Make someone else Owner first." : (failure.detail ?? failure.title)}</p>
          </Notice>
        ) : (
          <FormFailure error={failure} />
        ))}
      <ApiEquivalent request={{ method: "DELETE", path }} />
      <div className="form-actions">
        <button type="button" className="button" onClick={onClose} disabled={busy}>
          Cancel
        </button>
        <button type="button" className="button button--danger" onClick={remove} disabled={busy}>
          {busy ? "Removing…" : "Remove access"}
        </button>
      </div>
    </Dialog>
  );
}

/**
 * resolvePrincipal reads what was typed into a principal field: a known
 * subject, or the name of exactly one known principal, which resolves to
 * its subject. Anything else is taken as typed.
 */
export function resolvePrincipal(principals: Candidate[], type: PrincipalType, text: string): { id: string; name?: string } {
  const t = text.trim();
  const ofType = principals.filter((p) => p.type === type);
  const byId = ofType.find((p) => p.id === t);
  if (byId) return byId.displayName ? { id: t, name: byId.displayName } : { id: t };
  const byName = ofType.filter((p) => p.displayName === t);
  if (byName.length === 1) return { id: byName[0]!.id, name: t };
  return { id: t };
}

/**
 * PrincipalSuggestions offers known principals by name, with the subject
 * beside it. A name shared by two principals is offered by subject, so
 * picking it can't be ambiguous.
 */
function PrincipalSuggestions({ id, principals, type }: { id: string; principals: Candidate[]; type: PrincipalType }) {
  const ofType = principals.filter((p) => p.type === type);
  const shared = (n: string | undefined) => n !== undefined && ofType.filter((p) => p.displayName === n).length > 1;
  return (
    <datalist id={id}>
      {ofType.map((p) =>
        p.displayName && !shared(p.displayName) ? (
          <option key={p.id} value={p.displayName} label={p.id} />
        ) : (
          <option key={p.id} value={p.id} label={p.displayName ?? ""} />
        ),
      )}
    </datalist>
  );
}

/** The subject a typed name resolves to, shown under the field. */
function ResolvedSubject({ text, resolved }: { text: string; resolved: { id: string; name?: string } }) {
  if (!resolved.name || resolved.id === text.trim()) return null;
  return (
    <p className="field-hint">
      Identifier <span className="mono">{resolved.id}</span>
    </p>
  );
}

const idLabels: Record<string, [string, string]> = {
  person: ["Person", "Their name, or their identifier at the identity provider."],
  group: ["Group", "Its name at the identity provider."],
  agent: ["Agent", "As alias/subject. One that has called Serendip is suggested."],
  workload: ["App", "As app in environment. Turn on its own identity in its configuration first."],
  apiKey: ["API key", "Its name in SERENDIP_API_KEYS."],
};

/** Gives one role to someone. What it will do, and where, is said in a sentence above the button. */
function GiveAccess({ scope, name, envs, roles, principals, onAdded, onClose, initial }: { scope: Scope; name: string | undefined; envs: Environment[] | undefined; roles: RoleDefinition[]; principals: KnownPrincipal[]; onAdded: () => void; onClose: () => void; initial?: InitialPrincipal | undefined }) {
  const me = useMyName();
  const [type, setType] = useState<PrincipalType>(initial?.type ?? "person");
  const [id, setId] = useState(initial?.id ?? "");
  const [sponsorText, setSponsorText] = useState("");
  const [roleId, setRoleId] = useState("");
  const [envId, setEnvId] = useState("");
  const [description, setDescription] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();

  const isAgent = type === "agent";
  const isWorkload = type === "workload";
  // An agent may only hold the roles the server says it may (spec 018):
  // never one that can change who has access. A workload holds only the
  // data roles the server lists for it (spec 036).
  const offered = isAgent ? roles.filter((r) => r.assignableToAgents) : isWorkload ? roles.filter((r) => r.assignableToWorkloads) : roles;
  // Chosen, never defaulted: the first in the list can be Owner.
  const role = offered.find((r) => r.metadata.id === roleId);
  const dir = useDirectory(type, id);
  const options = candidates(type, principals, dir);
  const sponsorDir = useDirectory(isAgent ? "person" : undefined, sponsorText);
  const sponsorOptions = candidates("person", principals, sponsorDir);
  const idError = touched && id.trim() === "" ? "Enter who gets the role." : undefined;
  const sponsorError = isAgent && touched && sponsorText.trim() === "" ? "An agent needs a person who answers for it." : undefined;
  const roleError = touched && !role ? "Choose a role." : undefined;
  const resolved = resolvePrincipal(options, type, id);
  const sponsor = resolvePrincipal(sponsorOptions, "person", sponsorText);
  const principal: PrincipalRef = isAgent ? { type, id: resolved.id, sponsor: { type: "person", id: sponsor.id } } : { type, id: resolved.id };
  // In a Project, all of it or one of its environments.
  const choices = scope.kind === "Project" ? (envs ?? []) : [];
  const env = choices.find((e) => e.metadata.id === envId);
  const at: Scope = env ? { kind: "Environment", id: env.metadata.id } : scope;
  const place = placeWords(at, env ? env.metadata.name : name);
  const body = { metadata: {}, spec: { principal, roleDefinitionId: role?.metadata.id ?? "", scope: at, ...(description ? { description } : {}) } };
  const who = resolved.name ?? resolved.id;
  const mine = type === "person" && who !== "" && who === me;
  // The server's own words name both by ID.
  const already = failure instanceof ApiError && failure.status === 409 && /already grants/.test(failure.detail ?? "");
  const [label, hint] = idLabels[type] ?? ["Who", ""];

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (id.trim() === "" || !role || (isAgent && sponsorText.trim() === "")) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<RoleAssignment>("POST", "/v1/authorization/roleAssignments", body);
      say(`${who} is now ${role.spec.roleName} in ${place}`);
      onAdded();
      onClose();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <Dialog title="Give access" onClose={onClose} busy={busy}>
      <form className="form" onSubmit={submit} noValidate aria-label="Give access">
        <SelectField id="ra-type" label="To" value={type} onChange={(e) => setType(e.target.value as PrincipalType)} options={principalTypes} />
        <TextField id="ra-principal" label={label} hint={hint} list="ra-suggestions" value={id} onChange={(e) => setId(e.target.value)} {...(idError ? { error: idError } : {})} required />
        <ResolvedSubject text={id} resolved={resolved} />
        <DirectoryNote dir={dir} />
        <PrincipalSuggestions id="ra-suggestions" principals={options} type={type} />
        {isAgent && (
          <>
            <TextField id="ra-sponsor" label="Who answers for it" hint="The same person in each of this agent's roles." list="ra-sponsor-suggestions" value={sponsorText} onChange={(e) => setSponsorText(e.target.value)} {...(sponsorError ? { error: sponsorError } : {})} required />
            <ResolvedSubject text={sponsorText} resolved={sponsor} />
            <PrincipalSuggestions id="ra-sponsor-suggestions" principals={sponsorOptions} type="person" />
          </>
        )}
        <SelectField
          id="ra-role"
          label="Role"
          value={role?.metadata.id ?? ""}
          onChange={(e) => setRoleId(e.target.value)}
          options={[{ value: "", label: "Choose a role" }, ...offered.map((r) => ({ value: r.metadata.id, label: r.builtIn ? r.spec.roleName : `${r.spec.roleName} (custom)` }))]}
          {...(role?.spec.description ? { hint: role.spec.description } : {})}
          {...(roleError ? { error: roleError } : {})}
        />
        {isAgent && <p className="field-hint">An agent can't change who has access, and its deletes need an approval.</p>}
        {isWorkload && <p className="field-hint">An app reads, or with Secrets Officer writes, the values of the secrets here. It never deletes one.</p>}
        {choices.length > 0 && (
          <SelectField id="ra-where" label="Where" value={envId} onChange={(e) => setEnvId(e.target.value)} options={[{ value: "", label: "The whole project" }, ...choices.map((x) => ({ value: x.metadata.id, label: `Only ${x.metadata.name}` }))]} />
        )}
        <TextField id="ra-description" label="Why (optional)" value={description} onChange={(e) => setDescription(e.target.value)} />
        {who && role && (
          <p role="status">
            <strong>{who}</strong> will be <strong>{role.spec.roleName}</strong> in <strong>{place}</strong>
            {!env && choices.length > 1 ? `, every environment included: ${choices.map((x) => x.metadata.name).join(", ")}` : ""}.
          </p>
        )}
        {mine && <Notice>This is you. The change is recorded under your name.</Notice>}
        {already ? (
          <Notice>
            {who} is already {role?.spec.roleName} in {place}.
          </Notice>
        ) : (
          failure && <FormFailure error={failure} />
        )}
        <ApiEquivalent request={{ method: "POST", path: "/v1/authorization/roleAssignments", body }} />
        <div className="form-actions">
          <button type="button" className="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="button button--primary" type="submit" disabled={busy || offered.length === 0}>
            {busy ? "Giving access…" : "Give access"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/**
 * usePersonGroups reads a person's current groups for Check access. A 404
 * means the identity provider has no such person; any other failure (403
 * for callers who can't read the directory) leaves the sign-in record.
 */
function usePersonGroups(subject: string | undefined): { view?: GroupsView; notFound?: boolean; loading?: boolean } {
  const [state, setState] = useState<{ subject?: string; view?: GroupsView; notFound?: boolean }>({});
  useEffect(() => {
    if (!subject) return;
    const ctl = new AbortController();
    apiFetch<GroupsView>("GET", `/v1/authorization/principals/person/${encodeURIComponent(subject)}/groups`, undefined, ctl.signal)
      .then((view) => setState(Array.isArray(view?.groups) ? { subject, view } : { subject }))
      .catch((err) => {
        if (!ctl.signal.aborted) setState({ subject, notFound: err instanceof ApiError && err.status === 404 });
      });
    return () => ctl.abort();
  }, [subject]);
  if (!subject) return {};
  if (state.subject !== subject) return { loading: true };
  return { ...(state.view ? { view: state.view } : {}), ...(state.notFound ? { notFound: true } : {}) };
}

/**
 * CheckAccess shows what one principal can do here: the assignments that
 * apply to it, directly or, for a person, through their groups, and what
 * each role allows. A person's groups are read from the identity provider
 * now when it can be asked, otherwise taken from their last sign-in, and
 * the page says which (spec 018).
 */
function CheckAccess({ place, assignments, onlyIn, inside, roles, principals, onClose }: { place: string; assignments: RoleAssignment[]; /** The one environment a role was given in, in a Project. */ onlyIn: (a: RoleAssignment) => string | undefined; /** Those given in one environment aren't there. */ inside: "loading" | "unread" | undefined; roles: RoleDefinition[]; principals: KnownPrincipal[]; onClose: () => void }) {
  const [type, setType] = useState<PrincipalType>("person");
  const [id, setId] = useState("");
  const [checked, setChecked] = useState<{ type: PrincipalType; id: string; name?: string }>();
  const dir = useDirectory(type, id);
  const options = candidates(type, principals, dir);
  const resolved = resolvePrincipal(options, type, id);
  const who = checked ? (checked.name ?? checked.id) : "";
  const live = usePersonGroups(checked?.type === "person" ? checked.id : undefined);

  const now = useNow();
  const known = checked?.type === "person" ? principals.find((p) => p.type === "person" && p.id === checked.id) : undefined;
  const groupName = (id: string) => principals.find((p) => p.type === "group" && p.id === id)?.displayName ?? id;
  const groups = live.view ? live.view.groups : (known?.groups ?? []).map((g) => ({ id: g, name: groupName(g) }));
  const groupNames = groups.length ? groups.map((g) => g.name).join(", ") : "none";
  const applying = checked
    ? assignments.filter((a) => {
        const p = a.spec.principal;
        return (p.type === checked.type && p.id === checked.id) || (p.type === "group" && groups.some((g) => g.id === p.id));
      })
    : [];

  const from = known ? (
    <>
      {" "}
      from {who}'s last sign-in (<time dateTime={known.lastSeen}>{formatAge(known.lastSeen, now)}</time>)
    </>
  ) : null;
  return (
    <Dialog title="Check access" onClose={onClose}>
      <form
        className="form"
        aria-label="Check access"
        onSubmit={(e) => {
          e.preventDefault();
          if (id.trim()) setChecked({ type, ...resolved });
        }}
      >
        <SelectField id="ca-type" label="Of" value={type} onChange={(e) => setType(e.target.value as PrincipalType)} options={principalTypes} />
        <TextField id="ca-principal" label="Name" list="ca-suggestions" value={id} onChange={(e) => setId(e.target.value)} />
        <ResolvedSubject text={id} resolved={resolved} />
        <PrincipalSuggestions id="ca-suggestions" principals={options} type={type} />
        <div className="form-actions">
          <button type="button" className="button" onClick={onClose}>
            Close
          </button>
          <button className="button button--primary" type="submit">
            Check
          </button>
        </div>
      </form>
      {checked &&
        (live.loading || inside === "loading" ? (
          <LoadingState what={live.loading ? `${who}'s groups` : "who has access"} />
        ) : (
          <div role="status" className="section">
            {applying.length === 0 ? (
              <p>
                <strong>{who}</strong> has no role in {place}.
              </p>
            ) : (
              <>
                {applying.every(onlyIn) ? (
                  <p>
                    <strong>{who}</strong> has no role in {place}, only in part of it:
                  </p>
                ) : (
                  <p>
                    In {place}, <strong>{who}</strong> can do what any of these allow:
                  </p>
                )}
                <ul className="plain-list">
                  {applying.map((a) => (
                    <li key={a.metadata.id}>
                      <strong>{roles.find((r) => r.metadata.id === a.spec.roleDefinitionId)?.spec.roleName ?? a.spec.roleDefinitionId}</strong>, {a.spec.principal.type === "group" && checked.type !== "group" ? `through the group ${groups.find((g) => g.id === a.spec.principal.id)?.name ?? a.spec.principal.id}` : "given directly"}, {a.inherited ? <>at <GivenAt scope={a.spec.scope} /></> : onlyIn(a) ? `only in ${onlyIn(a)}` : `in ${place}`}
                    </li>
                  ))}
                </ul>
              </>
            )}
            {inside === "unread" && <p className="field-hint">Roles given in one environment couldn't be read, so there may be more.</p>}
            {checked.type === "person" && (
              <p className="field-hint">
                {live.view?.source === "live" ? (
                  <>Groups, read just now: {groupNames}.</>
                ) : live.notFound ? (
                  <>The identity provider has no such person, so only roles given to them directly are shown.</>
                ) : known || live.view ? (
                  <>
                    The identity provider can't be asked, so their groups come{from ?? " from their sign-ins"}: {groupNames}.
                  </>
                ) : (
                  <>{who} hasn't signed in and their groups can't be read, so only roles given to them directly are shown.</>
                )}
              </p>
            )}
            {checked.type === "agent" && <p className="field-hint">An agent has no groups. Its deletes need an approval, and it can never change who has access.</p>}
            {checked.type === "workload" && <p className="field-hint">An app has no groups. Its roles only reach the values of secrets.</p>}
          </div>
        ))}
      {checked && applying.length > 0 && !live.loading && inside !== "loading" && (
        <Expand title="The exact actions">
          <dl className="role-list">
            {applying.map((a) => {
              const role = roles.find((r) => r.metadata.id === a.spec.roleDefinitionId);
              const list = (yes: string[] | undefined, no: string[] | undefined) => [...(yes ?? []), ...(no ?? []).map((n) => `not ${n}`)];
              const acts = (role?.spec.permissions ?? []).flatMap((p) => [...list(p.actions, p.notActions), ...list(p.dataActions, p.notDataActions).map((x) => `${x} (data)`)]);
              return (
                <div key={a.metadata.id}>
                  <dt>{role?.spec.roleName ?? a.spec.roleDefinitionId}</dt>
                  <dd className="mono">{acts.join(", ") || "None"}</dd>
                </div>
              );
            })}
          </dl>
        </Expand>
      )}
    </Dialog>
  );
}
