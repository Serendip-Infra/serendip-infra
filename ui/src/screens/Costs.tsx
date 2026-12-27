import { useState, type FormEvent, type ReactNode } from "react";
import { apiDocument, apiFetch, apiList } from "../api/client";
import type { CostNodesAnswer, Expense, ExpenseSpec, ExpenseType, InsightsSettings, InsightsSettingsSpec } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { More } from "../components/Menu";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { projectPath } from "../lib/addresses";
import { money } from "../lib/money";
import { action } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { Failure, useWrite } from "./common";
import { Budgets } from "./costs/Budgets";
import { categoryWords, CostReport, Step } from "./costs/Report";

// The platform's costs and what they're worked out from (spec 030, laid out
// again in spec 035). The report itself is costs/Report.tsx.

const enc = encodeURIComponent;


const hours = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(1));

const costsCrumb = [{ label: "Costs", to: "/costs" }];
const when = (t: string | undefined) => t?.slice(0, 16).replace("T", " ") ?? "";

function Nodes() {
  const path = "/v1/costs/nodes";
  const a = usePoll((s) => apiDocument<CostNodesAnswer>(path, "nodes", s), 60_000, "cost-nodes");
  const d = a.data;
  return (
    <>
      <PageHeader title="Costs by machine" crumbs={costsCrumb} meta="This month so far" />
      {a.error ? (
        <RequestError error={a.error} what="the machines' cost" />
      ) : !d ? (
        <LoadingState what="the machines' cost" />
      ) : d.nodes.length === 0 ? (
        <EmptyState title="Nothing measured yet">Machines show up here about an hour after they join.</EmptyState>
      ) : (
        <>
          {d.moneyNote && <Notice>No prices for this period, so there are no amounts.</Notice>}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Machine</th>
                  <th scope="col">Hours measured</th>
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
                      <span className="cell-detail">{n.running ? "Running" : n.seen ? `Last seen ${when(n.lastSeen)}` : "Never seen"}</span>
                    </td>
                    <td className="chart-num">
                      {hours(n.coveredHours)}
                      <span className="cell-detail">
                        {hours(n.capacity.cpuCoreHours)} core-h, {hours(n.capacity.memoryGiBHours)} GiB-h
                      </span>
                    </td>
                    <td className="chart-num">{n.cost && n.pricedHours > 0 ? money(n.cost.hardware, d.currency) : "No price"}</td>
                    <td className="chart-num">
                      {n.cost
                        ? Object.entries(n.cost.electricity)
                            .map(([src, v]) => `${money(v, d.currency)}${src === "estimate" ? ", estimated" : ""}`)
                            .join(", ") || "None"
                        : "No price"}
                    </td>
                    <td className="chart-num">
                      {n.cost ? money(n.cost.total, d.currency) : "No price"}
                      {n.cost && n.cost.unobserved > 0 && <span className="cell-detail">{money(n.cost.unobserved, d.currency)} of it in hours not measured</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path }} />
    </>
  );
}

const equipment = ["computeHardware", "networkEquipment", "powerEquipment"];
/** The categories a type allows: an asset is equipment. */
const categoriesFor = (type: string) => Object.keys(categoryWords).filter((c) => type !== "asset" || equipment.includes(c));
const typeWords: Record<ExpenseType, string> = { asset: "Something bought", oneOff: "One-off", recurring: "Every month", bill: "A bill for a period" };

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

function ExpenseForm({ nodes, onClose, onDone }: { nodes: Array<{ uid: string; name: string }>; onClose: () => void; onDone: () => void }) {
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
      <SelectField id="exp-type" label="Type" value={f.type} onChange={setType} options={Object.entries(typeWords).map(([value, label]) => ({ value, label }))} hint="An asset is spread over its lifetime." />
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
        options={[{ value: "", label: "None: a shared cost" }, ...nodes.map((n) => ({ value: n.uid, label: n.name }))]}
        hint="From the date above."
      />
      <TextField id="exp-desc" label="Description (optional)" value={f.description} onChange={set("description")} />
      {w.failure && <Failure error={w.failure} what="the expense" />}
      <div className="form-actions">
        <button className="button button--primary" type="submit" disabled={w.busy}>
          Add expense
        </button>
        <button type="button" className="button" onClick={onClose} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "POST", path: "/v1/expenses", body }} />
    </form>
  );
}

