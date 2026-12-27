// Volumes and their backups in words, and the volume rules of the Component
// and Deployment forms (spec 032). The rules mirror core/resource/volumes.go,
// so a form doesn't send what the server would refuse for its shape.
// Protection from losing a machine and backups are always two separate facts
// (constitution 6).
import type { BackupSource, BackupPolicy, BackupSchedule, BackupVault, ComponentVolume, Condition, RecoveryPoint, StorageSpace, Volume, VolumeOverride, VolumeStorage } from "../api/types";
import { projectPath } from "./addresses";
import { defaultSecretFilesPath, mountPathError } from "./secretFiles";
import type { StatusKind } from "../components/Status";
import { formatAge } from "./time";

/** In a Project, or without one the address that finds it. */
const volumesOf = (project: string | undefined) => (project ? projectPath(project, "volumes") : "/volumes");
export const volumePath = (id: string, project?: string) => `${volumesOf(project)}/${encodeURIComponent(id)}`;
export const backupPath = (id: string, project?: string) => `${volumesOf(project)}/backups/${encodeURIComponent(id)}`;
export const vaultPath = (id: string) => `/volumes/vaults/${encodeURIComponent(id)}`;

const MiB = 1024 ** 2;
const units: Record<string, number> = { bytes: 1, MiB, GiB: 1024 ** 3, TiB: 1024 ** 4 };
/** core/resource MinVolumeBytes, MaxVolumeBytes and MaxComponentVolumes. */
const minBytes = MiB;
const maxBytes = 16 * 1024 ** 4;
export const maxVolumes = 8;

/** "512 MiB", "1.5 GiB", "29 bytes". */
export function bytesText(n: number): string {
  const unit = n >= units.TiB! ? "TiB" : n >= units.GiB! ? "GiB" : n >= MiB ? "MiB" : n >= 1024 ? "KiB" : "";
  if (!unit) return `${n} byte${n === 1 ? "" : "s"}`;
  return `${Math.round((n / (units[unit] ?? 1024)) * 10) / 10} ${unit}`;
}

/** A size as a form holds it: what was typed, and its unit. */
export interface SizeFields {
  size: string;
  unit: string;
}

/** A stored size in the largest unit that holds it exactly, so saving an untouched form changes nothing. */
export function toSize(bytes: number): SizeFields {
  const unit = ["TiB", "GiB", "MiB"].find((u) => bytes >= units[u]! && bytes % units[u]! === 0) ?? "bytes";
  return { size: String(bytes / units[unit]!), unit };
}

export const fromSize = (f: SizeFields) => Number(f.size) * (units[f.unit] ?? NaN);

/** The units offered: bytes only for a size that already needs them. */
export const unitOptions = (unit: string) => [...(unit === "bytes" ? ["bytes"] : []), "MiB", "GiB", "TiB"].map((u) => ({ value: u, label: u }));

export function sizeError(f: SizeFields): string | undefined {
  const n = f.size.trim() === "" ? NaN : fromSize(f);
  return Number.isInteger(n) && n >= minBytes && n <= maxBytes ? undefined : "Enter a size from 1 MiB to 16 TiB.";
}

export const storageOptions: Array<{ value: VolumeStorage; label: string }> = [
  { value: "local", label: "Local: on one machine" },
  { value: "replicated", label: "Replicated: 2 copies on different machines" },
];

/** What a storage package can hold, after replication and never raw. */
export function spaceText(s: StorageSpace): string {
  const text = `${bytesText(s.usableBytes)} for apps' data, with ${s.copies} copies of each volume. ${bytesText(s.freeBytes)} free now, and the largest volume that fits is ${bytesText(s.largestVolumeBytes)}.`;
  return s.estimate ? `About ${text} An estimate: it isn't installed.` : text;
}

export interface VolumeRow extends SizeFields {
  rowKey: number;
  storage: VolumeStorage;
  name: string;
  mountPath: string;
}

let next = 20000;
export const newVolumeRow = (): VolumeRow => ({ rowKey: next++, name: "", mountPath: "", size: "1", unit: "GiB", storage: "local" });
export const toVolumeRows = (list: ComponentVolume[] | undefined): VolumeRow[] => (list ?? []).map((v) => ({ rowKey: next++, name: v.name, mountPath: v.mountPath, storage: v.storage ?? "local", ...toSize(v.sizeBytes) }));
export const fromVolumeRows = (rows: VolumeRow[]): ComponentVolume[] => rows.map((r) => ({ name: r.name.trim(), mountPath: r.mountPath.trim(), sizeBytes: fromSize(r), ...(r.storage === "replicated" ? { storage: r.storage } : {}) }));

const volumeName = /^[a-z0-9]([a-z0-9-]{0,48}[a-z0-9])?$/;
const overlap = (a: string, b: string) => a === b || a.startsWith(`${b}/`) || b.startsWith(`${a}/`);

