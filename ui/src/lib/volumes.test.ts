import { describe, expect, it } from "vitest";
import type { BackupVault, Condition, RecoveryPoint, Volume } from "../api/types";
import { backupWords, bytesText, fromSize, fromSizeOverrides, outageText, pointWords, protectionText, restoreWords, scheduledCount, scheduleText, sizeError, sizeText, spaceText, storageWords, timeZoneOK, toSize, toSizeOverrides, fromVolumeRows, toVolumeRows, vaultWords, volumeErrors, type VolumeRow } from "./volumes";

const at = "2026-12-20T10:00:00Z";
const now = new Date("2026-12-20T12:00:00Z");
const meta = { id: "x", name: "x", kind: "X", createdAt: at, updatedAt: at, resourceVersion: 1 };
const c = (type: string, status: "True" | "False" | "Unknown", reason: string, message?: string): Condition => ({ type, status, reason, ...(message ? { message } : {}), lastTransitionTime: at });
const vol = (status: Volume["status"]): Volume => ({ metadata: meta, spec: { sizeBytes: 1024 ** 3, component: "c", environment: "e", name: "data" }, status });
const point = (status: RecoveryPoint["status"], spec = {}): RecoveryPoint => ({ metadata: meta, spec: { volume: "v1", vault: "b", consistency: "stop", ...spec }, status });

describe("sizes", () => {
  it.each([1024 ** 2, 1 << 29, 1024 ** 3, 1500 * 1024 ** 2, 3 * 1024 ** 4, 1_500_000])("%d bytes goes through the form unchanged", (n) => {
    expect(fromSize(toSize(n))).toBe(n);
  });
  it.each([
    ["", "GiB", false],
    ["0", "GiB", false],
    ["abc", "GiB", false],
    ["-1", "GiB", false],
    ["1.5", "GiB", true],
    ["1", "MiB", true],
    ["0.5", "MiB", false],
    ["16", "TiB", true],
    ["17", "TiB", false],
  ])("%s %s is valid: %s", (size, unit, ok) => expect(sizeError({ size, unit }) === undefined).toBe(ok));
  it("words them", () => {
    expect([29, 1, 2048, 1 << 29, 1.5 * 1024 ** 3].map(bytesText)).toEqual(["29 bytes", "1 byte", "2 KiB", "512 MiB", "1.5 GiB"]);
  });
  it("leaves out an Environment's empty size", () => {
    expect(fromSizeOverrides({ data: { size: "", unit: "GiB", storage: "" }, logs: { size: "2", unit: "GiB", storage: "" } })).toEqual([{ name: "logs", sizeBytes: 2 * 1024 ** 3 }]);
  });
  it("sends back what it was given, the storage too", () => {
    const overrides = [{ name: "a", storage: "replicated" as const }, { name: "b", sizeBytes: 1024 ** 3, storage: "local" as const }, { name: "c", sizeBytes: 1024 ** 3 }];
    expect(fromSizeOverrides(toSizeOverrides(overrides))).toEqual(overrides);
    const declared = [{ name: "a", mountPath: "/a", sizeBytes: 1024 ** 3, storage: "replicated" as const }, { name: "b", mountPath: "/b", sizeBytes: 1024 ** 3 }];
    expect(fromVolumeRows(toVolumeRows(declared))).toEqual(declared);
  });
  it("states a storage package's space after replication", () => {
    const s = { copies: 2, usableBytes: 100 * 1024 ** 3, freeBytes: 50 * 1024 ** 3, largestVolumeBytes: 40 * 1024 ** 3, readAt: "" };
    expect(spaceText(s)).toBe("100 GiB for apps' data, with 2 copies of each volume. 50 GiB free now, and the largest volume that fits is 40 GiB.");
    expect(spaceText({ ...s, estimate: true })).toContain("An estimate");
  });
});

describe("declared volumes", () => {
  const row = (name: string, mountPath: string): VolumeRow => ({ rowKey: 1, name, mountPath, size: "1", unit: "GiB", storage: "local" });
  it.each<[string, VolumeRow[], string | undefined, string[]]>([
    ["two apart", [row("data", "/data"), row("logs", "/logs")], undefined, []],
    ["a bad name", [row("My Data", "/data")], undefined, ["0-name"]],
    ["one name twice", [row("data", "/a"), row("data", "/b")], undefined, ["1-name"]],
    ["no directory", [row("data", "")], undefined, ["0-path"]],
    ["the root", [row("data", "/")], undefined, ["0-path"]],
    ["a reserved one", [row("data", "/proc/x")], undefined, ["0-path"]],
    ["one inside another", [row("data", "/data"), row("logs", "/data/logs")], undefined, ["1-path"]],
    ["names that only start alike", [row("data", "/data"), row("logs", "/data2")], undefined, []],
    ["over the secret files", [row("data", "/etc/serendip")], "/etc/serendip/secrets", ["0-path"]],
  ])("%s", (_n, rows, secrets, want) => expect(Object.keys(volumeErrors(rows, secrets))).toEqual(want));
});

