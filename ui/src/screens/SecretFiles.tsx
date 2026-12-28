import { useState } from "react";
import type { Condition, SecretFile } from "../api/types";
import { TextField } from "../components/Field";
import { AddSecretItem, SecretItemActions, SecretItemDialog } from "../components/SecretItem";
import { StatusText } from "../components/Status";
import { useOptional } from "../hooks/useOptional";
import { availability } from "../lib/health";
import { Link } from "../lib/router";
import { identityWords, nextFileRowKey, secretFilesWords, validateFileDraft, type SecretFileRow } from "../lib/secretFiles";
import { SecretFrom, SecretName, useFormSecrets, useSecretChoices } from "./SecretEnv";
import { scrollable } from "../lib/scrollable";

// Secret files (spec 036) on the Component and Deployment forms: a table
// of what's mounted (file, Secret, key), the directory, and a dialog that
// adds or edits one (components/SecretItem). No value is ever read (ui/CLAUDE.md).

/** A read-only table of secret files (file, Secret, key, and where each comes from when given). */
export function SecretFilesTable({ files, caption }: { files: Array<SecretFile & { from?: "component" | "environment" }>; caption: string }) {
  const { secrets } = useSecretChoices();
  const withFrom = files.some((f) => f.from);
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">File</th>
            <th scope="col">Secret</th>
            <th scope="col">Key</th>
            {withFrom && <th scope="col">Set by</th>}
          </tr>
        </thead>
        <tbody>
          {files.map((f) => (
            <tr key={f.name}>
              <td className="mono" translate="no">
                {f.name}
              </td>
              <td>
                <SecretName id={f.secret} known={secrets.data} />
              </td>
              <td className="mono" translate="no">
                {f.key}
              </td>
              {withFrom && <td>{f.from === "environment" ? "This environment" : "The app"}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Says when the package that mounts secret files isn't there, and where to install it. */
export function SecretFilesPackageNote() {
  const opt = useOptional("secretfiles");
  if (!opt.loaded) return null;
  const state = availability(opt.readiness);
  if (state === "ready") return null;
  const what = state === "installing" ? "is still being installed" : state === "notReady" ? "isn't ready" : state === "removing" ? "is being removed" : "isn't installed";
  return (
    <p className="field-hint">
      The <span className="mono">{opt.packageName}</span> package {what}, so files aren't delivered until it's ready. See <Link to="/packages">Packages</Link>.
    </p>
  );
}

/**
 * SecretFilesEditor edits one list of secret files inside a form: the
 * table, the directory, and a dialog that adds or edits one
 * (components/SecretItem).
 */
export function SecretFilesEditor({
  idPrefix,
  legend,
  hint,
  rows,
  onChange,
  mountPath,
  onMountPath,
  mountHint,
  mountError,
  projectId,
}: {
  idPrefix: string;
  legend: string;
  hint: string;
  rows: SecretFileRow[];
  onChange: (rows: SecretFileRow[]) => void;
  mountPath: string;
  onMountPath: (p: string) => void;
  mountHint: string;
  mountError?: string | undefined;
  projectId: string | undefined;
}) {
  const { known, choices, unread, addMade } = useFormSecrets(projectId);
  const [open, setOpen] = useState<SecretFileRow | "new">();
  const editing = open === "new" ? undefined : open;

  return (
    <fieldset>
      <legend>{legend}</legend>
      <p className="field-hint">{hint}</p>
      <SecretFilesPackageNote />
      <div className="rows">
        {rows.length > 0 && (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <caption className="visually-hidden">{legend}</caption>
              <thead>
                <tr>
                  <th scope="col">File</th>
                  <th scope="col">Secret</th>
                  <th scope="col">
                    <span className="visually-hidden">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.rowKey}>
                    <td className="mono" translate="no">
                      {r.name}
                    </td>
                    <td>
                      <SecretFrom id={r.secret} itemKey={r.key} known={known} />
                    </td>
                    <td>
                      <SecretItemActions what="secret file" item={r} known={known} projectId={projectId} onEdit={() => setOpen(r)} onRemove={() => onChange(rows.filter((x) => x.rowKey !== r.rowKey))} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <AddSecretItem what="secret file" onClick={() => setOpen("new")} />
        {open && (
          <SecretItemDialog
            title={editing ? `Edit ${editing.name}` : "Add secret file"}
            nameLabel="File name"
            item={editing}
            projectId={projectId}
            choices={choices}
            check={(d) => validateFileDraft(d, rows.filter((x) => x !== editing))}
            readsItself
            onDone={(item, made) => {
              addMade(made);
              const row = { ...item, rowKey: editing?.rowKey ?? nextFileRowKey() };
              onChange(editing ? rows.map((x) => (x === editing ? row : x)) : [...rows, row]);
              setOpen(undefined);
            }}
            onCancel={() => setOpen(undefined)}
          />
        )}
        <TextField id={`${idPrefix}-path`} label="Directory" mono hint={mountHint} value={mountPath} onChange={(e) => onMountPath(e.target.value)} {...(mountError ? { error: mountError } : {})} />
        <p className="field-hint">
          The app reads it with its own identity, so you don't need a role on the Secret.
        </p>
        {unread && <p className="field-hint">The list of secrets couldn't be read. Those already named are kept.</p>}
      </div>
    </fieldset>
  );
}

/** Whether a Deployment's secret files reached its pods (SecretFilesDelivered). */
export function SecretFilesDelivery({ conditions, count }: { conditions: Condition[] | undefined; count: number }) {
  const w = secretFilesWords(conditions?.find((c) => c.type === "SecretFilesDelivered"));
  const n = `${count} secret file${count === 1 ? "" : "s"}`;
  return <StatusText kind={w.kind}>{`${n}, ${w.word}${w.why ? `: ${w.why}` : ""}`}</StatusText>;
}

/** Whether a Deployment's identity works (IdentityReady). */
export function IdentityState({ conditions }: { conditions: Condition[] | undefined }) {
  const w = identityWords(conditions?.find((c) => c.type === "IdentityReady"));
  return <StatusText kind={w.kind}>{`On, ${w.word}${w.why ? `: ${w.why}` : ""}`}</StatusText>;
}
