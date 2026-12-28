import { useState, type ReactNode } from "react";
import { ApiError, apiDocument, apiList } from "../api/client";
import type { AppInsight, DeliveryRecord, Environment, InsightsAnswer } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { EventChart, Spark, type ChartEvent } from "../components/charts/EventChart";
import { KeyValueList } from "../components/Data";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand, Segmented } from "../components/Small";
import { EmptyState, LoadingState } from "../components/States";
import { StatusText, type StatusKind } from "../components/Status";
import { useNow, usePoll } from "../hooks/usePoll";
import { applicationPath, componentPath, projectPath } from "../lib/addresses";
import { capital } from "../lib/rollout";
import { Link, useLocation } from "../lib/router";
import { showHere } from "../lib/showHere";
import { scrollable } from "../lib/scrollable";

// How an application's changes reach people (spec 030, redrawn in spec 035
// T014): four figures, a chart of the one chosen, and the deploys behind it.
// Every figure is the API's. The chart only places what the API lists: days
// and failures counted by week, and a dot for each deploy's own time, so
// nothing is averaged here. A Project's applications stand side by side with
// no total: DORA measures one application at a time.

const enc = encodeURIComponent;
const DAY_MS = 86_400_000;
const WEEK_MS = 7 * DAY_MS;
const plural = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;

/** A duration in words: "45 s", "12 min", "3 h 20 min", "2 d 4 h". */
export function duration(s: number): string {
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 48) return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
  return h % 24 ? `${Math.floor(h / 24)} d ${h % 24} h` : `${Math.floor(h / 24)} d`;
}

type Show = "days" | "lead" | "failed" | "recovery";
interface Figure {
  show: Show;
  label: string;
  value: string;
  note?: string | undefined;
}

/** The four figures in words, never a rate without its counts. */
export function figures(a: AppInsight): Figure[] {
  const f = a.deploymentFrequency;
  const l = a.leadTime;
  const c = a.changeFailRate;
  const v = a.recovery;
  // Fewer than five are given one by one, not as a median (spec 030).
  const each = [...(l.valuesSeconds ?? [])].sort((x, y) => x - y);
  const range = each.length > 1 && duration(each[0]!) !== duration(each[each.length - 1]!) ? `${duration(each[0]!)} to ${duration(each[each.length - 1]!)}` : each.length ? duration(each[0]!) : undefined;
  const still = c.unresolved.length > 0 ? `${c.unresolved.length} still failing` : undefined;
  return [
    { show: "days", label: "Days with a deploy", value: String(f.deploymentDays), note: f.deploymentDays > 0 ? `${f.perWeek.toFixed(1)} a week` : undefined },
    {
      show: "lead",
      label: "Commit to running",
      value: l.medianSeconds !== undefined ? duration(l.medianSeconds) : (range ?? "Not known"),
      note: l.medianSeconds !== undefined ? `typical of ${l.count}` : l.count > 0 ? plural(l.count, "deploy") : l.withoutCommit.length > 0 ? "no commit times" : undefined,
    },
    { show: "failed", label: "Deploys that failed", value: c.settled > 0 ? `${c.failed} of ${c.settled}` : "None yet", note: [c.rate !== undefined && c.failed > 0 && `${(c.rate * 100).toFixed(0)}%`, still].filter(Boolean).join(", ") || undefined },
    {
      show: "recovery",
      label: "Time to recover",
      value: v.medianSeconds !== undefined ? duration(v.medianSeconds) : v.open.length > 0 ? "Not yet" : "Nothing to recover",
      note: [v.recovered.length > 1 && `typical of ${v.recovered.length}`, v.open.length > 0 && `${v.open.length} not recovered`].filter(Boolean).join(", ") || undefined,
    },
  ];
}

const shortDay = (t: number) => new Date(t).toLocaleDateString(undefined, { day: "numeric", month: "long", timeZone: "UTC" });

/** Counts things by week of the period, oldest first. */
function byWeek(from: number, weeks: number, times: number[]): number[] {
  const out = Array.from({ length: weeks }, () => 0);
  for (const t of times) {
    const i = Math.floor((t - from) / WEEK_MS);
    if (i >= 0 && i < weeks) out[i]!++;
  }
  return out;
}

