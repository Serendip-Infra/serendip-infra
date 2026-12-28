// One Alert: what it says, where, who's on it, and the way to its app
// (spec 035 T012). Beside its list and on its own page it's the same.
import { useState, type ReactNode } from "react";
import { ApiError, apiFetch, apiList, isShown, type NetworkError } from "../../api/client";
import type { Alert, AlertCondition, AlertRule, Application, ChannelListItem, Component, Environment, Severity } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { KeyValueList } from "../../components/Data";
import { Guarded } from "../../components/Guarded";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { Expand } from "../../components/Small";
import { LoadingState } from "../../components/States";
import { StatusText, type StatusKind } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { useSession } from "../../hooks/useSession";
import { alertActions, conditionText, deliveryWords, formatValue, resolvedWords, severityWord } from "../../lib/alerts";
import { who } from "../../lib/incidents";
import { ownerOf } from "../../lib/pipeline";
import { Link } from "../../lib/router";
import { formatAge } from "../../lib/time";
import { appPath, inEnv } from "../app/data";
import { Failure } from "../common";
import { AlertIncident, ProjectName } from "../incidents/shared";

const enc = encodeURIComponent;
export const alertPath = (id: string) => `/alerts/${enc(id)}`;

const severityKind: Record<Severity, StatusKind> = { critical: "error", warning: "warn", info: "unknown" };

export function SeverityText({ severity }: { severity: Severity }) {
  return <StatusText kind={severityKind[severity] ?? "unknown"}>{severityWord[severity] ?? severity}</StatusText>;
}

export function AlertStateText({ alert }: { alert: Alert }) {
  if (alert.status.state === "resolved") return <StatusText kind="ok">Resolved</StatusText>;
  return <StatusText kind={severityKind[alert.spec.severity] ?? "warn"}>Firing</StatusText>;
}

/** The app an Alert is about. gone: it has since been deleted. */
export interface AlertPlace {
  component?: string;
  application?: string;
  /** "" when it's in none: the platform's. */
  project?: string;
  environment?: string;
  gone?: true;
}

const status = (err: unknown) => (err instanceof ApiError ? err.status : 0);

/** Where the Alert's app is now. What the caller may not read is left out. */
export function useAlertPlace(alert: Alert): AlertPlace | undefined {
  const { componentId, environmentId } = alert.spec;
  const get = <T,>(path: string, s: AbortSignal) =>
    apiFetch<T>("GET", path, undefined, s).catch((err: unknown) => {
      if (status(err) === 404 || status(err) === 403) return status(err) as 404 | 403;
      throw err;
    });
  return usePoll<AlertPlace>(
    async (s) => {
      if (!componentId) return { project: "" };
      const [comp, env] = await Promise.all([get<Component>(`/v1/components/${enc(componentId)}`, s), environmentId ? get<Environment>(`/v1/environments/${enc(environmentId)}`, s) : undefined]);
      const inEnvironment = typeof env === "object" ? { environment: env.metadata.name, project: ownerOf(env.metadata, "Project") ?? "" } : {};
      if (typeof comp === "number") return comp === 404 ? { ...inEnvironment, gone: true } : inEnvironment;
      const application = ownerOf(comp.metadata, "Application");
      const app = application && !inEnvironment.project ? await get<Application>(`/v1/applications/${enc(application)}`, s) : undefined;
      return {
        ...inEnvironment,
        component: comp.metadata.name,
        ...(application ? { application } : {}),
        ...(typeof app === "object" ? { project: ownerOf(app.metadata, "Project") ?? "" } : application ? {} : { project: "" }),
      };
    },
    60_000,
    `alert-place-${componentId ?? ""}-${environmentId ?? ""}`,
  ).data;
}

/** The rule, for its units and words; absent for someone who may not read it. */
const useRule = (id: string) => usePoll((s) => apiFetch<AlertRule>("GET", `/v1/alertrules/${enc(id)}`, undefined, s), 60_000, `alert-rule-${id}`).data;

/** Conditions that are simply true or not: their value says nothing. */
const measured = (c: AlertCondition | undefined) => !c || !["backupHealth", "platformBackupHealth", "certificateHealth"].includes(c.type);

