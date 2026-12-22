// Serendip's own backup and the restore's review in words (spec 038). The
// backup's health, the recovery kit and each backup's phase map onto the
// five status kinds; nothing is said that the API didn't.
import type { PlatformBackupHealth, PlatformBackupPolicy, PlatformRecoveryPoint, RestoreImageState, ReviewVolume, VolumeChoice } from "../api/types";
import type { StatusKind } from "../components/Status";

interface Words {
  kind: StatusKind;
  word: string;
}

export const platformBackupPath = "/platform/backup";
export const platformRestorePath = "/platform/restore";
export const platformPointPath = (id: string) => `/platform/backup/${encodeURIComponent(id)}`;

/** Said on window once a person resumes, so the paused banner goes at once, not at its next poll. */
export const resumedEvent = "serendip:resumed";

/** The schedule the console recommends (plan decision 5). It applies only once a person saves it. */
export const recommendedPlatform = { frequency: "daily" as const, at: "03:00", keep: "7" };

/** core/resource MaxPlatformStop: past it the backup fails and both services start again. */
export const maxStopText = "2 minutes";

/** The platform's availability line for Serendip's own backups. */
export function healthWords(h: PlatformBackupHealth | undefined): Words {
  if (!h) return { kind: "unknown", word: "Not reported" };
  if (h.status === "True") return { kind: "ok", word: "Backed up" };
  if (h.status === "False") return { kind: "error", word: h.message ? capital(h.message) : h.reason };
  return { kind: "unknown", word: h.message ? capital(h.message) : "Never backed up" };
}

/** A platform backup's state. A failed one says why, from its Ready condition. */
export function platformPointWords(p: PlatformRecoveryPoint): Words {
  switch (p.status.phase) {
    case "Succeeded":
      return { kind: "ok", word: "Good" };
    case "Failed": {
      const c = p.status.conditions?.find((x) => x.type === "Ready");
      const why = c?.message || c?.reason;
      return { kind: "error", word: `Failed${why ? `: ${why}` : ""}` };
    }
    case "Preparing":
      return { kind: "progress", word: "Preparing the copy" };
    case "Copying":
      return { kind: "progress", word: "Copying, sign-in and Secrets stopped" };
    case "Uploading":
      return { kind: "progress", word: "Sending to the vault" };
    default:
      return { kind: "progress", word: "Waiting to start" };
  }
}

/** The seconds sign-in and Secrets were stopped; undefined when they weren't, or still are. */
export function stopSeconds(p: PlatformRecoveryPoint): number | undefined {
  const s = p.status.stop;
  if (!s?.startedAgainAt) return undefined;
  return Math.max(0, Math.round((Date.parse(s.startedAgainAt) - Date.parse(s.since)) / 1000));
}

export function secondsText(s: number): string {
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

/** How long a backup stopped sign-in and Secrets, in words. */
export function stopText(p: PlatformRecoveryPoint): string {
  const s = p.status.stop;
  if (!s) return "Not stopped";
  if (!s.startedAgainAt) return p.status.phase === "Failed" ? "Not started again yet" : "Stopped now";
  return secondsText(stopSeconds(p) ?? 0);
}

/** The newest measured stop, from backups newest first: what a schedule would cost. */
export function lastStop(points: PlatformRecoveryPoint[]): { seconds: number; point: PlatformRecoveryPoint } | undefined {
  for (const p of points) {
    const seconds = stopSeconds(p);
    if (seconds !== undefined) return { seconds, point: p };
  }
  return undefined;
}

/** The size of all of a backup's parts, or undefined when none reported one. */
export function pointBytes(p: PlatformRecoveryPoint): number | undefined {
  const sizes = (p.status.parts ?? []).map((x) => x.sizeBytes).filter((n): n is number => typeof n === "number");
  return sizes.length ? sizes.reduce((a, b) => a + b, 0) : undefined;
}

export const pointTime = (p: PlatformRecoveryPoint) => p.status.startedAt ?? p.metadata.createdAt;

export const pointDone = (p: PlatformRecoveryPoint) => p.status.phase === "Succeeded" || p.status.phase === "Failed";

/** Good scheduled backups: what keep counts. Ones asked for by hand don't. */
export const scheduledGood = (points: PlatformRecoveryPoint[]) => points.filter((p) => p.spec.scheduled && p.status.phase === "Succeeded").length;

export type KitState = "none" | "shown" | "saved" | "outOfDate";

/**
 * Where the recovery kit is: never made, made but nobody confirmed saving
 * it, confirmed, or confirmed but out of date (the health says so: a key or
 * the vault changed since).
 */
export function kitState(p: PlatformBackupPolicy, health: PlatformBackupHealth | undefined): KitState {
  if (p.status.kit) return health?.reason === "RecoveryKitOutOfDate" ? "outOfDate" : "saved";
  return p.status.kitShownAt ? "shown" : "none";
}

export const kitWords: Record<KitState, Words> = {
  none: { kind: "warn", word: "Not made yet" },
  shown: { kind: "warn", word: "Nobody has confirmed they saved it" },
  saved: { kind: "ok", word: "Saved" },
  outOfDate: { kind: "warn", word: "Out of date: make a new one" },
};

/** The person's name from an actor ("person:ana" is "ana"). */
export const actorName = (actor: string) => actor.replace(/^person:/, "");

/** A volume's choice before anyone picks: a restore of its last backup, or nothing. "Start empty" is never preselected. */
export const initialChoice = (v: ReviewVolume): VolumeChoice | "" => (v.lastBackup ? "restore" : "");

export const choiceWords: Record<VolumeChoice, string> = {
  restore: "Restore its last backup",
  empty: "Start empty",
  later: "Decide later: the app waits",
};

export const imageWords: Record<RestoreImageState, Words> = {
  Checking: { kind: "progress", word: "Looking for the image" },
  Present: { kind: "ok", word: "The image was still there" },
  Rebuilding: { kind: "progress", word: "Building it again" },
  Rebuilt: { kind: "ok", word: "Built again" },
  Lost: { kind: "error", word: "Couldn't be built again" },
};

function capital(s: string) {
  return s.charAt(0).toUpperCase() + s.slice(1);
}
