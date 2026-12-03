import { useState, type FormEvent, type ReactNode } from "react";
import { apiFetch, apiList } from "../api/client";
import type { AIConnection, AIConnectionSpec, AIConnectionTest, AISettings, AIStatus, ProviderInstance, Secret } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { Tabs } from "../components/Tabs";
import { listPackages } from "../hooks/useOptional";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { who } from "../lib/incidents";
import { gib, tierWords } from "../lib/investigations";
import { aiActions } from "../lib/permissions";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { Failure, UpdatedLine, useWrite } from "./common";

// Spec 029 T015: the AI page in platform settings. The connection and the
// masking classes are singletons at "/", written only by an Owner there
// (Contributor's NotActions hold them back); everyone else reads them. The
// tier and the watchers are the server's (GET /v1/ai), never worked out
// here.

/** The settings pages, as tabs across their own paths. */
export function SettingsTabs({ current }: { current: "notifications" | "ai" }) {
  return (
    <Tabs
      label="Settings"
      base="/settings/notifications"
      current={current}
      tabs={[
        { id: "notifications", label: "Notifications", to: "/settings/notifications" },
        { id: "ai", label: "AI", to: "/settings/ai" },
      ]}
    />
  );
}

const ownerOnly = "Only an Owner of the whole platform can change this.";

export function AISettingsPage() {
  const now = useNow();
  const access = usePermissions({});
  const status = usePoll((s) => apiFetch<AIStatus>("GET", "/v1/ai", undefined, s), 15_000, "ai-status");
  const conn = usePoll((s) => apiFetch<AIConnection>("GET", "/v1/ai/connection", undefined, s), 30_000, "ai-connection");
  const refresh = () => (status.refresh(), conn.refresh());
  return (
    <>
      <PageHeader crumbs={[{ label: "Settings", to: "/settings/notifications" }]} title="AI" meta={<UpdatedLine at={status.updatedAt} now={now} />} />
      <SettingsTabs current="ai" />
      <p>
        AI investigations read an incident's records and stored data, then report likely causes with evidence. A runner does the work: the built-in runner with the connection below, a watcher
        (<span className="mono">serendip investigate --watch</span>), or the Claude Code plugin.
      </p>
      <StatusSection status={status} now={now} />
      <ConnectionSection conn={conn} access={access} now={now} onChanged={refresh} />
      <LocalModel status={status.data} conn={conn.data} />
      <MaskSection access={access} />
    </>
  );
}

// ---- Runners and the tier ----

