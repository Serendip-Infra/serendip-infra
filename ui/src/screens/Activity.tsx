// Activity (spec 035 T023; Azure's Activity log): who did what, at the
// platform, a Project, a group, an app, a Secret or a machine, with what's
// under it. People and agents first: Serendip's own is behind a switch. An
// entry opens beside the list, and on a page of its own.
import { useMemo } from "react";
import { apiFetch, apiList } from "../api/client";
import type { ActivityEntry, Environment, Project, ProjectOverview } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { SelectField, TextField } from "../components/Field";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { ItemTable, narrow, openItem, SidePanel, WithPanel } from "../components/SidePanel";
import { Expand, Initials } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { useActivity } from "../hooks/useActivity";
import { useNow, usePoll } from "../hooks/usePoll";
import { useSession } from "../hooks/useSession";
import { actorDetail, actorName, changedText, changeText, decisionWords, fieldText, interfaceOptions, interfaceText, kindWord, knownFrom, placeText, rangeBounds, resourceAddress, titleOf, type Known, type Range } from "../lib/activity";
import { withQuery } from "../lib/oldAddresses";
import { currentLocation, Link, navigate, useLocation } from "../lib/router";
import { formatAge } from "../lib/time";

const enc = encodeURIComponent;
export const entryPath = (id: string) => `/activity/${enc(id)}`;

const kinds = {
  app: ["Component", "Deployment", "Build", "RoleAssignment", "Approval"],
  project: ["Project", "Environment", "Application", "Component", "Deployment", "Build", "Secret", "Volume", "RoleAssignment", "Approval", "AlertRule", "Incident"],
  platform: ["Node", "ProviderInstance", "NotificationChannel", "BackupVault"],
};

function kindOptions(scope: string | undefined, chosen: string) {
  const list = scope === "Component" ? kinds.app : scope === "Secret" ? ["Secret", "RoleAssignment", "Approval"] : scope === "Node" ? ["Node", "Approval"] : scope ? kinds.project : [...kinds.project, ...kinds.platform];
  const all = chosen && !list.includes(chosen) ? [...list, chosen] : list;
  return [{ value: "", label: "Anything" }, ...all.map((k) => ({ value: k, label: kindWord(k).replace(/^./, (c) => c.toUpperCase()) }))];
}

/** Names for what entries only give the ID of. */
function useKnown(entries: ActivityEntry[], project: string | undefined): Known {
  const inside = usePoll((s) => (project ? apiFetch<ProjectOverview>("GET", `/v1/projects/${enc(project)}/overview`, undefined, s) : Promise.resolve(undefined)), 60_000, `activity-overview-${project ?? ""}`);
  const others = usePoll(
    async (s) => (project ? [] : (await Promise.all([apiList<Project>("/v1/projects", s), apiList<Environment>("/v1/environments", s)])).flat()),
    60_000,
    `activity-names-${project ?? ""}`,
  );
  return useMemo(() => knownFrom(entries, inside.data, others.data), [entries, inside.data, others.data]);
}

function set(changes: Record<string, string | undefined>) {
  const { path, query: q } = currentLocation();
  for (const [k, v] of Object.entries(changes)) {
    if (v) q.set(k, v);
    else q.delete(k);
  }
  navigate(withQuery(path, q));
}

const none: ActivityEntry[] = [];

