import { useEffect, useState, type ReactNode } from "react";
import { apiDelete, apiFetch, apiList, ApiError, isShown, type NetworkError } from "../api/client";
import { usePoll } from "../hooks/usePoll";
import type { ApprovalRef, GraphRef, Metadata, Volume } from "../api/types";
import { ApiEquivalent } from "./ApiEquivalent";
import { Dialog } from "./Dialog";
import { TextField } from "./Field";
import { versionConflict } from "./RequestError";
import { Expand } from "./Small";
import { Notice } from "./States";
import { scrollable } from "../lib/scrollable";

// Deleting goes through Approvals (constitution 5, spec 019): every delete
// records one, decided by policy when the caller's roles allow it. These
// components show what a delete removes before it happens, and the request
// it sends.

/** The API path segment of each kind the console can name. */
const kindPaths = {
  Project: "projects",
  Application: "applications",
  Environment: "environments",
  Component: "components",
  Secret: "secrets",
  Volume: "volumes",
  Deployment: "deployments",
  ProviderInstance: "provider-instances",
  AlertRule: "alertrules",
  Alert: "alerts",
  NotificationChannel: "notificationchannels",
  SMTPServer: "smtpservers",
  Incident: "incidents",
  BackupVault: "backupvaults",
  BackupPolicy: "backuppolicies",
  RecoveryPoint: "recoverypoints",
  Expense: "expenses",
  Budget: "budgets",
};
type KnownKind = keyof typeof kindPaths;
const isKnown = (kind: string): kind is KnownKind => kind in kindPaths;

export const resourcePath = (kind: KnownKind, id: string) => `/v1/${kindPaths[kind]}/${encodeURIComponent(id)}`;

/** What to delete: a kind whose address is known here, or any other with its DELETE's path. Guessing one would only fail when it's pressed. */
type Target = { target: ApprovalRef & { kind: KnownKind }; path?: undefined } | { target: ApprovalRef; path: string };

