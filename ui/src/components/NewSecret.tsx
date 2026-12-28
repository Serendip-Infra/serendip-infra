import { useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { apiFetch, ApiError, isShown, NetworkError } from "../api/client";
import type { Scope, Secret } from "../api/types";
import { usePermissions, type Access } from "../hooks/usePermissions";
import { Link } from "../lib/router";
import { accessPath, action } from "../lib/permissions";
import { secretNameError, shownValueRequest, usualKey, valueBody, valueErrors, valuePath, valueRow, writeValue, type ValueRow } from "../lib/secretValue";
import type { ApiRequest } from "./ApiEquivalent";
import { DialogForm } from "./DialogForm";
import { TextField } from "./Field";
import { Icon } from "./Icon";
import { FormFailure, versionConflict } from "./RequestError";
import { SecretValueFields } from "./SecretValue";
import { say } from "./Small";
import { Notice } from "./States";

// Making a Secret and setting its value (spec 035 T034, journey J5). The
// console writes values and never reads one (ui/CLAUDE.md): what's typed is
// in these dialogs' state and in the one request that sends it.

/** Whether the caller may make a Secret at scope, and set the value of one there. */
export function useMaySecret(scope: Scope): { create: ReturnType<Access["can"]>; setValue: ReturnType<Access["can"]> } {
  const { can } = usePermissions(scope);
  return { create: can(action("Secret", "write")), setValue: can(writeValue, true) };
}

/** Values are apart from everything else (ADR 0014): an Owner can't set one either without this role. */
export function NeedsOfficer({ scope }: { scope: Scope }) {
  return (
    <p className="field-hint">
      Only a Secrets Officer can set a value. <Link to={accessPath(scope)}>Access control</Link> gives that role.
    </p>
  );
}

/** The owner's ID and kind, or undefined for the platform's own. */
export type SecretOwner = { kind: "Project" | "Application"; id: string } | undefined;

/** No answer in time: whether it was done isn't known, so it isn't said to have failed. */
const unsure = (err: unknown) => err instanceof NetworkError && !err.unreachable;

/**
 * NewSecret makes a Secret and stores its value: two requests. When the
 * second fails the Secret is there without a value, the dialog says so, and
 * trying again sends only the value. onDone is called once both are done.
 */
export function NewSecret({ owner, withValue = true, onDone, onCancel }: { owner: SecretOwner; /** False for someone who may make one but not set values. */ withValue?: boolean; onDone: (made: Secret, keys: string[]) => void; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [rows, setRows] = useState<ValueRow[]>(() => [valueRow(usualKey)]);
  const [taken, setTaken] = useState<string>();
  const [made, setMade] = useState<Secret>();
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ReactNode>();
  const nameError = made ? undefined : (secretNameError(name.trim()) ?? (name.trim() === taken ? "There's already a secret of this name here." : undefined));
  const wrong = withValue ? valueErrors(rows) : {};

  const body = { metadata: { name: name.trim(), ...(owner ? { ownerRefs: [owner] } : {}) }, spec: { path: name.trim() } };
  const create: ApiRequest = { method: "POST", path: "/v1/secrets", body };
  const request = [...(made ? [] : [create]), ...(withValue ? [shownValueRequest(made?.metadata.id, rows)] : [])];

  async function submit() {
    setTried(true);
    if (busy || nameError || Object.keys(wrong).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    let secret = made;
    try {
      if (!secret) {
        secret = await apiFetch<Secret>("POST", create.path, body);
        setMade(secret);
      }
      if (withValue) secret = await apiFetch<Secret>("POST", valuePath(secret.metadata.id), valueBody(rows));
      say(`${secret.metadata.name} created`);
      onDone(secret, rows.map((r) => r.key));
    } catch (err) {
      if (!secret && err instanceof ApiError && err.status === 409) setTaken(name.trim());
      else if (isShown(err)) setFailure(secret ? <ValueFailed name={secret.metadata.name} error={err} /> : unsure(err) ? <Notice tone="danger">No answer came, so it may have been created. Look in Secrets.</Notice> : <FormFailure error={err} />);
      setBusy(false);
    }
  }

  // On the page's body: it opens from inside an app's form, and a form can't hold another.
  return createPortal(
    <DialogForm
      title="New secret"
      submit={made ? "Store the value" : withValue ? "Create secret" : "Create without a value"}
      busyLabel={made ? "Storing…" : "Creating…"}
      busy={busy}
      failure={failure}
      request={request}
      onSubmit={() => void submit()}
      onCancel={onCancel}
    >
      <TextField id="new-secret-name" label="Name" value={name} onChange={(e) => setName(e.target.value)} {...(tried && nameError ? { error: nameError } : {})} disabled={busy || made !== undefined} required />
      {withValue ? <SecretValueFields rows={rows} errors={tried ? wrong : {}} onChange={setRows} disabled={busy} /> : <NeedsOfficer scope={owner ?? {}} />}
    </DialogForm>,
    document.body,
  );
}

function ValueFailed({ name, error }: { name: string; error: ApiError | NetworkError }) {
  return (
    <>
      <Notice tone="danger">{unsure(error) ? `${name} was created. No answer came about its value, so store it again.` : `${name} was created, but its value wasn't stored.`}</Notice>
      {!(error instanceof NetworkError) && <FormFailure error={error} />}
    </>
  );
}

/** Renames a Secret. Everything refers to it by its ID, and its path and value stay, so nothing that uses it is touched. */
export function RenameSecret({ secret, onDone, onCancel }: { secret: Secret; onDone: () => void; onCancel: () => void }) {
  const [opened] = useState(secret);
  const old = opened.metadata.name;
  const [name, setName] = useState(old);
  const [taken, setTaken] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ReactNode>();
  const wanted = name.trim();
  const nameError = secretNameError(wanted) ?? (wanted === taken ? "There's already a secret of this name here." : undefined);
  const path = `/v1/secrets/${encodeURIComponent(opened.metadata.id)}`;
  const named = (s: Secret) => ({ ...s, metadata: { ...s.metadata, name: wanted } });
  const stale = (err: unknown) => err instanceof ApiError && err.status === 409 && err.title === versionConflict;

  async function submit() {
    if (busy || nameError) return;
    if (wanted === old) return onCancel();
    setBusy(true);
    setFailure(undefined);
    try {
      // On what it is now: only its name is changed here. A check of its value can come in between, so once more then.
      const send = async () => apiFetch<Secret>("PUT", path, named(await apiFetch<Secret>("GET", path)));
      await send().catch((err) => (stale(err) ? send() : Promise.reject(err)));
      say(`${old} is now ${wanted}`);
      onDone();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && !stale(err)) setTaken(wanted);
      else if (isShown(err)) setFailure(<FormFailure error={err} />);
      setBusy(false);
    }
  }

  return (
    <DialogForm title={`Rename ${old}`} submit="Save name" busyLabel="Saving…" busy={busy} failure={failure} request={{ method: "PUT", path, body: named(opened) }} onSubmit={() => void submit()} onCancel={onCancel}>
      <TextField id="rename-secret" label="Name" value={name} onChange={(e) => setName(e.target.value)} {...(nameError ? { error: nameError } : {})} disabled={busy} required />
      <p className="field-hint">Apps that use it keep it. Nothing restarts.</p>
    </DialogForm>
  );
}

/**
 * SetValue stores a Secret's value, in place of the one it has. A write
 * replaces every key, and the console can't read which there are, so it
 * starts with those apps ask for and says which would go missing.
 */
export function SetValue({ secret, stored, asked, onDone, onCancel }: { secret: Secret; /** It has a value now. */ stored: boolean; /** Each key apps ask for, and the apps. */ asked: Map<string, string[]>; onDone: () => void; onCancel: () => void }) {
  const [rows, setRows] = useState<ValueRow[]>(() => (asked.size > 0 ? [...asked.keys()] : [usualKey]).map(valueRow));
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ReactNode>();
  const wrong = valueErrors(rows);
  const missing = [...asked].filter(([key]) => !rows.some((r) => r.key === key));

  async function submit() {
    setTried(true);
    if (busy || rows.length === 0 || Object.keys(wrong).length > 0) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await apiFetch<Secret>("POST", valuePath(secret.metadata.id), valueBody(rows));
      say("Value stored");
      onDone();
    } catch (err) {
      if (isShown(err)) setFailure(unsure(err) ? <Notice tone="danger">No answer came, so it may have been stored. Storing it again does no harm.</Notice> : <FormFailure error={err} />);
      setBusy(false);
    }
  }

  return (
    <DialogForm
      title={stored ? `Replace the value of ${secret.metadata.name}` : `Set the value of ${secret.metadata.name}`}
      submit={stored ? "Replace value" : "Store value"}
      busyLabel="Storing…"
      busy={busy}
      failure={failure}
      request={shownValueRequest(secret.metadata.id, rows)}
      onSubmit={() => void submit()}
      onCancel={onCancel}
    >
      {stored && (
        <div className="notes">
          <p>Every key is replaced. One you leave out is gone.</p>
          {asked.size > 0 && <p>Apps that get it as a variable restart, one instance at a time.</p>}
        </div>
      )}
      <SecretValueFields rows={rows} errors={tried ? wrong : {}} onChange={setRows} disabled={busy} />
      {missing.map(([key, apps]) => (
        <Notice key={key}>{`${apps.join(", ")} ${apps.length === 1 ? "asks" : "ask"} for ${key}, which isn't here.`}</Notice>
      ))}
    </DialogForm>
  );
}

/**
 * NewSecretHere is New secret beside a form's list of Secrets: what it makes
 * is chosen there, and only once its value is stored.
 */
export function NewSecretHere({ projectId, onMade }: { projectId: string | undefined; onMade: (made: Secret, keys: string[]) => void }) {
  const [open, setOpen] = useState(false);
  const scope: Scope = projectId ? { kind: "Project", id: projectId } : {};
  const may = useMaySecret(scope);
  if (!projectId) return null; // the app's Project isn't known yet
  const ready = may.create && may.setValue;
  return (
    <div>
      <button type="button" className="button" onClick={() => setOpen(true)} disabled={!ready}>
        <Icon name="plus" /> New secret
      </button>
      {may.create === false ? <p className="field-hint">Your roles here don't allow creating a secret.</p> : may.create && may.setValue === false && <NeedsOfficer scope={scope} />}
      {open && (
        <NewSecret
          owner={{ kind: "Project", id: projectId }}
          onDone={(made, keys) => {
            setOpen(false);
            onMade(made, keys);
          }}
          onCancel={() => setOpen(false)}
        />
      )}
    </div>
  );
}
