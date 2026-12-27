import { useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, type NetworkError } from "../../api/client";
import type { Budget, BudgetSpec, BudgetThreshold, InsightsSettings, NotificationChannel } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { BudgetMeter } from "../../components/charts/CostCharts";
import { KeyValueList } from "../../components/Data";
import { DeleteConfirm } from "../../components/Delete";
import { Dialog } from "../../components/Dialog";
import { SelectField, TextField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { More } from "../../components/Menu";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { Expand, say } from "../../components/Small";
import { LoadingState } from "../../components/States";
import { StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { money } from "../../lib/money";
import { action } from "../../lib/permissions";
import { navigate } from "../../lib/router";
import { putSpec } from "../../lib/specWrite";
import { Failure } from "../common";
import { verdict } from "./Report";

const enc = encodeURIComponent;

const qualityWords: Record<string, string> = {
  complete: "Complete",
  partial: "Partly measured: spend is at least this much, and the forecast estimates the gaps",
  insufficient: "Too little for a forecast yet",
};

/** The budget form's body, from its fields. */
export function budgetBody(name: string, amount: string, thresholds: Array<{ percent: string; type: BudgetThreshold["type"] }>, channelIds: string[], projectId?: string) {
  const spec: BudgetSpec = { amount: Number(amount), thresholds: thresholds.map((t) => ({ percent: Number(t.percent), type: t.type })) };
  if (channelIds.length) spec.channelIds = channelIds;
  return { metadata: { name, ...(projectId ? { ownerRefs: [{ kind: "Project", id: projectId }] } : {}) }, spec };
}

const thresholdWords = (ths: BudgetThreshold[]) => ths.map((t) => `${t.percent}% ${t.type === "actual" ? "spent" : "expected"}`).join(", ");

/** Makes a budget, or changes one: its name and whose it is stay. */
function BudgetForm({ projectId, budget, currency, onClose, onDone }: { projectId?: string | undefined; budget?: Budget | undefined; currency?: string | undefined; onClose: () => void; onDone: () => void }) {
  const channels = usePoll((s) => apiList<NotificationChannel>("/v1/notificationchannels", s), 300_000, "budget-channels");
  const [name, setName] = useState(budget?.metadata.name ?? (projectId ? "monthly" : "platform"));
  const [amount, setAmount] = useState(budget ? String(budget.spec.amount) : "");
  const [ths, setThs] = useState<Array<{ percent: string; type: BudgetThreshold["type"] }>>(budget?.spec.thresholds.map((t) => ({ percent: String(t.percent), type: t.type })) ?? [{ percent: "80", type: "actual" }, { percent: "100", type: "forecast" }]);
  const [chans, setChans] = useState<string[]>(budget?.spec.channelIds ?? []);
  const [busy, setBusy] = useState(false);
  const [touched, setTouched] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const made = budgetBody(name, amount, ths, chans, projectId);
  const path = budget ? `/v1/budgets/${enc(budget.metadata.id)}` : "/v1/budgets";
  const amountError = touched && !(Number(amount) > 0) ? "Enter an amount above 0." : undefined;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (!(Number(amount) > 0)) return;
    setBusy(true);
    setFailure(undefined);
    try {
      // The spec is sent whole, with whatever else the budget's holds.
      if (budget) await putSpec(path, budget, specOf(budget, made.spec));
      else await apiFetch("POST", path, made);
      say("Budget saved");
      onDone();
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  };
  const setTh = (i: number, patch: Partial<{ percent: string; type: BudgetThreshold["type"] }>) => setThs(ths.map((t, j) => (i === j ? { ...t, ...patch } : t)));
  return (
    <Dialog title={budget ? "Change budget" : "Set a budget"} onClose={onClose} busy={busy}>
      <form className="form" onSubmit={submit} noValidate aria-label={budget ? "Change budget" : "Set a budget"}>
        <TextField id="bud-amount" label={`Amount a month${currency ? `, ${currency}` : ""}`} hint="It only tells people: it never stops an app." inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} {...(amountError ? { error: amountError } : {})} />
        <fieldset className="rows">
          <legend>Tell people through</legend>
          {(channels.data ?? []).length === 0 && <p className="field-hint">No notification channels yet. It still shows here.</p>}
          {(channels.data ?? []).map((c) => (
            <label className="checkbox" key={c.metadata.id}>
              <input type="checkbox" checked={chans.includes(c.metadata.id)} onChange={(e) => setChans(e.target.checked ? [...chans, c.metadata.id] : chans.filter((x) => x !== c.metadata.id))} />
              {c.metadata.name} ({c.spec.type})
            </label>
          ))}
        </fieldset>
        <p className="field-hint">Told at {thresholdWords(ths.map((t) => ({ percent: Number(t.percent) || 0, type: t.type })))}.</p>
        <Expand title="Advanced" open={failure !== undefined}>
          <fieldset className="rows">
            <legend>Tell people at</legend>
            {ths.map((t, i) => (
              <div className="form-row" key={i}>
                <TextField id={`bud-th-${i}`} label="Percent" inputMode="decimal" value={t.percent} onChange={(e) => setTh(i, { percent: e.target.value })} />
                <SelectField
                  id={`bud-tt-${i}`}
                  label="Of"
                  value={t.type}
                  onChange={(e) => setTh(i, { type: e.target.value as BudgetThreshold["type"] })}
                  options={[
                    { value: "actual", label: "Spent so far" },
                    { value: "forecast", label: "Expected by month end" },
                  ]}
                />
                <button type="button" className="link-button" onClick={() => setThs(ths.filter((_, j) => j !== i))} disabled={ths.length === 1}>
                  Remove
                </button>
              </div>
            ))}
            {ths.length < 5 && (
              <button type="button" className="link-button" onClick={() => setThs([...ths, { percent: "", type: "actual" }])}>
                Add another
              </button>
            )}
          </fieldset>
          {!budget && <TextField id="bud-name" label="Name" value={name} onChange={(e) => setName(e.target.value)} />}
        </Expand>
        {failure && <Failure error={failure} what="the budget" />}
        <div className="form-actions">
          <button type="button" className="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Saving…" : "Save budget"}
          </button>
        </div>
        <ApiEquivalent request={budget ? { method: "PUT", path, body: { metadata: budget.metadata, spec: specOf(budget, made.spec) } } : { method: "POST", path, body: made }} />
      </form>
    </Dialog>
  );
}