/** What the chart of one figure draws. */
export function eventsOf(a: AppInsight, show: Show, from: number, weeks: number): ChartEvent[] {
  const records = new Map(a.records.map((r) => [r.id, r]));
  const bars = (counts: number[], reads: (n: number, week: number) => string) => counts.map((value, i): ChartEvent => ({ key: String(i), t: from + i * WEEK_MS, until: from + (i + 1) * WEEK_MS, value, reads: reads(value, i), at: `Week of ${shortDay(from + i * WEEK_MS)}` }));
  if (show === "days")
    return bars(
      byWeek(from, weeks, a.deploymentFrequency.days.map((d) => Date.parse(d))),
      (n) => (n === 0 ? "No deploys" : plural(n, "day")),
    );
  if (show === "failed") {
    const asked = (ids: string[]) => ids.flatMap((id) => records.get(id)?.requestedAt ?? []).map((t) => Date.parse(t));
    const settled = byWeek(from, weeks, asked(a.settled));
    return bars(byWeek(from, weeks, asked(a.changeFailRate.records)), (n, i) => (settled[i] === 0 ? "No deploys" : `${n} of ${settled[i]} failed`));
  }
  const dot = (id: string, when: string, value: number): ChartEvent => ({ key: id, t: Date.parse(when), value, reads: duration(value), at: `${records.get(id)?.component.name ?? "An app"}, ${shortDay(Date.parse(when))}` });
  const dots =
    show === "lead"
      ? a.leadTime.records.flatMap((id) => {
          const r = records.get(id);
          return r?.committedAt && r.readyAt ? [dot(id, r.readyAt, Math.round((Date.parse(r.readyAt) - Date.parse(r.committedAt)) / 1000))] : [];
        })
      : a.recovery.recovered.map((x) => dot(x.record, x.from, x.seconds));
  return dots.sort((x, y) => x.t - y.t);
}

const chartWords: Record<Show, { title: string; unit: "count" | "seconds"; empty: string }> = {
  days: { title: "Days with a deploy, each week", unit: "count", empty: "No deploys in this time." },
  lead: { title: "Commit to running, each deploy", unit: "seconds", empty: "No deploy here has a commit time. Apps built from Git have one." },
  failed: { title: "Deploys that failed, each week", unit: "count", empty: "No deploy failed." },
  recovery: { title: "Time to recover, each failure", unit: "seconds", empty: "Nothing had to recover." },
};

/** The records each figure counts. */
const behind = (a: AppInsight): Record<Show, string[]> => ({
  days: a.deploymentFrequency.records,
  lead: [...a.leadTime.records, ...a.leadTime.withoutCommit],
  failed: [...a.changeFailRate.records, ...a.changeFailRate.unresolved],
  recovery: [...a.recovery.recovered.map((x) => x.record), ...a.recovery.open],
});

const periods = [
  { value: "4", label: "4 weeks" },
  { value: "12", label: "12 weeks" },
  { value: "52", label: "A year" },
];

