import { useState, type FormEvent } from "react";
import { apiFetch, ApiError, apiList, isShown, type NetworkError } from "../api/client";
import type { AccessChange, AddedPerson, Group, Listed, MoreAccess, PasswordLink, Person, PersonDetail } from "../api/people";
import type { KnownPrincipal, RoleAssignment } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { DeleteConfirm } from "../components/Delete";
import { Dialog } from "../components/Dialog";
import { DialogForm } from "../components/DialogForm";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { Actions, type MenuItem } from "../components/Menu";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand, Initials, say } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { useSession } from "../hooks/useSession";
import { accessPath, assignRoles, parseScopeParam, peopleActions as can, removeRoles } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { scrollable } from "../lib/scrollable";
import { formatAge } from "../lib/time";
import { nameWords, suggestUsername } from "../lib/username";
import { RemoveAssignment } from "./Access";
import { changeWait, DirectoryError, GiveRole, GroupBrings, isElsewhere, LinkBox, pageAt, pagesOf, ProviderLink, readGroups, RoleFields, RolesTable, RoleWords, Section, ShowMore, useKept, usePlaces, useProvider, useRoles, useSearch, type Given } from "./people/parts";

// People (spec 040): who can sign in. (Azure: Entra ID's Users.) ThunderID
// holds them; with another identity provider the page lists who has signed in.

const enc = encodeURIComponent;
const nameOf = (p: { name?: string | undefined; username: string }) => p.name || p.username;
const firstName = (p: { name?: string | undefined; username: string }) => p.name?.split(" ")[0] || p.username;
const personPath = (id: string) => `/people/${enc(id)}`;
const noRight = "Your roles don't allow this.";

/** Someone as this page knows them, whoever manages them. */
type Listing = Pick<Person, "id" | "username" | "name" | "email" | "blocked" | "removing" | "lastSeen">;
const fromPrincipal = (p: KnownPrincipal): Listing => ({ id: p.id, username: p.displayName ?? p.id, blocked: p.blocked === true, lastSeen: p.lastSeen });

