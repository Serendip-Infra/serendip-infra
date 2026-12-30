// What the console offers depends on the caller's permissions at a scope
// (spec 017 plan.md decision 11). This mirrors core/policy's matching so
// controls can be hidden or disabled ahead of time; it is a convenience
// only. The server decides every request.
import type { Permission, Scope } from "../api/types";

/** A pattern covers an action, case-insensitively; one "*" matches any run, "/" included. */
export function matches(pattern: string, action: string): boolean {
  const p = pattern.toLowerCase();
  const a = action.toLowerCase();
  const star = p.indexOf("*");
  if (star < 0) return p === a;
  const prefix = p.slice(0, star);
  const suffix = p.slice(star + 1);
  return a.length >= prefix.length + suffix.length && a.startsWith(prefix) && a.endsWith(suffix);
}

const anyMatches = (patterns: string[] | undefined, action: string) => (patterns ?? []).some((p) => matches(p, action));

/** One permission block grants an action: covered and not excluded, within the block. */
export function grants(p: Permission, action: string, data = false): boolean {
  if (data) return anyMatches(p.dataActions, action) && !anyMatches(p.notDataActions, action);
  return anyMatches(p.actions, action) && !anyMatches(p.notActions, action);
}

/** Any block grants it: roles add up, as in Azure. */
export function allows(perms: Permission[], action: string, data = false): boolean {
  return perms.some((p) => grants(p, action, data));
}

/** The action namespace of each kind the console works with. */
const paths: Record<string, string> = {
  Application: "applications",
  Component: "components",
  Secret: "secrets",
  Project: "projects",
  Environment: "environments",
  Deployment: "deployments",
  ProviderInstance: "provider-instances",
  Build: "builds",
  Expense: "expenses",
  Budget: "budgets",
  Volume: "volumes",
  BackupVault: "backupvaults",
  BackupPolicy: "backuppolicies",
  RecoveryPoint: "recoverypoints",
  Capability: "capabilities",
  Template: "templates",
  TemplateVersion: "templates/versions",
};

export function action(kind: string, verb: "read" | "write" | "delete"): string {
  return `serendip/${paths[kind] ?? kind.toLowerCase()}/${verb}`;
}

export const readRuntime = "serendip/components/runtime/read";
export const readLogs = "serendip/components/logs/read";
export const readPlatform = "serendip/platform/read";

/** Spec 035's terminals: opening one is a person's alone (core/policy), allowing them in an environment an Owner's. */
export const openTerminal = "serendip/deployments/terminal/action";
export const allowTerminals = "serendip/environments/allowTerminals/action";

export const assignRoles = "serendip/authorization/roleAssignments/write";
export const removeRoles = "serendip/authorization/roleAssignments/delete";
export const readRoles = "serendip/authorization/roleAssignments/read";
export const writeRoleDefinitions = "serendip/authorization/roleDefinitions/write";
export const deleteRoleDefinitions = "serendip/authorization/roleDefinitions/delete";

/** "/" or "Kind/id", the form the API takes in ?scope=. */
export function scopeParam(s: Scope): string {
  return s.kind && s.id ? `${s.kind}/${s.id}` : "/";
}

export function parseScopeParam(v: string | null): Scope | undefined {
  if (v === null || v === "/") return {};
  const i = v.indexOf("/");
  if (i <= 0 || i === v.length - 1 || v.indexOf("/", i + 1) >= 0) return undefined;
  return { kind: v.slice(0, i), id: v.slice(i + 1) };
}

/** Kinds no role is ever assigned at: the API answers for their owner instead, whose roles they inherit. */
const heldByOwner = new Set(["RecoveryPoint", "TemplateVersion", "IncidentComment"]);

/** The scope to ask for the caller's permissions on a resource. owners is its owner chain, nearest first. */
export function permissionScope(target: Scope, owners: Scope[] | undefined): Scope {
  return target.kind && heldByOwner.has(target.kind) ? (owners?.find((o) => !heldByOwner.has(o.kind ?? "")) ?? {}) : target;
}

export const sameScope = (a: Scope, b: Scope) => (a.kind ?? "") === (b.kind ?? "") && (a.id ?? "") === (b.id ?? "");

/** The console's Access control page for a scope. */
export const accessPath = (s: Scope) => `/access?scope=${encodeURIComponent(scopeParam(s))}`;

/** Spec 032's actions beyond read, write and delete. The key's steps are a person's alone. */
export const backupActions = {
  createKey: "serendip/backupvaults/createKey/action",
  confirmKey: "serendip/backupvaults/confirmKey/action",
  /** Finds the backups in a vault, of every Project. */
  search: "serendip/backupvaults/search/action",
  /** Takes a backup's files out of its vault: needed for every restore. */
  restore: "serendip/recoverypoints/restore/action",
  /** Replaces a volume's data, through an Approval. */
  restoreOver: "serendip/volumes/restore/action",
};

/** Spec 038's actions, all decided at "/". All but the reads are a person's (core/policy personOnly). */
export const platformBackupActions = {
  policyRead: "serendip/platformbackups/policy/read",
  policyWrite: "serendip/platformbackups/policy/write",
  policyDelete: "serendip/platformbackups/policy/delete",
  createKit: "serendip/platformbackups/policy/createKit/action",
  confirmKit: "serendip/platformbackups/policy/confirmKit/action",
  backUp: "serendip/platformbackups/recoverypoints/write",
  deleteBackup: "serendip/platformbackups/recoverypoints/delete",
  cancelApproval: "serendip/platformbackups/restore/cancelApproval/action",
  resume: "serendip/platformbackups/restore/resume/action",
};

/** Spec 040's actions, all decided at "/". Whom, and which group, the server says with each. */
export const peopleActions = {
  write: "serendip/people/write",
  remove: "serendip/people/delete",
  passwordLink: "serendip/people/passwordLink/action",
  block: "serendip/people/block/action",
  unblock: "serendip/people/unblock/action",
  signOut: "serendip/people/signOut/action",
  groupWrite: "serendip/groups/write",
  groupDelete: "serendip/groups/delete",
  memberAdd: "serendip/groups/members/write",
  memberRemove: "serendip/groups/members/delete",
};

/** Spec 029's actions. Raising a run's access is a person's alone (core/policy personOnly). */
export const investigationActions = {
  read: "serendip/incidents/investigations/read",
  write: "serendip/incidents/investigations/write",
  access: "serendip/incidents/investigations/access/action",
};
export const aiActions = {
  connectionRead: "serendip/ai/connection/read",
  connectionWrite: "serendip/ai/connection/write",
  settingsRead: "serendip/ai/settings/read",
  settingsWrite: "serendip/ai/settings/write",
};
