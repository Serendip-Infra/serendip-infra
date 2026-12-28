import { useState } from "react";
import { ApiError, apiFetch, apiList, isShown, type NetworkError } from "../api/client";
import type { Allowance, ChannelListItem, ChannelType, Heartbeat, HeartbeatSpec, NotificationChannel, NotificationChannelSpec, Project, Secret, Severity, SMTPServer, SMTPServerSpec, TelegramChat } from "../api/types";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { DialogForm } from "../components/DialogForm";
import { SelectField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { More } from "../components/Menu";
import { Expand } from "../components/Small";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { alertActions, channelTarget, channelTypeWord, isPlatformChannel, severities, severityWord } from "../lib/alerts";
import { navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { dnsLabelError, Failure } from "./common";
import { SettingsTabs } from "./SettingsTabs";
import { scrollable } from "../lib/scrollable";

// Settings › Notifications (spec 024 plan decision 14): channels, SMTP
// servers and the heartbeat. Every credential is a Secret, chosen here by
// name; its value is never read or shown (secretSet only), and the console
// never calls /v1/secrets/{id}/value. The Telegram "Find chat" step asks
// the server to read the bot token for the caller and answers chats only.

const enc = encodeURIComponent;

/** Alert content leaves the laptop (RP-070): said wherever a destination is set. */
function LeavesNotice() {
  return (
    <Notice>
      <p>Alerts sent here leave this machine, with app and project names. Choose a service you trust.</p>
    </Notice>
  );
}

/** "Value stored" or "No value yet", for a Secret a resource names. Never the value. */
export function SecretSetText({ set }: { set: boolean | undefined }) {
  if (set === undefined) return <StatusText kind="unknown">Unknown</StatusText>;
  return set ? <StatusText kind="ok">Value stored</StatusText> : <StatusText kind="warn">No value yet</StatusText>;
}

/** A Secret picker: names only. */
function SecretField({ id, label, hint, value, secrets, onChange, error }: { id: string; label: string; hint?: string; value: string; secrets: Secret[] | undefined; onChange: (v: string) => void; error?: string | undefined }) {
  const options = [{ value: "", label: secrets === undefined ? "Loading secrets…" : "Choose a Secret" }, ...(secrets ?? []).map((s) => ({ value: s.metadata.id, label: s.metadata.name }))];
  if (value && !(secrets ?? []).some((s) => s.metadata.id === value)) options.push({ value, label: value });
  return <SelectField id={id} label={label} {...(hint ? { hint } : {})} value={value} onChange={(e) => onChange(e.target.value)} options={options} {...(error ? { error } : {})} />;
}

/** An allowance's checkbox and reason, shown only to Owners (the action is in Contributor's NotActions). */
function AllowanceField({ id, label, hint, value, onChange, error }: { id: string; label: string; hint: string; value: Allowance | undefined; onChange: (v: Allowance | undefined) => void; error?: string | undefined }) {
  return (
    <div className="rows">
      <label className="checkbox">
        <input type="checkbox" checked={value !== undefined} onChange={(e) => onChange(e.target.checked ? { reason: "" } : undefined)} />
        {label}
      </label>
      {value !== undefined && <TextField id={id} label="Why it's allowed" hint={hint} value={value.reason} maxLength={500} onChange={(e) => onChange({ reason: e.target.value })} {...(error ? { error } : {})} />}
    </div>
  );
}

/** One request and its failure, for test sends and Find chat. */
function useSend<T>() {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: true; value: T } | { ok: false; error: ApiError | NetworkError }>();
  async function run(path: string, done?: () => void) {
    setBusy(true);
    setResult(undefined);
    try {
      // A test send can take 30 s (an SMTP exchange); the server gives it 40.
      setResult({ ok: true, value: await apiFetch<T>("POST", path, undefined, undefined, 45_000) });
    } catch (err) {
      if (isShown(err)) setResult({ ok: false, error: err });
    } finally {
      setBusy(false);
      done?.();
    }
  }
  return { busy, result, run };
}

/** A test send's answer in words: 422 is the address check, 502 the receiver. */
function SendResult({ result }: { result: { ok: true } | { ok: false; error: ApiError | NetworkError } | undefined }) {
  if (!result) return null;
  if (result.ok) return <p className="field-hint" role="status"><StatusText kind="ok">Sent</StatusText> Accepted by the receiver; check that it arrived.</p>;
  const e = result.error;
  const why = e instanceof ApiError && e.status === 422 ? "The destination was refused by Serendip's address rules." : e instanceof ApiError && e.status === 502 ? "The receiver failed." : e instanceof ApiError && e.status === 503 ? "There's no sender: no cluster is configured." : "";
  return <Failure error={e} what={why} />;
}

// ---- Channels ----

interface ChannelState {
  name: string;
  owner: string; // "" for the platform, else a Project ID
  type: ChannelType;
  minSeverity: Severity;
  isDefault: boolean;
  chatId: string;
  botTokenSecretId: string;
  smtpServerId: string;
  to: string;
  urlInSecret: boolean;
  url: string;
  urlSecretId: string;
  host: string;
  signingSecretId: string;
  allowPrivate: Allowance | undefined;
  allowPlain: Allowance | undefined;
}

function channelState(c: NotificationChannel | undefined, owner: string): ChannelState {
  const s = c?.spec;
  return {
    name: c?.metadata.name ?? "",
    owner,
    type: s?.type ?? "telegram",
    minSeverity: s?.minSeverity ?? "info",
    isDefault: s?.default ?? false,
    chatId: s?.telegram?.chatId ?? "",
    botTokenSecretId: s?.telegram?.botTokenSecretId ?? "",
    smtpServerId: s?.email?.smtpServerId ?? "",
    to: (s?.email?.to ?? []).join(", "),
    urlInSecret: Boolean(s?.webhook?.urlSecretId),
    url: s?.webhook?.url ?? "",
    urlSecretId: s?.webhook?.urlSecretId ?? "",
    host: s?.webhook?.host ?? "",
    signingSecretId: s?.webhook?.signingSecretId ?? "",
    allowPrivate: s?.allowPrivateDestination,
    allowPlain: s?.allowPlainHTTP,
  };
}

function toChannelSpec(s: ChannelState): NotificationChannelSpec {
  const spec: NotificationChannelSpec = { type: s.type, minSeverity: s.minSeverity, default: s.isDefault };
  if (s.type === "telegram") spec.telegram = { chatId: s.chatId.trim(), botTokenSecretId: s.botTokenSecretId };
  if (s.type === "email")
    spec.email = {
      smtpServerId: s.smtpServerId.trim(),
      to: s.to
        .split(",")
        .map((x) => x.trim())
        .filter(Boolean),
    };
  if (s.type === "webhook")
    spec.webhook = s.urlInSecret
      ? { urlSecretId: s.urlSecretId, host: s.host.trim(), ...(s.signingSecretId ? { signingSecretId: s.signingSecretId } : {}) }
      : { url: s.url.trim(), ...(s.signingSecretId ? { signingSecretId: s.signingSecretId } : {}) };
  if (s.allowPrivate) spec.allowPrivateDestination = { reason: s.allowPrivate.reason.trim() };
  if (s.allowPlain) spec.allowPlainHTTP = { reason: s.allowPlain.reason.trim() };
  return spec;
}

export function validateChannel(s: ChannelState, creating: boolean): Record<string, string> {
  const e: Record<string, string> = {};
  if (creating) {
    const n = dnsLabelError(s.name.trim(), "name");
    if (n) e.name = n;
  }
  if (s.type === "telegram") {
    if (!s.botTokenSecretId) e.botTokenSecretId = "Choose the Secret holding the bot token.";
    if (!/^-?\d+$|^@[A-Za-z0-9_]{5,}$/.test(s.chatId.trim())) e.chatId = "A chat ID (a number, negative for groups) or a public channel's @name. Use Find chat.";
  }
  if (s.type === "email") {
    if (!s.smtpServerId.trim()) e.smtpServerId = "Choose an email server.";
    const to = s.to.split(",").map((x) => x.trim()).filter(Boolean);
    if (to.length === 0 || to.length > 20) e.to = "One to 20 addresses, separated by commas.";
    else if (to.some((a) => !/^[^\s@]+@[^\s@]+$/.test(a))) e.to = "Each address looks like name@example.com.";
  }
  if (s.type === "webhook") {
    if (s.urlInSecret) {
      if (!s.urlSecretId) e.urlSecretId = "Choose the Secret holding the URL.";
      if (!/^[A-Za-z0-9.-]+(:\d+)?$/.test(s.host.trim())) e.host = "The URL's host, for example n8n.example.com.";
    } else if (!/^https?:\/\/\S+$/.test(s.url.trim())) e.url = "An https:// URL.";
  }
  if (s.allowPrivate && s.allowPrivate.reason.trim() === "") e.allowPrivate = "Say why this channel may reach a private address.";
  if (s.allowPlain && s.allowPlain.reason.trim() === "") e.allowPlain = "Say why this channel may use plain HTTP.";
  return e;
}

/** Find chat: one getUpdates call, read by the server with the bot token. */
function FindChat({ secretId, onPick }: { secretId: string; onPick: (id: string) => void }) {
  const send = useSend<{ chats: TelegramChat[] }>();
  const path = `/v1/secrets/${secretId}/telegramchats`;
  return (
    <div className="rows">
      <p className="field-hint">Send your bot a message in the chat you want, then press Find chat.</p>
      <div className="form-actions">
        <button type="button" className="button" disabled={!secretId || send.busy} onClick={() => void send.run(`/v1/secrets/${enc(secretId)}/telegramchats`)}>
          {send.busy ? "Asking Telegram…" : "Find chat"}
        </button>
      </div>
      {send.result?.ok === false && <Failure error={send.result.error} what={send.result.error instanceof ApiError && send.result.error.status === 409 ? "" : "No chats were read."} />}
      {send.result?.ok && (send.result.value.chats.length === 0 ? (
        <p className="field-hint" role="status">The bot hasn't seen a message yet. Send it one, then try again.</p>
      ) : (
        <ul className="plain-list" aria-label="Chats the bot has seen">
          {send.result.value.chats.map((c) => (
            <li key={c.id}>
              <button type="button" className="button" onClick={() => onPick(c.id)}>
                Use {c.title || c.id} ({c.type}, {c.id})
              </button>
            </li>
          ))}
        </ul>
      ))}
      {secretId && <ApiEquivalent request={{ method: "POST", path }} />}
    </div>
  );
}

function ChannelForm({ channel, projects, secrets, smtp, onDone, onCancel }: {
  channel?: NotificationChannel;
  projects: Project[] | undefined;
  secrets: Secret[] | undefined;
  smtp: SMTPServer[] | undefined;
  onDone: () => void;
  onCancel: () => void;
}) {
  const creating = channel === undefined;
  const ownerOfChannel = channel?.metadata.ownerRefs?.find((o) => o.kind === "Project")?.id ?? "";
  const [s, setS] = useState(() => channelState(channel, ownerOfChannel));
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const ownerScope = s.owner ? { kind: "Project", id: s.owner } : {};
  const access = usePermissions(channel ? { kind: "NotificationChannel", id: channel.metadata.id } : ownerScope);
  const owner = access.can(alertActions.allowance);
  const update = (p: Partial<ChannelState>) => setS((x) => ({ ...x, ...p }));
  const errors = submitted ? validateChannel(s, creating) : {};
  const err = (k: string) => (errors[k] ? { error: errors[k] } : {});
  const spec = toChannelSpec(s);
  const request: ApiRequest = creating
    ? { method: "POST", path: "/v1/notificationchannels", body: { metadata: { name: s.name.trim(), ...(s.owner ? { ownerRefs: [{ kind: "Project", id: s.owner }] } : {}) }, spec } }
    : { method: "PUT", path: `/v1/notificationchannels/${channel.metadata.id}`, body: { metadata: channel.metadata, spec } };

  async function submit() {
    setSubmitted(true);
    if (Object.keys(validateChannel(s, creating)).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch(request.method as "POST" | "PUT", creating ? request.path : `/v1/notificationchannels/${enc(channel.metadata.id)}`, request.body);
      onDone();
    } catch (er) {
      if (isShown(er)) setFailure(er);
      setBusy(false);
    }
  }

  return (
    <DialogForm
      title={creating ? "New channel" : `Edit ${channel.metadata.name}`}
      submit={creating ? "Create channel" : "Save channel"}
      busyLabel="Saving…"
      busy={busy}
      failure={failure && <Failure error={failure} what="The channel wasn't saved." />}
      request={request}
      onSubmit={() => void submit()}
      onCancel={onCancel}
    >
      {Object.keys(errors).length > 0 && <Notice tone="danger">Some fields need attention. Nothing was sent.</Notice>}
      <LeavesNotice />
      {creating && (
        <div className="form-row">
          <TextField id="ch-name" label="Name" value={s.name} maxLength={63} onChange={(e) => update({ name: e.target.value })} {...err("name")} />
          <SelectField
            id="ch-owner"
            label="Belongs to"
            hint="A Project's channel is for its own rules."
            value={s.owner}
            onChange={(e) => update({ owner: e.target.value })}
            options={[{ value: "", label: "The platform" }, ...(projects ?? []).map((p) => ({ value: p.metadata.id, label: `Project ${p.metadata.name}` }))]}
          />
          <SelectField
            id="ch-type"
            label="Type"
            value={s.type}
            onChange={(e) => update({ type: e.target.value as ChannelType })}
            options={(["telegram", "email", "webhook"] as const).map((t) => ({ value: t, label: channelTypeWord[t] }))}
          />
        </div>
      )}
      {s.type === "telegram" && (
        <>
          <SecretField id="ch-bot" label="Bot token" hint="The Secret holding the token BotFather gave you." value={s.botTokenSecretId} secrets={secrets} onChange={(v) => update({ botTokenSecretId: v })} error={errors.botTokenSecretId} />
          <TextField id="ch-chat" label="Chat ID" mono value={s.chatId} maxLength={64} onChange={(e) => update({ chatId: e.target.value })} {...err("chatId")} />
          <FindChat secretId={s.botTokenSecretId} onPick={(chatId) => update({ chatId })} />
        </>
      )}
      {s.type === "email" && (
        <>
          {smtp ? (
            <SelectField
              id="ch-smtp"
              label="Email server"
              value={s.smtpServerId}
              onChange={(e) => update({ smtpServerId: e.target.value })}
              options={[{ value: "", label: "Choose a server" }, ...smtp.map((x) => ({ value: x.metadata.id, label: `${x.metadata.name} (${x.spec.host})` }))]}
              {...err("smtpServerId")}
            />
          ) : (
            <TextField id="ch-smtp" label="Email server ID" hint="Ask an Owner of the platform for it." mono value={s.smtpServerId} onChange={(e) => update({ smtpServerId: e.target.value })} {...err("smtpServerId")} />
          )}
          <TextField id="ch-to" label="To" hint="Up to 20 addresses, separated by commas." value={s.to} onChange={(e) => update({ to: e.target.value })} {...err("to")} />
        </>
      )}
      {s.type === "webhook" && (
        <>
          <label className="checkbox">
            <input type="checkbox" checked={s.urlInSecret} onChange={(e) => update({ urlInSecret: e.target.checked })} />
            The URL holds a token, so keep it in a Secret
          </label>
          {s.urlInSecret ? (
            <div className="form-row">
              <SecretField id="ch-urlsecret" label="URL" value={s.urlSecretId} secrets={secrets} onChange={(v) => update({ urlSecretId: v })} error={errors.urlSecretId} />
              <TextField id="ch-host" label="Its host" hint="Such as n8n.example.com." mono value={s.host} onChange={(e) => update({ host: e.target.value })} {...err("host")} />
            </div>
          ) : (
            <TextField id="ch-url" label="URL" mono value={s.url} maxLength={2048} onChange={(e) => update({ url: e.target.value })} {...err("url")} />
          )}
          <SecretField
            id="ch-signing"
            label="Signing key (optional)"
            hint="Signs each message, so the receiver can refuse forged ones."
            value={s.signingSecretId}
            secrets={secrets}
            onChange={(v) => update({ signingSecretId: v })}
          />
        </>
      )}
      <div className="form-row">
        <SelectField id="ch-min" label="Minimum severity" hint="Less severe alerts aren't sent here." value={s.minSeverity} onChange={(e) => update({ minSeverity: e.target.value as Severity })} options={[...severities].reverse().map((v) => ({ value: v, label: severityWord[v] }))} />
      </div>
      <label className="checkbox">
        <input type="checkbox" checked={s.isDefault} onChange={(e) => update({ isDefault: e.target.checked })} />
        Default: used by rules that name no channel
      </label>
      {owner && (
        <fieldset>
          <legend>Allowed exceptions (Owners only)</legend>
          <AllowanceField id="ch-private" label="May reach a private address (on the LAN)" hint="Never this machine itself, or the cluster's own addresses." value={s.allowPrivate} onChange={(v) => update({ allowPrivate: v })} error={errors.allowPrivate} />
          {s.type === "webhook" && <AllowanceField id="ch-plain" label="May use plain HTTP" hint="The body crosses the network unencrypted." value={s.allowPlain} onChange={(v) => update({ allowPlain: v })} error={errors.allowPlain} />}
        </fieldset>
      )}
    </DialogForm>
  );
}

type Open = { kind: "edit" | "delete"; id: string } | { kind: "new" } | undefined;

function ChannelRow({ c, projects, secrets, smtp, open, setOpen, onChanged, now }: {
  c: NotificationChannel;
  projects: Project[] | undefined;
  secrets: Secret[] | undefined;
  smtp: SMTPServer[] | undefined;
  open: Open;
  setOpen: (o: Open) => void;
  onChanged: () => void;
  now: Date;
}) {
  const access = usePermissions({ kind: "NotificationChannel", id: c.metadata.id });
  const test = useSend<{ result: string }>();
  const id = c.metadata.id;
  const project = c.metadata.ownerRefs?.find((o) => o.kind === "Project")?.id;
  const projectName = project ? (projects?.find((p) => p.metadata.id === project)?.metadata.name ?? project) : undefined;
  const secretFields = Object.entries(c.secretSet ?? {});
  const mine = open && open.kind !== "new" && open.id === id;
  const no = (what: string) => (allowed: boolean | undefined) => (allowed ? undefined : allowed === undefined ? "Checking your access…" : `Your roles don't allow ${what} this channel.`);
  const missing = secretFields.filter(([, set]) => !set).map(([field]) => secretFieldWord(field).toLowerCase());
  return (
    <>
      <tr>
        <td>
          {c.metadata.name}
          <span className="cell-detail">
            {channelTypeWord[c.spec.type] ?? c.spec.type}, {projectName ? `project ${projectName}` : "whole platform"}
          </span>
          {c.spec.default && <span className="cell-detail">Default</span>}
        </td>
        <td>
          {channelTarget(c)}
          {(c.spec.minSeverity ?? "info") !== "info" && <span className="cell-detail">{severityWord[c.spec.minSeverity!]} and worse</span>}
          {missing.length > 0 && <StatusText kind="warn">{`Its ${missing.join(" and ")} has no value yet`}</StatusText>}
          {c.spec.allowPrivateDestination && <span className="cell-detail">Private address allowed: {c.spec.allowPrivateDestination.reason}</span>}
          {c.spec.allowPlainHTTP && <span className="cell-detail">Plain HTTP allowed: {c.spec.allowPlainHTTP.reason}</span>}
        </td>
        <td>
          {c.status.lastTest ? (
            <>
              {c.status.lastTestResult ?? "Sent"}
              <span className="cell-detail">{formatAge(c.status.lastTest, now)}</span>
            </>
          ) : (
            "Never"
          )}
        </td>
        <td>
          <div className="page-actions">
            <Guarded allowed={access.can(alertActions.channelTest)} label="Send a test" reason="Your roles don't allow test sends to this channel.">
              <button type="button" className="button" aria-label={`Send a test to ${c.metadata.name}`} disabled={test.busy} onClick={() => void test.run(`/v1/notificationchannels/${enc(id)}/test`, onChanged)}>
                {test.busy ? "Sending…" : "Send a test"}
              </button>
            </Guarded>
            <More
              of={c.metadata.name}
              items={[
                { label: "Edit", onSelect: () => setOpen({ kind: "edit", id }), reason: no("changing")(access.can(alertActions.channelWrite)) },
                { label: "Delete channel", danger: true, onSelect: () => setOpen({ kind: "delete", id }), reason: no("deleting")(access.can(alertActions.channelDelete)) },
              ]}
            />
          </div>
        </td>
      </tr>
      {(test.busy || test.result || mine) && (
        <tr>
          <td colSpan={4}>
            <SendResult result={test.result} />
            {(test.busy || test.result) && <ApiEquivalent request={{ method: "POST", path: `/v1/notificationchannels/${id}/test` }} />}
            {mine && open.kind === "edit" && <ChannelForm channel={c} projects={projects} secrets={secrets} smtp={smtp} onDone={() => (setOpen(undefined), onChanged())} onCancel={() => setOpen(undefined)} />}
            {mine && open.kind === "delete" && (
              <DeleteConfirm
                target={{ kind: "NotificationChannel", id, name: c.metadata.name }}
                cascade={false}
                noun="channel"
                note="A channel a rule still names can't be deleted: take it off those rules first."
                onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : (setOpen(undefined), onChanged()))}
                onCancel={() => setOpen(undefined)}
              />
            )}
          </td>
        </tr>
      )}
    </>
  );
}