/** The delivery page of a Project, or of one Application. env is the switch's choice; without one the API picks the last stage. */
export function DeliveryReport({ project, application, env }: { project: string; application?: string; env: string | undefined }) {
  const now = useNow(60_000);
  const { query } = useLocation();
  const weeks = Number(periods.find((p) => p.value === query.get("weeks"))?.value ?? 12);
  // Whole weeks up to and including today, UTC.
  const from = Math.floor(now.getTime() / DAY_MS) * DAY_MS + DAY_MS - weeks * WEEK_MS;
  const path = `/v1/insights/delivery?${application ? `application=${enc(application)}` : `project=${enc(project)}`}${env ? `&environment=${enc(env)}` : ""}&from=${new Date(from).toISOString().slice(0, 10)}`;
  const q = usePoll((s) => apiDocument<InsightsAnswer>(path, "applications", s), 60_000, `insights-${path}`);
  const d = q.data;
  const one = d?.applications.length === 1 ? d.applications[0]! : undefined;
  const span = weeks === 52 ? "The last year" : `The last ${weeks} weeks`;
  return (
    <>
      <PageHeader title="Delivery" meta={d && `${span} in ${d.environment.name}${one ? countedFrom(one) : ""}`} actions={<Segmented label="Period" value={String(weeks)} options={periods} onChange={(w) => showHere({ weeks: w === "12" ? "" : w })} />} />
      {q.error ? (
        // Without a promotion order the API can't tell which environment is the last.
        q.error instanceof ApiError && q.error.status === 400 && !env ? <PickEnvironment project={project} error={q.error} /> : <RequestError error={q.error} what="the delivery figures" />
      ) : !d ? (
        <LoadingState what="the delivery figures" />
      ) : one ? (
        <One key={one.application.id} a={one} project={project} from={from} weeks={weeks} />
      ) : d.applications.length === 0 ? (
        <EmptyState title="No apps yet" />
      ) : (
        <SideBySide apps={d.applications} project={project} from={from} weeks={weeks} />
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

/** Says from when deploys count, when earlier ones were only found in the history. */
function countedFrom(a: AppInsight): string {
  const live = a.records.filter((r) => r.source !== "audit").map((r) => Date.parse(r.requestedAt));
  return live.length > 0 && live.length < a.records.length ? `, counted from ${shortDay(Math.min(...live))}` : "";
}

function PickEnvironment({ project, error }: { project: string; error: ApiError }) {
  const envs = usePoll((s) => apiList<Environment>(`/v1/environments?ownerId=${enc(project)}`, s), 60_000, `frame-envs-${project}`);
  if (!envs.data) return envs.error ? <RequestError error={error} what="the delivery figures" /> : <LoadingState what="environments" />;
  if (envs.data.length === 0)
    return (
      <EmptyState title="No environments yet" action={<Link to={projectPath(project, "settings")}>Add an environment</Link>}>
        Delivery is measured where an app runs.
      </EmptyState>
    );
  return (
    <EmptyState
      title="Which environment?"
      action={
        <div className="actions">
          {envs.data.map((e) => (
            <button key={e.metadata.id} type="button" className="button" onClick={() => showHere({ env: e.metadata.id })}>
              {e.metadata.name}
            </button>
          ))}
        </div>
      }
    >
      Delivery is measured in one at a time, usually production.
    </EmptyState>
  );
}

function One({ a, project, from, weeks }: { a: AppInsight; project: string; from: number; weeks: number }) {
  const { query } = useLocation();
  const four = figures(a);
  const chosen = four.find((f) => f.show === query.get("show")) ?? four[0]!;
  if (a.records.length === 0) return <EmptyState title="No deploys in this time">The figures show up after the first one.</EmptyState>;
  const chart = chartWords[chosen.show];
  // Every deploy found in the history only: none has the times to count.
  const none = a.records.every((r) => r.source === "audit");
  return (
    <>
      {none ? (
        <EmptyState title="Nothing to count yet">These deploys were made before Serendip kept their times. The next one counts.</EmptyState>
      ) : (
        <>
          <div className="measures" role="group" aria-label="Figure shown">
            {four.map((f) => (
              <button key={f.show} type="button" className="measure" aria-pressed={f === chosen} onClick={() => showHere({ show: f.show === "days" ? "" : f.show })}>
                <span className="measure-label">{f.label}</span>
                <span className="measure-value">{f.value}</span>
                <span className="measure-label">{f.note}</span>
              </button>
            ))}
          </div>
          <section className="section" aria-label={chart.title}>
            <h2 className="section-title">{chart.title}</h2>
            <EventChart key={chosen.show} title={chart.title} events={eventsOf(a, chosen.show, from, weeks)} from={from} to={from + weeks * WEEK_MS} unit={chart.unit} empty={chart.empty} />
          </section>
        </>
      )}
      <div>
        <Deploys key={chosen.show} a={a} project={project} ids={behind(a)[chosen.show]} open={none} />
        <Expand title="More figures">
          <More a={a} project={project} />
        </Expand>
        <Expand title="How this is worked out">
          <Limitations items={a.limitations} />
        </Expand>
      </div>
    </>
  );
}

const kindWords: Record<string, string> = { initial: "First deploy", newRelease: "New version", promotion: "Promotion", rollback: "Rollback", redeploy: "Same version again" };

/** How a deploy went. */
export function outcomeWords(r: DeliveryRecord): [StatusKind, string] {
  if (r.outcome === "ready" || r.outcome === "lateReady") {
    if (r.rolledBackBy) return ["error", "Rolled back"];
    if (r.outcome === "lateReady") return ["warn", "Worked, but late"];
    return r.failed ? ["warn", "Failed, then recovered"] : ["ok", "Worked"];
  }
  if (r.outcome === "failed") return ["error", "Failed"];
  if (r.outcome === "timedOut") return ["error", "Not ready in time"];
  if (r.outcome === "superseded") return ["unknown", "Replaced before it was ready"];
  if (r.outcome === "progressing") return ["progress", "In progress"];
  return ["unknown", "Not recorded"];
}

const SHOWN = 50;
const when = (t: string) => t.slice(0, 16).replace("T", " ");

/** The deploys a figure counts, newest first, or all of them. */
function Deploys({ a, project, ids, open }: { a: AppInsight; project: string; ids: string[]; open: boolean }) {
  const [all, setAll] = useState(false);
  const [long, setLong] = useState(false);
  const counted = new Set(ids);
  const part = !all && counted.size > 0 && counted.size < a.records.length;
  const rows = a.records.filter((r) => !part || counted.has(r.id)).sort((x, y) => Date.parse(y.requestedAt) - Date.parse(x.requestedAt));
  const shown = long ? rows : rows.slice(0, SHOWN);
  return (
    <Expand title="The deploys behind this" open={open}>
      <div className="table-wrap" ref={scrollable}>
        <table className="table">
          <thead>
            <tr>
              <th scope="col">App</th>
              <th scope="col">Deploy</th>
              <th scope="col">Result</th>
              <th scope="col">Asked for (UTC)</th>
              <th scope="col">Commit to running</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((r) => {
              const [kind, words] = outcomeWords(r);
              const at = (section: string) => componentPath(project, a.application.id, r.component.id, section);
              return (
                <tr key={r.id}>
                  <td>{r.component.name === "deleted" ? "Deleted app" : <Link to={at("deployments")}>{r.component.name}</Link>}</td>
                  <td>
                    {kindWords[r.kind ?? ""] ?? "Deploy"}
                    {r.build && (
                      <span className="cell-detail">
                        <Link to={at("builds")}>Its build</Link>
                      </span>
                    )}
                  </td>
                  <td>
                    <StatusText kind={kind}>{words}</StatusText>
                    {!r.counted && <span className="cell-detail">Not counted{r.source === "audit" ? ": its times weren't kept" : ""}</span>}
                  </td>
                  <td className="chart-num">{when(r.requestedAt)}</td>
                  <td className="chart-num">{r.committedAt && r.readyAt ? duration(Math.round((Date.parse(r.readyAt) - Date.parse(r.committedAt)) / 1000)) : <span className="field-hint">No commit time</span>}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {(part || shown.length < rows.length) && (
        <button type="button" className="link-button" onClick={() => (shown.length < rows.length ? setLong(true) : setAll(true))}>
          {shown.length < rows.length ? `Show all ${rows.length}` : `Show all ${plural(a.records.length, "deploy")}`}
        </button>
      )}
    </Expand>
  );
}

/** What's measured beside the four, each with what it counts. */
function More({ a, project }: { a: AppInsight; project: string }) {
  const f = a.deploymentFrequency;
  const rf = a.rolloutFailureRate;
  const ir = a.incidentResolution;
  const records = new Map(a.records.map((r) => [r.id, r]));
  const incidents = new Map(a.incidents.map((x) => [x.id, x]));
  const links = (ids: string[]) =>
    [...new Set(ids)].flatMap((id) => incidents.get(id) ?? []).map((x, i) => (
      <span key={x.id}>
        {i > 0 && ", "}
        <Link to={`/incidents/${enc(x.id)}`}>INC-{x.number}</Link>
      </span>
    ));
  const during = Object.values(a.context.deploys).flat();
  const rows: Array<[string, ReactNode]> = [
    ["Deploys of each app", f.perComponent.map((c) => `${c.component.name} ${c.deploys}`).join(", ") || "None"],
    ...(a.leadTime.p90Seconds !== undefined ? [["Commit to running", `9 in 10 within ${duration(a.leadTime.p90Seconds)}`] as [string, ReactNode]] : []),
    ["Between deploy days", f.medianBetweenSeconds !== undefined ? `${duration(f.medianBetweenSeconds)}, typically` : "Needs two days with a deploy"],
    [
      "Didn't start at first",
      <div key="r">
        {rf.settled > 0 ? `${rf.failed} of ${rf.settled}` : "None yet"}
        {rf.failures.map((x) => {
          const r = records.get(x.record);
          return (
            <span key={x.record} className="cell-detail">
              {r && r.component.name !== "deleted" ? <Link to={componentPath(project, a.application.id, r.component.id, "deployments")}>{r.component.name}</Link> : "Deleted app"}, {when(x.failureAt)}
              {x.selfRecovered && `, ready by itself in ${duration(x.toReadySeconds ?? 0)}`}
            </span>
          );
        })}
      </div>,
    ],
    [
      "Incidents resolved in",
      <span key="i">
        {ir.medianSeconds !== undefined ? `${duration(ir.medianSeconds)}, typically` : "None resolved"}
        {ir.open.length > 0 && `, ${ir.open.length} open`}
        {ir.resolved.length + ir.open.length > 0 && <span className="cell-detail">{links([...ir.resolved, ...ir.open])}</span>}
      </span>,
    ],
    [
      "Incidents while a version ran",
      <span key="x">
        {during.length > 0 ? links(during) : "None"}
        <span className="cell-detail">Shown for context. They never count as a failed deploy.</span>
      </span>,
    ],
  ];
  return <KeyValueList items={rows} />;
}

function Limitations({ items }: { items: Array<{ code: string; text: string }> }) {
  return (
    <ul className="plain-list">
      {items.map((l) => (
        <li key={l.code + l.text} className="field-hint">
          {capital(l.text)}.
        </li>
      ))}
    </ul>
  );
}

/**
 * A Project's limitations: those every Application shares once, and each
 * other one under its Application's name, so no caveat is hidden behind
 * another Application's.
 */
export function projectLimitations(apps: AppInsight[]): Array<{ code: string; text: string }> {
  const shared = (text: string) => apps.every((a) => a.limitations.some((l) => l.text === text));
  const out = (apps[0]?.limitations ?? []).filter((l) => shared(l.text));
  for (const a of apps) {
    for (const l of a.limitations) {
      if (!shared(l.text)) out.push({ code: `${a.application.id}-${l.code}`, text: `${a.application.name}: ${l.text}` });
    }
  }
  return out;
}

/** A Project's Applications, the most deployed first, never summed. */
function SideBySide({ apps, project, from, weeks }: { apps: AppInsight[]; project: string; from: number; weeks: number }) {
  const { query } = useLocation();
  const sorted = [...apps].sort((x, y) => y.deploymentFrequency.deploymentDays - x.deploymentFrequency.deploymentDays || x.application.name.localeCompare(y.application.name));
  const keep = query.get("weeks") ? `?weeks=${query.get("weeks")}` : "";
  return (
    <>
      <div className="table-wrap" ref={scrollable}>
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Group</th>
              {figures(apps[0]!).map((f) => (
                <th key={f.show} scope="col">
                  {f.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {sorted.map((a) => (
              <tr key={a.application.id}>
                <td>
                  <Link to={applicationPath(project, a.application.id, "delivery") + keep}>{a.application.name}</Link>
                </td>
                {figures(a).map((f) => (
                  <td key={f.show} className="chart-num">
                    {f.value}
                    {f.show === "days" && <Spark values={eventsOf(a, "days", from, weeks).map((e) => e.value)} max={7} />}
                    {f.note && <span className="cell-detail">{f.note}</span>}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="field-hint">Each group of apps is measured on its own, so there's no total.</p>
      <Expand title="How this is worked out">
        <Limitations items={projectLimitations(apps)} />
      </Expand>
    </>
  );
}