/** Problems by "<row>-name", "<row>-path" and "<row>-size". secretsDir is the secret files' directory, when there are any. */
export function volumeErrors(rows: VolumeRow[], secretsDir: string | undefined): Record<string, string> {
  const errors: Record<string, string> = {};
  rows.forEach((r, i) => {
    const name = r.name.trim();
    const path = r.mountPath.trim();
    const before = rows.slice(0, i);
    if (!volumeName.test(name)) errors[`${i}-name`] = "Use lowercase letters, digits and hyphens, at most 50.";
    else if (before.some((b) => b.name.trim() === name)) errors[`${i}-name`] = "Each volume needs a different name.";
    const clash = before.find((b) => overlap(b.mountPath.trim(), path));
    if (path === "") errors[`${i}-path`] = "Enter the directory your app keeps its files in, for example /data.";
    else if (mountPathError(path)) errors[`${i}-path`] = mountPathError(path)!;
    else if (clash) errors[`${i}-path`] = `This overlaps volume ${clash.name.trim() || "above"}, at ${clash.mountPath.trim()}.`;
    else if (secretsDir && overlap(secretsDir, path)) errors[`${i}-path`] = `This overlaps the secret files' directory, ${secretsDir}.`;
    const size = sizeError(r);
    if (size) errors[`${i}-size`] = size;
  });
  return errors;
}

/** The secret files' directory, or undefined when there are no files. */
export const secretsDirectory = (files: number, path: string) => (files > 0 ? path.trim() || defaultSecretFilesPath : undefined);

/** One Environment's sizes and storage as a form holds them, by volume name. Empty keeps the Component's. */
export interface OverrideFields extends SizeFields {
  storage: VolumeStorage | "";
}
export type SizeOverrides = Record<string, OverrideFields>;
export const emptyOverride: OverrideFields = { size: "", unit: "GiB", storage: "" };
export const toSizeOverrides = (list: VolumeOverride[] | undefined): SizeOverrides => Object.fromEntries((list ?? []).map((v) => [v.name, { ...emptyOverride, ...(v.sizeBytes ? toSize(v.sizeBytes) : {}), storage: v.storage ?? "" }]));
export const fromSizeOverrides = (o: SizeOverrides): VolumeOverride[] =>
  Object.entries(o).flatMap(([name, f]) =>
    f.size.trim() === "" && !f.storage ? [] : [{ name, ...(f.size.trim() === "" ? {} : { sizeBytes: fromSize(f) }), ...(f.storage ? { storage: f.storage } : {}) }],
  );
export const sizeOverrideErrors = (o: SizeOverrides): Record<string, string> =>
  Object.fromEntries(Object.entries(o).flatMap(([name, f]) => (f.size.trim() !== "" && sizeError(f) ? [[name, sizeError(f)!]] : [])));

export interface Words {
  kind: StatusKind;
  word: string;
}

const cond = (c: Condition[] | undefined, type: string) => c?.find((x) => x.type === type);
const because = (c: Condition) => c.message || c.reason || "no reason given";

/** Whether the storage is there (the Bound condition). */
export function storageWords(v: Volume): Words {
  const c = cond(v.status.conditions, "Bound");
  if (!c) return { kind: "unknown", word: "Not checked yet" };
  if (c.status === "True") return { kind: "ok", word: "Ready" };
  if (c.reason === "WaitingForFirstUse") return { kind: "progress", word: "Made when the app first starts" };
  if (c.reason === "DataMissing") return { kind: "error", word: `The data is missing: ${because(c)}` };
  return { kind: c.reason === "Pending" || c.status === "Unknown" ? "progress" : "error", word: because(c) };
}

/** What losing a machine does to the data. Never about backups. */
export function protectionText(v: Volume): string {
  const n = v.status.protection?.copies;
  if (n === undefined) return "Not known yet";
  if (n === 0) return "The files are gone already";
  const wanted = v.status.protection?.wanted ?? n;
  if (n < wanted) return `Reduced: ${n} of ${wanted} copies now${n === 1 ? ", so losing that machine loses the files" : ""}`;
  return n === 1 ? "Its files are lost: they're on one machine" : `${n} copies, each on another machine`;
}

/** protectionText in a word or two, for a list. */
export function lossText(v: Volume): string {
  const n = v.status.protection?.copies;
  if (n === undefined) return "Not known yet";
  const wanted = v.status.protection?.wanted ?? n;
  if (n === 0) return "The files are gone already";
  return n === 1 ? "Its files are lost" : n < wanted ? `Safe for now: ${n} of ${wanted} copies` : `Safe: ${n} copies`;
}