export function PeopleList() {
  const search = useSearch();
  const list = useKept(usePoll((s) => pagesOf<Person>((from) => apiFetch<Listed<Person>>("GET", `/v1/people?q=${enc(search.query)}&${pageAt(from)}`, undefined, s), search.shown), 30_000, `people-${search.query}-${search.shown}`));
  const elsewhere = isElsewhere(list.error);
  const known = usePoll((s) => (elsewhere ? apiList<KnownPrincipal>("/v1/authorization/principals?type=person", s) : Promise.resolve(undefined)), 30_000, `people-known-${elsewhere}`);
  const provider = useProvider(elsewhere);
  const access = usePermissions({});
  const me = useSession().data?.subject;
  const now = useNow();
  const word = search.query.toLowerCase();
  const seen = known.data?.map(fromPrincipal).filter((p) => p.username.toLowerCase().includes(word));
  const people: Listing[] | undefined = elsewhere ? seen : list.data?.items;
  const error = elsewhere ? known.error : list.error;

  return (
    <>
      <PageHeader
        title="People"
        {...(elsewhere ? { meta: "Only those who have signed in are listed." } : {})}
        actions={
          !elsewhere && (
            <Guarded allowed={access.can(can.write)} label="Add person" reason={noRight}>
              <Link className="button button--primary" to="/people/new">
                Add person
              </Link>
            </Guarded>
          )
        }
      />
      {elsewhere && (
        <Notice>
          People are added and removed at <ProviderLink at={provider} />.
        </Notice>
      )}
      {!(error && !isElsewhere(error)) && (
        <input type="search" className="input input--find" aria-label="Find a person" placeholder="Find by name, username or email" maxLength={100} autoComplete="off" value={search.text} onChange={(e) => search.setText(e.target.value)} />
      )}
      {error ? (
        <DirectoryError error={error} what="people" />
      ) : !people ? (
        <LoadingState what="people" />
      ) : people.length === 0 ? (
        <EmptyState title="Nobody matches">Try part of a name, username or email.</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                {!elsewhere && <th scope="col">Email</th>}
                <th scope="col">Last active</th>
                <th scope="col">
                  <span className="visually-hidden">State</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {people.map((p) => (
                <tr key={p.id} className="row-link" onClick={(e) => !(e.target as Element).closest("a") && navigate(personPath(p.id))}>
                  <td>
                    <span className="who">
                      <Initials name={nameOf(p)} kind="person" />
                      <span>
                        <Link to={personPath(p.id)}>{nameOf(p)}</Link>
                        {p.id === me && " (you)"}
                        {p.name && <span className="cell-detail">{p.username}</span>}
                      </span>
                    </span>
                  </td>
                  {!elsewhere && <td>{p.email}</td>}
                  <td>{p.lastSeen ? formatAge(p.lastSeen, now) : "Never"}</td>
                  <td>
                    <PersonState person={p} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {!elsewhere && list.data && <ShowMore list={list.data} onMore={search.more} />}
    </>
  );
}

function PersonState({ person: p }: { person: Listing }) {
  if (p.removing) return <StatusText kind="progress">Being removed</StatusText>;
  if (p.blocked) return <StatusText kind="error">Blocked</StatusText>;
  return p.lastSeen ? null : <span className="field-hint">Hasn't signed in yet</span>;
}

// ---- Adding someone ----

const usernameRule = /^[a-z0-9._-]{3,32}$/;

/** AddPerson adds someone, with a role and a group if chosen, then shows the link to send them. */
export function AddPerson() {
  const [added, setAdded] = useState<{ answer: AddedPerson; given: Given; group: string }>();
  const [turn, setTurn] = useState(0);
  if (added)
    return (
      <Added
        {...added}
        onAnother={() => {
          setAdded(undefined);
          setTurn(turn + 1);
        }}
      />
    );
  return <AddForm key={turn} onAdded={(answer, given, group) => setAdded({ answer, given, group })} />;
}

const crumbs = [{ label: "People", to: "/people" }];

function AddForm({ onAdded }: { onAdded: (a: AddedPerson, given: Given, group: string) => void }) {
  const [typed, setUsername] = useState<string>();
  const [name, setName] = useState("");
  // Who has a username that starts like the name's first word.
  const like = useSearch();
  const taken = usePoll((s) => (like.query ? apiFetch<Listed<Person>>("GET", `/v1/people?q=${enc(like.query)}&${pageAt(0)}`, undefined, s) : Promise.resolve(undefined)), 60_000, `taken-${like.query}`);
  const username = typed ?? suggestUsername(name, (taken.data?.items ?? []).map((p) => p.username));
  const [email, setEmail] = useState("");
  const [given, setGiven] = useState<Given>({ roleId: "", at: "" });
  const [group, setGroup] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const access = usePermissions({});
  const roles = useRoles();
  const places = usePlaces();
  const groups = usePoll(readGroups, 60_000, "groups-choice");
  const canGive = access.can(assignRoles);
  const canJoin = access.can(can.memberAdd);

  const role = roles.definitions.find((r) => r.metadata.id === given.roleId);
  const scope = given.at ? parseScopeParam(given.at) : undefined;
  const chosen = groups.data?.items.find((g) => g.id === group);
  const errors = {
    username: !username ? "Give them a username." : usernameRule.test(username) ? undefined : "Use 3 to 32 small letters, digits, dots, hyphens or underscores.",
    email: /^[^\s@]+@[^\s@]+$/.test(email) ? undefined : "Give an address like ann@example.com.",
    at: role && !scope ? "Choose where." : undefined,
  };
  const body = { username, name: name.trim(), email, groups: group ? [group] : [], roles: role && scope ? [{ roleDefinitionId: role.metadata.id, scope }] : [] };
  const who = name.trim() || username || "They";
  const gets = [role && scope && `${role.spec.roleName} in ${places.words(scope)}`, chosen && `what ${chosen.name} has`].filter(Boolean);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    const wrong = errors.username ? "un" : errors.email ? "em" : errors.at ? "give-where" : undefined;
    if (wrong) return document.getElementById(wrong)?.focus();
    setBusy(true);
    setFailure(undefined);
    try {
      onAdded(await apiFetch<AddedPerson>("POST", "/v1/people", body, undefined, changeWait), given, group);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  return (
    <>
      <PageHeader crumbs={crumbs} title="Add a person" meta="You get a link to send them. They choose their own password with it." />
      <form className="form" onSubmit={submit} noValidate aria-label="Add a person">
        <TextField
          id="nm"
          label="Name (optional)"
          value={name}
          maxLength={100}
          onChange={(e) => {
            setName(e.target.value);
            like.setText(nameWords(e.target.value)[0] ?? "");
          }}
        />
        <TextField id="un" label="Username" hint="For signing in, as well as the email. It can't be changed later." value={username} onChange={(e) => setUsername(e.target.value.trim() || undefined)} autoCapitalize="none" {...(touched && errors.username ? { error: errors.username } : {})} required />
        <TextField id="em" label="Email" type="email" value={email} onChange={(e) => setEmail(e.target.value.trim())} {...(touched && errors.email ? { error: errors.email } : {})} required />
        <RoleFields given={given} onChange={setGiven} definitions={roles.definitions} places={places} none="None yet" errors={touched ? { at: errors.at } : {}} disabled={canGive === false ? "Your roles don't allow giving one here." : undefined} />
        <SelectField
          id="gr"
          label="Group"
          value={group}
          disabled={canJoin === false}
          onChange={(e) => setGroup(e.target.value)}
          options={[{ value: "", label: "None yet" }, ...(groups.data?.items ?? []).filter((g) => !g.providerManaged && !g.removing).map((g) => ({ value: g.id, label: g.name }))]}
          {...(canJoin === false ? { hint: "Your roles don't allow changing groups." } : groups.error ? { hint: "The groups couldn't be read." } : {})}
        />
        {group && <GroupBrings group={group} roles={roles} places={places} />}
        <p role="status">{gets.length > 0 ? `${who} gets ${gets.join(", and ")}.` : "With no role or group they can sign in, but see nothing."}</p>
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Adding…" : "Add and make the link"}
          </button>
          <Link className="button" to="/people">
            Cancel
          </Link>
        </div>
        <ApiEquivalent request={{ method: "POST", path: "/v1/people", body }} />
      </form>
    </>
  );
}

type Problem = NonNullable<AddedPerson["problems"]>[number];

/** Someone was just added: their link, shown once, and what they didn't get, to give again. */
function Added({ answer, given, group, onAnother }: { answer: AddedPerson; given: Given; group: string; onAnother: () => void }) {
  const p = answer.person;
  const [link, setLink] = useState(answer.passwordLink);
  const [problems, setProblems] = useState(answer.problems ?? []);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const what: Record<Problem["step"], string> = { role: "the role", group: "the group", passwordLink: "a password link" };

  /** Gives again what failed. A role or a group ends an unused link, so a new one follows. */
  async function again(problem: Problem) {
    setBusy(true);
    setFailure(undefined);
    let left = problems.filter((x) => x !== problem);
    try {
      let ended = 0;
      if (problem.step === "role") {
        const body = { metadata: {}, spec: { principal: { type: "person", id: p.id }, roleDefinitionId: given.roleId, scope: parseScopeParam(given.at) } };
        ended = (await apiFetch<RoleAssignment & MoreAccess>("POST", "/v1/authorization/roleAssignments", body, undefined, changeWait)).passwordLinksCancelled ?? 0;
      } else if (problem.step === "group") ended = (await apiFetch<MoreAccess>("PUT", `/v1/groups/${enc(group)}/members/${enc(p.id)}`, undefined, undefined, changeWait)).passwordLinksCancelled ?? 0;
      if (problem.step === "passwordLink" || ended > 0) {
        setLink(undefined);
        // Until it's made, that's what is missing.
        if (problem.step !== "passwordLink") left = [...left.filter((x) => x.step !== "passwordLink"), { step: "passwordLink", detail: "the earlier one stopped working, since they got more access" }];
        setProblems(problem.step === "passwordLink" ? problems : left);
        setLink(await apiFetch<PasswordLink>("POST", `/v1/people/${enc(p.id)}/passwordLink`, undefined, undefined, changeWait));
        left = left.filter((x) => x.step !== "passwordLink");
      }
      setProblems(left);
    } catch (err) {
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }
  return (
    <>
      <PageHeader crumbs={crumbs} title={`${nameOf(p)} is added`} />
      {problems.map((x) => (
        <Notice key={x.step} tone="danger">
          <p>
            <strong>They didn't get {what[x.step]}.</strong> Everything else is done.
          </p>
          <p>{x.detail}</p>
          <button type="button" className="button" disabled={busy} onClick={() => again(x)}>
            {x.step === "passwordLink" ? "Make the link" : "Give it again"}
          </button>
        </Notice>
      ))}
      {failure && <FormFailure error={failure} />}
      {link && <LinkBox link={link} name={firstName(p)} />}
      <div className="form-actions">
        <Link className="button" to={personPath(p.id)}>
          Open {firstName(p)}'s page
        </Link>
        <button type="button" className="button" onClick={onAnother}>
          Add another
        </button>
      </div>
    </>
  );
}

// ---- One person ----

export function PersonPage({ id }: { id: string }) {
  const [ending, setEnding] = useState(false);
  const detail = usePoll((s) => apiFetch<PersonDetail>("GET", `/v1/people/${enc(id)}`, undefined, s), ending ? 3_000 : 15_000, `person-${id}`);
  const elsewhere = isElsewhere(detail.error);
  const known = usePoll((s) => (elsewhere ? apiList<KnownPrincipal>("/v1/authorization/principals", s) : Promise.resolve(undefined)), 15_000, `person-known-${elsewhere}`);
  const nowEnding = detail.data?.signIns?.ended === false && detail.data.signIns.reason !== "NotSupported";
  if (nowEnding !== ending) setEnding(nowEnding);

  if (elsewhere) {
    if (known.error) return <RequestError error={known.error} what="this person" />;
    if (!known.data) return <LoadingState what="this person" />;
    const p = known.data.find((x) => x.type === "person" && x.id === id);
    if (!p) return <Gone />;
    const groupName = (g: string) => known.data!.find((x) => x.type === "group" && x.id === g)?.displayName ?? g;
    return <PersonView person={{ ...fromPrincipal(p), groups: (p.groups ?? []).map((g) => ({ id: g, name: groupName(g) })) }} elsewhere onChanged={known.refresh} />;
  }
  if (detail.error instanceof ApiError && detail.error.status === 404) return <Gone />;
  if (detail.error) return <RequestError error={detail.error} what="this person" />;
  if (!detail.data) return <LoadingState what="this person" />;
  return <PersonView person={detail.data} onChanged={detail.refresh} />;
}

const Gone = () => (
  <EmptyState title="No such person" action={<Link to="/people">All people</Link>}>
    They may have been removed.
  </EmptyState>
);

type Doing = "link" | "block" | "unblock" | "signOut" | "remove" | "role" | "join" | { leave: Group } | { unrole: RoleAssignment };

function PersonView({ person: p, elsewhere = false, onChanged }: { person: PersonDetail; elsewhere?: boolean; onChanged: () => void }) {
  const session = useSession().data;
  const access = usePermissions({});
  const roles = useRoles();
  const places = usePlaces();
  const provider = useProvider(elsewhere);
  const now = useNow();
  const [doing, setDoing] = useState<Doing>();
  const [link, setLink] = useState<PasswordLink>();
  const [linkEnded, setLinkEnded] = useState(false);
  const me = session?.subject === p.id;
  const first = firstName(p);
  const close = () => setDoing(undefined);
  const changed = () => {
    close();
    roles.refresh();
    onChanged();
  };
  const gotMore = (linksEnded: number) => {
    if (linksEnded > 0) setLinkEnded(true);
    changed();
  };

  const why = p.removing ? "They're being removed." : p.needsOwner ? "Only an Owner can change someone who manages access." : undefined;
  const reason = (action: string) => why ?? (access.can(action) === false ? noRight : access.can(action) === undefined ? "Checking your access…" : undefined);
  const verbs: Array<MenuItem & { reason: string | undefined }> = [
    ...(p.blocked ? [{ label: "Unblock", onSelect: () => setDoing("unblock"), reason: reason(can.unblock) }] : []),
    ...(elsewhere ? [] : [{ label: p.lastSeen ? "Reset password" : "New password link", onSelect: () => setDoing("link"), reason: reason(can.passwordLink) }]),
    ...(p.blocked ? [] : [{ label: "Block", onSelect: () => setDoing("block"), reason: reason(can.block) }]),
  ];
  const ready = verbs.filter((v) => !v.reason);
  const more: MenuItem[] = [
    ...verbs.filter((v) => v.reason),
    { label: "Sign out everywhere", onSelect: () => setDoing("signOut"), reason: reason(can.signOut) },
    ...(elsewhere ? [] : [{ label: "Remove person", danger: true, onSelect: () => setDoing("remove"), reason: reason(can.remove) }]),
  ];

  const own = roles.of("person", p.id);
  const through = p.groups.flatMap((g) => roles.of("group", g.id).map((a) => ({ g, a })));
  const canRemoveRole = !me && access.can(removeRoles) === true;
  const rows = [
    ...own.map((a) => ({ key: a.metadata.id, role: roles.nameOf(a), scope: a.spec.scope, ...(canRemoveRole ? { onRemove: () => setDoing({ unrole: a }) } : {}) })),
    ...through.map(({ g, a }) => ({ key: `${g.id}-${a.metadata.id}`, role: roles.nameOf(a), scope: a.spec.scope, via: g })),
  ];
  const canJoin = access.can(can.memberAdd);
  const canLeave = access.can(can.memberRemove) === true && !elsewhere && !p.removing;

  return (
    <>
      <PageHeader
        crumbs={crumbs}
        title={nameOf(p)}
        status={<PersonState person={p} />}
        meta={`${p.username}${me ? ", this is you" : ""}`}
        actions={
          me ? (
            <Link className="button button--primary" to="/account">
              Your account
            </Link>
          ) : (
            <Actions
              others={ready.map((v) => (
                <button key={v.label} type="button" className={v.label === "Unblock" ? "button button--primary" : "button"} onClick={v.onSelect}>
                  {v.label}
                </button>
              ))}
              more={more}
            />
          )
        }
      />
      {why && !me && !p.removing && <p className="state-body">{why}</p>}
      {p.blocked && <p className="state-body">Nothing they hold works: not the console, the CLI or their assistants.</p>}
      {p.signIns && !p.signIns.ended && (
        <Notice>
          <p>{p.signIns.reason === "Pending" ? "Their sign-ins are being ended at the identity provider. They're refused here already." : p.signIns.message}</p>
        </Notice>
      )}
      {linkEnded && !link && (
        <Notice>
          <p>
            <strong>Their password link stopped working,</strong> since their access changed after it was made.
          </p>
          {!reason(can.passwordLink) && (
            <button type="button" className="button" onClick={() => setDoing("link")}>
              Make a new one
            </button>
          )}
        </Notice>
      )}
      <dl className="facts">
        {p.email && (
          <div>
            <dt>Email</dt>
            <dd>{p.email}</dd>
          </div>
        )}
        <div>
          <dt>Last active</dt>
          <dd>{p.lastSeen ? formatAge(p.lastSeen, now) : "Never"}</dd>
        </div>
        <div>
          <dt>Signs in with</dt>
          <dd>{elsewhere ? <ProviderLink at={provider} /> : p.lastSeen ? "Password" : "Nothing yet"}</dd>
        </div>
      </dl>

      <Section
        title="Roles"
        action={
          <Guarded allowed={access.can(assignRoles) === true && !p.removing} label="Give a role" reason={noRight}>
            <button type="button" className="button" onClick={() => setDoing("role")}>
              Give a role
            </button>
          </Guarded>
        }
      >
        {roles.canSee === false ? (
          <p className="state-body">Your roles don't show who has which role.</p>
        ) : roles.error ? (
          <RequestError error={roles.error} what="their roles" />
        ) : !roles.list ? (
          <LoadingState what="their roles" rows={2} />
        ) : rows.length === 0 ? (
          <p className="state-body">{p.groups.length > 0 || p.groupsUnknown ? "None of their own, and none given to their groups." : `None. ${first} can sign in but sees nothing.`}</p>
        ) : (
          <RolesTable rows={rows} places={places} />
        )}
      </Section>

      <Section
        title="Groups"
        action={
          !elsewhere && (
            <Guarded allowed={canJoin && !p.removing} label="Add to a group" reason={noRight}>
              <button type="button" className="button" onClick={() => setDoing("join")}>
                Add to a group
              </button>
            </Guarded>
          )
        }
      >
        {p.groupsUnknown ? (
          <Notice>Their groups couldn't be read now.</Notice>
        ) : p.groups.length === 0 ? (
          <p className="state-body">None.</p>
        ) : (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <tbody>
                {p.groups.map((g) => (
                  <tr key={g.id}>
                    <td>{elsewhere ? g.name : <Link to={`/groups/${enc(g.id)}`}>{g.name}</Link>}</td>
                    <td>
                      {canLeave && !g.providerManaged && !g.removing && (
                        <button type="button" className="link-button" aria-label={`Take out of ${g.name}`} onClick={() => setDoing({ leave: g })}>
                          Take out
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {elsewhere && <p className="field-hint">As of their last sign-in.</p>}
      </Section>

      {p.agents && p.agents.length > 0 && (
        <Section title="AI agents they answer for">
          <ul className="plain-list">
            {p.agents.map((a) => (
              <li key={a}>
                <span className="mono">{a}</span>
              </li>
            ))}
          </ul>
          <Link to={accessPath({})}>See their roles in Access control</Link>
        </Section>
      )}

      {p.lastSeen && <Link to={`/activity?actor=${enc(`person:${p.username}`)}`}>What {first} did</Link>}
      <Expand title="Technical details">
        <p>
          ID <span className="mono">{p.id}</span>
        </p>
        <ApiEquivalent request={{ method: "GET", path: `/v1/people/${enc(p.id)}` }} />
      </Expand>

      {doing === "link" && (
        <ActionConfirm<PasswordLink>
          label={p.lastSeen ? `Reset ${first}'s password?` : `Make a new link for ${first}?`}
          request={{ method: "POST", path: `/v1/people/${enc(p.id)}/passwordLink` }}
          send={() => apiFetch<PasswordLink>("POST", `/v1/people/${enc(p.id)}/passwordLink`, undefined, undefined, changeWait)}
          confirm="Make the link"
          busyLabel="Making it…"
          refusals
          onCancel={close}
          onDone={(l) => {
            setLinkEnded(false);
            setLink(l);
            close();
          }}
        >
          <p>You get a link to send them. {p.lastSeen ? "Their password works until they use it." : "Any earlier link stops working."}</p>
          {p.lastSeen && <p className="field-hint">To stop someone at once, block them instead.</p>}
        </ActionConfirm>
      )}
      {link && (
        <Dialog title="The link" onClose={() => setLink(undefined)}>
          <LinkBox link={link} name={first} />
          <div className="form-actions">
            <button type="button" className="button" onClick={() => setLink(undefined)}>
              Done
            </button>
          </div>
        </Dialog>
      )}
      {(doing === "block" || doing === "unblock" || doing === "signOut") && <ChangeAccess verb={doing} person={p} elsewhere={elsewhere} onDone={changed} onCancel={close} />}
      {doing === "remove" &&
        (p.agents && p.agents.length > 0 ? (
          <Dialog title={`${nameOf(p)} answers for ${p.agents.length === 1 ? "an AI agent" : `${p.agents.length} AI agents`}`} onClose={close}>
            <ul className="plain-list">
              {p.agents.map((a) => (
                <li key={a} className="mono">
                  {a}
                </li>
              ))}
            </ul>
            <p>First give their roles again in Access control, with someone else answering for them.</p>
            <div className="form-actions">
              <button type="button" className="button" onClick={close}>
                OK
              </button>
              <Link className="button button--primary" to={accessPath({})}>
                Access control
              </Link>
            </div>
          </Dialog>
        ) : (
          <DeleteConfirm
            target={{ kind: "Person", id: p.id, name: p.username }}
            path={`/v1/people/${enc(p.id)}`}
            cascade={false}
            words={{ title: `Remove ${nameOf(p)}?`, confirm: "Remove person", busy: "Removing…", intro: "They're refused at once, and it can't be undone. This goes with them:" }}
            goes={[
              "Their sign-in and password",
              ...own.map((a) => <RoleWords role={roles.nameOf(a)} scope={a.spec.scope} places={places} />),
              ...(roles.list ? [] : ["Every role given to them"]),
              ...(p.groupsUnknown ? ["Their place in every group"] : p.groups.map((g) => `Their place in ${g.name}`)),
            ]}
            note="Activity keeps their name."
            mustTypeWord={p.username}
            onCancel={close}
            onDeleted={() => {
              say(`${nameOf(p)} is removed`);
              navigate("/people");
            }}
          />
        ))}
      {doing === "role" && <GiveRole to={{ type: "person", id: p.id, name: nameOf(p) }} places={places} definitions={roles.definitions} onGiven={gotMore} onClose={close} />}
      {doing === "join" && <JoinGroup person={p} roles={roles} places={places} onDone={gotMore} onCancel={close} />}
      {typeof doing === "object" && "leave" in doing && <TakeOut person={p} group={doing.leave} roles={roles} places={places} onDone={changed} onCancel={close} />}
      {typeof doing === "object" && "unrole" in doing && <RemoveAssignment assignment={doing.unrole} role={roles.nameOf(doing.unrole)} who={nameOf(p)} place={places.words(doing.unrole.spec.scope) ?? "that place"} onDone={changed} onClose={close} />}
    </>
  );
}

/** Blocking, unblocking and signing out everywhere: what Serendip does by itself, whoever manages people. */
function ChangeAccess({ verb, person: p, elsewhere, onDone, onCancel }: { verb: "block" | "unblock" | "signOut"; person: PersonDetail; elsewhere: boolean; onDone: () => void; onCancel: () => void }) {
  const words = {
    block: { title: `Block ${nameOf(p)}?`, confirm: "Block", busy: "Blocking…", done: "Blocked", text: "They're refused from their next request, and open terminals close. Roles and groups stay." },
    unblock: { title: `Unblock ${nameOf(p)}?`, confirm: "Unblock", busy: "Unblocking…", done: "Unblocked", text: "They sign in again, with the same access as before." },
    signOut: { title: `Sign ${nameOf(p)} out everywhere?`, confirm: "Sign out everywhere", busy: "Signing out…", done: "Signed out everywhere", text: "Every console and CLI sign-in ends, and their assistants'. They can sign in again." },
  }[verb];
  const path = `/v1/people/${enc(p.id)}/${verb}`;
  return (
    <ActionConfirm<AccessChange>
      label={words.title}
      request={{ method: "POST", path }}
      send={() => apiFetch<AccessChange>("POST", path, undefined, undefined, changeWait)}
      confirm={words.confirm}
      busyLabel={words.busy}
      refusals
      onCancel={onCancel}
      onDone={() => {
        say(words.done);
        onDone();
      }}
    >
      <p>{words.text}</p>
      {elsewhere && verb === "signOut" && <Notice>CLI sign-ins last until they expire: their identity provider can't end them.</Notice>}
    </ActionConfirm>
  );
}

function JoinGroup({ person: p, roles, places, onDone, onCancel }: { person: PersonDetail; roles: ReturnType<typeof useRoles>; places: ReturnType<typeof usePlaces>; onDone: (linksEnded: number) => void; onCancel: () => void }) {
  const groups = usePoll(readGroups, 60_000, "groups-choice");
  const [group, setGroup] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const left = groups.data?.items.filter((g) => !g.providerManaged && !g.removing && !p.groups.some((x) => x.id === g.id));
  const path = `/v1/groups/${group ? enc(group) : "GROUP_ID"}/members/${enc(p.id)}`;
  async function add() {
    setTouched(true);
    if (!group) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const done = await apiFetch<MoreAccess>("PUT", path, undefined, undefined, changeWait);
      say("Added, from their next request");
      onDone(done.passwordLinksCancelled ?? 0);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  return (
    <DialogForm title={`Add ${nameOf(p)} to a group`} submit="Add" busyLabel="Adding…" busy={busy} failure={failure && <FormFailure error={failure} />} request={{ method: "PUT", path }} onSubmit={add} onCancel={onCancel}>
      <SelectField
        id="join-group"
        label="Group"
        value={group}
        onChange={(e) => setGroup(e.target.value)}
        options={[{ value: "", label: left?.length === 0 ? "There is no other group" : "Choose a group" }, ...(left ?? []).map((g) => ({ value: g.id, label: g.name }))]}
        {...(groups.error ? { hint: "The groups couldn't be read." } : {})}
        {...(touched && !group ? { error: "Choose a group." } : {})}
      />
      {group && <GroupBrings group={group} roles={roles} places={places} />}
    </DialogForm>
  );
}

/** Takes someone out of a group: from their page, and from the group's. */
export function TakeOut({ person: p, group: g, roles, places, onDone, onCancel }: { person: { id: string; username: string; name?: string }; group: Group; roles: ReturnType<typeof useRoles>; places: ReturnType<typeof usePlaces>; onDone: () => void; onCancel: () => void }) {
  const brings = roles.of("group", g.id);
  return (
    <DeleteConfirm
      target={{ kind: "GroupMembership", id: p.id, name: p.username }}
      path={`/v1/groups/${enc(g.id)}/members/${enc(p.id)}`}
      cascade={false}
      words={{
        title: `Take ${nameOf(p)} out of ${g.name}?`,
        confirm: "Take out",
        busy: "Taking out…",
        intro: !roles.list ? "From their next request they lose the roles it has." : brings.length > 0 ? "From their next request they lose, unless they have it another way:" : "The group has no roles of its own.",
      }}
      goes={brings.map((a) => (
        <RoleWords role={roles.nameOf(a)} scope={a.spec.scope} places={places} />
      ))}
      onCancel={onCancel}
      onDeleted={() => {
        say("Taken out");
        onDone();
      }}
    />
  );
}
