import type { ReactNode } from "react";
import { apiDocument, apiList } from "../../api/client";
import type { Budget, CostAnswer, CostDay, CostGroup, CostLabel, CostMoney, CostUsage } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { dayWords, PartBars, SpendChart, type Part } from "../../components/charts/CostCharts";
import { KeyValueList } from "../../components/Data";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { Expand, Segmented } from "../../components/Small";
import { EmptyState, LoadingState, Notice } from "../../components/States";
import { StatusText, type StatusKind } from "../../components/Status";
import { useNow, usePoll } from "../../hooks/usePoll";
import { money } from "../../lib/money";
import { withQuery } from "../../lib/oldAddresses";
import { Link, navigate, useLocation } from "../../lib/router";
import { UpdatedLine } from "../common";

// What a month cost, wherever it's asked: the platform, a Project, one of its
// environments, an Application or an app (spec 035 T013, journey J9). The
// answer first, then a chart of it, then what it's made of; choosing a part
// shows only that. Every amount is the API's: this only adds days up.

const enc = encodeURIComponent;
const DAY_MS = 86_400_000;

type By = "part" | "environment" | "kind";
const byWords: Record<By, string> = { part: "By app", environment: "By environment", kind: "By kind" };

export interface CostPlace {
  project?: string;
  /** One environment, in place of the whole Project. */
  environment?: string | undefined;
  application?: string;
  component?: string;
}

/** The scope a place is read at, and how it can be split. */
function view(p: CostPlace): { scope: string; by: By[] } {
  if (p.component) return { scope: `Application/${p.application}`, by: ["environment", "kind"] };
  if (p.application) return { scope: `Application/${p.application}`, by: ["part", "environment", "kind"] };
  if (p.environment) return { scope: `Environment/${p.environment}`, by: ["part", "kind"] };
  if (p.project) return { scope: `Project/${p.project}`, by: ["part", "environment", "kind"] };
  return { scope: "/", by: ["part", "kind"] };
}

/** Changes what the page shows, in its address, so a link or a reload shows the same. "" clears. */
function show(changes: Record<string, string>) {
  const q = new URLSearchParams(window.location.search);
  // An empty env means all of them: without it, the switch's choice is kept.
  for (const [k, v] of Object.entries(changes)) {
    if (v || k === "env") q.set(k, v);
    else q.delete(k);
  }
  navigate(withQuery(window.location.pathname, q), { replace: true });
}

const hours = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1));
const coreHours = (u: CostUsage | undefined) => (u?.reconciled ?? u?.requested)?.cpuCoreHours ?? 0;

const lineWords: Array<[string, string]> = [
  ["platform", "Serendip and its platform"],
  ["idle", "Unused capacity"],
  ["unattributed", "Not attributed"],
  ["unobservedHours", "Hours not measured"],
  ["noRunningNode", "Machines no longer running"],
  ["shared", "Shared costs"],
];

export const categoryWords: Record<string, string> = {
  computeHardware: "Compute hardware",
  networkEquipment: "Network equipment",
  powerEquipment: "Power equipment",
  internet: "Internet",
  electricity: "Electricity",
  maintenance: "Maintenance",
  other: "Other",
};

interface Split extends Part {
  days: CostDay[];
}

/** What the total is made of, the largest first. of is the one environment looked at, on an app's page. */
function split(a: CostAnswer, by: By, of: CostGroup | undefined): Split[] {
  const priced = !!a.cost;
  const out: Split[] = [];
  if (by === "kind" && a.scope === "/") {
    for (const c of a.categories ?? []) out.push({ id: c.category, name: categoryWords[c.category] ?? c.category, value: c.amount, days: c.days ?? [] });
    out.push({ id: "electricityEstimated", name: "Electricity, estimated", value: a.electricityEstimated ?? 0, days: a.electricityEstimatedDays ?? [] });
  } else if (by === "kind") {
    const cost = of ? of.cost : a.cost;
    const days = (of ? of.days : a.days) ?? [];
    for (const k of ["cpu", "memory"] as const) out.push({ id: k, name: k === "cpu" ? "CPU" : "Memory", value: cost?.[k] ?? 0, days: days.map((d) => ({ ...d, amount: d[k] ?? 0 })) });
  } else {
    const names = a.groups.map((g) => g.name);
    for (const g of a.groups) {
      const twice = names.indexOf(g.name) !== names.lastIndexOf(g.name);
      out.push({
        id: g.id || "none",
        name: g.name === "(hidden)" ? "One you can't open" : g.name || "Not attributed",
        note: [twice && g.application && `in ${g.application.name}`, g.deleted && "deleted"].filter(Boolean).join(", ") || undefined,
        value: priced ? (g.cost?.amount ?? 0) : coreHours(g.usage),
        days: g.days ?? [],
      });
    }
    for (const [id, name] of lineWords) {
      const l = a.lines?.[id];
      out.push({ id, name, value: priced ? (l?.cost?.amount ?? 0) : coreHours(l?.usage), days: l?.days ?? [] });
    }
  }
  return out.filter((p) => p.value > 0).sort((x, y) => y.value - x.value);
}

