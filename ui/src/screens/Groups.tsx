import { useState } from "react";
import { apiFetch, ApiError, isShown, type NetworkError } from "../api/client";
import type { Group, GroupDetail, Listed, MoreAccess, Person } from "../api/people";
import type { RoleAssignment } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { DeleteConfirm } from "../components/Delete";
import { DialogForm } from "../components/DialogForm";
import { TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { Actions } from "../components/Menu";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand, Initials, say } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { assignRoles, peopleActions as can, removeRoles } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { scrollable } from "../lib/scrollable";
import { RemoveAssignment } from "./Access";
import { TakeOut } from "./People";
import { changeWait, DirectoryError, GiveRole, GroupBrings, isElsewhere, pageAt, pagesOf, ProviderLink, RolesTable, RoleWords, Section, ShowMore, useKept, usePlaces, useProvider, useRoles, useSearch } from "./people/parts";

// Groups (spec 040): a role given once, to everyone in one. (Azure: Entra
// ID's Groups.) Known by their ID: a new one by an old name has nothing.

const enc = encodeURIComponent;
const groupPath = (id: string) => `/groups/${enc(id)}`;
const noRight = "Your roles don't allow this.";

export function GroupList() {
  const search = useSearch();
  const list = useKept(usePoll((s) => pagesOf<Group>((from) => apiFetch<Listed<Group>>("GET", `/v1/groups?q=${enc(search.query)}&${pageAt(from)}`, undefined, s), search.shown), 30_000, `groups-${search.query}-${search.shown}`));
  const elsewhere = isElsewhere(list.error);
  const provider = useProvider(elsewhere);
  const access = usePermissions({});
  const roles = useRoles();
  const places = usePlaces();
  const [making, setMaking] = useState(false);

  if (elsewhere)
    return (
      <>
        <PageHeader title="Groups" />
        <EmptyState title="Groups are managed at your identity provider" action={<ProviderLink at={provider} />}>
          A role can still be given to one here. A change there counts from a person's next sign-in.
        </EmptyState>
      </>
    );
  return (
    <>
      <PageHeader
        title="Groups"
        meta="Give a role once, to everyone in the group."
        actions={
          <Guarded allowed={access.can(can.groupWrite)} label="New group" reason={noRight}>
            <button type="button" className="button button--primary" onClick={() => setMaking(true)}>
              New group
            </button>
          </Guarded>
        }
      />
      {making && <NewGroup onClose={() => setMaking(false)} />}
      {!list.error && <input type="search" className="input input--find" aria-label="Find a group" placeholder="Find a group" maxLength={100} autoComplete="off" value={search.text} onChange={(e) => search.setText(e.target.value)} />}
      {list.error ? (
        <DirectoryError error={list.error} what="groups" />
      ) : !list.data ? (
        <LoadingState what="groups" />
      ) : list.data.items.length === 0 ? (
        <EmptyState title={search.query ? "No group matches" : "No groups yet"}>{search.query ? "Try part of its name." : "Make one to give several people the same access."}</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Group</th>
                {roles.canSee && <th scope="col">Roles</th>}
              </tr>
            </thead>
            <tbody>
              {list.data.items.map((g) => (
                <tr key={g.id} className="row-link" onClick={(e) => !(e.target as Element).closest("a") && navigate(groupPath(g.id))}>
                  <td>
                    <Link to={groupPath(g.id)}>{g.name}</Link>
                    {g.providerManaged && " (read only)"}
                    {g.removing && <StatusText kind="progress">Being deleted</StatusText>}
                    {g.description && <span className="cell-detail">{g.description}</span>}
                  </td>
                  {roles.canSee && <td>{roles.list && <GroupRoles list={roles.of("group", g.id)} roles={roles} places={places} />}</td>}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {list.data && <ShowMore list={list.data} onMore={search.more} />}
    </>
  );
}

function GroupRoles({ list, roles, places }: { list: RoleAssignment[]; roles: ReturnType<typeof useRoles>; places: ReturnType<typeof usePlaces> }) {
  if (list.length === 0) return <span className="field-hint">None</span>;
  return (
    <ul className="plain-list">
      {list.map((a) => (
        <li key={a.metadata.id}>
          <RoleWords role={roles.nameOf(a)} scope={a.spec.scope} places={places} />
        </li>
      ))}
    </ul>
  );
}

function NewGroup({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const body = { name: name.trim(), description: description.trim() };
  async function make() {
    setTouched(true);
    if (!body.name) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const made = await apiFetch<Group>("POST", "/v1/groups", body, undefined, changeWait);
      say("Group created");
      navigate(groupPath(made.id));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  return (
    <DialogForm title="New group" submit="Create group" busyLabel="Creating…" busy={busy} failure={failure && <FormFailure error={failure} />} request={{ method: "POST", path: "/v1/groups", body }} onSubmit={make} onCancel={onClose}>
      <TextField id="group-name" label="Name" hint="It can't be changed later." value={name} onChange={(e) => setName(e.target.value)} {...(touched && !body.name ? { error: "Give it a name." } : {})} required />
      <TextField id="group-description" label="What it's for (optional)" value={description} onChange={(e) => setDescription(e.target.value)} />
    </DialogForm>
  );
}

type Doing = "add" | "describe" | "delete" | "role" | { leave: { id: string; username: string } } | { unrole: RoleAssignment };

export function GroupPage({ id }: { id: string }) {
  const [shown, setShown] = useState(50);
  const group = useKept(
    usePoll(
      async (s) => {
        let first: GroupDetail | undefined;
        const members = await pagesOf(async (from) => {
          const got = await apiFetch<GroupDetail>("GET", `/v1/groups/${enc(id)}?${pageAt(from)}`, undefined, s);
          first ??= got;
          return got.members;
        }, shown);
        return { ...first!, members };
      },
      15_000,
      `group-${id}-${shown}`,
    ),
  );
  const elsewhere = isElsewhere(group.error);
  const access = usePermissions({});
  const roles = useRoles();
  const places = usePlaces();
  const [doing, setDoing] = useState<Doing>();
  const [linksEnded, setLinksEnded] = useState(0);

  if (elsewhere) return <GroupList />;
  if (group.error instanceof ApiError && group.error.status === 404)
    return (
      <EmptyState title="No such group" action={<Link to="/groups">All groups</Link>}>
        It may have been deleted.
      </EmptyState>
    );
  if (group.error) return <RequestError error={group.error} what="this group" />;
  if (!group.data) return <LoadingState what="this group" />;

  const g = group.data;
  const close = () => setDoing(undefined);
  const changed = () => {
    close();
    roles.refresh();
    group.refresh();
  };
  const gaveMore = (ended: number) => {
    setLinksEnded(ended);
    changed();
  };
  const fixed = g.providerManaged ? "Its people are chosen at the identity provider." : g.removing ? "It's being deleted." : undefined;
  const why = fixed ?? (g.needsRoles ? "You can't give this group's roles, so you can't change its people." : undefined);
  const held = roles.of("group", id);
  const right = (action: string) => (access.can(action) === false ? noRight : undefined);
  const canRemoveRole = access.can(removeRoles) === true;

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Groups", to: "/groups" }]}
        title={g.name}
        {...(g.description ? { meta: g.description } : {})}
        status={g.removing ? <StatusText kind="progress">Being deleted</StatusText> : g.providerManaged ? <span className="field-hint">Read only</span> : undefined}
        actions={
          !fixed && (
            <Actions
              main={
                !why && (
                  <Guarded allowed={access.can(can.memberAdd)} label="Add people" reason={noRight}>
                    <button type="button" className="button button--primary" onClick={() => setDoing("add")}>
                      Add people
                    </button>
                  </Guarded>
                )
              }
              more={[
                { label: "Edit description", onSelect: () => setDoing("describe"), reason: right(can.groupWrite) },
                { label: "Delete group", danger: true, onSelect: () => setDoing("delete"), reason: why ?? right(can.groupDelete) },
              ]}
            />
          )
        }
      />
      {why && <p className="state-body">{why}</p>}
      {linksEnded > 0 && (
        <Notice>
          <p>{linksEnded === 1 ? "One unused password link" : `${linksEnded} unused password links`} stopped working, since access changed.</p>
          <p>Make a new one on each person's page.</p>
        </Notice>
      )}

      <Section title="People">
        {g.members.items.length === 0 ? (
          <p className="state-body">Nobody yet.</p>
        ) : (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <tbody>
                {g.members.items.map((m) => (
                  <tr key={m.id}>
                    <td>
                      <span className="who">
                        <Initials name={m.username} kind="person" />
                        <Link to={`/people/${enc(m.id)}`}>{m.username}</Link>
                      </span>
                    </td>
                    <td>{m.removing ? <StatusText kind="progress">Being taken out</StatusText> : m.blocked && <StatusText kind="error">Blocked</StatusText>}</td>
                    <td>
                      {!why && !m.removing && access.can(can.memberRemove) && (
                        <button type="button" className="link-button" aria-label={`Take out ${m.username}`} onClick={() => setDoing({ leave: m })}>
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
        <ShowMore list={g.members} onMore={() => setShown(shown + 50)} />
      </Section>

      {!g.providerManaged && (
        <Section
          title="Roles"
          action={
            <Guarded allowed={access.can(assignRoles) === true && !g.removing} label="Give a role" reason={noRight}>
              <button type="button" className="button" onClick={() => setDoing("role")}>
                Give a role
              </button>
            </Guarded>
          }
        >
          {roles.canSee === false ? (
            <p className="state-body">Your roles don't show who has which role.</p>
          ) : roles.error ? (
            <RequestError error={roles.error} what="its roles" />
          ) : !roles.list ? (
            <LoadingState what="its roles" rows={2} />
          ) : held.length === 0 ? (
            <p className="state-body">None of its own yet.</p>
          ) : (
            <RolesTable how={false} places={places} rows={held.map((a) => ({ key: a.metadata.id, role: roles.nameOf(a), scope: a.spec.scope, ...(canRemoveRole ? { onRemove: () => setDoing({ unrole: a }) } : {}) }))} />
          )}
        </Section>
      )}

      <Expand title="Technical details">
        <p>
          ID <span className="mono">{g.id}</span>. Roles follow this ID, never the name.
        </p>
        <ApiEquivalent request={{ method: "GET", path: `/v1/groups/${enc(g.id)}` }} />
      </Expand>

      {doing === "add" && <AddPeople group={g} roles={roles} places={places} onDone={gaveMore} onChanged={group.refresh} onCancel={close} />}
      {doing === "describe" && <Describe group={g} onDone={changed} onCancel={close} />}
      {doing === "role" && <GiveRole to={{ type: "group", id: g.id, name: g.name }} places={places} definitions={roles.definitions} onGiven={gaveMore} onClose={close} />}
      {doing === "delete" && (
        <DeleteConfirm
          target={{ kind: "Group", id: g.id, name: g.name }}
          path={`/v1/groups/${enc(g.id)}`}
          cascade={false}
          words={{ title: `Delete ${g.name}?`, confirm: "Delete group", busy: "Deleting…", intro: "It can't be undone. This goes with it:" }}
          goes={[
            `Its list of ${g.members.total} ${g.members.total === 1 ? "person" : "people"}. Nobody is removed`,
            ...held.map((a) => (
              <>
                <RoleWords role={roles.nameOf(a)} scope={a.spec.scope} places={places} />, for all of them
              </>
            )),
            ...(roles.list ? [] : ["Its roles, for all of them"]),
          ]}
          note="A new group with this name starts with no roles."
          mustTypeWord={g.name}
          onCancel={close}
          onDeleted={() => {
            say("Group deleted");
            navigate("/groups");
          }}
        />
      )}
      {typeof doing === "object" && "leave" in doing && <TakeOut person={doing.leave} group={g} roles={roles} places={places} onDone={changed} onCancel={close} />}
      {typeof doing === "object" && "unrole" in doing && <RemoveAssignment assignment={doing.unrole} role={roles.nameOf(doing.unrole)} who={g.name} place={places.words(doing.unrole.spec.scope) ?? "that place"} onDone={changed} onClose={close} />}
    </>
  );
}

function Describe({ group: g, onDone, onCancel }: { group: Group; onDone: () => void; onCancel: () => void }) {
  const [text, setText] = useState(g.description ?? "");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const path = `/v1/groups/${enc(g.id)}`;
  const body = { description: text.trim() };
  async function save() {
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<Group>("PUT", path, body, undefined, changeWait);
      say("Saved");
      onDone();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  return (
    <DialogForm title={`What is ${g.name} for?`} submit="Save" busyLabel="Saving…" busy={busy} failure={failure && <FormFailure error={failure} />} request={{ method: "PUT", path, body }} onSubmit={save} onCancel={onCancel}>
      <TextField id="group-description" label="Description" value={text} onChange={(e) => setText(e.target.value)} />
    </DialogForm>
  );
}

/** Adds several people at once, one request each. Whoever couldn't be added stays chosen. */
function AddPeople({ group: g, roles, places, onDone, onChanged, onCancel }: { group: GroupDetail; roles: ReturnType<typeof useRoles>; places: ReturnType<typeof usePlaces>; onDone: (linksEnded: number) => void; onChanged: () => void; onCancel: () => void }) {
  const search = useSearch();
  const people = useKept(usePoll((s) => pagesOf<Person>((from) => apiFetch<Listed<Person>>("GET", `/v1/people?q=${enc(search.query)}&${pageAt(from)}`, undefined, s), search.shown), 60_000, `people-${search.query}-${search.shown}`));
  const [chosen, setChosen] = useState<Person[]>([]);
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const [ended, setEnded] = useState(0);
  const inside = new Set(g.members.items.map((m) => m.id));
  // Those chosen stay in sight whatever is searched for next.
  const offered = [...chosen, ...(people.data?.items ?? []).filter((p) => !inside.has(p.id) && !p.removing && !chosen.some((c) => c.id === p.id))];
  const memberPath = (p: Person) => `/v1/groups/${enc(g.id)}/members/${enc(p.id)}`;

  async function add() {
    setTouched(true);
    if (chosen.length === 0) return;
    setBusy(true);
    setFailure(undefined);
    let left = chosen;
    let links = ended;
    try {
      for (const p of chosen) {
        links += (await apiFetch<MoreAccess>("PUT", memberPath(p), undefined, undefined, changeWait)).passwordLinksCancelled ?? 0;
        left = left.filter((x) => x !== p);
      }
      say(chosen.length === 1 ? "1 person added" : `${chosen.length} people added`);
      onDone(links);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      if (left.length < chosen.length) onChanged();
      setEnded(links);
      setChosen(left);
      setBusy(false);
    }
  }
  return (
    <DialogForm
      title={`Add people to ${g.name}`}
      submit="Add"
      busyLabel="Adding…"
      busy={busy}
      failure={
        failure ? (
          <>
            {chosen[0] && <p>{chosen[0].name || chosen[0].username} couldn't be added:</p>}
            <FormFailure error={failure} />
          </>
        ) : (
          touched && chosen.length === 0 && <p className="field-error">Choose at least one person.</p>
        )
      }
      request={chosen.map((p) => ({ method: "PUT" as const, path: memberPath(p) }))}
      onSubmit={add}
      onCancel={ended > 0 ? () => onDone(ended) : onCancel}
    >
      <TextField id="add-find" type="search" label="Find" value={search.text} maxLength={100} onChange={(e) => search.setText(e.target.value)} />
      {people.error ? (
        <RequestError error={people.error} what="people" />
      ) : !people.data ? (
        <LoadingState what="people" />
      ) : (
        <div className="pick-list" role="group" aria-label="People">
          {offered.map((p) => (
            <label key={p.id} className="checkbox">
              <input type="checkbox" checked={chosen.includes(p)} onChange={(e) => setChosen(e.target.checked ? [...chosen, p] : chosen.filter((x) => x !== p))} />
              <Initials name={p.name || p.username} kind="person" />
              <span>
                {p.name || p.username}
                {p.name && <span className="field-hint"> {p.username}</span>}
              </span>
            </label>
          ))}
          {offered.length === 0 && <p className="field-hint">{search.query ? "Nobody else matches." : "Everyone is in it already."}</p>}
          <ShowMore list={people.data} onMore={search.more} />
        </div>
      )}
      <GroupBrings group={g.id} roles={roles} places={places} />
    </DialogForm>
  );
}
