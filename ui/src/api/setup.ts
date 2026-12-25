// Spec 033's setup API, as the console's wizard reads it (api/setup_*.go).
// GET /v1/setup answers without sign-in; the rest need the setup code that
// serendipd printed, sent as "Authorization: Setup <code>" (setupFetch).
import type { HTTPSSpecRecord, SetupHTTPS, SetupHTTPSOptions } from "./https";

export type SetupState = "notSetUp" | "restoring" | "installing" | "installed" | "done";

export interface SetupProgressItem {
  name: string;
  ready: boolean;
  reason?: string;
  /** Only for the setup code's holder (GET /v1/setup/progress): it can carry a backend's words. */
  message?: string;
}
export interface SetupProgress {
  capabilities: SetupProgressItem[];
  packages: SetupProgressItem[];
}
export interface SetupChoices {
  profile?: string;
  providers?: Record<string, string>;
  packages?: string[];
  adminUsername?: string;
  /** Spec 034: the domain and certificates chosen; left out for localhost. */
  https?: HTTPSSpecRecord;
}
export interface SetupRecord {
  choices?: SetupChoices;
  confirmedAt?: string;
  confirmedBy?: string;
  installedAt?: string;
  finishedAt?: string;
  finishedBy?: string;
  adopted?: string;
}
/** GET /v1/setup. */
export interface SetupStateView {
  state: SetupState;
  progress?: SetupProgress;
  /** serendipd's build stamp: preview-YYYYMMDD-sha7, or dev-… */
  version?: string;
  record?: SetupRecord;
}
/** GET /v1/setup/session: the code works. */
export interface SetupSession {
  state: SetupState;
  actor: string;
}

export interface SetupProfile {
  name: string;
  minNodes: number;
  minControlPlanes?: number;
  summary: string;
  lacks: string[];
  recommendedPackages?: string[];
}
export interface SetupNode {
  name: string;
  ready: boolean;
  controlPlane: boolean;
  cpuMillicores: number;
  memoryMiB: number;
  allocatableMiB: number;
  diskGiB: number;
  os?: string;
  kernel?: string;
  arch?: string;
  kubernetesVersion?: string;
}
export interface SetupMachine {
  nodes: SetupNode[];
  nodesError?: string;
  profile?: SetupProfile;
  notes?: string[];
}
export interface SetupProviderOption {
  name: string;
  summary?: string;
  availability: string;
  reason?: string;
  choosable: boolean;
  recommended: boolean;
}
export interface SetupCapabilityOption {
  name: string;
  title?: string;
  /** "bootstrap" for one chosen before Serendip started (the CNI). */
  chosenAt: string;
  default: string;
  recommendation?: string;
  found?: string;
  foundError?: string;
  change?: string;
  providers: SetupProviderOption[];
}
export interface PackageFit {
  name: string;
  tickable: boolean;
  reason?: string;
  shortMiB?: number;
  ticked: boolean;
}
export interface SetupPackageOption {
  name: string;
  capability: string;
  description?: string;
  requirements: unknown;
  recommended: boolean;
  fit: PackageFit;
}
/** An estimate from idle costs measured on reference hardware. */
export interface SetupFit {
  estimate: boolean;
  allocatableMiB: number;
  platformMiB: number;
  packagesMiB: number;
  appsMiB: number;
  headroomMiB: number;
  fits: boolean;
  shortMiB?: number;
}
/** GET /v1/setup/options. */
export interface SetupOptions {
  machine: SetupMachine;
  capabilities: SetupCapabilityOption[];
  packages: SetupPackageOption[];
  fit: SetupFit;
  /** Spec 034's "Domain and certificates" page; absent from a server before it. */
  https?: SetupHTTPSOptions;
}

export interface SetupAdmin {
  username: string;
  password?: string;
  generate?: boolean;
}
/** The body of review and confirm. */
export interface SetupDraft {
  providers: Record<string, string>;
  packages: string[];
  admin: SetupAdmin;
  /** Spec 034: left out keeps localhost. */
  https?: SetupHTTPS;
}
export interface SetupFailure {
  field: string;
  reason: string;
}
/** POST /v1/setup/review: never holds a password. */
export interface SetupReview {
  ok: boolean;
  choices: SetupChoices;
  password?: "chosen" | "generated";
  fit: SetupFit;
  failures: SetupFailure[];
}
/** POST /v1/setup/confirm: password only when generated, the one time it's shown. */
export interface SetupConfirmed {
  state: SetupState;
  choices: SetupChoices;
  password?: string;
}

export interface SetupRestoreBackup {
  id: string;
  madeAt: string;
  versions?: { format: number; storeSchema: number; secrets?: string; identity?: string };
  parts?: string[];
  counts?: Record<string, number>;
}
/** POST /v1/setup/restore/look. */
export interface SetupRestoreLook {
  install: string;
  vault: string;
  backups: SetupRestoreBackup[];
  more?: number;
  chosen?: SetupRestoreBackup;
  canRestore: boolean;
  refusals?: string[];
  unfinished?: { backup: string; startedAt: string };
}
export type SetupRestoreStatus = "none" | "running" | "failed" | "cutShort" | "restored";
export interface SetupRestoreStep {
  number: string;
  name: string;
  title: string;
  status: "pending" | "running" | "done" | "doneBefore" | "failed" | string;
  at?: string;
  lines?: string[];
}
/** GET /v1/setup/restore, and POST /v1/setup/restore's answer. */
export interface SetupRestoreProgress {
  status: SetupRestoreStatus;
  backup?: string;
  startedAt?: string;
  look?: string[];
  steps?: SetupRestoreStep[];
  error?: string;
  next?: string;
}

// The setup code is kept for reloads in sessionStorage (plan decision 12;
// RP-293): this tab only, gone when it closes, and cleared once the install
// is up, when the code stops working anyway. It's the one credential the
// console keeps in the browser, and only before anyone can sign in.
const codeKey = "serendip-setup-code";

export function savedSetupCode(): string {
  try {
    return sessionStorage.getItem(codeKey) ?? "";
  } catch {
    return "";
  }
}
export function saveSetupCode(code: string) {
  try {
    sessionStorage.setItem(codeKey, code);
  } catch {
    // Storage refused (private mode): the code is asked again after a reload.
  }
}
export function clearSetupCode() {
  try {
    sessionStorage.removeItem(codeKey);
  } catch {
    // Nothing kept.
  }
}
