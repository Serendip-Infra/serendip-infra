import { useState } from "react";
import { createPortal } from "react-dom";
import type { Scope, Secret } from "../api/types";
import { useSecretUses } from "../hooks/useSecretUses";
import { shownValueRequest, usualKey, valueErrors, valueRow, type ValueRow } from "../lib/secretValue";
import { Dialog } from "./Dialog";
import { DialogForm } from "./DialogForm";
import { SelectField, TextAreaField, TextField } from "./Field";
import { Icon } from "./Icon";
import { NeedsOfficer, SetValue, createSecretRequest, useMakeSecret, useMaySecret } from "./NewSecret";
import { LoadingState, Notice } from "./States";
import { strayHint } from "./SecretValue";

// One secret an app gets, as a variable or a file (journey J5, as the
// person's walk of it asked): its name and its value in one dialog. The
// Secret that keeps the value is made behind it, or an existing one chosen.

/** What an app gets: under which name, and from which key of which Secret. */
export interface SecretItem {
  name: string;
  secret: string;
  key: string;
}
export type SecretItemErrors = Partial<Record<keyof SecretItem, string>>;

/** name, or the first of name-2, name-3 and so on that no Secret has. tries passes over that many. */
export function freeSecretName(name: string, known: Secret[], tries = 0): string {
  const names = [name, ...Array.from({ length: known.length + 10 }, (_, i) => `${name}-${i + 2}`)];
  return names.filter((n) => !known.some((s) => s.metadata.name === n))[tries]!;
}

/** Makes the Secret behind an item, with its value. One this person can't see may have the name: then the next. */
export async function makeNamed(store: Pick<ReturnType<typeof useMakeSecret>, "make">, name: string, known: Secret[], value: ValueRow) {
  let made = await store.make(freeSecretName(name, known), [value]);
  for (let i = 1; made === "taken" && i < 5; i++) made = await store.make(freeSecretName(name, known, i), [value]);
  return made;
}

/** The value typed for a name that has a saved Secret already: it may be the one meant. */
export function SavedAlready({ secret, onUse }: { secret: Secret; onUse: () => void }) {
  return (
    <Notice>
      <p>{secret.metadata.name} is already saved. Use it, or enter a value to keep a separate one.</p>
      <button type="button" className="button" onClick={onUse}>
        Use the saved one
      </button>
    </Notice>
  );
}