describe("a volume in words", () => {
  it("keeps protection and backups apart", () => {
    const v = vol({ protection: { copies: 1 }, sizeEnforced: false });
    expect(protectionText(v)).toBe("None: the data is on one node");
    expect(backupWords(v, now)).toEqual({ kind: "warn", word: "Never backed up" });
    expect(sizeText(v)).toContain("It isn't a limit");
    expect(protectionText(vol({}))).toBe("Not known yet");
    expect(protectionText(vol({ protection: { copies: 0 } }))).toBe("None: the data is gone");
    expect(protectionText(vol({ protection: { copies: 1, wanted: 2 } }))).toBe("Reduced: 1 of 2 copies now, so losing that node loses the data");
    expect(protectionText(vol({ protection: { copies: 2, wanted: 2 } }))).toBe("2 copies, each on another node");
  });
  it("says when backups go wrong, and when the last good one was", () => {
    expect(backupWords(vol({ lastBackup: at }), now).kind).toBe("ok");
    expect(backupWords(vol({ lastBackup: at, conditions: [c("BackedUp", "False", "BackupOverdue")] }), now).word).toMatch(/^Backup overdue, last backed up/);
    expect(backupWords(vol({ conditions: [c("BackedUp", "False", "LastBackupFailed")] }), now).word).toBe("Last backup failed, never backed up");
  });
  it("words its storage and restore", () => {
    expect(storageWords(vol({})).kind).toBe("unknown");
    expect(storageWords(vol({ conditions: [c("Bound", "False", "WaitingForFirstUse")] })).kind).toBe("progress");
    expect(storageWords(vol({ conditions: [c("Bound", "False", "DataMissing", "the claim is gone")] }))).toEqual({ kind: "error", word: "The data is missing: the claim is gone" });
    expect(restoreWords(vol({}))).toBeUndefined();
    const r = { id: "r", recoveryPoint: "p", requestedAt: at };
    expect(restoreWords(vol({ restore: { ...r, phase: "Failed" }, conditions: [c("Restored", "False", "WrongKey", "the key is wrong")] }))).toEqual({ kind: "error", word: "The restore failed: the key is wrong" });
    expect(restoreWords(vol({ restore: { ...r, phase: "Queued" }, conditions: [c("Restored", "Unknown", "Pending", "waiting for the app to be deployed")] }))!.word).toBe("Restore waiting for the app to be deployed");
    // Only a volume that had files of its own keeps them meanwhile.
    expect(restoreWords(vol({ restore: { ...r, phase: "Filling" } }))).toEqual({ kind: "progress", word: "Copying the backup into it" });
    expect(restoreWords(vol({ claim: "x", restore: { ...r, phase: "Filling" } }))!.word).toContain("keeps its own files");
  });
});

describe("backups and vaults in words", () => {
  it("never calls a live copy simply good", () => {
    expect(pointWords(point({ phase: "Succeeded", consistent: true })).kind).toBe("ok");
    expect(pointWords(point({ phase: "Succeeded", consistent: false }))).toEqual({ kind: "warn", word: "Good, but may be inconsistent" });
    expect(pointWords(point({ phase: "Failed", conditions: [c("Ready", "False", "TimedOut")] })).word).toBe("Failed: TimedOut");
  });
  it("measures the outage", () => {
    expect(outageText(point({}))).toBeUndefined();
    expect(outageText(point({ stoppedAt: at }))).toBe("The app is still stopped");
    expect(outageText(point({ stoppedAt: at, startedAgainAt: "2026-12-20T10:01:05Z" }))).toBe("1 min 5 s");
  });
  it("counts only good scheduled backups of the volume", () => {
    const good = { phase: "Succeeded" as const };
    expect(scheduledCount([point(good, { policy: "p" }), point(good), point({ phase: "Failed" }, { policy: "p" }), point(good, { policy: "p", volume: "v2" })], "v1")).toBe(1);
  });
  it("has a vault ready only with its key confirmed", () => {
    const vault = (keyConfirmed: boolean, conditions: Condition[], key?: string): BackupVault => ({
      metadata: meta,
      spec: { endpoint: "https://s3", bucket: "b", accessKeySecretId: "a", secretKeySecretId: "s", ...(key ? { encryptionKeySecretId: key } : {}) },
      status: { keyConfirmed, conditions },
    });
    const ok = [c("Ready", "True", "Verified")];
    expect(vaultWords(vault(true, ok, "k")).kind).toBe("ok");
    expect(vaultWords(vault(false, ok)).word).toBe("Needs an encryption key");
    expect(vaultWords(vault(false, ok, "k")).word).toBe("Nobody has confirmed they saved the key");
    expect(vaultWords(vault(true, [c("Ready", "False", "NoSuchBucket", "no bucket b")], "k")).word).toBe("Not ready: no bucket b");
    expect(vaultWords(vault(true, [], "k")).kind).toBe("progress");
  });
  it("words a schedule and checks a time zone", () => {
    expect(scheduleText({ frequency: "daily", at: "02:30", timeZone: "UTC" })).toBe("Every day at 02:30 (UTC)");
    expect(scheduleText({ frequency: "weekly", weekday: "sunday", at: "02:30", timeZone: "UTC" })).toBe("Every Sunday at 02:30 (UTC)");
    expect(["Europe/Amsterdam", "UTC", "", "Local", "Mars/Base", "+02:00"].map(timeZoneOK)).toEqual([true, true, false, false, false, false]);
  });
});