/** A changed budget's spec: what the form shows replaces its own, no channels included. */
function specOf(budget: Budget, made: BudgetSpec): BudgetSpec {
  const { channelIds: _channelIds, ...rest } = budget.spec;
  return { ...rest, ...made };
}

/** One budget: its month as a bar and a sentence, the rest one step away. */
function BudgetCard({ b, currency, channelName, canWrite, canDelete, onChange, onDelete }: { b: Budget; currency: string | undefined; channelName: (id: string) => string; canWrite: boolean | undefined; canDelete: boolean | undefined; onChange: () => void; onDelete: () => void }) {
  const st = b.status;
  const f = st.forecast;
  const format = (v: number) => money(v, currency);
  const when = (t: string) => t.slice(0, 16).replace("T", " ");
  const refused = (can: boolean | undefined, what: string) => (can ? undefined : can === undefined ? "Checking your access…" : `Your roles here don't allow ${what} budgets.`);
  const failed = st.conditions?.find((c) => c.type === "Evaluated" && c.status === "False");
  const says = st.month ? verdict(st.spend, f?.total, b.spec.amount, format) : undefined;
  return (
    <div className="panel">
      <div className="card-head">
        <h3 className="subsection-title">{b.metadata.name}</h3>
        {says && <StatusText kind={says[0]}>{says[1]}</StatusText>}
        <More
          of={b.metadata.name}
          items={[
            { label: "Change", onSelect: onChange, reason: refused(canWrite, "changing") },
            { label: "Delete", danger: true, onSelect: onDelete, reason: refused(canDelete, "deleting") },
          ]}
        />
      </div>
      {failed && <p className="field-error">{failed.message}</p>}
      {st.month ? (
        <>
          <BudgetMeter id={`meter-${b.metadata.id}`} spend={st.spend} forecast={f?.total} amount={b.spec.amount} format={format} partial={st.quality === "partial"} />
          <Expand title="Details">
            <KeyValueList
              items={[
                ["Month (UTC)", st.month],
                ["Data", qualityWords[st.quality ?? ""] ?? "Not looked at yet"],
                ...(f ? ([["Expected", `${format(f.observed)} measured + ${format(f.estimatedGaps)} for hours not measured + ${format(f.projected)} for the rest of the month`]] as Array<[string, string]>) : []),
                ["Tells people at", thresholdWords(b.spec.thresholds)],
                ["Reached this month", st.notified?.map((n) => `${n.threshold.percent}% ${n.threshold.type === "actual" ? "spent" : "expected"} at ${when(n.at)} (${format(n.value)})${n.month !== st.month ? `, for ${n.month}: still being sent` : ""}`).join("; ") || "None"],
                ["Messages", st.deliveries?.length ? st.deliveries.map((d) => `${channelName(d.channelId)}: ${d.state} at ${when(d.at)}${d.attempts && d.attempts > 1 ? ` after ${d.attempts} attempts` : ""}${d.lastError ? ` (${d.lastError})` : ""}`).join("; ") : "None"],
              ]}
            />
          </Expand>
        </>
      ) : (
        !failed && <p className="field-hint">Its first figures come within 5 minutes.</p>
      )}
    </div>
  );
}