/** Every day of the month so far, the ones without a figure included. */
function everyDay(a: CostAnswer, days: CostDay[], priced: boolean) {
  const from = Date.parse(a.from);
  const n = Math.max(0, Math.ceil((Date.parse(a.to) - from) / DAY_MS));
  // A day on which something was recorded, but nothing of this part, is a
  // real 0; one with nothing at all wasn't measured.
  const known = new Set(a.days.filter((d) => d.usage.cpuCoreHours > 0 || d.usage.memoryGiBHours > 0 || (d.amount ?? 0) > 0).map((d) => d.day));
  const of = new Map(days.map((d) => [d.day, priced ? d.amount : d.usage.cpuCoreHours]));
  return Array.from({ length: n }, (_, i) => {
    const day = new Date(from + i * DAY_MS).toISOString().slice(0, 10);
    return { day, value: known.has(day) ? (of.get(day) ?? 0) : undefined };
  });
}

function monthOf(from: string) {
  const d = new Date(from);
  return { name: d.toLocaleDateString(undefined, { month: "long", timeZone: "UTC" }), days: new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 0)).getUTCDate() };
}

/** The whole month before the current one, as from and to. */
function lastMonth(now: Date): string {
  const day = (t: number) => new Date(t).toISOString().slice(0, 10);
  const first = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1);
  return `&from=${day(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - 1, 1))}&to=${day(first - DAY_MS)}`;
}

/** How spend and what's expected stand against the budget. */
export function verdict(spend: number, expected: number | undefined, budget: number, format: (v: number) => string): [StatusKind, string] {
  if (spend > budget) return ["error", `Over budget by ${format(spend - budget)}`];
  if (expected === undefined) return ["ok", "Under budget so far"];
  if (expected > budget) return ["warn", `Will pass the budget by ${format(expected - budget)}`];
  return ["ok", "Within budget"];
}

/**
 * CostReport is the cost page. title is its heading, actions what can be
 * done from it; budgets says whose budgets it's held against (undefined:
 * none, as a budget is a Project's or the platform's).
 */