function secretFieldWord(field: string): string {
  const words: Record<string, string> = {
    botTokenSecretId: "Bot token",
    urlSecretId: "URL",
    signingSecretId: "Signing key",
    usernameSecretId: "Username",
    passwordSecretId: "Password",
  };
  return words[field] ?? field;
}

function Channels({ projects, secrets, smtp }: { projects: Project[] | undefined; secrets: Secret[] | undefined; smtp: SMTPServer[] | undefined }) {
  const channels = usePoll((s) => apiList<ChannelListItem>("/v1/notificationchannels", s), 30_000, "settings-channels");
  const [open, setOpen] = useState<Open>();
  const now = useNow();
  const readable = (channels.data ?? []).filter((c): c is NotificationChannel => !isPlatformChannel(c));
  const platform = (channels.data ?? []).filter(isPlatformChannel);
  return (
    <section className="section" aria-labelledby="set-channels">
      <div className="pipeline-head">
        <h2 id="set-channels" className="section-title">
          Channels
        </h2>
        <button type="button" className="button" onClick={() => setOpen({ kind: "new" })} disabled={open?.kind === "new"}>
          New channel
        </button>
      </div>
      <p className="state-body">Where alerts are sent: Telegram, email or a webhook.</p>
      {open?.kind === "new" && <ChannelForm projects={projects} secrets={secrets} smtp={smtp} onDone={() => (setOpen(undefined), channels.refresh())} onCancel={() => setOpen(undefined)} />}
      {channels.error ? (
        <RequestError error={channels.error} what="channels" />
      ) : !channels.data ? (
        <LoadingState what="channels" />
      ) : channels.data.length === 0 ? (
        <EmptyState title="No channels yet">Alerts show here in the console, but nobody is told.</EmptyState>
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Channels">
            <thead>
              <tr>
                <th scope="col">Channel</th>
                <th scope="col">Sends to</th>
                <th scope="col">Last test</th>
                <th scope="col">
                  <span className="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {readable.map((c) => (
                <ChannelRow key={c.metadata.id} c={c} projects={projects} secrets={secrets} smtp={smtp} open={open} setOpen={setOpen} onChanged={channels.refresh} now={now} />
              ))}
              {platform.map((c) => (
                <tr key={c.metadata.id}>
                  <td>
                    {c.metadata.name}
                    <span className="cell-detail">{channelTypeWord[c.spec.type] ?? c.spec.type}, whole platform</span>
                  </td>
                  <td colSpan={3}>Your rules can use it. Its settings are shown to platform readers only.</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/notificationchannels" }} />
    </section>
  );
}

// ---- SMTP servers ----

function SMTPForm({ server, secrets, onDone, onCancel }: { server?: SMTPServer; secrets: Secret[] | undefined; onDone: () => void; onCancel: () => void }) {
  const creating = server === undefined;
  const [name, setName] = useState(server?.metadata.name ?? "");
  const [spec, setSpec] = useState<SMTPServerSpec>(server?.spec ?? { host: "smtp.gmail.com", port: 587, tls: "starttls", from: "", usernameSecretId: "", passwordSecretId: "" });
  const [port, setPort] = useState(String(server?.spec.port ?? 587));
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const body = { ...spec, host: spec.host.trim(), from: spec.from.trim(), port: Number(port) };
  const e: Record<string, string> = {};
  if (submitted) {
    if (creating) {
      const n = dnsLabelError(name.trim(), "name");
      if (n) e.name = n;
    }
    if (!/^[A-Za-z0-9.-]+$/.test(body.host)) e.host = "A host name, for example smtp.gmail.com.";
    if (!Number.isInteger(body.port) || body.port < 1 || body.port > 65535) e.port = "A port, usually 587 (STARTTLS) or 465 (TLS).";
    if (!/^[^\s@]+@[^\s@]+$/.test(body.from)) e.from = "The sender address, for example alerts@example.com.";
    if (!body.usernameSecretId) e.usernameSecretId = "Choose the Secret holding the username.";
    if (!body.passwordSecretId) e.passwordSecretId = "Choose the Secret holding the password.";
  }
  const request: ApiRequest = creating ? { method: "POST", path: "/v1/smtpservers", body: { metadata: { name: name.trim() }, spec: body } } : { method: "PUT", path: `/v1/smtpservers/${server.metadata.id}`, body: { metadata: server.metadata, spec: body } };
  async function submit() {
    setSubmitted(true);
    // Validation runs on the next render too; this repeats it for the click.
    const ok = (!creating || !dnsLabelError(name.trim(), "name")) && /^[A-Za-z0-9.-]+$/.test(body.host) && /^[^\s@]+@[^\s@]+$/.test(body.from) && body.usernameSecretId && body.passwordSecretId && Number.isInteger(body.port) && body.port >= 1 && body.port <= 65535;
    if (!ok) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch(request.method as "POST" | "PUT", creating ? request.path : `/v1/smtpservers/${enc(server.metadata.id)}`, request.body);
      onDone();
    } catch (er) {
      if (isShown(er)) setFailure(er);
      setBusy(false);
    }
  }
  return (
    <DialogForm
      title={creating ? "New email server" : `Edit ${server.metadata.name}`}
      submit={creating ? "Create email server" : "Save email server"}
      busyLabel="Saving…"
      busy={busy}
      failure={failure && <Failure error={failure} what="The server wasn't saved." />}
      request={request}
      onSubmit={() => void submit()}
      onCancel={onCancel}
    >
      <Expand title="Which one can I use?">
        <ul>
          <li>Gmail, with 2-Step Verification and an app password: smtp.gmail.com, about 500 messages a day.</li>
          <li>A relay such as Brevo: smtp-relay.brevo.com, 300 a day free. It needs a domain you own, or mail lands in spam.</li>
        </ul>
      </Expand>
      {creating && <TextField id="smtp-name" label="Name" value={name} maxLength={63} onChange={(ev) => setName(ev.target.value)} {...(e.name ? { error: e.name } : {})} />}
      <div className="form-row">
        <TextField id="smtp-host" label="Host" mono value={spec.host} onChange={(ev) => setSpec({ ...spec, host: ev.target.value })} {...(e.host ? { error: e.host } : {})} />
        <TextField id="smtp-port" label="Port" inputMode="numeric" value={port} onChange={(ev) => setPort(ev.target.value)} {...(e.port ? { error: e.port } : {})} />
        <SelectField
          id="smtp-tls"
          label="Encryption"
          hint="The password is only ever sent encrypted."
          value={spec.tls}
          onChange={(ev) => setSpec({ ...spec, tls: ev.target.value as SMTPServerSpec["tls"] })}
          options={[
            { value: "starttls", label: "STARTTLS (usually 587)" },
            { value: "implicit", label: "TLS (usually 465)" },
          ]}
        />
      </div>
      <TextField id="smtp-from" label="From" value={spec.from} onChange={(ev) => setSpec({ ...spec, from: ev.target.value })} {...(e.from ? { error: e.from } : {})} />
      <div className="form-row">
        <SecretField id="smtp-user" label="Username" value={spec.usernameSecretId} secrets={secrets} onChange={(v) => setSpec({ ...spec, usernameSecretId: v })} error={e.usernameSecretId} />
        <SecretField id="smtp-pass" label="Password" hint="For Gmail, the app password, not the account's." value={spec.passwordSecretId} secrets={secrets} onChange={(v) => setSpec({ ...spec, passwordSecretId: v })} error={e.passwordSecretId} />
      </div>
    </DialogForm>
  );
}

function SMTPServers({ access, smtp, secrets, onChanged }: { access: Access; smtp: { data: SMTPServer[] | undefined; error: ApiError | NetworkError | undefined }; secrets: Secret[] | undefined; onChanged: () => void }) {
  const [open, setOpen] = useState<Open>();
  return (
    <section className="section" aria-labelledby="set-smtp">
      <div className="pipeline-head">
        <h2 id="set-smtp" className="section-title">
          Email servers
        </h2>
        <Guarded allowed={access.can(alertActions.smtpWrite)} label="New email server" reason="Only an Owner of the whole platform sets these up.">
          <button type="button" className="button" onClick={() => setOpen({ kind: "new" })} disabled={open?.kind === "new"}>
            New email server
          </button>
        </Guarded>
      </div>
      <p className="state-body">Email channels send through one of these (SMTP).</p>
      {open?.kind === "new" && <SMTPForm secrets={secrets} onDone={() => (setOpen(undefined), onChanged())} onCancel={() => setOpen(undefined)} />}
      {smtp.error ? (
        smtp.error instanceof ApiError && smtp.error.status === 403 ? (
          <p className="state-body">Your roles don't allow reading these.</p>
        ) : (
          <RequestError error={smtp.error} what="email servers" />
        )
      ) : !smtp.data ? (
        <LoadingState what="email servers" />
      ) : smtp.data.length === 0 ? (
        <p className="state-body">None yet.</p>
      ) : (
        <ul className="plain-list" aria-label="Email servers">
          {smtp.data.map((x) => {
            const mine = open && open.kind !== "new" && open.id === x.metadata.id;
            return (
              <li key={x.metadata.id} className="panel rows">
                <div className="card-head">
                  <h3 className="subsection-title">{x.metadata.name}</h3>
                  <More
                    of={x.metadata.name}
                    items={[
                      { label: "Edit", onSelect: () => setOpen({ kind: "edit", id: x.metadata.id }), reason: access.can(alertActions.smtpWrite) ? undefined : "Only an Owner of the whole platform changes these." },
                      { label: "Delete email server", danger: true, onSelect: () => setOpen({ kind: "delete", id: x.metadata.id }), reason: access.can(alertActions.smtpDelete) ? undefined : "Only an Owner of the whole platform deletes these." },
                    ]}
                  />
                </div>
                <p>
                  Sends as {x.spec.from} through {x.spec.host}:{x.spec.port}, encrypted.
                </p>
                {!(x.secretSet?.usernameSecretId && x.secretSet?.passwordSecretId) && (
                  <p>
                    Username: <SecretSetText set={x.secretSet?.usernameSecretId} /> Password: <SecretSetText set={x.secretSet?.passwordSecretId} />
                  </p>
                )}
                {mine && open.kind === "edit" && <SMTPForm server={x} secrets={secrets} onDone={() => (setOpen(undefined), onChanged())} onCancel={() => setOpen(undefined)} />}
                {mine && open.kind === "delete" && (
                  <DeleteConfirm
                    target={{ kind: "SMTPServer", id: x.metadata.id, name: x.metadata.name }}
                    cascade={false}
                    noun="email server"
                    note="A server an email channel still uses can't be deleted."
                    onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : (setOpen(undefined), onChanged()))}
                    onCancel={() => setOpen(undefined)}
                  />
                )}
              </li>
            );
          })}
        </ul>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/smtpservers" }} />
    </section>
  );
}

// ---- The heartbeat ----

function HeartbeatForm({ hb, secrets, owner, onDone, onCancel }: { hb: Heartbeat | undefined; secrets: Secret[] | undefined; owner: boolean | undefined; onDone: () => void; onCancel: () => void }) {
  const [spec, setSpec] = useState<HeartbeatSpec>(hb?.spec ?? { urlSecretId: "", host: "hc-ping.com", method: "GET", intervalMinutes: 1 });
  const [interval, setIntervalText] = useState(String(hb?.spec.intervalMinutes ?? 1));
  const [submitted, setSubmitted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const body: HeartbeatSpec = { ...spec, host: spec.host.trim(), intervalMinutes: Number(interval) };
  if (body.allowPrivateDestination) body.allowPrivateDestination = { reason: body.allowPrivateDestination.reason.trim() };
  const check = () => {
    const e: Record<string, string> = {};
    if (!body.urlSecretId) e.url = "Choose the Secret holding the ping URL.";
    if (!/^[A-Za-z0-9.-]+(:\d+)?$/.test(body.host)) e.host = "The URL's host, for example hc-ping.com.";
    if (!Number.isInteger(body.intervalMinutes) || body.intervalMinutes! < 1 || body.intervalMinutes! > 10) e.interval = "Whole minutes, 1 to 10.";
    if (body.allowPrivateDestination && body.allowPrivateDestination.reason === "") e.allow = "Say why the monitor is on a private address.";
    return e;
  };
  const e = submitted ? check() : {};
  const request: ApiRequest = { method: "PUT", path: "/v1/heartbeat", body: { ...(hb ? { metadata: hb.metadata } : {}), spec: body } };
  async function submit() {
    setSubmitted(true);
    if (Object.keys(check()).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch("PUT", "/v1/heartbeat", request.body);
      onDone();
    } catch (er) {
      if (isShown(er)) setFailure(er);
      setBusy(false);
    }
  }
  return (
    <DialogForm
      title={hb ? "Edit the heartbeat" : "Set up a heartbeat"}
      label="Heartbeat settings"
      submit="Save heartbeat"
      busyLabel="Saving…"
      busy={busy}
      failure={failure && <Failure error={failure} what="The heartbeat wasn't saved." />}
      request={request}
      onSubmit={() => void submit()}
      onCancel={onCancel}
    >
      <div className="form-row">
        <SecretField id="hb-url" label="Ping URL" hint="The monitor's ping URL holds its key, so it's a Secret." value={spec.urlSecretId} secrets={secrets} onChange={(v) => setSpec({ ...spec, urlSecretId: v })} error={e.url} />
        <TextField id="hb-host" label="Its host" mono value={spec.host} onChange={(ev) => setSpec({ ...spec, host: ev.target.value })} {...(e.host ? { error: e.host } : {})} />
      </div>
      <div className="form-row">
        <SelectField id="hb-method" label="Method" value={spec.method ?? "GET"} onChange={(ev) => setSpec({ ...spec, method: ev.target.value as "GET" | "POST" })} options={[{ value: "GET", label: "GET" }, { value: "POST", label: "POST, empty body" }]} />
        <TextField id="hb-interval" label="Every, minutes" inputMode="numeric" value={interval} onChange={(ev) => setIntervalText(ev.target.value)} {...(e.interval ? { error: e.interval } : {})} />
      </div>
      {owner && (
        <AllowanceField
          id="hb-private"
          label="The monitor is on a private address, such as another machine here"
          hint="Recorded with the setting."
          value={spec.allowPrivateDestination}
          onChange={(v) => setSpec(v ? { ...spec, allowPrivateDestination: v } : (({ allowPrivateDestination: _, ...rest }) => rest)(spec))}
          error={e.allow}
        />
      )}
    </DialogForm>
  );
}

function HeartbeatSection({ access, secrets }: { access: Access; secrets: Secret[] | undefined }) {
  const hb = usePoll(
    (s) =>
      apiFetch<Heartbeat>("GET", "/v1/heartbeat", undefined, s).catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 404) return null;
        throw err;
      }),
    30_000,
    "settings-heartbeat",
  );
  const [open, setOpen] = useState<"edit" | "delete">();
  const test = useSend<{ result: string }>();
  const now = useNow();
  const h = hb.data ?? undefined;
  const canWrite = access.can(alertActions.heartbeatWrite);
  return (
    <section className="section" aria-labelledby="set-heartbeat">
      <div className="pipeline-head">
        <h2 id="set-heartbeat" className="section-title">
          Heartbeat
        </h2>
      </div>
      <p className="state-body">Serendip pings a monitor outside this machine. If the pings stop, the monitor tells you.</p>
      {hb.error ? (
        hb.error instanceof ApiError && hb.error.status === 403 ? (
          <p className="state-body">Your roles don't allow reading the heartbeat: it's a platform setting.</p>
        ) : (
          <RequestError error={hb.error} what="the heartbeat" />
        )
      ) : hb.data === undefined ? (
        <LoadingState what="the heartbeat" />
      ) : !h ? (
        <>
          <Notice>
            <p>No heartbeat is set. If this machine stops, nobody is told.</p>
          </Notice>
          <Expand title="Which monitor can I use?">
            <p>healthchecks.io's free tier, or Uptime Kuma or Gatus on another machine. It must not run on this one.</p>
          </Expand>
        </>
      ) : (
        <>
          <KeyValueList
            items={[
              ["Pings", `${h.spec.method ?? "GET"} ${h.spec.host}, every ${h.spec.intervalMinutes ?? 1} min`],
              ["Ping URL", <SecretSetText set={h.secretSet?.urlSecretId} />],
              ["Last result", h.status.lastResult ?? "Nothing sent yet"],
              ["Last sent", h.status.lastSent ? `${new Date(h.status.lastSent).toLocaleString()} (${formatAge(h.status.lastSent, now)})` : "Never"],
              ...(h.spec.allowPrivateDestination ? ([["Private address allowed", h.spec.allowPrivateDestination.reason]] as Array<[string, string]>) : []),
            ]}
          />
          <Expand title="Technical details">
            <ConditionsTable conditions={h.status.conditions} now={now} />
          </Expand>
        </>
      )}
      {hb.data !== undefined && (
        <div className="form-actions">
          <Guarded allowed={canWrite} label={h ? "Edit" : "Set up a heartbeat"} reason="Only platform Owners set the heartbeat.">
            <button type="button" className="button" disabled={open !== undefined} onClick={() => setOpen("edit")}>
              {h ? "Edit" : "Set up a heartbeat"}
            </button>
          </Guarded>
          {h && (
            <>
              <Guarded allowed={canWrite} label="Send one now" reason="Only platform Owners test the heartbeat.">
                <button type="button" className="button" disabled={test.busy} onClick={() => void test.run("/v1/heartbeat/test", hb.refresh)}>
                  {test.busy ? "Sending…" : "Send one now"}
                </button>
              </Guarded>
              <More of="the heartbeat" items={[{ label: "Stop the heartbeat", danger: true, onSelect: () => setOpen("delete"), reason: access.can(alertActions.heartbeatDelete) ? undefined : "Only platform Owners stop the heartbeat." }]} />
            </>
          )}
        </div>
      )}
      <SendResult result={test.result} />
      {open === "edit" && <HeartbeatForm hb={h} secrets={secrets} owner={access.can(alertActions.allowance)} onDone={() => (setOpen(undefined), hb.refresh())} onCancel={() => setOpen(undefined)} />}
      {open === "delete" && h && (
        <DeleteConfirm
          target={{ kind: "Heartbeat", id: h.metadata.id, name: h.metadata.name }}
          cascade={false}
          noun="heartbeat"
          path="/v1/heartbeat"
          note="The outside monitor will raise its alarm when the pings stop: pause it there first."
          onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : (setOpen(undefined), hb.refresh()))}
          onCancel={() => setOpen(undefined)}
        />
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/heartbeat" }} />
    </section>
  );
}

/** NotificationsPage: Settings › Notifications. */
export function NotificationsPage() {
  const access = usePermissions({});
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "settings-projects");
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "settings-secrets");
  const smtp = usePoll((s) => apiList<SMTPServer>("/v1/smtpservers", s), 60_000, "settings-smtp");
  return (
    <>
      <PageHeader crumbs={[{ label: "Settings", to: "/settings/notifications" }]} title="Notifications" />
      <SettingsTabs current="notifications" />
      <Channels projects={projects.data} secrets={secrets.data} smtp={smtp.data} />
      <SMTPServers access={access} smtp={smtp} secrets={secrets.data} onChanged={smtp.refresh} />
      <HeartbeatSection access={access} secrets={secrets.data} />
    </>
  );
}