export function ActivityPage({ scope, project }: { scope?: { kind: string; id: string }; project?: string | undefined }) {
  const { query } = useLocation();
  const get = (name: string) => query.get(name) ?? "";
  const me = useSession().data?.actor;
  const now = useNow();
  const item = get("item") || undefined;
  const [by, kind, result, through, about, actor] = [get("by"), get("kind"), get("result"), get("through"), get("about"), get("actor")];
  const own = get("own") === "1";
  const range = get("when") as Range;
  const [from, to] = [get("from"), get("to")];
  // Fixed when it's chosen, so the list doesn't start again as time goes by.
  const wrongDays = range === "days" && from !== "" && to !== "" && to < from;
  const bounds = useMemo(() => rangeBounds(range, from, wrongDays ? "" : to, new Date()), [range, from, to, wrongDays]);

  const q = new URLSearchParams();
  // Serendip's status updates are only on the page of what they're about (T021), so "only this" asks for that page.
  const at = about || (scope && `${scope.kind}/${scope.id}`);
  if (at) q.set("scope", at);
  if (by === "me" && me) q.set("actor", me);
  else if (by && by !== "me") q.set("actorType", by);
  if (actor) q.set("actor", actor);
  if (kind) q.set("kind", kind);
  if (result) q.set("result", result);
  if (through) q.set("interface", through);
  if (bounds.from) q.set("from", bounds.from);
  if (bounds.to) q.set("to", bounds.to);
  if (own) q.set("includeSerendip", "true");
  const path = `/v1/activity${q.size > 0 ? `?${q}` : ""}`;

  const log = useActivity(path);
  const entries = log.entries ?? none;
  const known = useKnown(entries, project);
  const filtered = [by, kind, result, through, about, actor, range].some(Boolean);
  const index = entries.findIndex((e) => e.id === item);
  const aboutName = about && known.names.get(about.split("/")[1] ?? "");

  return (
    <>
      <PageHeader
        title="Activity"
        actions={
          <button type="button" className="button" onClick={() => narrow("own", own ? "" : "1")}>
            {own ? "Hide Serendip's own" : "Show Serendip's own"}
          </button>
        }
      />
      <WithPanel
        panel={
          item && (
            <SidePanel label="Entry" at={index} total={entries.length} onMove={(i) => openItem(entries[i]!.id)} onClose={() => openItem(undefined)} fullPage={entryPath(item)}>
              <EntryLook key={item} id={item} listed={entries[index]} known={known} project={project} me={me} around={entries} />
            </SidePanel>
          )
        }
      >
        <div className="form-row filters">
          <SelectField
            id="activity-by"
            label="Who"
            value={by}
            onChange={(e) => narrow("by", e.target.value)}
            options={[
              { value: "", label: "Anyone" },
              { value: "me", label: "Me" },
              { value: "person", label: "People" },
              { value: "agent", label: "AI agents" },
              { value: "other", label: "API keys and tools" },
              { value: "serendip", label: "Serendip" },
            ]}
          />
          <SelectField id="activity-kind" label="What" value={kind} onChange={(e) => narrow("kind", e.target.value)} options={kindOptions(scope?.kind, kind)} />
          <SelectField
            id="activity-result"
            label="Result"
            value={result}
            onChange={(e) => narrow("result", e.target.value)}
            options={[
              { value: "", label: "Any" },
              { value: "done", label: "Done" },
              { value: "refused", label: "Refused" },
              { value: "needsApproval", label: "Sent for approval" },
            ]}
          />
          <SelectField id="activity-through" label="Through" value={through} onChange={(e) => narrow("through", e.target.value)} options={[{ value: "", label: "Any" }, ...interfaceOptions]} />
          <SelectField
            id="activity-when"
            label="When"
            value={range}
            onChange={(e) => narrow("when", e.target.value)}
            options={[
              { value: "", label: "Any time" },
              { value: "day", label: "Last 24 hours" },
              { value: "week", label: "Last 7 days" },
              { value: "month", label: "Last 30 days" },
              { value: "days", label: "Chosen days" },
            ]}
          />
          {range === "days" && (
            <>
              <TextField id="activity-from" label="From" type="date" value={from} onChange={(e) => narrow("from", e.target.value)} />
              <TextField id="activity-to" label="To" type="date" value={to} onChange={(e) => narrow("to", e.target.value)} {...(wrongDays ? { error: "Before the first day." } : {})} />
            </>
          )}
        </div>
        {(about || actor) && (
          <p role="status">
            Only {[actor && `by ${actorName(actor, me).replace(/^You$/, "you")}`, about && `about ${kindWord(about.split("/")[0]!)} ${aboutName || ""}`.trim()].filter(Boolean).join(", ")}.{" "}
            <button type="button" className="link-button" onClick={() => set({ about: undefined, actor: undefined, item: undefined })}>
              Show everything
            </button>
          </p>
        )}
        {own && !about && <p className="field-hint">Serendip's status updates show only for one thing: open an entry, then "Only this".</p>}
        {log.pending && <Notice>Older entries are still being prepared after an upgrade.</Notice>}
        {log.error && !wrongDays ? (
          <RequestError error={log.error} what="activity" />
        ) : wrongDays ? null : !log.entries ? (
          <LoadingState what="activity" />
        ) : entries.length > 0 ? (
          <ItemTable
            caption="Activity, newest first"
            headings={["What", "Who", "When"]}
            current={item}
            rows={entries.map((e) => ({
              id: e.id,
              title: titleOf(e, known),
              detail: [placeText(e, known), changedText(e)].filter(Boolean).join(". "),
              cells: [<Who e={e} me={me} />, <When at={e.at} now={now} e={e} />],
            }))}
          />
        ) : (
          !log.looking && !log.more && <EmptyState title={filtered ? "Nothing matches" : "No activity yet"}>{filtered ? "Try fewer filters." : "Changes show up here as they happen."}</EmptyState>
        )}
        {log.olderError && <RequestError error={log.olderError} what="older entries" />}
        {!wrongDays && log.entries && (log.looking ? (
          <p role="status">{entries.length === 0 ? "Looking through older entries…" : "Loading older entries…"}</p>
        ) : (
          log.more && (
            <div className="form-actions">
              {entries.length === 0 && !log.olderError && <span>Nothing found so far.</span>}
              <button type="button" className="button" onClick={log.older}>
                {entries.length === 0 ? "Look further back" : "Show older"}
              </button>
            </div>
          )
        ))}
      </WithPanel>
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

function Who({ e, me }: { e: ActivityEntry; me: string | undefined }) {
  const detail = actorDetail(e, me);
  return (
    <span className="who">
      <Initials name={actorName(e.actor)} kind={e.actorType} />
      <span>
        {actorName(e.actor, me)}
        {detail && <span className="cell-detail">{detail}</span>}
      </span>
    </span>
  );
}

function Result({ e }: { e: ActivityEntry }) {
  if (e.result === "refused") return <StatusText kind="error">Refused</StatusText>;
  if (e.result === "needsApproval") return <StatusText kind="unknown">Sent for approval</StatusText>;
  return <StatusText kind="ok">Done</StatusText>;
}

/** When, and how it ended unless it was simply done. */
function When({ at, now, e }: { at: string; now: Date; e: ActivityEntry }) {
  return (
    <>
      <time dateTime={at} title={new Date(at).toLocaleString()}>
        {formatAge(at, now)}
      </time>
      {e.result !== "done" && (
        <span className="cell-detail">
          <Result e={e} />
        </span>
      )}
    </>
  );
}

/** One entry. It's read by itself, with every change, and stays right when the list no longer holds it. */
function EntryLook({ id, listed, known, project, me, around = none, titled = true }: { id: string; listed?: ActivityEntry | undefined; known: Known; project: string | undefined; me: string | undefined; around?: ActivityEntry[]; titled?: boolean }) {
  const whole = useEntry(id);
  const now = useNow();
  const e = whole.data ?? listed;
  if (whole.error && !e) return <RequestError error={whole.error} what="entry" />;
  if (!e) return <LoadingState what="the entry" />;
  const decision = decisionWords(e, known);
  const to = resourceAddress(e, known, project);
  const changes = e.changes ?? [];
  const shown = changes.filter((c) => !c.hidden);
  const hidden = changes.filter((c) => c.hidden && c.field.startsWith("spec."));
  const inside = changes.filter((c) => c.hidden && !c.field.startsWith("spec."));
  const together = e.requestId ? around.filter((o) => o.requestId === e.requestId && o.id !== e.id) : none;
  const r = e.resource;
  // On its own page the lists it leads to are the platform's.
  const list = (filter: string, value: string) => (titled ? set({ [filter]: value, item: undefined }) : navigate(`/activity?${filter}=${enc(value)}`));
  return (
    <>
      {titled && <h2 className="section-title">{titleOf(e, known)}</h2>}
      <p role="status">
        <Result e={e} />
      </p>
      {e.result === "refused" && decision && (
        <p>
          {decision.text}.
          {decision.missing && (
            <>
              {" "}
              Missing: <span className="mono">{decision.missing}</span>
            </>
          )}
        </p>
      )}
      <KeyValueList
        items={[
          ["Who", <Who e={e} me={me} />],
          [
            "When",
            <>
              <time dateTime={e.at}>{new Date(e.at).toLocaleString()}</time>, {formatAge(e.at, now)}
            </>,
          ],
          ["Through", interfaceText(e)],
          ...(e.result !== "refused" && decision
            ? [[e.result === "needsApproval" ? "Approval" : "Allowed by", decision.approval ? <Link to={`/approvals/${enc(decision.approval)}`}>{decision.text}</Link> : decision.text] as [string, React.ReactNode]]
            : []),
          ...(placeText(e, known) ? [["Where", placeText(e, known)] as [string, React.ReactNode]] : []),
        ]}
      />
      <div className="form-actions">
        {to && r && (
          <Link className="button" to={to}>
            Open {kindWord(r.kind)}
          </Link>
        )}
        {r?.id && (
          <button type="button" className="button" onClick={() => list("about", `${r.kind}/${r.id}`)}>
            Only this
          </button>
        )}
        <button type="button" className="button" onClick={() => list("actor", e.actor)}>
          Only {actorName(e.actor, me).replace(/^You$/, "yours")}
        </button>
      </div>
      {e.verb === "read" ? (
        e.result === "done" && <p>The value itself is never recorded.</p>
      ) : shown.length + hidden.length > 0 ? (
        <>
          <h3 className="subsection-title">{e.verb === "create" ? "Made with" : e.verb === "delete" ? "What it was" : "What changed"}</h3>
          <KeyValueList items={[...shown, ...hidden].map((c) => [fieldText(c.field), <span className="text-block">{changeText(c, e.verb, known)}</span>])} />
        </>
      ) : (
        e.result === "done" && <p>{inside.length > 0 || e.statusOnly ? "Only its status changed." : "No details were recorded."}</p>
      )}
      {(e.moreChanges ?? 0) > 0 && whole.data && <p className="field-hint">And {e.moreChanges} more changes.</p>}
      {together.length > 0 && (
        <>
          <h3 className="subsection-title">In the same request</h3>
          <ul className="plain-list">
            {together.slice(0, 10).map((o) => (
              <li key={o.id}>
                <button type="button" className="link-button" onClick={() => openItem(o.id)}>
                  {titleOf(o, known)}
                </button>
              </li>
            ))}
          </ul>
          {together.length > 10 && <p className="field-hint">And {together.length - 10} more.</p>}
        </>
      )}
      <Expand title="Technical details">
        <KeyValueList
          items={[
            ["Actor", <Mono>{e.actor}</Mono>],
            ...(e.sponsor ? [["For", <Mono>{e.sponsor}</Mono>] as [string, React.ReactNode]] : []),
            ["Interface", <Mono>{e.interface}</Mono>],
            ...(r ? [["Resource", <Mono>{r.id ? `${r.kind} ${r.id}` : r.kind}</Mono>] as [string, React.ReactNode]] : []),
            ...(e.decision ? [["Decision", <Mono>{e.decision}</Mono>] as [string, React.ReactNode]] : []),
            ...(e.cause ? [["Cause", <Mono>{e.cause}</Mono>] as [string, React.ReactNode]] : []),
            ...(e.requestId ? [["Request ID", <Mono>{e.requestId}</Mono>] as [string, React.ReactNode]] : []),
            ...(inside.length > 0 ? [["Also changed, not shown", <Mono>{inside.map((c) => c.field).join(", ")}</Mono>] as [string, React.ReactNode]] : []),
          ]}
        />
      </Expand>
    </>
  );
}

const Mono = ({ children }: { children: string }) => (
  <span className="mono" translate="no">
    {children}
  </span>
);

/** An entry never changes, so it's hardly asked for again. */
const useEntry = (id: string) => usePoll((s) => apiFetch<ActivityEntry>("GET", `/v1/activity/${enc(id)}`, undefined, s), 600_000, `activity-entry-${id}`);

/** One entry as a page: what a link sent to someone opens. */
export function ActivityDetail({ id }: { id: string }) {
  const entry = useEntry(id);
  const me = useSession().data?.actor;
  const list = useMemo(() => (entry.data ? [entry.data] : none), [entry.data]);
  const known = useKnown(list, undefined);
  if (entry.error && !entry.data) return <RequestError error={entry.error} what="entry" action={<Link to="/activity">All activity</Link>} />;
  if (!entry.data) return <LoadingState what="the entry" />;
  return (
    <>
      <PageHeader title={titleOf(entry.data, known)} meta={<Link to="/activity">All activity</Link>} />
      <EntryLook id={id} listed={entry.data} known={known} project={undefined} me={me} titled={false} />
      <ApiEquivalent request={{ method: "GET", path: `/v1/activity/${id}` }} />
    </>
  );
}
