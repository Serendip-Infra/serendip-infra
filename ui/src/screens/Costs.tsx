import { useState, type FormEvent } from "react";
import { apiFetch, apiList } from "../api/client";
import type { Budget, BudgetSpec, BudgetThreshold, CostAnswer, CostGroup, CostLabel, CostMoney, CostNodesAnswer, CostUsage, Expense, ExpenseSpec, ExpenseType, InsightsSettings, InsightsSettingsSpec, NotificationChannel } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { BudgetMeter, DailyBars } from "../components/CostCharts";
import { KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { Tabs } from "../components/Tabs";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { navigate } from "../lib/router";
import { action } from "../lib/permissions";
import { Failure, UpdatedLine, useWrite } from "./common";

// Spec 030 T023: the cost screens. Every figure carries its label
// (entered, estimated, measured, unavailable), and every section its API
// equivalent. The console computes nothing the API doesn't answer.

const enc = encodeURIComponent;

/** An amount with its currency: two decimals, or three significant digits below a cent. */
export function money(v: number, currency?: string): string {
  const n = v !== 0 && Math.abs(v) < 0.01 ? v.toPrecision(3) : v.toFixed(2);
  return currency ? `${n} ${currency}` : n;
}

const hours = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1));

const labelWords: Record<CostLabel, string> = { measured: "measured", entered: "entered", estimated: "estimated", unavailable: "unavailable" };

/** An amount and where it comes from, and whether part of it is unpriced. */
export function Amount({ m, currency }: { m: CostMoney | undefined; currency?: string | undefined }) {
  if (!m) return <span className="field-hint">no cost (units only)</span>;
  return (
    <span className="chart-num">
      {money(m.amount, currency)} <span className="field-hint">({labelWords[m.label]}{m.partial ? ", partly priced" : ""})</span>
    </span>
  );
}

const units = (u: CostUsage) => `${hours(u.requested.cpuCoreHours)} core-h, ${hours(u.requested.memoryGiBHours)} GiB-h`;

/** The figures every scope shows: the total, its coverage and the notes. */
function Summary({ a }: { a: CostAnswer }) {
  const cov = a.coverage;
  return (
    <>
      {a.moneyNote && <Notice>{a.moneyNote}</Notice>}
      <KeyValueList
        items={[
          ["Period (UTC)", `${a.from.slice(0, 10)} to ${a.to.replace("T", " ").slice(0, 16)}`],
          ["Cost", <Amount key="c" m={a.cost} currency={a.currency} />],
          ["Requested", units(a.usage)],
          [
            "Hours observed",
            `${hours(cov.observedHours)} of ${hours(cov.hours)} observed, ${hours(cov.pricedHours)} priced (${(cov.pricedShare * 100).toFixed(0)}%)`,
          ],
          ...(a.rates && a.cost ? ([["Priced at", `${money(a.rates.cpuCoreHour, a.currency)} a core-hour, ${money(a.rates.memoryGiBHour, a.currency)} a GiB-hour`]] as Array<[string, string]>) : []),
          ["Policy", `${a.policy.cpuWeightPercent}% CPU, ${a.policy.memoryWeightPercent}% memory. ${a.policy.note}`],
          ["Storage", a.storageNote],
        ]}
      />
    </>
  );
}

/** Daily bars: money when the answer is priced, otherwise core-hours. */
function Days({ id, a }: { id: string; a: CostAnswer }) {
  const priced = !!a.cost;
  return (
    <DailyBars
      id={id}
      title={priced ? `Cost per day, ${a.currency ?? "no currency set"}` : "CPU requested per day, core-hours"}
      days={a.days.map((d) => ({ day: d.day, value: priced ? d.amount : d.usage.cpuCoreHours }))}
      format={priced ? (v) => money(v, a.currency) : (v) => `${hours(v)} core-h`}
    />
  );
}

const kindWords: Record<string, string> = { deployment: "Deployment", component: "Component", application: "Application", environment: "Environment", project: "Project", node: "Node" };