function StatusSection({ status, now }: { status: ReturnType<typeof usePoll<AIStatus>>; now: Date }) {
  const s = status.data;
  return (
    <section className="section" aria-labelledby="ai-status">
      <h2 id="ai-status" className="section-title">
        Runners
      </h2>
      {status.error && <RequestError error={status.error} what="AI status" />}
      {!s && !status.error && <LoadingState what="the AI status" />}
      {s && (
        <>
          <p role="status">
            {s.runnerConnected ? <StatusText kind="ok">A runner is connected</StatusText> : <StatusText kind="warn">No runner connected</StatusText>}
          </p>
          {!s.runnerConnected && <p>Investigations wait for a runner, then fail as "no runner" if none takes them.</p>}
          <KeyValueList items={statusFacts(s)} />
          {s.hint && <Notice>{s.hint}</Notice>}
          <h3 className="subsection-title">Watchers seen in the last 10 minutes</h3>
          {(s.watchers ?? []).length === 0 ? (
            <p className="state-body">
              None. A person runs <span className="mono">serendip investigate --watch</span> to lend their own Claude Code to investigations.
            </p>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <caption className="visually-hidden">Watchers seen in the last 10 minutes</caption>
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col">Whose</th>
                    <th scope="col">Version</th>
                    <th scope="col">Scopes</th>
                    <th scope="col">Last seen</th>
                  </tr>
                </thead>
                <tbody>
                  {s.watchers.map((w) => (
                    <tr key={`${w.principal}-${w.name}`}>
                      <td>{w.name}</td>
                      <td>{who(w.actor)}</td>
                      <td className="mono">{w.version ?? ""}</td>
                      <td className="mono">{(w.scopes ?? []).join(", ") || "/"}</td>
                      <td>
                        <time dateTime={w.lastSeen}>{formatAge(w.lastSeen, now)}</time>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/ai" }} />
    </section>
  );
}

function statusFacts(s: AIStatus): Array<[string, ReactNode]> {
  const out: Array<[string, ReactNode]> = [["Hardware tier", tierWords(s)]];
  if (s.hardware) {
    const h = s.hardware;
    out.push(["Best node", `${gib(h.memoryBytes)} memory free, ${(h.cpuMillis / 1000).toFixed(1)} cores, ${h.gpus === 0 ? "no GPU" : `${h.gpus} GPU${h.gpus > 1 ? "s" : ""}${h.gpuMemoryBytes ? `, ${gib(h.gpuMemoryBytes)} free on the largest` : ""}`}`]);
  } else out.push(["Best node", "Not known: the cluster's hardware couldn't be read"]);
  out.push(["Built-in runner", s.builtIn.enabled ? `On, with ${s.builtIn.model ?? "its model"}` : "Off"]);
  return out;
}

// ---- The connection ----

function testWords(t: AIConnectionTest, now: Date): ReactNode {
  const when = formatAge(t.at, now);
  if (t.error)
    return (
      <>
        <StatusText kind="error">Failed</StatusText> {when}: <span className="text-block">{t.error}</span>
      </>
    );
  return (
    <>
      <StatusText kind={t.toolCalls ? "ok" : "warn"}>{t.toolCalls ? "Passed" : "Answered without calling tools"}</StatusText> {when}, in {(t.latencyMs / 1000).toFixed(1)} s
      {!t.toolCalls && ". Investigations need a model that calls tools."}
    </>
  );
}

function ConnectionSection({ conn, access, now, onChanged }: { conn: ReturnType<typeof usePoll<AIConnection>>; access: Access; now: Date; onChanged: () => void }) {
  const [open, setOpen] = useState<"edit" | "test">();
  const c = conn.data;
  const canWrite = access.can(aiActions.connectionWrite);
  return (
    <section className="section" aria-labelledby="ai-connection">
      <div className="pipeline-head">
        <h2 id="ai-connection" className="section-title">
          Built-in runner's connection
        </h2>
        {c && !open && (
          <span className="form-actions">
            <Guarded allowed={canWrite} label="Edit connection" reason={ownerOnly}>
              <button type="button" className="button" onClick={() => setOpen("edit")}>
                Edit connection
              </button>
            </Guarded>
            {c.spec.baseURL && (
              <Guarded allowed={canWrite} label="Test connection" reason={ownerOnly}>
                <button type="button" className="button" onClick={() => setOpen("test")}>
                  Test connection
                </button>
              </Guarded>
            )}
          </span>
        )}
      </div>
      {conn.error && <RequestError error={conn.error} what="AI connection" />}
      {!c && !conn.error && <LoadingState what="the connection" />}
      {c && open === "edit" && <ConnectionForm c={c} onDone={() => (setOpen(undefined), onChanged())} onCancel={() => setOpen(undefined)} />}
      {c && open === "test" && (
        <ActionConfirm<AIConnection> label="Test the connection" request={{ method: "POST", path: "/v1/ai/connection/test" }} confirm="Test connection" busyLabel="Testing…" onDone={() => (setOpen(undefined), onChanged())} onCancel={() => setOpen(undefined)}>
          <p>Sends one short request to the model, asking it to call a tool, and records how it went. It can take up to a minute.</p>
        </ActionConfirm>
      )}
      {c && open !== "edit" && (
        <KeyValueList
          items={[
            ["State", c.spec.enabled ? "On" : "Off"],
            ["Endpoint", c.spec.baseURL ? <span className="mono">{c.spec.baseURL}</span> : "Not set"],
            ["Model", c.spec.model ? <span className="mono">{c.spec.model}</span> : "Not set"],
            ["API key", c.spec.apiKeySecret ? <Link to={`/secrets/${encodeURIComponent(c.spec.apiKeySecret)}`}>Secret {c.spec.apiKeySecret}</Link> : "None"],
            ["Context", `${c.spec.contextTokens || 16384} tokens`],
            ["Time limit", `${c.spec.timeoutMinutes || 30} minutes a run`],
            ["Set by", c.spec.source === "package" ? "The local-model package" : "A person"],
            ["Last test", c.status.lastTest ? testWords(c.status.lastTest, now) : "Not tested"],
          ]}
        />
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/ai/connection" }} />
    </section>
  );
}

function ConnectionForm({ c, onDone, onCancel }: { c: AIConnection; onDone: () => void; onCancel: () => void }) {
  const [enabled, setEnabled] = useState(c.spec.enabled);
  const [baseURL, setBaseURL] = useState(c.spec.baseURL ?? "");
  const [model, setModel] = useState(c.spec.model ?? "");
  const [secret, setSecret] = useState(c.spec.apiKeySecret ?? "");
  const [context, setContext] = useState(c.spec.contextTokens ? String(c.spec.contextTokens) : "");
  const [timeout, setTimeoutText] = useState(c.spec.timeoutMinutes ? String(c.spec.timeoutMinutes) : "");
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "ai-secrets");
  const w = useWrite();
  const num = (v: string) => (v.trim() && Number.isInteger(Number(v)) ? Number(v) : undefined);
  const spec: AIConnectionSpec = {
    enabled,
    ...(baseURL.trim() ? { baseURL: baseURL.trim() } : {}),
    ...(model.trim() ? { model: model.trim() } : {}),
    ...(secret ? { apiKeySecret: secret } : {}),
    ...(num(context) !== undefined ? { contextTokens: num(context)! } : {}),
    ...(num(timeout) !== undefined ? { timeoutMinutes: num(timeout)! } : {}),
    ...(c.spec.source ? { source: c.spec.source } : {}),
  };
  const body = { metadata: { resourceVersion: c.metadata.resourceVersion ?? 0 }, spec };
  const secretOptions = [{ value: "", label: "No key" }, ...(secrets.data ?? []).map((s) => ({ value: s.metadata.id, label: s.metadata.name }))];
  if (secret && !secretOptions.some((o) => o.value === secret)) secretOptions.push({ value: secret, label: secret });
  function submit(e: FormEvent) {
    e.preventDefault();
    void w.run("PUT", "/v1/ai/connection", body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="AI connection">
      {c.spec.source === "package" && <Notice>The local-model package set this connection. Changes here are kept until the package is removed.</Notice>}
      <label className="checkbox">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        On: the built-in runner takes investigations
      </label>
      <TextField id="ai-base-url" label="Endpoint" hint="An OpenAI-compatible base URL, such as http://192.168.1.20:8080/v1. No credentials in it." mono value={baseURL} onChange={(e) => setBaseURL(e.target.value)} />
      <TextField id="ai-model" label="Model" mono value={model} maxLength={256} onChange={(e) => setModel(e.target.value)} />
      <SelectField id="ai-key" label="API key" hint="A Secret holding the key. The server reads it for you, so you need to be allowed to read its value." options={secretOptions} value={secret} onChange={(e) => setSecret(e.target.value)} />
      <div className="form-row">
        <TextField id="ai-context" label="Context, in tokens" hint="16384 by default." inputMode="numeric" value={context} onChange={(e) => setContext(e.target.value)} />
        <TextField id="ai-timeout" label="Time limit, in minutes" hint="30 by default, at most 240." inputMode="numeric" value={timeout} onChange={(e) => setTimeoutText(e.target.value)} />
      </div>
      {w.failure && <Failure error={w.failure} what="The connection wasn't saved." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Saving…" : "Save connection"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path: "/v1/ai/connection", body }} />
    </form>
  );
}

// ---- The local-model package ----

function LocalModel({ status, conn }: { status: AIStatus | undefined; conn: AIConnection | undefined }) {
  const packages = usePoll((s) => listPackages(s), 60_000, "packages");
  const instances = usePoll((s) => apiList<ProviderInstance>("/v1/provider-instances", s), 30_000, "provider-instances");
  const pkg = packages.data?.find((p) => p.capability === "inference");
  const installed = pkg && instances.data?.some((i) => i.spec.providerId === pkg.provider);
  return (
    <section className="section" aria-labelledby="ai-local-model">
      <h2 id="ai-local-model" className="section-title">
        Local model
      </h2>
      {!packages.data && !packages.error && <LoadingState what="the packages" />}
      {packages.data && !pkg && <p className="state-body">This server offers no local-model package.</p>}
      {pkg && (
        <>
          <p>{pkg.description}</p>
          <KeyValueList
            items={[
              ["Package", <span className="mono">{pkg.provider}</span>],
              ["Installed", installed === undefined ? "Checking…" : installed ? "Yes" : "No"],
              ["Offered here", pkg.installable === false ? `No: ${pkg.notInstallable ?? "it doesn't fit this hardware"}` : status?.tier === "tooSmall" ? "No: the hardware is too small" : "Yes"],
              ["Connection", conn?.spec.source === "package" ? "Points at the installed local model" : "Set by a person, not the package"],
            ]}
          />
          <p>
            <Link to="/packages">Install or remove it on the Packages page</Link>, which shows what it costs.
          </p>
        </>
      )}
    </section>
  );
}

// ---- Masking ----

const classes: Array<{ key: keyof AISettings["spec"]["mask"]; label: string; hint: string }> = [
  { key: "emails", label: "Email addresses", hint: "Shown to the model as [email]." },
  { key: "publicIPs", label: "Public IP addresses", hint: "Shown as [ip]. Private, loopback, link-local and shared addresses are never masked." },
  { key: "tokens", label: "Tokens", hint: "JWTs, Bearer values, cloud and Git hosting keys, and private-key blocks, shown as [token]." },
];

function MaskSection({ access }: { access: Access }) {
  const settings = usePoll((s) => apiFetch<AISettings>("GET", "/v1/ai/settings", undefined, s), 60_000, "ai-settings");
  const [editing, setEditing] = useState(false);
  const s = settings.data;
  return (
    <section className="section" aria-labelledby="ai-masking">
      <div className="pipeline-head">
        <h2 id="ai-masking" className="section-title">
          Masking
        </h2>
        {s && !editing && (
          <Guarded allowed={access.can(aiActions.settingsWrite)} label="Edit masking" reason={ownerOnly}>
            <button type="button" className="button" onClick={() => setEditing(true)}>
              Edit masking
            </button>
          </Guarded>
        )}
      </div>
      <p>Secret values are always masked before anything reaches a model. These classes are masked too while they're on.</p>
      {settings.error && <RequestError error={settings.error} what="AI settings" />}
      {!s && !settings.error && <LoadingState what="the masking settings" />}
      {s && editing && <MaskForm s={s} onDone={() => (setEditing(false), settings.refresh())} onCancel={() => setEditing(false)} />}
      {s && !editing && <KeyValueList items={classes.map((c) => [c.label, s.spec.mask[c.key] ? "Masked" : "Not masked"] as [string, ReactNode])} />}
      <ApiEquivalent request={{ method: "GET", path: "/v1/ai/settings" }} />
    </section>
  );
}

function MaskForm({ s, onDone, onCancel }: { s: AISettings; onDone: () => void; onCancel: () => void }) {
  const [mask, setMask] = useState(s.spec.mask);
  const w = useWrite();
  const body = { metadata: { resourceVersion: s.metadata.resourceVersion ?? 0 }, spec: { mask } };
  function submit(e: FormEvent) {
    e.preventDefault();
    void w.run("PUT", "/v1/ai/settings", body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label="Masking">
      {classes.map((c) => (
        <div key={c.key} className="field">
          <label className="checkbox">
            <input type="checkbox" checked={mask[c.key]} onChange={(e) => setMask({ ...mask, [c.key]: e.target.checked })} aria-describedby={`mask-${c.key}-hint`} />
            {c.label}
          </label>
          <span id={`mask-${c.key}-hint`} className="field-hint">
            {c.hint}
          </span>
        </div>
      ))}
      {w.failure && <Failure error={w.failure} what="The masking settings weren't saved." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Saving…" : "Save masking"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path: "/v1/ai/settings", body }} />
    </form>
  );
}
