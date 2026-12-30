import { useEffect, useRef, useState, type ReactNode } from "react";
import { apiFetch, ApiError, apiList, isShown, type NetworkError } from "../../api/client";
import type { Account, Group, Listed, MoreAccess, PasswordLink } from "../../api/people";
import { managedElsewhere } from "../../api/people";
import type { Environment, Project, RoleAssignment, RoleDefinition, Scope } from "../../api/types";
import { SafeLink } from "../../components/Data";
import { DialogForm } from "../../components/DialogForm";
import { SelectField } from "../../components/Field";
import { FormFailure, RequestError } from "../../components/RequestError";
import { say } from "../../components/Small";
import { EmptyState, Notice } from "../../components/States";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll, type Poll } from "../../hooks/usePoll";
import { accessPath, parseScopeParam, readRoles, scopeParam } from "../../lib/permissions";
import { ownerOf } from "../../lib/pipeline";
import { capital } from "../../lib/rollout";
import { Link } from "../../lib/router";
import { scrollable } from "../../lib/scrollable";
import { placeWords, useScopeName } from "../Access";

// What People, Groups and Your account share (spec 040).

/** The server gives the identity provider 40 seconds for a change. */
export const changeWait = 45_000;

const pageSize = 50;

/** Reads pages until want of them are there: "Show more" adds to what's shown. */
export async function pagesOf<T>(read: (offset: number) => Promise<Listed<T>>, want: number): Promise<Listed<T>> {
  let out = await read(0);
  while (out.items.length < want && out.items.length < out.total) {
    const next = await read(out.items.length);
    if (next.items.length === 0) break;
    out = { ...next, items: [...out.items, ...next.items] };
  }
  return out;
}

export const pageAt = (offset: number) => `offset=${offset}&limit=${pageSize}`;

/** Every group, for a choice of one. */
export const readGroups = (signal?: AbortSignal) => pagesOf<Group>((from) => apiFetch<Listed<Group>>("GET", `/v1/groups?${pageAt(from)}`, undefined, signal), 1_000);

/** A search box's text, and what to ask for once the person stops typing. */
export function useSearch() {
  const [text, setText] = useState("");
  const [query, setQuery] = useState("");
  const [shown, setShown] = useState(pageSize);
  useEffect(() => {
    const id = setTimeout(() => {
      setQuery(text.trim());
      setShown(pageSize);
    }, 250);
    return () => clearTimeout(id);
  }, [text]);
  return { text, setText, query, shown, more: () => setShown(shown + pageSize) };
}

/** The last answer, kept while a longer list or another search is read, so the page doesn't blink. */
export function useKept<T>(poll: Poll<T>): Poll<T> {
  const last = useRef<T>(undefined);
  if (poll.data !== undefined) last.current = poll.data;
  return { ...poll, data: poll.error ? undefined : (poll.data ?? last.current), loading: poll.loading && last.current === undefined };
}

/** How many are shown, and the way to the rest. */
export function ShowMore({ list, onMore }: { list: Listed<unknown>; onMore: () => void }) {
  return (
    <>
      {list.items.length < list.total && (
        <div className="form-actions">
          <button type="button" className="button" onClick={onMore}>
            Show more
          </button>
          <span className="field-hint">
            {list.items.length} of {list.total}
          </span>
        </div>
      )}
      {list.truncated && <p className="field-hint">There are more than could be searched: type more of the name.</p>}
    </>
  );
}

export const isElsewhere = (err: unknown) => err instanceof ApiError && err.type === managedElsewhere;

/** Why people or groups can't be read. Says which role it takes: Contributor isn't one, on any scope. */
export function DirectoryError({ error, what }: { error: ApiError | NetworkError; what: "people" | "groups" }) {
  if (error instanceof ApiError && error.status === 403)
    return (
      <EmptyState title={`You can't see ${what} here`}>
        It takes the role Owner or {what === "people" ? "User" : "Groups"} Administrator, on the whole platform.
      </EmptyState>
    );
  return <RequestError error={error} what={what} />;
}

/** Where people are managed, when that isn't Serendip. */
export function useProvider(ask: boolean): string | undefined {
  return usePoll((s) => (ask ? apiFetch<Account>("GET", "/v1/account", undefined, s) : Promise.resolve(undefined)), 300_000, `provider-${ask}`).data?.managedAt;
}

export function ProviderLink({ at }: { at: string | undefined }) {
  return at ? <SafeLink href={at}>{at.replace(/^https?:\/\//, "")}</SafeLink> : <>your identity provider</>;
}

export interface Places {
  /** Every project the caller can read, with its environments, as somewhere to give a role. */
  projects: Array<{ id: string; name: string; environments: Array<{ id: string; name: string }> }>;
  /** A place in a sentence: "the whole platform", "shop, development". Undefined for one that must be read by itself. */
  words: (s: Scope) => string | undefined;
}

export function usePlaces(): Places {
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "places-projects").data ?? [];
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 60_000, "places-envs").data ?? [];
  const projectName = (id: string | undefined) => projects.find((p) => p.metadata.id === id)?.metadata.name;
  const envWords = (e: Environment) => [projectName(ownerOf(e.metadata, "Project")), e.metadata.name].filter(Boolean).join(", ");
  return {
    projects: projects.map((p) => ({
      id: p.metadata.id,
      name: p.metadata.name,
      environments: envs.filter((e) => ownerOf(e.metadata, "Project") === p.metadata.id).map((e) => ({ id: e.metadata.id, name: e.metadata.name })),
    })),
    words: (s) => {
      if (!s.kind) return "the whole platform";
      if (s.kind === "Project") return projectName(s.id);
      const env = s.kind === "Environment" ? envs.find((e) => e.metadata.id === s.id) : undefined;
      return env && envWords(env);
    },
  };
}