function Groups({ a }: { a: CostAnswer }) {
  if (a.groups.length === 0) return <EmptyState title="Nothing ran here in this period">Cost follows what Deployments request, sampled every 5 minutes.</EmptyState>;
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">{kindWords[a.groupBy] ?? a.groupBy}</th>
            <th scope="col">Requested</th>
            <th scope="col">Used (measured)</th>
            <th scope="col">Cost</th>
          </tr>
        </thead>
        <tbody>
          {a.groups.map((g: CostGroup) => (
            <tr key={g.id || g.name}>
              <td>
                {g.name || "not attributed"}
                {g.deleted && <span className="field-hint"> (deleted, kept by ID)</span>}
              </td>
              <td className="chart-num">
                {units(g.usage)}
                {g.usage.overcommitted && <span className="field-hint"> (node overcommitted: priced by reconciled shares)</span>}
              </td>
              <td className="chart-num">
                {g.usage.used ? `${hours(g.usage.used.cpuCoreHours)} core-h, ${hours(g.usage.used.memoryGiBHours)} GiB-h` : <span className="field-hint">not measured</span>}
                {g.usage.useAboveRequest?.length ? <span className="field-hint"> (use above request: {g.usage.useAboveRequest.join(", ")})</span> : null}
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

/** One scope's cost: the summary, daily bars and the breakdown. Used at /, on a Project, and as a card. */
export function CostView({ scope, groupBy, id, title = "Cost this month" }: { scope: string; groupBy?: string; id: string; title?: string }) {
  const now = useNow();
  const path = `/v1/costs?scope=${enc(scope)}${groupBy ? `&groupBy=${groupBy}` : ""}`;
  const a = usePoll((s) => apiFetch<CostAnswer>("GET", path, undefined, s), 60_000, `cost-${path}`);
  return (
    <section className="section" aria-labelledby={`${id}-h`}>
      <h2 id={`${id}-h`} className="section-title">
        {title}
      </h2>
      {a.error ? (
        <RequestError error={a.error} what="the cost" />
      ) : !a.data ? (
        <LoadingState what="the cost" />
      ) : (
        <>
          <Summary a={a.data} />
          <Days id={`${id}-days`} a={a.data} />
          <Groups a={a.data} />
          <p className="page-meta">
            <UpdatedLine at={a.updatedAt} now={now} />
          </p>
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}

const lineWords: Array<[string, string]> = [
  ["platform", "Platform (system pods, non-allocatable)"],
  ["idle", "Idle capacity"],
  ["unattributed", "Not attributed"],
  ["unobservedHours", "Unobserved hours"],
  ["noRunningNode", "Hardware with no running node"],
  ["shared", "Shared infrastructure"],
];

function PlatformOverview() {
  const now = useNow();
  const path = "/v1/costs?scope=%2F";
  const a = usePoll((s) => apiFetch<CostAnswer>("GET", path, undefined, s), 60_000, "cost-root");
  if (a.error) return <RequestError error={a.error} what="the cost" />;
  if (!a.data) return <LoadingState what="the cost" />;
  const d = a.data;
  return (
    <>
      <section className="section" aria-labelledby="cost-total">
        <h2 id="cost-total" className="section-title">
          Total platform operating cost this month
        </h2>
        <Summary a={d} />
        <Days id="cost-root-days" a={d} />
        <p className="page-meta">
          <UpdatedLine at={a.updatedAt} now={now} />
        </p>
      </section>
      <section className="section" aria-labelledby="cost-lines">
        <h2 id="cost-lines" className="section-title">
          Where it goes
        </h2>
        <p className="field-hint">The Projects and these lines add up to the total exactly. Shared costs stay here and are never spread to Projects.</p>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Line</th>
                <th scope="col">Cost</th>
              </tr>
            </thead>
            <tbody>
              {lineWords.map(([k, words]) => (
                <tr key={k}>
                  <td>{words}</td>
                  <td>
                    <Amount m={d.lines?.[k]?.cost} currency={d.currency} />
                  </td>
                </tr>
              ))}
              {d.electricityEstimated !== undefined && (
                <tr>
                  <td>Electricity, estimated from entered watts (in the lines above)</td>
                  <td className="chart-num">
                    {money(d.electricityEstimated, d.currency)} <span className="field-hint">(estimated)</span>
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        <Groups a={d} />
      </section>
      {d.categories && d.categories.length > 0 && (
        <section className="section" aria-labelledby="cost-categories">
          <h2 id="cost-categories" className="section-title">
            By expense category
          </h2>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Category</th>
                  <th scope="col">Expenses</th>
                  <th scope="col">This period</th>
                </tr>
              </thead>
              <tbody>
                {d.categories.map((c) => (
                  <tr key={c.category}>
                    <td>{categoryWords[c.category] ?? c.category}</td>
                    <td>{c.noneRecorded ? "none recorded" : c.records}</td>
                    <td className="chart-num">{c.noneRecorded ? "—" : `${money(c.amount, d.currency)} (entered)`}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

function Nodes() {
  const path = "/v1/costs/nodes";
  const a = usePoll((s) => apiFetch<CostNodesAnswer>("GET", path, undefined, s), 60_000, "cost-nodes");
  if (a.error) return <RequestError error={a.error} what="the nodes' cost" />;
  if (!a.data) return <LoadingState what="the nodes' cost" />;
  const d = a.data;
  return (
    <section className="section" aria-labelledby="cost-nodes">
      <h2 id="cost-nodes" className="section-title">
        Nodes this month
      </h2>
      {d.moneyNote && <Notice>{d.moneyNote}</Notice>}
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Node</th>
              <th scope="col">Hours sampled</th>
              <th scope="col">Capacity</th>
              <th scope="col">Hardware</th>
              <th scope="col">Electricity</th>
              <th scope="col">Total</th>
            </tr>
          </thead>
          <tbody>
            {d.nodes.map((n) => (
              <tr key={n.uid}>
                <td>
                  {n.name || n.uid}
                  <span className="field-hint"> {n.running ? "running" : n.seen ? `last seen ${n.lastSeen?.slice(0, 16).replace("T", " ") ?? ""}` : "never sampled"}</span>
                </td>
                <td className="chart-num">
                  {hours(n.coveredHours)} <span className="field-hint">({n.pricedHours ? `of ${n.pricedHours} hours with a price` : "no hours with a price"})</span>
                </td>
                <td className="chart-num">
                  {hours(n.capacity.cpuCoreHours)} core-h, {hours(n.capacity.memoryGiBHours)} GiB-h
                </td>
                <td className="chart-num">{n.cost ? `${money(n.cost.hardware, d.currency)} (entered)` : "—"}</td>
                <td className="chart-num">
                  {n.cost
                    ? Object.entries(n.cost.electricity)
                        .map(([src, v]) => `${money(v, d.currency)} (${src})`)
                        .join(", ") || "none"
                    : "—"}
                </td>
                <td className="chart-num">{n.cost ? `${money(n.cost.total, d.currency)}, ${money(n.cost.unobserved, d.currency)} unobserved` : "—"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="field-hint">{d.storageNote}</p>
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}

const categoryWords: Record<string, string> = {
  computeHardware: "Compute hardware",
  networkEquipment: "Network equipment",
  powerEquipment: "Power equipment",
  internet: "Internet",
  electricity: "Electricity",
  maintenance: "Maintenance",
  other: "Other",
};
const equipment = ["computeHardware", "networkEquipment", "powerEquipment"];
/** The categories a type allows: an asset is equipment. */
const categoriesFor = (type: string) => Object.keys(categoryWords).filter((c) => type !== "asset" || equipment.includes(c));
const typeWords: Record<ExpenseType, string> = { asset: "Asset (CAPEX, amortized)", oneOff: "One-off (OPEX)", recurring: "Recurring, monthly (OPEX)", bill: "Bill for a period (OPEX)" };

/** The expense form: the type decides which fields there are (and the class). */
export function expenseBody(f: Record<string, string>, nodes: Array<{ uid: string; name: string }>): { metadata: { name: string }; spec: ExpenseSpec } {
  const type = f.type as ExpenseType;
  const spec: ExpenseSpec = { type, category: f.category!, amount: Number(f.amount), from: f.from! };
  if (f.description) spec.description = f.description;
  if (type === "asset") {
    spec.lifetimeMonths = Number(f.lifetimeMonths);
    if (f.salvage) spec.salvage = Number(f.salvage);
  }
  if (type !== "oneOff" && f.until) spec.until = f.until;
  const node = nodes.find((n) => n.uid === f.node);
  if (node) spec.nodeLinks = [{ nodeName: node.name, nodeUID: node.uid, from: f.from! }];
  return { metadata: { name: f.name! }, spec };
}

function ExpenseForm({ nodes, onDone }: { nodes: Array<{ uid: string; name: string }>; onDone: () => void }) {
  const [f, setF] = useState<Record<string, string>>({ name: "", type: "recurring", category: "internet", amount: "", from: "", until: "", lifetimeMonths: "36", salvage: "", description: "", node: "" });
  const w = useWrite();
  const set = (k: string) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  // A type that doesn't allow the chosen category resets it, so the select
  // always shows what is sent.
  const setType = (e: { target: { value: string } }) => {
    const allowed = categoriesFor(e.target.value);
    setF({ ...f, type: e.target.value, category: allowed.includes(f.category!) ? f.category! : allowed[0]! });
  };
  const body = expenseBody(f, nodes);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void w.run("POST", "/v1/expenses", body, () => onDone());
  };
  const categories = categoriesFor(f.type!);
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="New expense">
      <TextField id="exp-name" label="Name" value={f.name} onChange={set("name")} hint="Lowercase letters, digits and dashes." />
      <SelectField id="exp-type" label="Type" value={f.type} onChange={setType} options={Object.entries(typeWords).map(([value, label]) => ({ value, label }))} hint="The type decides the class: an asset is CAPEX, the rest OPEX." />
      <SelectField id="exp-category" label="Category" value={f.category} onChange={set("category")} options={categories.map((c) => ({ value: c, label: categoryWords[c]! }))} />
      <TextField id="exp-amount" label={f.type === "asset" ? "Purchase price" : f.type === "recurring" ? "Amount a month" : "Amount"} inputMode="decimal" value={f.amount} onChange={set("amount")} />
      {f.type === "asset" && (
        <>
          <TextField id="exp-life" label="Lifetime, months" inputMode="numeric" value={f.lifetimeMonths} onChange={set("lifetimeMonths")} />
          <TextField id="exp-salvage" label="Salvage value (optional)" inputMode="decimal" value={f.salvage} onChange={set("salvage")} />
        </>
      )}
      <TextField id="exp-from" label={f.type === "asset" ? "Purchased (YYYY-MM-DD)" : f.type === "oneOff" ? "Date (YYYY-MM-DD)" : "From (YYYY-MM-DD)"} value={f.from} onChange={set("from")} />
      {f.type !== "oneOff" && <TextField id="exp-until" label={f.type === "bill" ? "Last day (YYYY-MM-DD)" : f.type === "asset" ? "Disposed (optional)" : "Until (optional)"} value={f.until} onChange={set("until")} />}
      <SelectField
        id="exp-node"
        label="Node"
        value={f.node}
        onChange={set("node")}
        options={[{ value: "", label: "None: shared infrastructure, kept at /" }, ...nodes.map((n) => ({ value: n.uid, label: n.name }))]}
        hint="Linked from the date above. Later relinks go through the API or the CLI."
      />
      <TextField id="exp-desc" label="Description (optional)" value={f.description} onChange={set("description")} />
      {w.failure && <Failure error={w.failure} what="the expense" />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={w.busy}>
          Create expense
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: "/v1/expenses", body }} />
    </form>
  );
}

function Expenses() {
  const list = usePoll((s) => apiList<Expense>("/v1/expenses", s), 30_000, "expenses");
  const nodes = usePoll((s) => apiFetch<CostNodesAnswer>("GET", "/v1/costs/nodes", undefined, s), 300_000, "cost-nodes-form");
  const canWrite = usePermissions({}).can(action("Expense", "write"));
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Expense>();
  const seen = (nodes.data?.nodes ?? []).filter((n) => n.seen).map((n) => ({ uid: n.uid, name: n.name }));
  return (
    <section className="section" aria-labelledby="cost-expenses">
      <div className="section-row">
        <h2 id="cost-expenses" className="section-title">
          Expenses
        </h2>
        <Guarded allowed={canWrite} label="Add expense" reason="Only an Owner at / enters expenses.">
          <button type="button" className="button" onClick={() => setAdding(!adding)}>
            Add expense
          </button>
        </Guarded>
      </div>
      {adding && <ExpenseForm nodes={seen} onDone={() => setAdding(false)} />}
      {list.error ? (
        <RequestError error={list.error} what="expenses" />
      ) : !list.data ? (
        <LoadingState what="expenses" />
      ) : list.data.length === 0 ? (
        <EmptyState title="No expenses yet">Without expenses, costs are units only. Enter what the hardware, power and internet cost, and Serendip prices the hours.</EmptyState>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Type</th>
                <th scope="col">Category</th>
                <th scope="col">Amount (entered)</th>
                <th scope="col">Dates</th>
                <th scope="col">Node</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((x) => (
                <tr key={x.metadata.id}>
                  <td>{x.metadata.name}</td>
                  <td>{typeWords[x.spec.type] ?? x.spec.type}</td>
                  <td>{categoryWords[x.spec.category] ?? x.spec.category}</td>
                  <td className="chart-num">
                    {money(x.spec.amount)}
                    {x.spec.type === "asset" && ` over ${x.spec.lifetimeMonths} months`}
                  </td>
                  <td>{x.spec.until ? `${x.spec.from} to ${x.spec.until}` : `from ${x.spec.from}`}</td>
                  <td>{x.spec.nodeLinks?.map((l) => `${l.nodeName} from ${l.from}${l.until ? ` until ${l.until}` : ""}`).join("; ") || "shared"}</td>
                  <td>
                    <Guarded allowed={canWrite} label="Delete" reason="Only an Owner at / deletes expenses.">
                      <button type="button" className="link-button" onClick={() => setDeleting(x)}>
                        Delete
                      </button>
                    </Guarded>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {deleting && (
        <DeleteConfirm
          target={{ kind: "Expense", id: deleting.metadata.id, name: deleting.metadata.name }}
          cascade={false}
          onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : setDeleting(undefined))}
          onCancel={() => setDeleting(undefined)}
        />
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/expenses" }} />
    </section>
  );
}

function Settings() {
  const path = "/v1/insights/settings";
  const s = usePoll((sig) => apiFetch<InsightsSettings>("GET", path, undefined, sig), 60_000, "insights-settings");
  if (s.error) return <RequestError error={s.error} what="the settings" />;
  if (!s.data) return <LoadingState what="the settings" />;
  return <SettingsForm key={s.data.metadata.resourceVersion ?? 0} spec={s.data.spec} />;
}

function SettingsForm({ spec }: { spec: InsightsSettingsSpec }) {
  const canWrite = usePermissions({}).can("serendip/insightssettings/write");
  const [f, setF] = useState({
    currency: spec.currency ?? "",
    kWhPrice: spec.kWhPrice ? String(spec.kWhPrice) : "",
    cpuWeightPercent: String(spec.cpuWeightPercent ?? 50),
    completeCoveragePercent: String(spec.completeCoveragePercent ?? 95),
    minForecastHours: String(spec.minForecastHours ?? 24),
    deployReadyMinutes: String(spec.deployReadyMinutes ?? 10),
  });
  const [saved, setSaved] = useState(false);
  const w = useWrite();
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const body = {
    spec: {
      ...(f.currency ? { currency: f.currency } : {}),
      ...(f.kWhPrice ? { kWhPrice: Number(f.kWhPrice) } : {}),
      ...(spec.nodeWatts ? { nodeWatts: spec.nodeWatts } : {}),
      cpuWeightPercent: Number(f.cpuWeightPercent),
      completeCoveragePercent: Number(f.completeCoveragePercent),
      minForecastHours: Number(f.minForecastHours),
      deployReadyMinutes: Number(f.deployReadyMinutes),
    },
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setSaved(false);
    void w.run("PUT", "/v1/insights/settings", body, () => setSaved(true));
  };
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="Insights settings">
      <TextField id="set-currency" label="Currency" value={f.currency} onChange={set("currency")} hint="An ISO 4217 code such as EUR or LKR. Shown, never converted; fixed once any expense or budget exists." />
      <TextField id="set-kwh" label="Price of one kWh (optional)" inputMode="decimal" value={f.kWhPrice} onChange={set("kWhPrice")} hint="With node watts (set through the API), electricity is estimated where no bill covers it." />
      <TextField
        id="set-cpu"
        label="CPU weight, percent"
        inputMode="numeric"
        value={f.cpuWeightPercent}
        onChange={set("cpuWeightPercent")}
        hint="An allocation policy, not what CPU or memory cost to buy: each node's cost is split between CPU and memory by this weight. 1 to 99."
      />
      <TextField id="set-coverage" label="Complete coverage, percent" inputMode="numeric" value={f.completeCoveragePercent} onChange={set("completeCoveragePercent")} hint="A budget's data is complete at this share of the month's hours observed and priced." />
      <TextField id="set-minhours" label="Forecast minimum, hours" inputMode="numeric" value={f.minForecastHours} onChange={set("minForecastHours")} hint="Observed and priced hours in the last 28 days before a forecast runs." />
      <TextField id="set-ready" label="Deploy deadline, minutes" inputMode="numeric" value={f.deployReadyMinutes} onChange={set("deployReadyMinutes")} hint="A deploy not Ready by then counts as a rollout failure." />
      {w.failure && <Failure error={w.failure} what="the settings" />}
      {saved && <p role="status">Settings saved.</p>}
      <div className="form-actions">
        <Guarded allowed={canWrite} label="Save settings" reason="Only an Owner at / changes the insights settings.">
          <button className="button button--primary" type="submit" disabled={w.busy}>
            Save settings
          </button>
        </Guarded>
      </div>
      <ApiEquivalent request={{ method: "PUT", path: "/v1/insights/settings", body }} />
    </form>
  );
}

const qualityWords: Record<string, string> = {
  complete: "Complete data",
  partial: "Partial data: the actual is a lower bound, and the forecast estimates the gaps",
  insufficient: "Too little data for a forecast: forecast thresholds don't fire",
};

/** The budget form's body, from its fields. */
export function budgetBody(name: string, amount: string, thresholds: Array<{ percent: string; type: BudgetThreshold["type"] }>, channelIds: string[], projectId?: string) {
  const spec: BudgetSpec = { amount: Number(amount), thresholds: thresholds.map((t) => ({ percent: Number(t.percent), type: t.type })) };
  if (channelIds.length) spec.channelIds = channelIds;
  return { metadata: { name, ...(projectId ? { ownerRefs: [{ kind: "Project", id: projectId }] } : {}) }, spec };
}

function BudgetForm({ projectId, currency, onDone }: { projectId?: string | undefined; currency?: string | undefined; onDone: () => void }) {
  const channels = usePoll((s) => apiList<NotificationChannel>("/v1/notificationchannels", s), 300_000, "budget-channels");
  const [name, setName] = useState("");
  const [amount, setAmount] = useState("");
  const [ths, setThs] = useState<Array<{ percent: string; type: BudgetThreshold["type"] }>>([{ percent: "80", type: "actual" }, { percent: "100", type: "forecast" }]);
  const [chans, setChans] = useState<string[]>([]);
  const w = useWrite();
  const body = budgetBody(name, amount, ths, chans, projectId);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void w.run("POST", "/v1/budgets", body, () => onDone());
  };
  const setTh = (i: number, patch: Partial<{ percent: string; type: BudgetThreshold["type"] }>) => setThs(ths.map((t, j) => (i === j ? { ...t, ...patch } : t)));
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="New budget">
      <TextField id="bud-name" label="Name" value={name} onChange={(e) => setName(e.target.value)} />
      <TextField id="bud-amount" label={`Amount a month${currency ? `, ${currency}` : ""}`} inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} />
      <fieldset className="rows">
        <legend>Thresholds (1 to 5, 0.01 to 1000%)</legend>
        {ths.map((t, i) => (
          <div className="form-row" key={i}>
            <TextField id={`bud-th-${i}`} label="Percent" inputMode="decimal" value={t.percent} onChange={(e) => setTh(i, { percent: e.target.value })} />
            <SelectField
              id={`bud-tt-${i}`}
              label="On"
              value={t.type}
              onChange={(e) => setTh(i, { type: e.target.value as BudgetThreshold["type"] })}
              options={[
                { value: "actual", label: "Actual (observed)" },
                { value: "forecast", label: "Forecast (month end)" },
              ]}
            />
            <button type="button" className="link-button" onClick={() => setThs(ths.filter((_, j) => j !== i))} disabled={ths.length === 1}>
              Remove
            </button>
          </div>
        ))}
        {ths.length < 5 && (
          <button type="button" className="link-button" onClick={() => setThs([...ths, { percent: "", type: "actual" }])}>
            Add threshold
          </button>
        )}
      </fieldset>
      <fieldset className="rows">
        <legend>Notify</legend>
        {(channels.data ?? []).length === 0 && <p className="field-hint">No notification channels yet: a crossing is still recorded on the budget.</p>}
        {(channels.data ?? []).map((c) => (
          <label className="checkbox" key={c.metadata.id}>
            <input type="checkbox" checked={chans.includes(c.metadata.id)} onChange={(e) => setChans(e.target.checked ? [...chans, c.metadata.id] : chans.filter((x) => x !== c.metadata.id))} />
            {c.metadata.name} ({c.spec.type})
          </label>
        ))}
      </fieldset>
      <p className="field-hint">Each threshold notifies once a month. A budget never stops or scales anything.</p>
      {w.failure && <Failure error={w.failure} what="the budget" />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={w.busy}>
          Create budget
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: "/v1/budgets", body }} />
    </form>
  );
}

/** Budgets at / (projectId unset) or of one Project, with their status. */
export function Budgets({ projectId }: { projectId?: string }) {
  const path = projectId ? `/v1/budgets?ownerId=${enc(projectId)}` : "/v1/budgets";
  const list = usePoll((s) => apiList<Budget>(path, s), 30_000, `budgets-${projectId ?? "root"}`);
  const settings = usePoll((s) => apiFetch<InsightsSettings>("GET", "/v1/insights/settings", undefined, s), 300_000, "insights-settings-budgets");
  // Names for the sends; a channel the reader can't see shows its ID.
  const channels = usePoll((s) => apiList<NotificationChannel>("/v1/notificationchannels", s), 300_000, "budget-channels");
  const channelName = (id: string) => channels.data?.find((c) => c.metadata.id === id)?.metadata.name ?? id;
  const when = (t: string) => t.slice(0, 16).replace("T", " ");
  const scope = projectId ? { kind: "Project", id: projectId } : {};
  const access = usePermissions(scope);
  const canWrite = access.can(action("Budget", "write"));
  const canDelete = access.can(action("Budget", "delete"));
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Budget>();
  const currency = settings.data?.spec.currency;
  const shown = (list.data ?? []).filter((b) => (projectId ? true : !b.metadata.ownerRefs?.length));
  return (
    <section className="section" aria-labelledby={`budgets-${projectId ?? "root"}`}>
      <div className="section-row">
        <h2 id={`budgets-${projectId ?? "root"}`} className="section-title">
          {projectId ? "Budgets" : "Platform budgets"}
        </h2>
        <Guarded allowed={canWrite} label="Add budget" reason={projectId ? "Your roles here don't allow budgets." : "Only an Owner at / sets platform budgets."}>
          <button type="button" className="button" onClick={() => setAdding(!adding)}>
            Add budget
          </button>
        </Guarded>
      </div>
      {adding && <BudgetForm projectId={projectId} currency={currency} onDone={() => setAdding(false)} />}
      {list.error ? (
        <RequestError error={list.error} what="budgets" />
      ) : !list.data ? (
        <LoadingState what="budgets" />
      ) : shown.length === 0 ? (
        <EmptyState title="No budgets yet">A monthly budget notifies its channels when a threshold is crossed, evaluated after each hour closes.</EmptyState>
      ) : (
        shown.map((b) => (
          <div className="panel" key={b.metadata.id}>
            <div className="section-row">
              <h3 className="subsection-title">{b.metadata.name}</h3>
              <Guarded allowed={canDelete} label="Delete" reason="Your roles here don't allow deleting budgets.">
                <button type="button" className="link-button" onClick={() => setDeleting(b)}>
                  Delete
                </button>
              </Guarded>
            </div>
            {b.status.month ? (
              <>
                <BudgetMeter id={`meter-${b.metadata.id}`} spend={b.status.spend} forecast={b.status.forecast?.total} amount={b.spec.amount} format={(v) => money(v, currency)} partial={b.status.quality === "partial"} />
                <KeyValueList
                  items={[
                    ["Month (UTC)", b.status.month],
                    ["Data", qualityWords[b.status.quality ?? ""] ?? "not evaluated yet"],
                    ...(b.status.forecast
                      ? ([
                          [
                            "Forecast (straight-line, estimated)",
                            `${money(b.status.forecast.total, currency)} = ${money(b.status.forecast.observed, currency)} observed + ${money(b.status.forecast.estimatedGaps, currency)} estimated gaps + ${money(b.status.forecast.projected, currency)} projected (future only ${money(b.status.forecast.projectionOnly, currency)})`,
                          ],
                        ] as Array<[string, string]>)
                      : []),
                    ["Thresholds", b.spec.thresholds.map((t) => `${t.percent}% ${t.type}`).join(", ")],
                    ["Notified this month", b.status.notified?.map((n) => `${n.threshold.percent}% ${n.threshold.type} at ${when(n.at)} (${money(n.value, currency)})${n.month !== b.status.month ? `, in ${n.month}: its send is still pending` : ""}`).join("; ") || "none"],
                    ["Sends", b.status.deliveries?.length ? b.status.deliveries.map((d) => `${channelName(d.channelId)}: ${d.state} at ${when(d.at)}${d.attempts && d.attempts > 1 ? ` after ${d.attempts} attempts` : ""}${d.lastError ? ` (${d.lastError})` : ""}`).join("; ") : "none"],
                  ]}
                />
              </>
            ) : (
              <p className="field-hint">Not evaluated yet: within 5 minutes of being created, then after each hour closes.</p>
            )}
          </div>
        ))
      )}
      {deleting && (
        <DeleteConfirm
          target={{ kind: "Budget", id: deleting.metadata.id, name: deleting.metadata.name }}
          cascade={false}
          onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : setDeleting(undefined))}
          onCancel={() => setDeleting(undefined)}
        />
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}

const tabs = [
  { id: "overview", label: "Overview" },
  { id: "nodes", label: "Nodes" },
  { id: "expenses", label: "Expenses" },
  { id: "budgets", label: "Budgets" },
  { id: "settings", label: "Settings" },
];

/** /costs: the platform's cost, its nodes, expenses, budgets and settings. */
export function CostsPage({ tab }: { tab: string }) {
  const current = tabs.some((t) => t.id === tab) ? tab : "overview";
  return (
    <>
      <PageHeader title="Costs" meta="Requests sampled every 5 minutes, priced from the expenses entered. UTC days and months." />
      <Tabs label="Cost sections" base="/costs" current={current} tabs={tabs} />
      {current === "overview" && <PlatformOverview />}
      {current === "nodes" && <Nodes />}
      {current === "expenses" && <Expenses />}
      {current === "budgets" && <Budgets />}
      {current === "settings" && <Settings />}
    </>
  );
}

/** A Project's Costs tab: its cost by a chosen grouping, and its budgets. */
export function ProjectCosts({ id }: { id: string }) {
  const [by, setBy] = useState("environment");
  return (
    <>
      <div className="form-row">
        <SelectField
          id="cost-by"
          label="Group by"
          value={by}
          onChange={(e) => setBy(e.target.value)}
          options={["environment", "application", "component", "deployment"].map((v) => ({ value: v, label: kindWords[v]! }))}
        />
      </div>
      <CostView scope={`Project/${id}`} groupBy={by} id="project-cost" />
      <Budgets projectId={id} />
    </>
  );
}