export function CostReport({ place = {}, budgets, actions, noPrices }: { place?: CostPlace; budgets?: "platform" | "project"; actions?: (budget: Budget | undefined) => ReactNode; /** What to do when no prices were entered. */ noPrices?: ReactNode }) {
  const now = useNow(60_000);
  const { query } = useLocation();
  const v = view(place);
  const past = query.get("month") === "last";
  const wanted = query.get("by") as By;
  const by = v.by.includes(wanted) ? wanted : v.by[0]!;
  const groupBy = by === "environment" || place.component ? "environment" : v.scope === "/" ? "project" : "component";
  const path = `/v1/costs?scope=${enc(v.scope)}&groupBy=${groupBy}${place.component ? `&component=${enc(place.component)}` : ""}&partDays=true${past ? lastMonth(now) : "&forecast=true"}`;
  const poll = usePoll((s) => apiDocument<CostAnswer>(path, "coverage", s), 300_000, `cost-${path}`);
  const wide = budgets && !place.environment;
  const budgetPath = budgets === "project" ? `/v1/budgets?ownerId=${enc(place.project!)}` : "/v1/budgets";
  const owned = usePoll<Budget[]>((s) => (wide ? apiList<Budget>(budgetPath, s) : Promise.resolve([])), 60_000, `cost-budgets-${wide ? budgetPath : ""}`);
  // The tightest one: it's the first to be passed.
  const own = (owned.data ?? []).filter((b) => budgets === "project" || !b.metadata.ownerRefs?.length).sort((x, y) => x.spec.amount - y.spec.amount);
  const budget = own[0];

  const header = (meta?: ReactNode) => (
    <PageHeader
      title="Costs"
      meta={meta}
      actions={
        <>
          <Segmented label="Month" value={past ? "last" : "this"} options={[{ value: "this", label: "This month" }, { value: "last", label: "Last month" }]} onChange={(m) => show({ month: m === "last" ? "last" : "" })} />
          {actions?.(budget)}
        </>
      }
    />
  );
  const a = poll.data;
  if (!a)
    return (
      <>
        {header()}
        {poll.error ? <RequestError error={poll.error} what="the cost" /> : <LoadingState what="the cost" />}
      </>
    );

  const month = monthOf(a.from);
  const api = <ApiEquivalent request={{ method: "GET", path }} />;
  if (a.groups.length === 0 && !a.lines) {
    return (
      <>
        {header()}
        <EmptyState title={past ? `Nothing was measured in ${month.name}` : "Nothing measured yet"}>{past ? "" : a.from === a.to ? `${month.name} has just begun: costs show up after its first hour.` : "Costs show up about an hour after an app starts."}</EmptyState>
        {api}
      </>
    );
  }

  const priced = !!a.cost;
  const format = (n: number) => (priced ? money(n, a.currency) : `${hours(n)} core-h`);
  // On an app's page the switch's environment is the part looked at.
  const env = place.component ? place.environment : undefined;
  const of = env ? a.groups.find((g) => g.id === env) : undefined;
  if (env && !of) {
    return (
      <>
        {header()}
        <EmptyState
          title={`Nothing measured here ${past ? `in ${month.name}` : "this month"}`}
          action={
            <button type="button" className="button" onClick={() => show({ env: "" })}>
              Show all environments
            </button>
          }
        >
          It ran in other environments.
        </EmptyState>
        {api}
      </>
    );
  }
  const parts = split(a, by, of);
  const only = place.component && by === "environment" ? env : (query.get("only") ?? undefined);
  const part = parts.find((p) => p.id === only);
  const whole = !part && !of;
  const days = everyDay(a, part?.days ?? of?.days ?? a.days, priced);
  const total = part?.value ?? (priced ? (of ? of.cost?.amount : a.cost?.amount) : coreHours((of ?? a).usage)) ?? 0;
  const expected = whole ? a.forecast?.total : undefined;
  // The server's own setting for "complete" decides when it says so; 95% is its default.
  const partial = priced && (a.cost!.partial || (a.forecast?.quality === "complete" ? false : a.coverage.pricedShare < 0.95));
  const against = whole && priced && !past ? budget?.spec.amount : undefined;
  const says = against !== undefined ? verdict(total, expected, against, format) : undefined;
  const choose = (id: string | undefined) => (place.component && by === "environment" ? show({ env: id ?? "" }) : show({ only: id ?? "" }));
  const mode = query.get("view") === "day" ? "day" : "total";
  const splits = v.by.filter((b) => b !== "kind" || priced);
  const [figure, unit] = priced ? [money(total), a.currency] : [hours(total), "core-hours"];
  const gaps = a.coverage.observedHours < a.coverage.hours * 0.95 ? `. Measured for ${hours(a.coverage.observedHours)} of ${hours(a.coverage.hours)} hours` : "";

  return (
    <>
      {header(`${month.name}${past ? "" : " so far"}${part ? `, only ${part.name}` : ""}${gaps}`)}
      {!priced && (
        <Notice>
          No prices for this period, so this shows CPU use, not money. {noPrices ?? "The platform's owner enters them."}
        </Notice>
      )}
      <div className="figure-row">
        <p className="figure">
          {partial && <span className="figure-unit">At least </span>}
          {figure}
          {unit && <span className="figure-unit"> {unit}</span>}
        </p>
        {whole && priced && !past && (
          <dl className="facts">
            {a.forecast && (
              <div>
                <dt>Expected by {dayWords(a.forecast.until)}</dt>
                <dd>{expected === undefined ? "Too early to say" : format(expected)}</dd>
              </div>
            )}
            {against !== undefined && (
              <div>
                <dt>{own.length > 1 ? `Lowest of ${own.length} budgets` : "Budget"}</dt>
                <dd>{format(against)}</dd>
              </div>
            )}
          </dl>
        )}
        {says && <StatusText kind={says[0]}>{says[1]}</StatusText>}
      </div>

      <section className="section" aria-labelledby="cost-over-time">
        <div className="section-row">
          <h2 id="cost-over-time" className="section-title">
            {mode === "day" ? (priced ? "Spend per day" : "CPU per day") : priced ? "Spend building up" : "CPU building up"}
          </h2>
          <Segmented label="Show" value={mode} options={[{ value: "total", label: "Running total" }, { value: "day", label: "Per day" }]} onChange={(m) => show({ view: m === "day" ? "day" : "" })} />
        </div>
        <SpendChart title={`${mode === "day" ? "Per day" : "Running total"}${part ? `, ${part.name}` : ""}, ${priced ? (a.currency ?? "no currency set") : "core-hours"}`} days={days} view={mode} monthDays={month.days} budget={against} expected={expected} format={format} />
      </section>

      <section className="section" aria-labelledby="cost-parts">
        <div className="section-row">
          <h2 id="cost-parts" className="section-title">
            Where it goes
          </h2>
          {splits.length > 1 && <Segmented label="Split" value={by} options={splits.map((b) => ({ value: b, label: b === "part" && v.scope === "/" ? "By project" : byWords[b] }))} onChange={(b) => show({ by: b === v.by[0] ? "" : b, only: "" })} />}
        </div>
        <PartBars label="Where it goes" parts={parts} chosen={part?.id} onChoose={choose} format={format} />
        {part ? (
          <button type="button" className="link-button" onClick={() => choose(undefined)}>
            Show everything
          </button>
        ) : (
          parts.length > 1 && <p className="field-hint">Choose one to see only that.</p>
        )}
      </section>

      <div>
        <Expand title="What was asked for and used">
          <Groups a={a} />
        </Expand>
        <Expand title="How this is worked out">
          <Method a={a} />
          <p className="field-hint">
            <UpdatedLine at={poll.updatedAt} now={now} />
          </p>
        </Expand>
        {api}
      </div>
    </>
  );
}

