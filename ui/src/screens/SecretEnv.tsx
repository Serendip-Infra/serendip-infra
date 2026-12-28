import { useState } from "react";
import { apiList } from "../api/client";
import type { Application, ComponentSecretEnv, Condition, Secret } from "../api/types";
import { AddSecretItem, SecretItemActions, SecretItemDialog } from "../components/SecretItem";
import { StatusText, findCondition, type StatusKind } from "../components/Status";
import { usePoll } from "../hooks/usePoll";
import { Link } from "../lib/router";
import { mayBeInScope, nextRowKey, validateDraft, type SecretEnvRow } from "../lib/secretEnv";
import { usualKey } from "../lib/secretValue";
import { scrollable } from "../lib/scrollable";

// Secret variables (spec 026) on the Component and Deployment forms: a
// table of what's named (variable, Secret, key), and a dialog that adds or
// edits one (components/SecretItem), where a value is typed. No value is
// ever read (ui/CLAUDE.md).

const secretPath = (id: string) => `/secrets/${encodeURIComponent(id)}`;

/** The Secret's name, linked to its page; its ID when the caller can't list it. */
export function SecretName({ id, known }: { id: string; known: Secret[] | undefined }) {
  const s = known?.find((x) => x.metadata.id === id);
  return s ? (
    <Link to={secretPath(id)}>{s.metadata.name}</Link>
  ) : (
    <span className="mono" translate="no">
      {`Secret ${id}`}
    </span>
  );
}

/** The Secrets the caller can list, and the Applications to tell which may be in scope. */
export function useSecretChoices() {
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "secretenv-secrets");
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 60_000, "secretenv-apps");
  return { secrets, apps };
}

/** A read-only table of secret variables (variable, Secret, key). */
export function SecretEnvTable({ list, caption }: { list: ComponentSecretEnv[]; caption: string }) {
  const { secrets } = useSecretChoices();
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">Variable</th>
            <th scope="col">Secret</th>
            <th scope="col">Key</th>
          </tr>
        </thead>
        <tbody>
          {list.map((e) => (
            <tr key={e.env}>
              <td className="mono" translate="no">
                {e.env}
              </td>
              <td>
                <SecretName id={e.secret} known={secrets.data} />
              </td>
              <td className="mono" translate="no">
                {e.key}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Where a listed one comes from: the Secret, and the key when it isn't the usual one. */
export function SecretFrom({ id, itemKey, known }: { id: string; itemKey: string; known: Secret[] }) {
  return (
    <>
      <SecretName id={id} known={known} />
      {itemKey !== usualKey && (
        <span className="cell-detail">
          Key{" "}
          <span className="mono" translate="no">
            {itemKey}
          </span>
        </span>
      )}
    </>
  );
}

/** The Secrets a form may choose from, one made in it at once, before the list is read again. */
export function useFormSecrets(projectId: string | undefined) {
  const { secrets, apps } = useSecretChoices();
  const [made, setMade] = useState<Secret[]>([]);
  const listed = secrets.data ?? [];
  const known = [...listed, ...made.filter((m) => !listed.some((s) => s.metadata.id === m.metadata.id))];
  return {
    known,
    choices: known.filter((s) => mayBeInScope(s, projectId, apps.data)),
    unread: secrets.error !== undefined,
    addMade: (s: Secret | undefined) => s && setMade((m) => [...m, s]),
  };
}

/**
 * SecretEnvEditor edits one list of secret variables inside a form: the
 * table, and a dialog that adds or edits one (components/SecretItem). taken
 * names the variables the server would refuse as clashes, with what they
 * are; listErrors are the clashes found at submit, by variable.
 */
export function SecretEnvEditor({
  idPrefix,
  legend,
  hint,
  rows,
  onChange,
  taken,
  projectId,
  listErrors,
}: {
  idPrefix: string;
  legend: string;
  hint: string;
  rows: SecretEnvRow[];
  onChange: (rows: SecretEnvRow[]) => void;
  taken: Map<string, string>;
  projectId: string | undefined;
  listErrors: Record<string, string>;
}) {
  const { known, choices, unread, addMade } = useFormSecrets(projectId);
  const [open, setOpen] = useState<SecretEnvRow | "new">();
  const editing = open === "new" ? undefined : open;

  return (
    <fieldset>
      <legend>{legend}</legend>
      <p className="field-hint">{hint}</p>
      <div className="rows">
        {rows.length > 0 && (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <caption className="visually-hidden">{legend}</caption>
              <thead>
                <tr>
                  <th scope="col">Variable</th>
                  <th scope="col">Secret</th>
                  <th scope="col">
                    <span className="visually-hidden">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.rowKey}>
                    <td>
                      <span className="mono" translate="no">
                        {r.env}
                      </span>
                      {listErrors[r.env] && (
                        <span id={`${idPrefix}-${r.rowKey}-error`} className="field-error">
                          {" "}
                          {listErrors[r.env]}
                        </span>
                      )}
                    </td>
                    <td>
                      <SecretFrom id={r.secret} itemKey={r.key} known={known} />
                    </td>
                    <td>
                      <SecretItemActions what="secret variable" item={{ name: r.env, secret: r.secret, key: r.key }} known={known} projectId={projectId} onEdit={() => setOpen(r)} onRemove={() => onChange(rows.filter((x) => x.rowKey !== r.rowKey))} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <AddSecretItem what="secret variable" onClick={() => setOpen("new")} />
        {open && (
          <SecretItemDialog
            title={editing ? `Edit ${editing.env}` : "Add secret variable"}
            nameLabel="Variable"
            item={editing && { name: editing.env, secret: editing.secret, key: editing.key }}
            projectId={projectId}
            choices={choices}
            check={({ name, ...from }) => {
              const { env, ...e } = validateDraft({ env: name, ...from }, rows.filter((x) => x !== editing), taken);
              return { ...e, ...(env ? { name: env } : {}) };
            }}
            onDone={({ name, ...from }, made) => {
              addMade(made);
              const row = { env: name, ...from, rowKey: editing?.rowKey ?? nextRowKey() };
              onChange(editing ? rows.map((x) => (x === editing ? row : x)) : [...rows, row]);
              setOpen(undefined);
            }}
            onCancel={() => setOpen(undefined)}
          />
        )}
        {unread && <p className="field-hint">The list of secrets couldn't be read. Those already named are kept.</p>}
      </div>
    </fieldset>
  );
}

// SecretEnvDelivered's reasons (core/reconcile/secretenv.go) as the
// console's status words.
const waitingReasons = new Set(["ProviderNotReady", "SecretEnvPending"]);

/** Whether a Deployment's secret variables reached its workload (SecretEnvDelivered). */
export function SecretEnvDelivery({ conditions, count }: { conditions: Condition[] | undefined; count: number }) {
  const c = findCondition(conditions, "SecretEnvDelivered");
  const n = `${count} secret variable${count === 1 ? "" : "s"}`;
  if (!c) return <StatusText kind="unknown">{`${n}, not checked yet`}</StatusText>;
  const kind: StatusKind = c.status === "True" ? "ok" : waitingReasons.has(c.reason ?? "") || c.status === "Unknown" ? "progress" : "error";
  const word = kind === "ok" ? "delivered" : kind === "progress" ? "waiting" : "not delivered";
  const why = c.status === "True" ? "" : `: ${c.message || c.reason || "no reason given"}`;
  return <StatusText kind={kind}>{`${n}, ${word}${why}`}</StatusText>;
}