/** A place read by itself: a secret, an app. */
function OtherPlace({ scope }: { scope: Scope }) {
  return <>{capital(placeWords(scope, useScopeName(scope)))}</>;
}

/** Where a role applies, as a link to who else has access there. */
export function PlaceLink({ scope, places }: { scope: Scope; places: Places }) {
  const words = places.words(scope);
  return <Link to={accessPath(scope)}>{words === undefined ? <OtherPlace scope={scope} /> : scope.kind ? words : capital(words)}</Link>;
}

/** Who has which role. Someone who may not read that gets told so, never "none". */
export function useRoles() {
  const root = usePermissions({});
  const canSee = root.can(readRoles);
  const assignments = usePoll((s) => (canSee ? apiList<RoleAssignment>("/v1/authorization/roleAssignments", s) : Promise.resolve(undefined)), 15_000, `all-assignments-${canSee}`);
  const definitions = usePoll((s) => apiList<RoleDefinition>("/v1/authorization/roleDefinitions", s), 60_000, "role-definitions");
  const nameOf = (a: RoleAssignment) => definitions.data?.find((r) => r.metadata.id === a.spec.roleDefinitionId)?.spec.roleName ?? a.spec.roleDefinitionId;
  return {
    canSee,
    error: assignments.error,
    list: assignments.data,
    definitions: definitions.data ?? [],
    nameOf,
    of: (type: "person" | "group", id: string) => (assignments.data ?? []).filter((a) => a.spec.principal.type === type && a.spec.principal.id === id),
    refresh: assignments.refresh,
  };
}
export type RolesKnown = ReturnType<typeof useRoles>;

/** "Contributor, shop" for each role, one a line. */
export function RoleWords({ role, scope, places }: { role: string; scope: Scope; places: Places }) {
  const words = places.words(scope);
  return (
    <>
      {role}, {words ?? <OtherPlace scope={scope} />}
    </>
  );
}

export interface RoleRow {
  key: string;
  role: string;
  scope: Scope;
  /** The group it comes through. */
  via?: { id: string; name?: string | undefined };
  onRemove?: () => void;
}

