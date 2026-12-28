import { useState } from "react";
import type { Condition, Secret, SecretFile } from "../api/types";
import { SelectField, TextField } from "../components/Field";
import { Icon } from "../components/Icon";
import { NewSecretHere } from "../components/NewSecret";
import { StatusText } from "../components/Status";
import { useOptional } from "../hooks/useOptional";
import { availability } from "../lib/health";
import { Link } from "../lib/router";
import { mayBeInScope } from "../lib/secretEnv";
import { identityWords, nextFileRowKey, secretFilesWords, validateFileDraft, type SecretFileDraft, type SecretFileErrors, type SecretFileRow } from "../lib/secretFiles";
import { SecretName, useSecretChoices } from "./SecretEnv";
import { scrollable } from "../lib/scrollable";

// Secret files (spec 036) on the Component and Deployment forms: a table
// of what's mounted (file, Secret, key), the directory, and a form that
// adds one. Only names pass through here. No value is ever read (ui/CLAUDE.md);
// a new Secret's is typed in a dialog of its own (components/NewSecret).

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
 * table with Remove, the directory, and an add form that picks a Secret
 * from those in scope, then takes the key and the file's name. Changing a
 * file is removing it and adding it again.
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
  const { secrets, apps } = useSecretChoices();
  const [draft, setDraft] = useState<SecretFileDraft>({ secret: "", key: "", name: "" });
  const [errors, setErrors] = useState<SecretFileErrors>({});
  // One made here is offered at once, before the list is read again.
  const [made, setMade] = useState<Secret[]>([]);
  const listed = secrets.data ?? [];
  const known = [...listed, ...made.filter((m) => !listed.some((s) => s.metadata.id === m.metadata.id))];
  const choices = known.filter((s) => mayBeInScope(s, projectId, apps.data));

  function add() {
    const e = validateFileDraft(draft, rows);
    setErrors(e);
    if (Object.keys(e).length > 0) return;
    onChange([...rows, { name: draft.name.trim(), secret: draft.secret, key: draft.key, rowKey: nextFileRowKey() }]);
    setDraft({ secret: "", key: "", name: "" });
  }

  return (
    <fieldset>
      <legend>{legend}</legend>
      <p className="field-hint">{hint}</p>
      <SecretFilesPackageNote />
      <div className="rows">
        {rows.length === 0 ? (
          <p className="field-hint">None yet.</p>
        ) : (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <caption className="visually-hidden">{legend}</caption>
              <thead>
                <tr>
                  <th scope="col">File</th>
                  <th scope="col">Secret</th>
                  <th scope="col">Key</th>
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
                      <SecretName id={r.secret} known={known} />
                    </td>
                    <td className="mono" translate="no">
                      {r.key}
                    </td>
                    <td>
                      <button type="button" className="button" aria-label={`Remove secret file ${r.name} from this form`} onClick={() => onChange(rows.filter((x) => x.rowKey !== r.rowKey))}>
                        Remove
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <div className="row">
          <SelectField
            id={`${idPrefix}-secret`}
            label="Secret"
            value={draft.secret}
            onChange={(e) => setDraft({ ...draft, secret: e.target.value })}
            options={[{ value: "", label: "Choose a Secret" }, ...choices.map((s) => ({ value: s.metadata.id, label: s.metadata.name }))]}
            {...(errors.secret ? { error: errors.secret } : {})}
          />
          <TextField id={`${idPrefix}-key`} label="Key" mono value={draft.key} onChange={(e) => setDraft({ ...draft, key: e.target.value })} {...(errors.key ? { error: errors.key } : {})} />
          <TextField id={`${idPrefix}-name`} label="File name" mono value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} {...(errors.name ? { error: errors.name } : {})} />
          <button type="button" className="button" onClick={add}>
            <Icon name="plus" /> Add secret file
          </button>
        </div>
        <NewSecretHere
          projectId={projectId}
          onMade={(s, keys) => {
            setMade([...made, s]);
            setErrors({});
            setDraft({ ...draft, secret: s.metadata.id, key: keys.length === 1 ? keys[0]! : "" });
          }}
        />
        <TextField id={`${idPrefix}-path`} label="Directory" mono hint={mountHint} value={mountPath} onChange={(e) => onMountPath(e.target.value)} {...(mountError ? { error: mountError } : {})} />
        <p className="field-hint">
          The app reads it with its own identity, so you don't need a role on the Secret.
        </p>
        {secrets.error && <p className="field-hint">The list of Secrets couldn't be read, so none can be added now. Those already named are kept.</p>}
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
