import { useState } from "react";
import { apiFetch, apiList } from "../api/client";
import type { BackupKeyCreated, BackupVault, BackupVaultSpec, Project, RecoveryPoint, Secret } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent, type ApiRequest } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { accessPath, action, backupActions } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { putSpec } from "../lib/specWrite";
import { formatAge } from "../lib/time";
import { sourceText, vaultPath, vaultWords } from "../lib/volumes";
import { dnsLabelError, UpdatedLine } from "./common";

// Backup vaults (spec 032; Azure: a Recovery Services vault): an S3 store
// outside the cluster, and the key its backups are encrypted with. The key
// is in one answer, when it's made, and lives only in VaultKey's state
// until the person is done with it.

const enc = encodeURIComponent;
const vaultsTab = "/volumes?tab=vaults";
const ownerOnly = "Only an Owner of the whole platform may change a backup vault.";

/** VaultList is the Volumes page's vaults tab. */
export function VaultList() {
  const now = useNow();
  const vaults = usePoll((s) => apiList<BackupVault>("/v1/backupvaults", s), 10_000, "vaults");
  const canCreate = usePermissions({}).can(action("BackupVault", "write"));
  return (
    <>
      <div className="pipeline-head">
        <p className="state-body">A backup vault is a place outside the cluster that backups are sent to: a bucket in any S3-compatible store. Backups are encrypted before they leave the node.</p>
        <Guarded allowed={canCreate} label="Create backup vault" reason={ownerOnly}>
          <Link className="button button--primary" to="/volumes/vaults/new">
            Create backup vault
          </Link>
        </Guarded>
      </div>
      {vaults.error ? (
        <RequestError error={vaults.error} what="backup vaults" />
      ) : !vaults.data ? (
        <LoadingState what="backup vaults" />
      ) : vaults.data.length === 0 ? (
        <EmptyState title="No backup vault you can see">Nothing is backed up until there is one: if a disk dies, the files on it are lost.</EmptyState>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Store</th>
                <th scope="col">Status</th>
                <th scope="col">Last checked</th>
              </tr>
            </thead>
            <tbody>
              {vaults.data.map((v) => {
                const w = vaultWords(v);
                return (
                  <tr key={v.metadata.id}>
                    <td>
                      <Link to={vaultPath(v.metadata.id)}>{v.metadata.name}</Link>
                    </td>
                    <td className="mono" translate="no">
                      {[v.spec.endpoint, v.spec.bucket, v.spec.prefix].filter(Boolean).join("/")}
                    </td>
                    <td>
                      <StatusText kind={w.kind}>{w.word}</StatusText>
                    </td>
                    <td>{v.status.lastVerified ? <time dateTime={v.status.lastVerified}>{formatAge(v.status.lastVerified, now)}</time> : "Never good"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/backupvaults" }} />
    </>
  );
}

type Fields = Record<"endpoint" | "bucket" | "prefix" | "region" | "caCertificate" | "accessKeySecretId" | "secretKeySecretId" | "encryptionKeySecretId", string>;
const empty: Fields = { endpoint: "", bucket: "", prefix: "", region: "", caCertificate: "", accessKeySecretId: "", secretKeySecretId: "", encryptionKeySecretId: "" };

/** Empty optional fields are left out, so the server's defaults apply. */
function toSpec(f: Fields): BackupVaultSpec {
  const t = (k: keyof Fields) => (f[k].trim() ? { [k]: f[k].trim() } : {});
  return {
    endpoint: f.endpoint.trim(),
    bucket: f.bucket.trim(),
    accessKeySecretId: f.accessKeySecretId,
    secretKeySecretId: f.secretKeySecretId,
    ...t("prefix"),
    ...t("region"),
    ...t("caCertificate"),
    ...t("encryptionKeySecretId"),
  };
}

function fieldErrors(f: Fields): Partial<Fields> {
  const e: Partial<Fields> = {};
  if (!/^https?:\/\/[^/@?#]+\/?$/.test(f.endpoint.trim())) e.endpoint = "Enter the server's address only, for example https://s3.example.com.";
  if (!/^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(f.bucket.trim())) e.bucket = "3 to 63 lowercase letters, digits, dots and hyphens.";
  if (!f.accessKeySecretId) e.accessKeySecretId = "Choose a Secret.";
  if (!f.secretKeySecretId) e.secretKeySecretId = "Choose a Secret.";
  return e;
}

function VaultFields({ f, set, errors, keyFixed }: { f: Fields; set: (p: Partial<Fields>) => void; errors: Partial<Fields>; keyFixed: boolean }) {
  const secrets = usePoll((s) => apiList<Secret>("/v1/secrets", s), 60_000, "vault-secrets");
  const choices = (none: string, current: string) => [
    { value: "", label: none },
    ...(secrets.data ?? []).map((s) => ({ value: s.metadata.id, label: `${s.metadata.name} (${s.spec.path})` })),
    ...(current && !secrets.data?.some((s) => s.metadata.id === current) ? [{ value: current, label: `Secret ${current}` }] : []),
  ];
  const err = (k: keyof Fields) => (errors[k] ? { error: errors[k] } : {});
  const text = (k: keyof Fields) => ({ id: `vault-${k}`, mono: true, value: f[k], onChange: (e: { target: { value: string } }) => set({ [k]: e.target.value }), ...err(k) });
  const pick = (k: keyof Fields) => ({ id: `vault-${k}`, value: f[k], onChange: (e: { target: { value: string } }) => set({ [k]: e.target.value }), ...err(k) });
  return (
    <>
      <TextField label="Endpoint" hint="The S3 server's address, without the bucket. It must be outside this cluster." {...text("endpoint")} />
      <TextField label="Bucket" hint="It must exist already." {...text("bucket")} />
      <TextField label="Folder (optional)" hint="Where in the bucket, for example serendip. Empty is its top." {...text("prefix")} />
      <TextField label="Region (optional)" hint="Empty is us-east-1." {...text("region")} />
      <TextAreaField id="vault-ca" label="Server certificate (optional)" hint="PEM. Only for a server with a private certificate." value={f.caCertificate} onChange={(e) => set({ caCertificate: e.target.value })} />
      <SelectField label="Access key" hint="The Secret holding the store's access key. Naming a Secret here needs permission to read its value." options={choices("Choose a Secret", f.accessKeySecretId)} {...pick("accessKeySecretId")} />
      <SelectField label="Secret key" hint="The Secret holding the store's secret key." options={choices("Choose a Secret", f.secretKeySecretId)} {...pick("secretKeySecretId")} />
      {!keyFixed && (
        <SelectField
          label="Encryption key from an earlier install (optional)"
          hint="To read backups another Serendip made here, choose the Secret holding the key you saved then. Otherwise leave it, and Serendip makes a key next."
          options={choices(f.encryptionKeySecretId ? "Choose a Secret" : "None: make a new key", f.encryptionKeySecretId)}
          {...pick("encryptionKeySecretId")}
        />
      )}
      {secrets.error && <p className="field-hint">The list of Secrets couldn't be read: {secrets.error.message}</p>}
    </>
  );
}

export function NewVault() {
  const [name, setName] = useState("");
  const [f, setF] = useState(empty);
  const [touched, setTouched] = useState(false);
  const errors = fieldErrors(f);
  const nameError = dnsLabelError(name.trim(), "name");
  const invalid = nameError !== undefined || Object.keys(errors).length > 0;
  const request: ApiRequest = { method: "POST", path: "/v1/backupvaults", body: { metadata: { name: name.trim() }, spec: toSpec(f) } };
  return (
    <>
      <PageHeader crumbs={[{ label: "Volumes", to: "/volumes" }, { label: "Backup vaults", to: vaultsTab }]} title="Create backup vault" />
      <p className="state-body">
        The store's credentials are Secrets. Create those first, through the API or <span className="mono">serendip secrets create</span>; their values are never shown here. Once the vault
        is saved, Serendip checks that it can write, read and delete there.
      </p>
      <ActionConfirm<BackupVault>
        label="New backup vault"
        request={request}
        confirm="Create backup vault"
        busyLabel="Creating…"
        refusals
        disabled={touched && invalid}
        send={async () => {
          setTouched(true);
          if (invalid) throw new FormInvalid();
          return apiFetch<BackupVault>("POST", request.path, request.body);
        }}
        onDone={(v) => navigate(vaultPath(v.metadata.id))}
        onCancel={() => navigate(vaultsTab)}
      >
        <TextField id="vault-name" label="Name" hint="Lowercase letters, digits and hyphens, for example offsite." value={name} onChange={(e) => setName(e.target.value)} {...(touched && nameError ? { error: nameError } : {})} />
        <VaultFields f={f} set={(p) => setF({ ...f, ...p })} errors={touched ? errors : {}} keyFixed={false} />
      </ActionConfirm>
    </>
  );
}

/** Stops a send whose fields are invalid: the fields say why, so nothing else is shown. */
class FormInvalid extends Error {}

export function VaultDetail({ id }: { id: string }) {
  const now = useNow();
  const vault = usePoll((s) => apiFetch<BackupVault>("GET", `/v1/backupvaults/${enc(id)}`, undefined, s), 5_000, `vault-${id}`);
  const points = usePoll((s) => apiList<RecoveryPoint>(`/v1/recoverypoints?vault=${enc(id)}`, s), 15_000, `vault-points-${id}`);
  const root = usePermissions({});
  const here = usePermissions({ kind: "BackupVault", id });
  const [open, setOpen] = useState<"edit" | "delete">();
  if (vault.error) return <RequestError error={vault.error} what="backup vault" action={<Link to={vaultsTab}>Back to backup vaults</Link>} />;
  if (!vault.data) return <LoadingState what="the backup vault" />;
  const v = vault.data;
  const w = vaultWords(v);
  const good = points.data?.filter((p) => p.status.phase === "Succeeded").length;
  const secret = (sid: string) => <Link to={`/secrets/${enc(sid)}`}>{sid}</Link>;
  return (
    <>
      <PageHeader
        crumbs={[{ label: "Volumes", to: "/volumes" }, { label: "Backup vaults", to: vaultsTab }]}
        title={v.metadata.name}
        status={
          <span role="status">
            <StatusText kind={w.kind}>{w.word}</StatusText>
          </span>
        }
        actions={
          <>
            <Link className="button" to={accessPath({ kind: "BackupVault", id })}>
              Access control (IAM)
            </Link>
            <Guarded allowed={here.can(action("BackupVault", "delete"))} label="Delete vault" reason="Your roles here don't allow deleting this vault.">
              <button type="button" className="button" onClick={() => setOpen("delete")} disabled={open !== undefined}>
                Delete vault
              </button>
            </Guarded>
            <Guarded allowed={root.can(action("BackupVault", "write"))} label="Edit vault" reason={ownerOnly}>
              <button type="button" className="button" onClick={() => setOpen("edit")} disabled={open !== undefined}>
                Edit vault
              </button>
            </Guarded>
          </>
        }
        meta={<UpdatedLine at={vault.updatedAt} now={now} />}
      />
      {open === "delete" && (
        <DeleteConfirm
          target={{ kind: "BackupVault", id, name: v.metadata.name }}
          cascade={false}
          noun="backup vault"
          note="Nothing in the store is deleted. Serendip refuses while the vault has backups or a backup policy uses it."
          onDeleted={(a) => navigate(a ? `/approvals/${enc(a)}` : vaultsTab)}
          onCancel={() => setOpen(undefined)}
        />
      )}
      {open === "edit" && (
        <EditVault
          vault={v}
          onDone={() => {
            setOpen(undefined);
            vault.refresh();
          }}
          onCancel={() => setOpen(undefined)}
        />
      )}

      <VaultKey vault={v} canCreate={here.can(backupActions.createKey)} canConfirm={here.can(backupActions.confirmKey)} onChanged={vault.refresh} />

      {v.status.keyConfirmed && <VaultContents vault={v} canSearch={here.can(backupActions.search)} onChanged={vault.refresh} />}

      <div className="section-row">
        <section className="section" aria-labelledby="vault-config">
          <h2 id="vault-config" className="section-title">
            Configuration
          </h2>
          <KeyValueList
            items={[
              ["Endpoint", <span className="mono">{v.spec.endpoint}</span>],
              ["Bucket", <span className="mono">{v.spec.bucket}</span>],
              ["Folder", v.spec.prefix ? <span className="mono">{v.spec.prefix}</span> : "The bucket's top"],
              ["Region", v.spec.region || "us-east-1 (the default)"],
              ["Certificate", v.spec.endpoint.startsWith("http:") ? "None: the connection isn't encrypted. Backups themselves still are" : v.spec.caCertificate ? "A private one, given with the vault" : "Checked against the system's authorities"],
              ["Access key Secret", secret(v.spec.accessKeySecretId)],
              ["Secret key Secret", secret(v.spec.secretKeySecretId)],
              ["Last good check", v.status.lastVerified ? <time dateTime={v.status.lastVerified}>{formatAge(v.status.lastVerified, now)}</time> : "Never"],
              ["Good backups you can see", good === undefined ? "Not read yet" : String(good)],
            ]}
          />
          <p>
            <Link to="/volumes?tab=backups">See the backups</Link>
          </p>
        </section>
        <section className="section" aria-labelledby="vault-conditions">
          <h2 id="vault-conditions" className="section-title">
            Conditions
          </h2>
          <ConditionsTable conditions={v.status.conditions} now={now} />
        </section>
      </div>
      <ApiEquivalent request={{ method: "GET", path: `/v1/backupvaults/${id}` }} />
    </>
  );
}

function EditVault({ vault, onDone, onCancel }: { vault: BackupVault; onDone: () => void; onCancel: () => void }) {
  // What the form opened: a check that runs meanwhile changes only the status.
  const [opened] = useState(vault);
  const [f, setF] = useState<Fields>({ ...empty, ...opened.spec });
  const errors = fieldErrors(f);
  const spec = toSpec(f);
  const path = `/v1/backupvaults/${opened.metadata.id}`;
  return (
    <ActionConfirm<BackupVault>
      label={`Edit ${opened.metadata.name}`}
      request={{ method: "PUT", path, body: { ...opened, spec } }}
      confirm="Save changes"
      busyLabel="Saving…"
      refusals
      disabled={Object.keys(errors).length > 0}
      send={() => putSpec<BackupVaultSpec, BackupVault>(path, opened, spec)}
      onDone={onDone}
      onCancel={onCancel}
    >
      <p className="field-hint">Once the vault has backups, its endpoint, bucket and folder can't change, or they couldn't be found.</p>
      <VaultFields f={f} set={(p) => setF({ ...f, ...p })} errors={errors} keyFixed={opened.status.keyConfirmed} />
    </ActionConfirm>
  );
}

/** VaultContents finds the backups in the vault that this Serendip has no record of, such as a lost cluster's, and adds them to a Project. */
function VaultContents({ vault, canSearch, onChanged }: { vault: BackupVault; canSearch: boolean | undefined; onChanged: () => void }) {
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "vault-projects");
  const [adding, setAdding] = useState(false);
  const [project, setProject] = useState("");
  const [picked, setPicked] = useState<string[]>([]);
  const s = vault.status.search;
  const busy = s !== undefined && !s.settled;
  const found = s?.found ?? [];
  const missing = found.filter((f) => f.recorded < f.backups);
  const chosen = picked.filter((id) => missing.some((f) => f.volume === id));
  const path = `/v1/backupvaults/${vault.metadata.id}/search`;
  return (
    <section className="section" aria-labelledby="vault-contents">
      <h2 id="vault-contents" className="section-title">
        What's in the vault
      </h2>
      <p className="state-body">
        If a cluster was lost, or a Project was deleted by mistake, its backups are still here. Look for them, then add them to a Project to restore from them. Nothing in the vault changes.
      </p>
      <div role="status">
        {busy && <StatusText kind="progress">Looking through the vault. It takes a minute or so</StatusText>}
        {!busy && s?.phase === "Failed" && <StatusText kind="error">{`The search failed${s.message ? `: ${s.message}` : ""}`}</StatusText>}
        {!busy && s?.phase === "Succeeded" && found.length === 0 && <p>The vault holds no backups.</p>}
      </div>
      {!busy && found.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                {adding && <th scope="col">Add</th>}
                <th scope="col">Came from</th>
                <th scope="col">Backups</th>
                <th scope="col">Newest</th>
                <th scope="col">In Serendip</th>
              </tr>
            </thead>
            <tbody>
              {found.map((f) => {
                const from = f.source ? sourceText(f.source) : `Volume ${f.volume}`;
                return (
                  <tr key={f.volume}>
                    {adding && (
                      <td>
                        {missing.includes(f) && (
                          <input
                            type="checkbox"
                            aria-label={`Add the backups of ${from}`}
                            checked={chosen.includes(f.volume)}
                            onChange={(e) => setPicked(e.target.checked ? [...chosen, f.volume] : chosen.filter((id) => id !== f.volume))}
                          />
                        )}
                      </td>
                    )}
                    <td>{from}</td>
                    <td>{f.message ? <StatusText kind="error">{f.message}</StatusText> : f.backups}</td>
                    <td>{f.newest ? <time dateTime={f.newest}>{new Date(f.newest).toLocaleString()}</time> : "Not known"}</td>
                    <td>{f.message ? "Not known" : f.recorded === f.backups ? "All of them" : `${f.recorded} of ${f.backups}`}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {!busy && (s?.skipped ?? 0) > 0 && <p className="field-hint">{s?.skipped} older volumes weren't looked at: one search has a limit. The API can search for them by ID.</p>}
      {adding && !busy ? (
        <ActionConfirm<BackupVault>
          label="Add backups to a Project"
          request={{ method: "POST", path, body: { project, volumes: chosen } }}
          confirm="Add to the Project"
          busyLabel="Asking…"
          refusals
          disabled={!project || chosen.length === 0 || chosen.length > 100}
          onDone={() => {
            setAdding(false);
            setPicked([]);
            onChanged();
          }}
          onCancel={() => setAdding(false)}
        >
          <p>Tick the volumes above. Everyone who may restore backups in the Project you choose can then restore these.</p>
          <SelectField
            id="vault-project"
            label="Project"
            value={project}
            onChange={(e) => setProject(e.target.value)}
            options={[{ value: "", label: "Choose a Project" }, ...(projects.data ?? []).map((p) => ({ value: p.metadata.id, label: p.metadata.name }))]}
          />
        </ActionConfirm>
      ) : (
        !busy && <SearchButtons path={path} allowed={canSearch} again={s !== undefined} canAdd={missing.length > 0} onAdd={() => setAdding(true)} onAsked={onChanged} />
      )}
    </section>
  );
}

function SearchButtons({ path, allowed, again, canAdd, onAdd, onAsked }: { path: string; allowed: boolean | undefined; again: boolean; canAdd: boolean; onAdd: () => void; onAsked: () => void }) {
  const [error, setError] = useState<Error>();
  const [sending, setSending] = useState(false);
  const label = again ? "Look again" : "Look for backups";
  async function look() {
    setSending(true);
    setError(undefined);
    try {
      await apiFetch<BackupVault>("POST", path, {});
      onAsked();
    } catch (e) {
      setError(e as Error);
    } finally {
      setSending(false);
    }
  }
  return (
    <>
      <div className="form-actions">
        <Guarded allowed={allowed} label={label} reason="Your roles don't allow this: what's found names every Project's apps.">
          <button type="button" className="button" onClick={look} disabled={sending}>
            {label}
          </button>
        </Guarded>
        {canAdd && (
          <button type="button" className="button button--primary" onClick={onAdd}>
            Add to a Project
          </button>
        )}
      </div>
      {error && <RequestError error={error} what="the vault's backups" />}
    </>
  );
}

/** VaultKey makes the encryption key, shows it once, and takes a person's word that they saved it. */
function VaultKey({ vault, canCreate, canConfirm, onChanged }: { vault: BackupVault; canCreate: boolean | undefined; canConfirm: boolean | undefined; onChanged: () => void }) {
  const id = vault.metadata.id;
  const [making, setMaking] = useState(false);
  const [key, setKey] = useState<string>();
  const [copied, setCopied] = useState<boolean>();
  const [last, setLast] = useState("");
  const has = Boolean(vault.spec.encryptionKeySecretId) || key !== undefined;
  const who = "Your roles don't allow this. The key's steps are a person's, with rights over the vault.";
  const confirmPath = `/v1/backupvaults/${id}/confirmkey`;

  async function copy() {
    try {
      await navigator.clipboard.writeText(key ?? "");
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  if (vault.status.keyConfirmed && !key) {
    const c = vault.status.keyConfirmation;
    return (
      <section className="section" aria-labelledby="vault-key">
        <h2 id="vault-key" className="section-title">
          Encryption key
        </h2>
        <p>
          {c ? `${c.by.replace(/^person:/, "")} confirmed on ${new Date(c.at).toLocaleString()} that the key is saved outside this cluster.` : "Confirmed as saved."} Without it, no backup here can be read.
          It can't change.
        </p>
      </section>
    );
  }
  return (
    <section className="section" aria-labelledby="vault-key">
      <h2 id="vault-key" className="section-title">
        Encryption key
      </h2>
      <p className="state-body">Backups are encrypted with this key. If the cluster is lost, only a copy you saved elsewhere can read them, so no backup starts until you confirm you have one.</p>
      {!making && !key && (
        <div className="form-actions">
          <Guarded allowed={canCreate} label={has ? "Make another key" : "Create encryption key"} reason={who}>
            <button type="button" className={has ? "button" : "button button--primary"} onClick={() => setMaking(true)}>
              {has ? "Make another key" : "Create encryption key"}
            </button>
          </Guarded>
        </div>
      )}
      {making && (
        <ActionConfirm<BackupKeyCreated>
          label="Create encryption key"
          request={{ method: "POST", path: `/v1/backupvaults/${id}/key`, ...(has ? { body: { replace: true } } : {}) }}
          confirm="Show the key"
          busyLabel="Creating…"
          refusals
          onDone={(r) => {
            setMaking(false);
            setCopied(undefined);
            setLast("");
            setKey(r.key);
            onChanged();
          }}
          onCancel={() => setMaking(false)}
        >
          <p>
            {has ? "Make a new key in place of the one nobody confirmed? " : "Make the key? "}
            It's shown once. Have your password manager, or paper, ready.
          </p>
        </ActionConfirm>
      )}
      {key && (
        <div className="panel rows" role="group" aria-label="The encryption key">
          <Notice>
            <p>Shown only now. Save it outside this cluster, hyphens included, before you leave this page.</p>
          </Notice>
          <pre className="text-block mono" translate="no">
            {key}
          </pre>
          {copied === false && <p className="field-error">The browser didn't allow copying. Select the text and copy it.</p>}
          <div className="form-actions">
            <button type="button" className="button" onClick={copy}>
              {copied ? "Copied" : "Copy key"}
            </button>
          </div>
        </div>
      )}
      {has && !making && (
        <Guarded allowed={canConfirm} label="Confirm it's saved" reason={who}>
          <ActionConfirm<BackupVault>
            label="Confirm the key is saved"
            request={{ method: "POST", path: confirmPath, body: { lastCharacters: "(what you typed)" } }}
            send={() => apiFetch<BackupVault>("POST", confirmPath, { lastCharacters: last.trim() })}
            confirm="Confirm it's saved"
            busyLabel="Checking…"
            refusals
            disabled={last.trim().length < 8}
            onDone={() => {
              setKey(undefined);
              setLast("");
              onChanged();
            }}
            onCancel={() => setLast("")}
          >
            <TextField id="vault-key-last" label="The key's last characters" hint="At least 8, hyphens included, read from the copy you saved." mono value={last} onChange={(e) => setLast(e.target.value)} />
          </ActionConfirm>
        </Guarded>
      )}
    </section>
  );
}