const labelWords: Record<CostLabel, string> = { measured: "measured", entered: "from entered prices", estimated: "partly estimated", unavailable: "unavailable" };

/** An amount, where it comes from, and whether part of it has no price. */
export function Amount({ m, currency }: { m: CostMoney | undefined; currency?: string | undefined }) {
  if (!m) return <span className="field-hint">No price</span>;
  return (
    <span className="chart-num">
      {money(m.amount, currency)}
      {(m.label !== "entered" || m.partial) && <span className="field-hint"> ({[m.label !== "entered" && labelWords[m.label], m.partial && "part of it has no price"].filter(Boolean).join(", ")})</span>}
    </span>
  );
}

const amounts = (u: { cpuCoreHours: number; memoryGiBHours: number }) => `${hours(u.cpuCoreHours)} core-h, ${hours(u.memoryGiBHours)} GiB-h`;
const headings: Record<string, string> = { deployment: "Deployment", component: "App", application: "Application", environment: "Environment", project: "Project" };

/** The numbers behind the bars: what each asked for, used and cost. */
function Groups({ a }: { a: CostAnswer }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">{headings[a.groupBy] ?? a.groupBy}</th>
            <th scope="col">Asked for</th>
            <th scope="col">Used</th>
            <th scope="col">Cost</th>
          </tr>
        </thead>
        <tbody>
          {a.groups.map((g) => (
            <tr key={g.id || g.name}>
              <td>
                {g.name || "Not attributed"}
                {g.deleted && <span className="cell-detail">Deleted</span>}
              </td>
              <td className="chart-num">
                {amounts(g.usage.requested)}
                {g.usage.overcommitted && <span className="cell-detail">Its machine was asked for more than it has</span>}
              </td>
              <td className="chart-num">
                {g.usage.used ? amounts(g.usage.used) : <span className="field-hint">Not measured</span>}
                {g.usage.useAboveRequest?.length ? <span className="cell-detail">More {g.usage.useAboveRequest.join(" and ")} than it asked for</span> : null}
              </td>
              <td>
                <Amount m={g.cost} currency={a.currency} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Method({ a }: { a: CostAnswer }) {
  const cov = a.coverage;
  const f = a.forecast;
  const rows: Array<[string, ReactNode]> = [
    ["Period (UTC)", `${a.from.slice(0, 10)} to ${a.to.replace("T", " ").slice(0, 16)}`],
    ["Hours measured", `${hours(cov.observedHours)} of ${hours(cov.hours)}, ${hours(cov.pricedHours)} with a price`],
  ];
  if (a.cost) rows.push(["The total", labelWords[a.cost.label]]);
  if (a.moneyNote) rows.push(["Money", a.moneyNote]);
  if (a.rates && a.cost) rows.push(["Priced at", `${money(a.rates.cpuCoreHour, a.currency)} a core-hour, ${money(a.rates.memoryGiBHour, a.currency)} a GiB-hour`]);
  if (f?.total !== undefined) rows.push(["Expected", `${money(f.observed ?? 0, a.currency)} measured + ${money(f.estimatedGaps ?? 0, a.currency)} for hours not measured + ${money(f.projected ?? 0, a.currency)} for the rest of the month, at the last 28 days' average`]);
  rows.push(["Shared out", `${a.policy.cpuWeightPercent}% by CPU, ${a.policy.memoryWeightPercent}% by memory. ${a.policy.note}`], ["Storage", a.storageNote]);
  return <KeyValueList items={rows} />;
}

/** A link styled as the page's button, for its one step away. */
export function Step({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link className="button" to={to}>
      {children}
    </Link>
  );
}