/** Where to go about it: the app in its environment, or the part of the platform. */
function destination(a: Alert, place: AlertPlace | undefined, rule: AlertRule | undefined): { to: string; label: string } | undefined {
  if (a.spec.nodeId) return { to: `/nodes/${enc(a.spec.nodeId)}`, label: "Open machine" };
  if (rule?.spec.condition.type === "platformBackupHealth") return { to: "/backup", label: "Open backup" };
  if (rule?.spec.condition.type === "certificateHealth") return { to: "/settings/domain", label: "Open certificates" };
  if (!a.spec.componentId || !place?.component || !place.application) return undefined;
  const path = appPath(place.project || undefined, place.application, a.spec.componentId);
  return { to: a.spec.environmentId ? inEnv(path, a.spec.environmentId) : path, label: `Open ${place.component}` };
}

/**
 * Being on it shows at once, before the server has answered: it's small, and
 * the next answer corrects it. When it's refused it's taken back, with why.
 */
function useAcknowledge(alert: Alert, onDone: () => void) {
  const actor = useSession().data?.actor;
  const [mine, setMine] = useState<{ by: string; at: string }>();
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const known = alert.status.acknowledged ?? mine;
  async function send() {
    setFailure(undefined);
    setMine({ by: actor ?? "", at: new Date().toISOString() });
    try {
      await apiFetch("POST", `/v1/alerts/${enc(alert.metadata.id)}/acknowledge`);
      onDone();
    } catch (err) {
      setMine(undefined);
      if (isShown(err)) setFailure(err);
    }
  }
  return { by: known && (mine === known || known.by === actor ? "You're on it" : `${who(known.by)} is on it`), failure, send };
}

/** What's shown of an Alert, and the actions for it, for a panel or a page to lay out. */
function useAlertView(a: Alert, onChanged: () => void) {
  // An Alert inherits its rule's access, and the permissions route takes
  // only kinds with routes of their own.
  const access = usePermissions({ kind: "AlertRule", id: a.spec.ruleId });
  const place = useAlertPlace(a);
  const rule = useRule(a.spec.ruleId);
  const ack = useAcknowledge(a, onChanged);
  const now = useNow();
  const go = destination(a, place, rule);
  const condition = rule?.spec.condition;
  const where = place?.gone ? `An app since deleted${place.environment ? `, in ${place.environment}` : ""}` : [place?.component, place?.environment && `in ${place.environment}`].filter(Boolean).join(" ") || (place?.project === "" ? "The platform" : a.spec.componentId ? "An app you can't open" : "");
  const facts: Array<[string, ReactNode]> = [
    ["Severity", <SeverityText severity={a.spec.severity} />],
    ...(place?.project ? ([["Project", <ProjectName id={place.project} />]] as Array<[string, ReactNode]>) : []),
    ["Where", where],
    ...(condition ? ([["Rule", conditionText(condition)]] as Array<[string, ReactNode]>) : []),
    ...(measured(condition) ? ([["Measured", `${formatValue(a.status.value, condition)}, limit ${formatValue(a.status.threshold, condition)}`]] as Array<[string, ReactNode]>) : []),
    ["Started", <time dateTime={a.status.startedAt} title={new Date(a.status.startedAt).toLocaleString()}>{formatAge(a.status.startedAt, now)}</time>],
    ...(a.status.resolvedAt ? ([["Resolved", `${formatAge(a.status.resolvedAt, now)}${a.status.resolvedReason ? `: ${resolvedWords(a.status.resolvedReason)}` : ""}`]] as Array<[string, ReactNode]>) : []),
  ];
  const actions = (
    <>
      {go && (
        <Link className="button button--primary" to={go.to}>
          {go.label}
        </Link>
      )}
      {a.status.state === "firing" && !ack.by && (
        <Guarded allowed={access.can(alertActions.acknowledge)} label="I'm on it" reason="Your roles here don't allow taking alerts.">
          <button type="button" className="button" onClick={() => void ack.send()}>
            I'm on it
          </button>
        </Guarded>
      )}
    </>
  );
  const body = (
    <>
      {ack.failure && <Failure error={ack.failure} what="It wasn't recorded that you're on it." />}
      {ack.by && (
        <p role="status">
          <StatusText kind="ok">{ack.by}</StatusText>
        </p>
      )}
      {place?.gone && <p>The app this was about has since been deleted.</p>}
      <KeyValueList items={facts} />
      <AlertIncident alert={a} projectId={place?.project} />
      <Sent a={a} now={now} />
      <Expand title="Technical details">
        <KeyValueList
          items={[
            ["Alert rule", rule?.metadata.name ?? a.spec.ruleId],
            ["Alert ID", <span className="mono">{a.metadata.id}</span>],
            ...(a.spec.componentId ? ([["Component ID", <span className="mono">{a.spec.componentId}</span>]] as Array<[string, ReactNode]>) : []),
          ]}
        />
      </Expand>
    </>
  );
  return { actions, body };
}