/** Adds an item, or edits one: then only where it comes from, since its value is replaced by ReplaceValue. */
export function SecretItemDialog({
  title,
  nameLabel,
  item,
  projectId,
  choices,
  check,
  readsItself = false,
  onDone,
  onCancel,
}: {
  title: string;
  nameLabel: string;
  /** The one edited. */
  item?: SecretItem | undefined;
  projectId: string | undefined;
  choices: Secret[];
  check: (item: SecretItem) => SecretItemErrors;
  /** The app reads it with its own identity, so the person needs no role on it. */
  readsItself?: boolean;
  /** made is the Secret this made. */
  onDone: (item: SecretItem, made?: Secret) => void;
  onCancel: () => void;
}) {
  const scope: Scope = projectId ? { kind: "Project", id: projectId } : {};
  const may = useMaySecret(scope);
  const [name, setName] = useState(item?.name ?? "");
  const [from, setFrom] = useState<"new" | "existing">();
  const [value, setValue] = useState(() => valueRow(usualKey));
  const [secret, setSecret] = useState(item?.secret ?? "");
  const [key, setKey] = useState(item?.key ?? usualKey);
  const [tried, setTried] = useState(false);
  const [crowded, setCrowded] = useState(false);
  const store = useMakeSecret(projectId ? { kind: "Project", id: projectId } : undefined, name.trim());

  const refused = !projectId || may.create === false || may.setValue === false;
  const fresh = !item && !refused && (from ?? "new") === "new";
  // The Secret behind it has its name, or the next free one: the person is never asked for a second name.
  const same = fresh && !store.made ? choices.find((s) => s.metadata.name === name.trim()) : undefined;
  const freeName = () => freeSecretName(name.trim(), choices);
  const errors = check(fresh ? { name: name.trim(), secret: "new", key: usualKey } : { name: name.trim(), secret, key });
  const valueError = fresh ? valueErrors([value])[value.rowKey]?.value : undefined;
  const shown = tried ? errors : {};
  const waiting = fresh && (may.create === undefined || may.setValue === undefined);

  function choose(f: "new" | "existing") {
    setFrom(f);
    setTried(false); // what it asks for now hasn't been tried yet
  }

  async function submit() {
    setTried(true);
    if (store.busy || waiting || Object.keys(errors).length > 0) return;
    if (!fresh) return onDone({ name: name.trim(), secret, key });
    if (valueError) return;
    const made = await makeNamed(store, name.trim(), choices, value);
    if (made === "taken") setCrowded(true);
    else if (made) onDone({ name: name.trim(), secret: made.metadata.id, key: usualKey }, made);
  }

  // On the page's body: it opens from inside an app's form, and a form can't hold another.
  return createPortal(
    <DialogForm
      title={title}
      submit={store.made ? "Store the value" : item ? "Done" : "Add"}
      busyLabel="Storing…"
      busy={store.busy}
      failure={!fresh ? undefined : crowded ? <Notice tone="danger">Other secrets have this name. Choose another.</Notice> : store.failure}
      request={fresh ? [...(store.made ? [] : [createSecretRequest(store.owner, freeName())]), shownValueRequest(store.made?.metadata.id, [value])] : []}
      onSubmit={() => void submit()}
      onCancel={onCancel}
    >
      <TextField id="secret-item-name" label={nameLabel} mono value={name} onChange={(e) => {
          setName(e.target.value);
          setCrowded(false);
        }} {...(shown.name ? { error: shown.name } : {})} disabled={store.busy} required />
      {!item && !refused && (
        <div role="radiogroup" className="rows" aria-label="Its value">
          <label className="checkbox">
            <input type="radio" name="secret-item-from" checked={fresh} onChange={() => choose("new")} disabled={store.busy || store.made !== undefined} />
            New value
          </label>
          <label className="checkbox">
            <input type="radio" name="secret-item-from" checked={!fresh} onChange={() => choose("existing")} disabled={store.busy || store.made !== undefined} />
            One already saved{choices.length > 0 && ` (${choices.length})`}
          </label>
        </div>
      )}
      {!item && may.create === false ? <p className="field-hint">Your roles here don't allow creating a secret.</p> : !item && may.create && may.setValue === false && <NeedsOfficer scope={scope} />}
      {same && !store.busy && (
        <SavedAlready
          secret={same}
          onUse={() => {
            setSecret(same.metadata.id);
            choose("existing");
          }}
        />
      )}
      {fresh ? (
        <>
          <TextAreaField
            id="secret-item-value"
            label="Value"
            concealed
            autoComplete="off"
            autoCorrect="off"
            autoCapitalize="off"
            value={value.value}
            onChange={(e) => setValue({ ...value, value: e.target.value })}
            {...strayHint(value.value)}
            {...(tried && valueError ? { error: valueError } : {})}
            disabled={store.busy}
          />
          <p className="field-hint">You can replace it later, but not see it again.</p>
        </>
      ) : (
        <>
          <SelectField
            id="secret-item-secret"
            label="Secret"
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
            options={[{ value: "", label: "Choose a secret" }, ...(item && !choices.some((s) => s.metadata.id === item.secret) ? [{ value: item.secret, label: `Secret ${item.secret}` }] : []), ...choices.map((s) => ({ value: s.metadata.id, label: s.metadata.name }))]}
            {...(shown.secret ? { error: shown.secret } : {})}
          />
          <TextField id="secret-item-key" label="Key" mono hint={`Which part of the secret: "${usualKey}", unless it has several.`} value={key} onChange={(e) => setKey(e.target.value)} {...(shown.key ? { error: shown.key } : {})} />
          {!readsItself && <p className="field-hint">You need permission to read a secret's value to use it here.</p>}
        </>
      )}
    </DialogForm>,
    document.body,
  );
}

/** Replaces the value behind an item, without leaving the app's form. */
export function ReplaceValue({ secret, itemKey, onClose }: { secret: Secret; itemKey: string; onClose: () => void }) {
  const uses = useSecretUses(secret.metadata.id);
  const title = `Replace the value of ${secret.metadata.name}`;
  if (!uses.asked && !uses.error)
    return createPortal(
      <Dialog title={title} onClose={onClose}>
        <LoadingState what="the apps that use it" />
      </Dialog>,
      document.body,
    );
  // The form may not be saved yet, so its own key may be asked for by nobody.
  const asked = new Map(uses.asked);
  if (!asked.has(itemKey)) asked.set(itemKey, ["This app"]);
  return createPortal(<SetValue secret={secret} stored asked={asked} onDone={onClose} onCancel={onClose} />, document.body);
}

/** What can be done with a listed item. Removing it leaves its Secret. */
export function SecretItemActions({ what, item, known, projectId, onEdit, onRemove }: { /** "secret variable" or "secret file". */ what: string; item: SecretItem; known: Secret[]; projectId: string | undefined; onEdit: () => void; onRemove: () => void }) {
  const [replacing, setReplacing] = useState(false);
  const may = useMaySecret(projectId ? { kind: "Project", id: projectId } : {});
  const secret = known.find((s) => s.metadata.id === item.secret);
  return (
    <div className="item-actions">
      <button type="button" className="link-button" aria-label={`Edit ${what} ${item.name}`} onClick={onEdit}>
        Edit
      </button>
      {secret && may.setValue && (
        <button type="button" className="link-button" aria-label={`Replace the value of ${what} ${item.name}`} onClick={() => setReplacing(true)}>
          Replace value
        </button>
      )}
      <button type="button" className="link-button" aria-label={`Remove ${what} ${item.name} from this form`} onClick={onRemove}>
        Remove
      </button>
      {replacing && secret && <ReplaceValue secret={secret} itemKey={item.key} onClose={() => setReplacing(false)} />}
    </div>
  );
}

/** The one way to add an item. */
export function AddSecretItem({ what, onClick }: { what: string; onClick: () => void }) {
  return (
    <div>
      <button type="button" className="button" onClick={onClick}>
        <Icon name="plus" /> Add {what}
      </button>
    </div>
  );
}