export function RolesTable({ rows, places, how = true }: { rows: RoleRow[]; places: Places; /** Whether to say if it's their own or a group's. */ how?: boolean }) {
  const removable = rows.some((r) => r.onRemove);
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Role</th>
            <th scope="col">Where</th>
            {how && <th scope="col">How</th>}
            {removable && (
              <th scope="col">
                <span className="visually-hidden">Remove</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.key}>
              <td>{r.role}</td>
              <td>
                <PlaceLink scope={r.scope} places={places} />
              </td>
              {how && <td>{r.via ? <>Through {r.via.name ? <Link to={`/groups/${encodeURIComponent(r.via.id)}`}>{r.via.name}</Link> : "a group"}</> : "Given directly"}</td>}
              {removable && (
                <td>
                  {r.onRemove && (
                    <button type="button" className="link-button" aria-label={`Remove ${r.role}`} onClick={r.onRemove}>
                      Remove
                    </button>
                  )}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** A role and where, chosen and never defaulted. */
export interface Given {
  roleId: string;
  /** As in ?scope=; "" while it isn't chosen. */
  at: string;
}

/** The fields that choose a role and where it applies. With none, the role may be left out. */
export function RoleFields({ given, onChange, definitions, places, none, errors = {}, disabled }: { given: Given; onChange: (g: Given) => void; definitions: RoleDefinition[]; places: Places; none: string; errors?: { role?: string | undefined; at?: string | undefined }; disabled?: string | undefined }) {
  const offered = definitions.filter((r) => r.assignableToPeople !== false);
  const role = offered.find((r) => r.metadata.id === given.roleId);
  const everywhere = role?.wholePlatformOnly === true;
  const at = given.at ? parseScopeParam(given.at) : undefined;
  const project = places.projects.find((p) => (at?.kind === "Project" && p.id === at.id) || (at?.kind === "Environment" && p.environments.some((e) => e.id === at.id)));
  const wholeProject = project ? scopeParam({ kind: "Project", id: project.id }) : "";
  return (
    <>
      <SelectField
        id="give-role"
        label="Role"
        value={given.roleId}
        disabled={disabled !== undefined}
        onChange={(e) => {
          const next = offered.find((r) => r.metadata.id === e.target.value);
          onChange({ roleId: e.target.value, at: next?.wholePlatformOnly ? "/" : everywhere ? "" : given.at });
        }}
        options={[{ value: "", label: none }, ...offered.map((r) => ({ value: r.metadata.id, label: r.builtIn ? r.spec.roleName : `${r.spec.roleName} (custom)` }))]}
        {...(disabled ? { hint: disabled } : role?.spec.description ? { hint: role.spec.description } : {})}
        {...(errors.role ? { error: errors.role } : {})}
      />
      {role && (
        <SelectField
          id="give-where"
          label="Where"
          value={project ? wholeProject : given.at}
          disabled={everywhere}
          onChange={(e) => onChange({ ...given, at: e.target.value })}
          options={[{ value: "", label: "Choose where" }, { value: "/", label: "The whole platform" }, ...places.projects.map((p) => ({ value: scopeParam({ kind: "Project", id: p.id }), label: p.name }))]}
          {...(errors.at ? { error: errors.at } : {})}
        />
      )}
      {role && project && project.environments.length > 0 && (
        <SelectField
          id="give-env"
          label="Environment"
          value={given.at}
          onChange={(e) => onChange({ ...given, at: e.target.value })}
          options={[{ value: wholeProject, label: "All of them" }, ...project.environments.map((e) => ({ value: scopeParam({ kind: "Environment", id: e.id }), label: e.name }))]}
        />
      )}
    </>
  );
}

/** Gives a person or a group one more role. */
export function GiveRole({ to, places, definitions, onGiven, onClose }: { to: { type: "person" | "group"; id: string; name: string }; places: Places; definitions: RoleDefinition[]; onGiven: (linksEnded: number) => void; onClose: () => void }) {
  const [given, setGiven] = useState<Given>({ roleId: "", at: "" });
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const role = definitions.find((r) => r.metadata.id === given.roleId);
  const scope = given.at ? parseScopeParam(given.at) : undefined;
  const where = scope && places.words(scope);
  const path = "/v1/authorization/roleAssignments";
  const body = { metadata: {}, spec: { principal: { type: to.type, id: to.id }, roleDefinitionId: given.roleId, scope: scope ?? {} } };
  const already = failure instanceof ApiError && failure.status === 409 && /already grants/.test(failure.detail ?? "");

  async function give() {
    setTouched(true);
    if (!role || !scope) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const done = await apiFetch<RoleAssignment & MoreAccess>("POST", path, body, undefined, changeWait);
      say(`${to.name} is now ${role.spec.roleName} in ${where}`);
      onGiven(done.passwordLinksCancelled ?? 0);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  return (
    <DialogForm
      title={`Give ${to.name} a role`}
      submit="Give role"
      busyLabel="Giving…"
      busy={busy}
      failure={already ? <Notice>{to.name} has this role there already.</Notice> : failure && <FormFailure error={failure} />}
      request={{ method: "POST", path, body }}
      onSubmit={give}
      onCancel={onClose}
    >
      <RoleFields given={given} onChange={setGiven} definitions={definitions} places={places} none="Choose a role" errors={touched ? { role: role ? undefined : "Choose a role.", at: scope ? undefined : "Choose where." } : {}} />
      {role && where && (
        <p role="status">
          <strong>{to.name}</strong> will be <strong>{role.spec.roleName}</strong> in <strong>{where}</strong>.
        </p>
      )}
    </DialogForm>
  );
}

/** What being in a group brings, in one sentence, for those who may see roles. */
export function GroupBrings({ group, roles, places }: { group: string; roles: RolesKnown; places: Places }) {
  if (!roles.canSee || !roles.list) return null;
  const brings = roles.of("group", group);
  if (brings.length === 0) return <p className="field-hint">This group has no roles of its own.</p>;
  return (
    <div>
      They get:
      <ul className="plain-list">
        {brings.map((a) => (
          <li key={a.metadata.id}>
            <RoleWords role={roles.nameOf(a)} scope={a.spec.scope} places={places} />
          </li>
        ))}
      </ul>
    </div>
  );
}

/** The one time a link to choose a password is shown. */
export function LinkBox({ link, name }: { link: PasswordLink; name: string }) {
  const [copied, setCopied] = useState<boolean>();
  return (
    <div className="panel rows" role="group" aria-label={`${name}'s link to choose a password`}>
      <h2 className="subsection-title">{name}'s link to choose a password</h2>
      <pre className="text-block mono" translate="no">
        {link.url}
      </pre>
      <div className="form-actions">
        <button
          type="button"
          className="button button--primary"
          onClick={() =>
            navigator.clipboard.writeText(link.url).then(
              () => setCopied(true),
              () => setCopied(false),
            )
          }
        >
          {copied ? "Copied" : "Copy link"}
        </button>
      </div>
      {copied === false && <p className="field-error">The browser didn't allow copying. Select the text and copy it.</p>}
      <p className="field-hint">Send it to them yourself. Whoever has it can sign in as them.</p>
      <p className="field-hint">It works once, until {new Date(link.expires).toLocaleString()}, and isn't shown again.</p>
    </div>
  );
}

/** A part of the page with a title and its own action. */
export function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="section" aria-label={title}>
      <div className="pipeline-head">
        <h2 className="section-title">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  );
}