/** The last good backup, or what's wrong with them. Never about copies. */
export function backupWords(v: Volume, now: Date): Words {
  const last = v.status.lastBackup ? `last backed up ${formatAge(v.status.lastBackup, now)}` : "never backed up";
  const c = cond(v.status.conditions, "BackedUp");
  if (c?.status === "False") return { kind: "error", word: `${c.reason === "BackupOverdue" ? "Backup overdue" : "Last backup failed"}, ${last}` };
  return { kind: v.status.lastBackup ? "ok" : "warn", word: last.charAt(0).toUpperCase() + last.slice(1) };
}

/** A volume made by a restore that has no files yet. */
export const awaitingRestore = (v: Volume) => Boolean(v.status.restore) && !v.status.restore?.switchedAt && !v.status.claim;

/** How the last restore into the volume went, or undefined when there was none. */
export function restoreWords(v: Volume): Words | undefined {
  const r = v.status.restore;
  if (!r) return undefined;
  const c = cond(v.status.conditions, "Restored");
  const why = c?.message ? `: ${c.message}` : "";
  switch (r.phase) {
    case "Succeeded":
      return { kind: "ok", word: "Restored" };
    case "Failed":
      return { kind: "error", word: `The restore failed${why}` };
    case "Queued":
      return { kind: "progress", word: c?.message ? `Restore ${c.message}` : "The restore is waiting" };
    case "Filling":
      return { kind: "progress", word: awaitingRestore(v) ? "Copying the backup into it" : "Copying the backup into new storage. The volume keeps its own files until the copy is whole" };
    default:
      return { kind: "progress", word: "Starting the app on the restored files" };
  }
}

/** A backup's state, with what its files are worth. */
export function pointWords(p: RecoveryPoint): Words {
  switch (p.status.phase) {
    case "Succeeded":
      return p.status.consistent ? { kind: "ok", word: "Good, consistent" } : { kind: "warn", word: "Good, but may be inconsistent" };
    case "Failed": {
      const c = cond(p.status.conditions, "Ready");
      return { kind: "error", word: `Failed${c ? `: ${because(c)}` : ""}` };
    }
    case "Stopping":
      return { kind: "progress", word: "Stopping the app" };
    case "Running":
      return { kind: "progress", word: "Copying" };
    default:
      return { kind: "progress", word: "Waiting to start" };
  }
}

/** Where a backup came from, as "shop / storefront / web, development, volume data at /data". */
export function sourceText(s: BackupSource | undefined): string {
  if (!s) return "The backup doesn't say";
  const app = [s.project, s.application, s.component].filter(Boolean).join(" / ");
  const volume = s.volume ? `volume ${s.volume}${s.mountPath ? ` at ${s.mountPath}` : ""}` : "";
  return [app, s.environment, volume].filter(Boolean).join(", ");
}

export const pointTime = (p: RecoveryPoint) => p.status.startedAt ?? p.metadata.createdAt;

/** How long the backup kept the app stopped; undefined when it didn't. */
export function outageText(p: RecoveryPoint): string | undefined {
  const { stoppedAt, startedAgainAt } = p.status;
  if (!stoppedAt) return undefined;
  if (!startedAgainAt) return "The app is still stopped";
  const s = Math.max(0, Math.round((Date.parse(startedAgainAt) - Date.parse(stoppedAt)) / 1000));
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

/** Whether a vault can take backups. */
export function vaultWords(v: BackupVault): Words {
  const c = cond(v.status.conditions, "Ready");
  if (c?.status === "False") return { kind: "error", word: `Not ready: ${because(c)}` };
  if (!v.status.keyConfirmed) return { kind: "warn", word: v.spec.encryptionKeySecretId ? "Nobody has confirmed they saved the key" : "Needs an encryption key" };
  if (c?.status !== "True") return { kind: "progress", word: "Being checked" };
  return { kind: "ok", word: "Ready" };
}
export const vaultUsable = (v: BackupVault) => vaultWords(v).kind === "ok";

export const weekdays = ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"];
export const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** "Every day at 02:30 (Europe/Amsterdam)". */
export const scheduleText = (s: BackupSchedule) => `${s.frequency === "weekly" ? `Every ${capital(s.weekday ?? "week")}` : "Every day"} at ${s.at} (${s.timeZone})`;

export function timeZoneOK(zone: string): boolean {
  try {
    new Intl.DateTimeFormat(undefined, { timeZone: zone });
    // An offset ("+02:00") is fine for the browser, but isn't a zone's name.
    return /^[A-Za-z]/.test(zone);
  } catch {
    return false;
  }
}

/** The good scheduled backups of a volume: what a policy's keep counts. Ones asked for by hand don't. */
export const scheduledCount = (points: RecoveryPoint[], volume: string) => points.filter((p) => p.spec.volume === volume && p.spec.policy && p.status.phase === "Succeeded").length;

export const policyVolume = (p: BackupPolicy) => p.metadata.ownerRefs?.find((o) => o.kind === "Volume")?.id;