function Expenses() {
  const list = usePoll((s) => apiList<Expense>("/v1/expenses", s), 30_000, "expenses");
  const nodes = usePoll((s) => apiDocument<CostNodesAnswer>("/v1/costs/nodes", "nodes", s), 300_000, "cost-nodes-form");
  const canWrite = usePermissions({}).can(action("Expense", "write"));
  const settings = usePoll((s) => apiFetch<InsightsSettings>("GET", "/v1/insights/settings", undefined, s), 300_000, "insights-settings-budgets");
  const currency = settings.data?.spec?.currency;
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Expense>();
  const seen = (nodes.data?.nodes ?? []).filter((n) => n.seen).map((n) => ({ uid: n.uid, name: n.name }));
  const add = (
    <Guarded allowed={canWrite} label="Add expense" reason="Only an Owner of the platform enters or deletes expenses.">
      <button type="button" className="button button--primary" onClick={() => setAdding(true)}>
        Add expense
      </button>
    </Guarded>
  );
  return (
    <>
      <PageHeader title="Expenses" crumbs={costsCrumb} meta="What the platform costs you. Serendip shares it out by use." actions={!adding && add} />
      {adding && (
        <ExpenseForm
          nodes={seen}
          onClose={() => setAdding(false)}
          onDone={() => {
            setAdding(false);
            list.refresh();
          }}
        />
      )}
      {list.error ? (
        <RequestError error={list.error} what="expenses" />
      ) : !list.data ? (
        <LoadingState what="expenses" />
      ) : list.data.length === 0 ? (
        <EmptyState title="No expenses yet">Start with what the machine cost. Then add power and internet.</EmptyState>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Amount</th>
                <th scope="col">When</th>
                {canWrite && (
                  <th scope="col">
                    <span className="visually-hidden">Delete</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {list.data.map((x) => (
                <tr key={x.metadata.id}>
                  <td>
                    {x.metadata.name}
                    <span className="cell-detail">
                      {categoryWords[x.spec.category] ?? x.spec.category}
                      {x.spec.nodeLinks?.length ? `, for ${[...new Set(x.spec.nodeLinks.map((l) => l.nodeName))].join(", ")}` : ", shared"}
                    </span>
                  </td>
                  <td className="chart-num">
                    {money(x.spec.amount, currency)}
                    <span className="cell-detail">{x.spec.type === "asset" ? `Over ${x.spec.lifetimeMonths} months` : (typeWords[x.spec.type] ?? x.spec.type)}</span>
                  </td>
                  <td>{x.spec.type === "oneOff" ? x.spec.from : x.spec.until ? `${x.spec.from} to ${x.spec.until}` : `From ${x.spec.from}`}</td>
                  {canWrite && (
                    <td>
                      <button type="button" className="link-button" aria-label={`Delete ${x.metadata.name}`} onClick={() => setDeleting(x)}>
                        Delete
                      </button>
                    </td>
                  )}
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
    </>
  );
}

function Settings() {
  const path = "/v1/insights/settings";
  const s = usePoll((sig) => apiDocument<InsightsSettings>(path, "spec", sig), 60_000, "insights-settings");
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
      <TextField id="set-currency" label="Currency" value={f.currency} onChange={set("currency")} hint="A code such as EUR or LKR. Fixed once there is an expense or a budget." />
      <TextField id="set-kwh" label="Price of one kWh (optional)" inputMode="decimal" value={f.kWhPrice} onChange={set("kWhPrice")} hint="Estimates electricity where no bill covers it." />
      <TextField
        id="set-cpu"
        label="Shared out by CPU, percent"
        inputMode="numeric"
        value={f.cpuWeightPercent}
        onChange={set("cpuWeightPercent")}
        hint="How much of a machine's cost is shared out by CPU. The rest goes by memory."
      />
      <Expand title="Advanced">
        <TextField id="set-coverage" label="Fully measured at, percent" inputMode="numeric" value={f.completeCoveragePercent} onChange={set("completeCoveragePercent")} hint="Below this share of the hours, costs read “at least”." />
        <TextField id="set-minhours" label="Hours before a forecast" inputMode="numeric" value={f.minForecastHours} onChange={set("minForecastHours")} hint="Measured in the last 28 days." />
        <TextField id="set-ready" label="A deploy fails after, minutes" inputMode="numeric" value={f.deployReadyMinutes} onChange={set("deployReadyMinutes")} hint="For the delivery figures." />
      </Expand>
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

const pages: Record<string, () => ReactNode> = {
  nodes: () => <Nodes />,
  expenses: () => <Expenses />,
  budgets: () => <Budgets />,
  settings: () => (
    <>
      <PageHeader title="Prices and sharing" crumbs={costsCrumb} />
      <Settings />
    </>
  ),
};

/** /costs: what the platform costs, with its machines, expenses, budgets and settings one step away. */
export function CostsPage({ tab }: { tab: string }) {
  const canEnter = usePermissions({}).can(action("Expense", "write"));
  const page = Object.hasOwn(pages, tab) ? pages[tab] : undefined;
  if (page) return page();
  return (
    <CostReport
      budgets="platform"
      noPrices={canEnter ? <Link to="/costs?tab=expenses">Enter what it costs</Link> : undefined}
      actions={(budget) => (
        <>
          <Step to="/costs?tab=budgets">{budget ? "Budgets" : "Set a budget"}</Step>
          <Step to="/costs?tab=expenses">Expenses</Step>
          <More
            items={[
              { label: "By machine", to: "/costs?tab=nodes" },
              { label: "Prices and sharing", to: "/costs?tab=settings" },
            ]}
          />
        </>
      )}
    />
  );
}

/** A Project's costs, or one of its environments'. Its budgets are in its settings. */
export function ProjectCosts({ id, env }: { id: string; env?: string | undefined }) {
  const canBudget = usePermissions({ kind: "Project", id }).can(action("Budget", "write"));
  return <CostReport place={{ project: id, environment: env }} budgets="project" actions={(budget) => canBudget && !env && <Step to={projectPath(id, "settings")}>{budget ? "Change budget" : "Set a budget"}</Step>} />;
}
