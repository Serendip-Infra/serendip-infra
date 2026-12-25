// The setup wizard's rules that aren't drawing (spec 033). The server checks
// every draft again on review and confirm: these only say early what it
// will say, and never decide for it.
import type { StatusKind } from "../components/Status";
import type { SetupDraft, SetupOptions, SetupProgressItem, SetupRestoreStep } from "../api/setup";

export { wizardState } from "./setupState";

/** The wizard's pages, in order, for a fresh install. */
export const freshPages = ["machine", "path", "capabilities", "packages", "domain", "admin", "review"] as const;
export type FreshPage = (typeof freshPages)[number];

/** A typed code as the server compares it: upper case, hyphens and spaces gone. */
export function normalizeCode(code: string): string {
  return code.replace(/[-\s]/g, "").toUpperCase();
}

/**
 * The draft the wizard starts from: each capability's recommended provider,
 * and the packages that fit and start ticked. A capability chosen at
 * bootstrap is left out: the server records what it found, and refuses a
 * name for one it can't tell.
 */
export function initialDraft(o: SetupOptions): SetupDraft {
  const providers: Record<string, string> = {};
  for (const c of o.capabilities) {
    if (c.chosenAt !== "bootstrap" && c.default) providers[c.name] = c.default;
  }
  return { providers, packages: o.packages.filter((p) => p.fit.ticked && p.fit.tickable).map((p) => p.name), admin: { username: "admin", generate: false } };
}

/** What a review failure is about, in words: the capability's title for "providers.x". */
export function failureSubject(field: string, titles: Record<string, string>): string | undefined {
  if (field === "https" || field.startsWith("https.")) return "Domain and certificates";
  const m = /^providers\.(.+)$/.exec(field);
  return m ? (titles[m[1]!] ?? m[1]) : undefined;
}

/** The page a review failure belongs on, from its field. */
export function pageOfField(field: string): FreshPage {
  if (field === "machine") return "machine";
  if (field.startsWith("providers")) return "capabilities";
  if (field.startsWith("packages")) return "packages";
  if (field.startsWith("admin")) return "admin";
  if (field === "https" || field.startsWith("https.")) return "domain";
  return "review";
}

/** The administrator's username, as identity.FirstAdmin checks it. */
export function usernameError(u: string): string | undefined {
  if (u === "") return undefined; // the server's default, admin
  if (u.length < 3 || u.length > 32) return "3 to 32 characters.";
  if (!/^[a-z0-9._-]+$/.test(u)) return "Lowercase letters, digits, dots, hyphens and underscores only.";
  return undefined;
}

/** At least 12 characters; the server checks the rest (no control characters, at most 128 bytes). */
export const passwordMin = 12;
export function passwordError(p: string, again: string): string | undefined {
  if ([...p].length < passwordMin) return `At least ${passwordMin} characters, or let Serendip generate one.`;
  if (new TextEncoder().encode(p).length > 128) return "At most 128 bytes.";
  if (p !== again) return "The two passwords differ.";
  return undefined;
}

/** Memory in MiB as people read it. */
export function memoryText(mib: number): string {
  if (!Number.isFinite(mib) || mib <= 0) return "unknown";
  return mib >= 1024 ? `${(mib / 1024).toFixed(1)} GiB` : `${Math.round(mib)} MiB`;
}

/** A capability's or package's progress, on the five states. */
export function progressKind(item: SetupProgressItem): StatusKind {
  if (item.ready) return "ok";
  if (item.reason === "SetupFailed" || item.reason === "InstallFailed") return "error";
  if (!item.reason) return "unknown";
  return "progress";
}
export function progressWord(item: SetupProgressItem): string {
  if (item.ready) return "Ready";
  if (item.reason === "SetupFailed" || item.reason === "InstallFailed") return "Failed, retrying";
  if (!item.reason) return "Waiting";
  return "Installing";
}

/** One restore step's status, on the five states. */
export function restoreStepKind(s: SetupRestoreStep["status"]): StatusKind {
  switch (s) {
    case "done":
    case "doneBefore":
      return "ok";
    case "running":
      return "progress";
    case "failed":
      return "error";
    default:
      return "unknown";
  }
}
export const restoreStepWords: Record<string, string> = {
  pending: "Not started",
  running: "Running",
  done: "Done",
  doneBefore: "Done before",
  failed: "Failed",
};
