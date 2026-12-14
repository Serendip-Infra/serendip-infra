// Secret files (spec 036): a key of a Secret's value mounted as a file,
// read by the pod's node through the Deployment's own identity. The
// console handles names only (the file, the Secret's ID and the key); it
// never reads a value. The shape rules mirror core/resource/secretfiles.go,
// so the form doesn't send what the server would refuse for its shape.
// Whether the identity may read the Secret, the server's status says.
import type { Condition, SecretFile, SecretFiles } from "../api/types";
import { secretKeyOK } from "./secretEnv";

export interface SecretFileRow extends SecretFile {
  /** React's key for the row. */
  rowKey: number;
}

/** core/resource DefaultSecretFilesPath. */
export const defaultSecretFilesPath = "/etc/serendip/secrets";
/** core/resource MaxSecretFiles: at most this many in one list. */
export const maxSecretFiles = 32;

const fileNameRE = /^[A-Za-z0-9_-][A-Za-z0-9._-]*$/;
const reservedRoots = ["/var/run/secrets", "/run/secrets", "/proc", "/sys", "/dev"];

let next = 12000;
export const nextFileRowKey = () => next++;
export const toFileRows = (f: SecretFiles | undefined): SecretFileRow[] => (f?.files ?? []).map((e) => ({ name: e.name, secret: e.secret, key: e.key, rowKey: next++ }));

/** The list as sent: undefined when there's nothing to say, so an untouched form sends what it read. */
export function fromFileRows(rows: SecretFileRow[], mountPath: string): SecretFiles | undefined {
  const path = mountPath.trim();
  if (rows.length === 0 && path === "") return undefined;
  return { ...(path ? { mountPath: path } : {}), ...(rows.length > 0 ? { files: rows.map(({ name, secret, key }) => ({ name, secret, key })) } : {}) };
}

/** A file name the server takes: letters, digits, '.', '_' and '-', not starting with '.'. */
export const fileNameOK = (n: string) => n.length >= 1 && n.length <= 253 && fileNameRE.test(n);

/** Normalises a path as Go's path.Clean does, for the "clean" check. */
function cleanPath(p: string): string {
  const out: string[] = [];
  for (const seg of p.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === "..") out.pop();
    else out.push(seg);
  }
  return `/${out.join("/")}`;
}

/** Why a mount directory would be refused, or undefined when it's fine. Empty is fine: the default applies. */
export function mountPathError(p: string): string | undefined {
  if (p === "") return undefined;
  if (p.length > 256 || !p.startsWith("/") || /[\u0000-\u001f\u007f:\\]/.test(p)) return "An absolute directory such as /etc/app/secrets, at most 256 characters, without ':' or '\\'.";
  if (p === "/" || cleanPath(p) !== p) return "A clean directory below /, without a trailing '/', '.' or '..'.";
  const root = reservedRoots.find((r) => p === r || p.startsWith(`${r}/`));
  if (root) return `${root} is reserved for the platform's own files.`;
  return undefined;
}

export interface SecretFileDraft {
  secret: string;
  key: string;
  name: string;
}

export type SecretFileErrors = Partial<Record<"secret" | "key" | "name", string>>;

/** Checks a draft before it's added to rows. */
export function validateFileDraft(d: SecretFileDraft, rows: SecretFileRow[]): SecretFileErrors {
  const errors: SecretFileErrors = {};
  if (d.secret === "") errors.secret = "Choose a Secret.";
  if (!secretKeyOK(d.key)) errors.key = "Enter the key in the Secret's value: 1 to 256 bytes, no control characters.";
  const name = d.name.trim();
  if (!fileNameOK(name)) errors.name = "Use letters, digits, '.', '_' and '-', not starting with '.'.";
  else if (rows.some((r) => r.name === name)) errors.name = "A file of this name is already listed: remove it first to change it.";
  if (rows.length >= maxSecretFiles) errors.name = `At most ${maxSecretFiles} secret files.`;
  return errors;
}

/**
 * What a Deployment mounts (core/resource MergeSecretFiles): the
 * Component's files, each replaced by the override of the same name, plus
 * the overrides' new ones, in the overrides' directory if set, else the
 * Component's, else the default. Each says where it comes from.
 */
export function mergeSecretFiles(comp: SecretFiles | undefined, overrides: SecretFiles | undefined): { mountPath: string; files: Array<SecretFile & { from: "component" | "environment" }> } {
  const by = new Map<string, SecretFile & { from: "component" | "environment" }>();
  for (const e of comp?.files ?? []) by.set(e.name, { ...e, from: "component" });
  for (const e of overrides?.files ?? []) by.set(e.name, { ...e, from: "environment" });
  const mountPath = overrides?.mountPath || comp?.mountPath || defaultSecretFilesPath;
  return { mountPath, files: [...by.values()].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)) };
}

/** Whether a Deployment's spec asks for an identity. */
export const identityOn = (spec: { identity?: { type: string } }) => spec.identity?.type === "SystemAssigned";

export type ConditionWord = { kind: "ok" | "progress" | "warn" | "error" | "unknown"; word: string; why?: string };

// The reasons that clear on their own (core/reconcile secretfiles.go and
// deploymentidentity.go): being set up, or waiting for the secrets store
// or the identity.
const waiting = new Set(["Pending", "ProviderNotReady", "IdentityNotReady"]);

function words(c: Condition | undefined, ok: string, wait: string, bad: string): ConditionWord {
  if (!c) return { kind: "unknown", word: "not checked yet" };
  // A ready condition's message says what it covers ("reaches 2 Secret(s)").
  if (c.status === "True") return c.message ? { kind: "ok", word: ok, why: c.message } : { kind: "ok", word: ok };
  const why = c.message || c.reason || "no reason given";
  if (c.status === "Unknown" || waiting.has(c.reason ?? "")) return { kind: "progress", word: wait, why };
  return { kind: "error", word: bad, why };
}

/** IdentityReady in words. */
export const identityWords = (c: Condition | undefined) => words(c, "ready", "being set up", "not ready");

/** SecretFilesDelivered in words. */
export const secretFilesWords = (c: Condition | undefined) => words(c, "delivered", "waiting", "not delivered");

/** The secret-files package's settings (providers/secrets/openbao FileSettings), as the API states them. */
export interface FileRefresh {
  enabled: boolean;
  pollInterval: string;
}

/** Reads a package's settings as file-refresh settings, or undefined when they're another shape. */
export function fileRefresh(settings: Record<string, unknown> | undefined): FileRefresh | undefined {
  const r = settings?.rotation;
  if (!r || typeof r !== "object") return undefined;
  const { enabled, pollInterval } = r as { enabled?: unknown; pollInterval?: unknown };
  if (typeof enabled !== "boolean" || typeof pollInterval !== "string") return undefined;
  return { enabled, pollInterval };
}

/** A poll interval the server may take: a whole number of seconds, minutes or hours ("90s", "2m", "1h"). It checks the range. */
export const intervalShapeOK = (v: string) => /^[1-9][0-9]{0,4}(s|m|h)$/.test(v.trim());