/** The platform's budgets (projectId unset), or one Project's. */
export function Budgets({ projectId }: { projectId?: string }) {
  const path = projectId ? `/v1/budgets?ownerId=${enc(projectId)}` : "/v1/budgets";
  const list = usePoll((s) => apiList<Budget>(path, s), 30_000, `budgets-${projectId ?? "root"}`);
  // Only some may read the settings: without them an amount has no currency.
  const settings = usePoll((s) => apiFetch<InsightsSettings>("GET", "/v1/insights/settings", undefined, s), 300_000, "insights-settings-budgets");
  // Names for the messages; a channel the reader can't see shows its ID.
  const channels = usePoll((s) => apiList<NotificationChannel>("/v1/notificationchannels", s), 300_000, "budget-channels");
  const access = usePermissions(projectId ? { kind: "Project", id: projectId } : {});
  const canWrite = access.can(action("Budget", "write"));
  const canDelete = access.can(action("Budget", "delete"));
  const [editing, setEditing] = useState<Budget | "new">();
  const [deleting, setDeleting] = useState<Budget>();
  const currency = settings.data?.spec?.currency;
  const shown = (list.data ?? []).filter((b) => (projectId ? true : !b.metadata.ownerRefs?.length));
  const add = (
    <Guarded allowed={canWrite} label="Set a budget" reason={projectId ? "Your roles here don't allow budgets." : "Only an Owner of the platform sets its budgets."}>
      <button type="button" className="button" onClick={() => setEditing("new")}>
        {shown.length > 0 ? "Add another" : "Set a budget"}
      </button>
    </Guarded>
  );
  return (
    <>
      {!projectId && <PageHeader title="Platform budgets" crumbs={[{ label: "Costs", to: "/costs" }]} actions={add} />}
      <section className="section" aria-label="Budget">
        {projectId && (
          <div className="section-row">
            <h2 className="section-title">Budget</h2>
            {add}
          </div>
        )}
        {list.error ? (
          <RequestError error={list.error} what="budgets" />
        ) : !list.data ? (
          <LoadingState what="budgets" />
        ) : shown.length === 0 ? (
          <p className="field-hint">None yet. A budget tells you when a month's spend gets close to it.</p>
        ) : (
          shown.map((b) => <BudgetCard key={b.metadata.id} b={b} currency={currency} channelName={(id) => channels.data?.find((c) => c.metadata.id === id)?.metadata.name ?? id} canWrite={canWrite} canDelete={canDelete} onChange={() => setEditing(b)} onDelete={() => setDeleting(b)} />)
        )}
        {editing && (
          <BudgetForm
            projectId={projectId}
            budget={editing === "new" ? undefined : editing}
            currency={currency}
            onClose={() => setEditing(undefined)}
            onDone={() => {
              setEditing(undefined);
              list.refresh();
            }}
          />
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
    </>
  );
}