/** BlastRadius lists what an action removes: kind, name and ID, the target first. */
export function BlastRadius({ refs, caption }: { refs: ApprovalRef[]; caption: string }) {
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table">
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">Kind</th>
            <th scope="col">Name</th>
            <th scope="col">ID</th>
          </tr>
        </thead>
        <tbody>
          {refs.map((r) => (
            <tr key={`${r.kind}/${r.id}`}>
              <td>{r.kind}</td>
              <td>{r.name ?? ""}</td>
              <td className="mono" translate="no">
                {r.id}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** "BackupPolicy", 2 is "2 backup policies". A Component is an app, as everywhere in the console. */
export function countOf(kind: string, n: number): string {
  const word = kind === "Component" ? "app" : kind.replace(/([a-z])([A-Z])/g, "$1 $2").replace(/([A-Z]+)([A-Z][a-z])/g, "$1 $2").toLowerCase();
  return `${n} ${n === 1 ? word : word.endsWith("y") ? `${word.slice(0, -1)}ies` : `${word}s`}`;
}

/** What goes, by kind, in the order it was found: "2 environments: dev, prod". The whole list, with IDs, is one click away. */
export function RemovedSummary({ refs, caption }: { refs: ApprovalRef[]; caption: string }) {
  const kinds = new Map<string, ApprovalRef[]>();
  for (const r of refs) kinds.set(r.kind, [...(kinds.get(r.kind) ?? []), r]);
  return (
    <>
      <ul className="plain-list" aria-label={caption}>
        {[...kinds].map(([kind, all]) => {
          const names = all.flatMap((r) => r.name ?? []);
          return (
            <li key={kind}>
              <strong>{countOf(kind, all.length)}</strong>
              {names.length > 0 && `: ${names.slice(0, 5).join(", ")}${all.length > 5 || names.length < all.length ? " and more" : ""}`}
            </li>
          );
        })}
      </ul>
      <Expand title={`All ${refs.length}, with IDs`}>
        <BlastRadius refs={refs} caption={`${caption}, with IDs`} />
      </Expand>
    </>
  );
}

/**
 * useRemoved walks what deleting target would remove: the target, and with
 * cascade everything it owns (and a Component's Deployments and Volumes), by the graph
 * API. Resources the caller can't
 * read aren't listed (the server hides them), and deleting them needs
 * delete there anyway, which the server checks.
 */
export function useRemoved(target: ApprovalRef, cascade: boolean): { refs?: ApprovalRef[]; error?: ApiError | NetworkError } {
  const [state, setState] = useState<{ refs?: ApprovalRef[]; error?: ApiError | NetworkError }>({});
  useEffect(() => {
    const ctl = new AbortController();
    async function walk(): Promise<ApprovalRef[]> {
      const out: ApprovalRef[] = [target];
      if (!cascade) return out;
      const seen = new Set([`${target.kind}/${target.id}`]);
      for (let i = 0; i < out.length; i++) {
        const node = out[i]!;
        // An app's old Alerts can be many: they're counted, and hold nothing.
        if (node.kind === "Alert") continue;
        const children = (await apiFetch<GraphRef[] | null>("GET", `/v1/graph/${encodeURIComponent(node.kind)}/${encodeURIComponent(node.id)}/children`, undefined, ctl.signal)) ?? [];
        // A Component's Deployments and Volumes go with it (the server's
        // resource.GoesWithDependency), though its Environment owns them.
        if (node.kind === "Component") {
          const deps = (await apiFetch<GraphRef[] | null>("GET", `/v1/graph/Component/${encodeURIComponent(node.id)}/dependents`, undefined, ctl.signal)) ?? [];
          children.push(...deps.filter((d) => d.Kind === "Deployment" || d.Kind === "Volume"));
        }
        for (const c of children) {
          const key = `${c.Kind}/${c.ID}`;
          if (seen.has(key)) continue;
          seen.add(key);
          let name: string | undefined;
          if (isKnown(c.Kind) && c.Kind !== "Alert") {
            const r = await apiFetch<{ metadata: Metadata }>("GET", resourcePath(c.Kind, c.ID), undefined, ctl.signal).catch(() => undefined);
            name = r?.metadata.name;
          }
          out.push(name === undefined ? { kind: c.Kind, id: c.ID } : { kind: c.Kind, id: c.ID, name });
        }
      }
      return out;
    }
    walk()
      .then((refs) => setState({ refs }))
      .catch((err) => !ctl.signal.aborted && isShown(err) && setState({ error: err }));
    return () => ctl.abort();
  }, [target.kind, target.id, target.name, cascade]);
  return state;
}

/**
 * DeleteConfirm asks before deleting, showing everything the delete
 * removes and the request it sends. The server records an Approval with
 * the delete; onDeleted gets its ID.
 */
export function DeleteConfirm({
  target,
  cascade,
  noun = target.kind.toLowerCase(),
  note,
  warning,
  path: fixedPath,
  words = { title: `Delete ${noun} ${target.name ?? target.id}?`, confirm: `Delete ${noun}`, busy: "Deleting…", intro: undefined },
  goes = [],
  mustTypeWord,
  onDeleted,
  onCancel,
}: Target & {
  cascade: boolean;
  /** Its own words, where "delete" isn't one a person would use: removing someone, taking them out of a group. */
  words?: { title: string; confirm: string; busy: string; intro?: string | undefined };
  /** What goes with it that the ownership graph doesn't hold. */
  goes?: ReactNode[];
  /** What to type before it can be pressed, whatever goes with it. */
  mustTypeWord?: string;
  /** What to call it, when its kind isn't a plain word ("package"). */
  noun?: string;
  /** What else the delete takes with it, such as stored data. */
  note?: ReactNode;
  /** What the delete breaks elsewhere, such as an app that calls it. */
  warning?: ReactNode;
  onDeleted: (approvalId: string | undefined) => void;
  onCancel: () => void;
}) {
  const removed = useRemoved(target, cascade);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const path = fixedPath ?? resourcePath(target.kind as KnownKind, target.id) + (cascade ? "?cascade=true" : "");
  const secrets = (removed.refs ?? []).filter((r) => r.kind === "Secret").length;
  const volumes = (removed.refs ?? []).filter((r) => r.kind === "Volume").length;
  // The more it takes with it, the more it asks (spec 035 item 35): the
  // name, when other things or data go too.
  const [typed, setTyped] = useState("");
  const name = target.name ?? target.id;
  const word = mustTypeWord ?? name;
  const others = (removed.refs ?? []).filter((r) => r.kind !== target.kind || r.id !== target.id);
  const mustType = mustTypeWord !== undefined || others.length > 0 || volumes > 0;

  async function remove() {
    setBusy(true);
    setFailure(undefined);
    try {
      onDeleted(await apiDelete(path));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <Dialog title={words.title} onClose={onCancel} busy={busy}>
      <p>{words.intro ?? (others.length > 0 ? "This goes with it, and can't be undone:" : "This can't be undone.")}</p>
      {goes.length > 0 && (
        <ul className="plain-list">
          {goes.map((g, i) => (
            <li key={i}>{g}</li>
          ))}
        </ul>
      )}
      {removed.error ? (
        <Notice tone="danger">
          <p>What this would remove couldn't be listed: {removed.error.message}</p>
        </Notice>
      ) : !removed.refs ? (
        <p className="field-hint" role="status">
          Listing what this removes…
        </p>
      ) : (
        others.length > 0 && <RemovedSummary refs={others} caption={`What goes with ${name}`} />
      )}
      {secrets > 0 && (
        <p className="field-hint">{secrets === 1 ? "The secret's value is" : `All ${secrets} secrets' values are`} erased too, shortly after.</p>
      )}
      {volumes > 0 && (
        <Notice>
          <p>
            {volumes === 1 ? "The volume's files are" : `The files of all ${volumes} volumes are`} erased from disk.{" "}
            {target.kind === "Project" ? "Backups stay in their vault, but Serendip forgets them." : "Backups in a vault stay; anything newer is lost."}
          </p>
        </Notice>
      )}
      {volumes > 0 && <NeverBackedUp refs={removed.refs ?? []} />}
      {cascade && ["Project", "Application", "Environment", "Component"].includes(target.kind) && <p className="field-hint">Access given in it goes too.</p>}
      {warning && <Notice>{warning}</Notice>}
      {note && <p className="field-hint">{note}</p>}
      {failure && <DeleteFailure error={failure} />}
      {removed.refs && mustType && <TextField id="confirm-name" label={`Type ${word} to confirm`} value={typed} onChange={(e) => setTyped(e.target.value)} disabled={busy} />}
      <ApiEquivalent request={{ method: "DELETE", path }} />
      <div className="form-actions">
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
        <button type="button" className="button button--danger" onClick={remove} disabled={busy || !removed.refs || (mustType && typed.trim() !== word)}>
          {busy ? words.busy : words.confirm}
        </button>
      </div>
    </Dialog>
  );
}

/** Names the volumes going whose files have no backup: those can't come back. */
function NeverBackedUp({ refs }: { refs: ApprovalRef[] }) {
  const all = usePoll((s) => apiList<Volume>("/v1/volumes", s), 30_000, "delete-volumes");
  if (all.error) return <Notice tone="danger">Whether these files are backed up couldn't be read.</Notice>;
  const names = refs.filter((r) => r.kind === "Volume" && all.data?.some((v) => v.metadata.id === r.id && !v.status.lastBackup)).map((r) => r.name ?? r.id);
  if (names.length === 0) return null;
  return (
    <Notice tone="danger">
      <p>
        <strong>Never backed up: {names.join(", ")}.</strong> {names.length === 1 ? "Its files" : "Their files"} can't be brought back.
      </p>
    </Notice>
  );
}

function DeleteFailure({ error }: { error: ApiError | NetworkError }) {
  if (!(error instanceof ApiError)) return <Notice tone="danger">{error.message} Nothing was deleted; try again.</Notice>;
  const detail =
    error.status === 409
      ? error.title === "resource has children"
        ? "It still owns other resources. Delete those first."
        : error.title === "stale target" || error.title === versionConflict
          ? "It changed since you opened it. Reload the page and try again."
          : (error.detail ?? "Something else still uses it.")
      : error.status === 403
        ? (error.detail ?? "Your roles don't allow deleting it.")
        : (error.detail ?? error.title);
  return (
    <Notice tone="danger">
      <p>
        {detail}
        {/* After a 5xx it may have been: the detail says what's known. */}
        {error.status < 500 && " Nothing was deleted."}
      </p>
      {error.requestId && (
        <p className="request-id">
          Request ID <span className="mono">{error.requestId}</span>
        </p>
      )}
    </Notice>
  );
}