function Sent({ a, now }: { a: Alert; now: Date }) {
  const channels = usePoll((s) => apiList<ChannelListItem>("/v1/notificationchannels", s), 60_000, "alert-channels");
  return <Notifications sent={(a.status.deliveries ?? []).map((d) => ({ ...d, words: deliveryWords(d), when: d.event === "firing" ? "When it started" : "When it resolved" }))} channels={channels.data} now={now} />;
}

interface SentTo {
  channelId: string;
  state: string;
  at: string;
  lastError?: string;
  words: { kind: StatusKind; word: string };
  when: string;
}

/** Who was told. One that failed isn't tucked away. */
export function Notifications({ sent, channels, now }: { sent: SentTo[]; channels: ChannelListItem[] | undefined; now: Date }) {
  if (sent.length === 0) return <p className="field-hint">No notification was sent about it.</p>;
  const failed = sent.filter((d) => d.state === "failed").length;
  return (
    <Expand title={failed > 0 ? `Notifications: ${failed} failed` : `Notifications (${sent.length})`} open={failed > 0}>
      <ul className="plain-list" aria-label="Notifications">
        {sent.map((d, i) => (
          <li key={i}>
            <strong>{channels?.find((c) => c.metadata.id === d.channelId)?.metadata.name ?? d.channelId}</strong> <StatusText kind={d.words.kind}>{d.words.word}</StatusText>
            <span className="cell-detail">
              {d.when}, {formatAge(d.at, now)}
              {d.lastError ? `. ${d.lastError}` : ""}
            </span>
          </li>
        ))}
      </ul>
    </Expand>
  );
}

/** The Alert beside its list. It's read by itself, so it stays right when the list no longer holds it. */
export function AlertLook({ id, listed, onChanged }: { id: string; listed: Alert | undefined; onChanged: () => void }) {
  const alert = usePoll((s) => apiFetch<Alert>("GET", `/v1/alerts/${enc(id)}`, undefined, s), 15_000, `alert-${id}`);
  const a = alert.data ?? listed;
  if (alert.error && !alert.data) return <RequestError error={alert.error} what="alert" />;
  if (!a) return <LoadingState what="the alert" />;
  return <Look a={a} onChanged={() => (alert.refresh(), onChanged())} />;
}

function Look({ a, onChanged }: { a: Alert; onChanged: () => void }) {
  const v = useAlertView(a, onChanged);
  return (
    <>
      <h2 className="section-title">{a.spec.summary}</h2>
      <p role="status">
        <AlertStateText alert={a} />
      </p>
      <div className="form-actions">{v.actions}</div>
      {v.body}
    </>
  );
}

/** AlertDetail: one Alert as a page; the notifications' "View in console" opens it. */
export function AlertDetail({ id }: { id: string }) {
  const alert = usePoll((s) => apiFetch<Alert>("GET", `/v1/alerts/${enc(id)}`, undefined, s), 15_000, `alert-${id}`);
  if (alert.error) return <RequestError error={alert.error} what="alert" action={<Link to="/alerts">All alerts</Link>} />;
  if (!alert.data) return <LoadingState what="the alert" />;
  return <AlertPage a={alert.data} refresh={alert.refresh} />;
}

function AlertPage({ a, refresh }: { a: Alert; refresh: () => void }) {
  const v = useAlertView(a, refresh);
  return (
    <>
      <PageHeader
        title={a.spec.summary}
        status={
          <span role="status">
            <AlertStateText alert={a} />
          </span>
        }
        actions={v.actions}
        meta={<Link to="/alerts">All alerts</Link>}
      />
      {v.body}
      <ApiEquivalent request={{ method: "GET", path: `/v1/alerts/${a.metadata.id}` }} />
    </>
  );
}
