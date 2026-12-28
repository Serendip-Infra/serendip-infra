import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { leave } from "../lib/passwordAgain";
import { kitState, lastStop, pointBytes, stopText, healthWords, initialChoice } from "../lib/platformbackup";
import type { PlatformBackupPolicy, PlatformRecoveryPoint } from "../api/types";

// Spec 038 T016: Serendip's own backup (status, schedule, kit, backups), the
// paused banner and the restore's review.

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

let calls: Array<{ url: string; init: RequestInit }>;

function mockFetch(routes: Record<string, unknown>, write?: (url: string, init: RequestInit) => Response | undefined, perms: Array<{ actions: string[] }> = [{ actions: ["*"] }]) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const method = init.method ?? "GET";
      if (method !== "GET") return write?.(url, init) ?? json(500, { title: "unexpected write", status: 500 });
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "/", permissions: perms });
      if (url in routes) {
        const r = routes[url];
        return r instanceof Response ? r.clone() : json(200, r);
      }
      if (url === "/v1/platformbackup/policy" || url === "/v1/platform/restore" || url.startsWith("/v1/approvals/")) return json(404, { title: "not found", status: 404 });
      if (url === "/v1/readiness") return json(200, {});
      return json(200, []);
    }),
  );
}

const sent = (method: string) => {
  const c = calls.filter((x) => x.init.method === method).at(-1);
  return c ? { url: c.url, body: c.init.body ? JSON.parse(c.init.body as string) : undefined } : undefined;
};
const open = (path: string) => {
  window.history.replaceState(null, "", path);
  render(<App />);
};
const enabled = (name: string) =>
  waitFor(() => {
    const b = screen.getByRole("button", { name }) as HTMLButtonElement;
    expect(b.disabled).toBe(false);
    return b;
  });

beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-21T03:00:00Z";
const MiB = 1024 ** 2;
const meta = (id: string, name: string, kind: string) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 4 });
const vault = {
  metadata: meta("vault1", "offsite", "BackupVault"),
  spec: { endpoint: "https://s3.example.com", bucket: "serendip", accessKeySecretId: "s1", secretKeySecretId: "s2", encryptionKeySecretId: "s3" },
  status: { keyConfirmed: true, conditions: [{ type: "Ready", status: "True", reason: "Verified", lastTransitionTime: at }] },
};
const policy = (status: Partial<PlatformBackupPolicy["status"]> = {}): PlatformBackupPolicy => ({
  metadata: meta("pol1", "platform", "PlatformBackupPolicy"),
  spec: { vault: "vault1", schedule: { frequency: "daily", at: "03:00", timeZone: "UTC" }, keep: 7 },
  status: { since: at, ...status },
});
/** A good backup; a key given as undefined in extra is left out. */
function point(id: string, extra: { [K in keyof PlatformRecoveryPoint["status"]]?: PlatformRecoveryPoint["status"][K] | undefined } = {}, scheduled = false): PlatformRecoveryPoint {
  const status: Record<string, unknown> = {
    phase: "Succeeded",
    startedAt: at,
    finishedAt: "2026-12-21T03:00:40Z",
    parts: [
      { part: "secrets", snapshot: "a1", sizeBytes: 2 * MiB, files: 12 },
      { part: "identity", snapshot: "b2", sizeBytes: 3 * MiB, files: 40 },
      { part: "host", snapshot: "c3", sizeBytes: 5 * MiB, files: 6 },
    ],
    stop: { approval: "ap1", since: "2026-12-21T03:00:05Z", deadline: "2026-12-21T03:02:05Z", startedAgainAt: "2026-12-21T03:00:15Z" },
    versions: { format: 2, storeSchema: 17, secrets: "2.4.1", identity: "0.9.0" },
  };
  for (const [k, v] of Object.entries(extra)) {
    if (v === undefined) delete status[k];
    else status[k] = v;
  }
  return { metadata: meta(id, `platform-${id}`, "PlatformRecoveryPoint"), spec: { vault: "vault1", scheduled }, status: status as PlatformRecoveryPoint["status"] };
}
const confirmed = { confirmedAt: at, confirmedBy: "person:ana", from: { install: "i", vault: "vault1", endpoint: "https://s3.example.com", bucket: "serendip" } };

describe("words", () => {
  it("says the stop, the size, the kit and the health honestly", () => {
    const p = point("x");
    expect(stopText(p)).toBe("10 s");
    expect(pointBytes(p)).toBe(10 * MiB);
    expect(stopText(point("y", { stop: undefined }))).toBe("Not stopped");
    expect(lastStop([point("q", { phase: "Failed", stop: undefined }), p])?.seconds).toBe(10);
    expect(lastStop([])).toBeUndefined();
    expect(kitState(policy(), undefined)).toBe("none");
    expect(kitState(policy({ kitShownAt: at }), undefined)).toBe("shown");
    expect(kitState(policy({ kit: confirmed }), undefined)).toBe("saved");
    expect(kitState(policy({ kit: confirmed }), { status: "False", reason: "RecoveryKitOutOfDate", message: "the recovery kit is out of date" })).toBe("outOfDate");
    expect(healthWords(undefined).word).toBe("Not reported");
    expect(healthWords({ status: "Unknown", reason: "NeverBackedUp", message: "never backed up" })).toEqual({ kind: "unknown", word: "Never backed up" });
    expect(healthWords({ status: "False", reason: "Failed", message: "the last platform backup failed" }).kind).toBe("error");
    // "Start empty" is never preselected.
    expect(initialChoice({ id: "v", name: "data" })).toBe("");
    expect(initialChoice({ id: "v", name: "data", lastBackup: { id: "rp", finishedAt: at } })).toBe("restore");
  });
});

describe("Serendip's own backup", () => {
  it("recommends a daily schedule, shows the outage before it's turned on, and saves it", async () => {
    mockFetch({ "/v1/backupvaults": [vault], "/v1/availability": { layers: [], environment: "single-instance", platformBackup: { status: "Unknown", reason: "NeverBackedUp", message: "never backed up" } } }, (url, init) =>
      url === "/v1/platformbackup/policy" && init.method === "PUT" ? json(201, policy()) : undefined,
    );
    open("/platform/backup");
    await screen.findByText(/Nothing backs Serendip up/);
    expect(screen.getByRole("status").textContent).toContain("Never backed up");
    fireEvent.click(await enabled("Set up backups"));
    expect(screen.getByText(/Every day at 03:00, keeping 7, is recommended/)).toBeTruthy();
    expect(screen.getByText(/Not measured here yet/)).toBeTruthy();
    expect((screen.getByLabelText("Time") as HTMLInputElement).value).toBe("03:00");
    expect((screen.getByLabelText("Backups to keep") as HTMLInputElement).value).toBe("7");
    fireEvent.change(screen.getByLabelText("Backup vault"), { target: { value: "vault1" } });
    fireEvent.change(screen.getByLabelText("Time zone"), { target: { value: "UTC" } });
    fireEvent.click(await enabled("Save schedule"));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT")).toEqual({ url: "/v1/platformbackup/policy", body: { spec: { vault: "vault1", schedule: { frequency: "daily", at: "03:00", timeZone: "UTC" }, keep: 7 } } });
  });

  it("holds backups back until the kit is saved, shows the kit once, and confirms it by its last characters", async () => {
    const kit = "serendip-recovery-kit: 1\nendpoint: https://s3.example.com\ncheck: ABCD-EFGH";
    mockFetch({ "/v1/platformbackup/policy": policy(), "/v1/backupvaults": [vault] }, (url) => {
      if (url === "/v1/platformbackup/policy/kit") return json(201, { policy: policy({ kitShownAt: at, kitShownTo: "person:ana" }), kit });
      if (url === "/v1/platformbackup/policy/confirmkit") return json(200, policy({ kit: confirmed }));
      return undefined;
    });
    open("/platform/backup");
    await screen.findByText("Not made yet");
    expect(screen.getByText(/can read every secret/)).toBeTruthy();
    // Back up now waits for the kit, and says why.
    await waitFor(() => expect(screen.getByText(/Save the recovery kit first/)).toBeTruthy());
    expect((screen.getByRole("button", { name: "Back up now" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(await enabled("Make recovery kit"));
    fireEvent.click(await enabled("Show the kit"));
    const shown = await screen.findByRole("group", { name: "The recovery kit" });
    expect(within(shown).getByText(/check: ABCD-EFGH/)).toBeTruthy();
    // The kit is never in the "same request" box.
    for (const box of document.querySelectorAll(".api-eq")) expect(box.textContent).not.toContain("ABCD-EFGH");
    // Beside the kit, never a dialog over it: it's shown only once.
    expect(screen.getByRole("group", { name: "Confirm the kit is saved" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.change(screen.getByLabelText("The kit's last characters"), { target: { value: "ABCD-EFGH" } });
    fireEvent.click(await enabled("Confirm it's saved"));
    await waitFor(() => expect(sent("POST")).toEqual({ url: "/v1/platformbackup/policy/confirmkit", body: { lastCharacters: "ABCD-EFGH" } }));
    await waitFor(() => expect(screen.queryByRole("group", { name: "The recovery kit" })).toBeNull());
    for (const box of document.querySelectorAll(".api-eq")) expect(box.textContent).not.toContain("ABCD-EFGH");
  });

  it("asks for the password before the kit, and opens the dialog again after", async () => {
    sessionStorage.clear();
    const went = vi.spyOn(leave, "to").mockImplementation(() => {});
    mockFetch({ "/v1/platformbackup/policy": policy(), "/v1/backupvaults": [vault] }, (url) =>
      url === "/v1/platformbackup/policy/kit" ? json(403, { type: "urn:serendip:problem:confirm-sign-in", title: "confirm", detail: "Your password wasn't confirmed." }) : undefined,
    );
    open("/platform/backup");
    fireEvent.click(await enabled("Make recovery kit"));
    fireEvent.click(await enabled("Show the kit"));
    await waitFor(() => expect(went).toHaveBeenCalledWith("/auth/confirm?return=%2Fbackup"));
    // Not left busy: the browser's Back may show this page as it was.
    await enabled("Show the kit");
    cleanup();
    open("/platform/backup");
    await enabled("Show the kit");
    expect(calls.filter((c) => c.url.endsWith("/kit"))).toHaveLength(1);
    expect(sessionStorage).toHaveLength(0);
    // It wasn't enough: the reason, not the password page over and over.
    fireEvent.click(await enabled("Show the kit"));
    await screen.findByText(/wasn't confirmed/);
    expect(went).toHaveBeenCalledTimes(1);
    went.mockRestore();
  });

  it("lists backups with their stop and size, and asks before a backup with the measured outage", async () => {
    const made = point("new1", { phase: "Queued", parts: [], stop: undefined, startedAt: undefined });
    mockFetch(
      { "/v1/platformbackup/policy": policy({ kit: confirmed }), "/v1/platformbackup/backups": [point("p2", {}, true)], "/v1/backupvaults": [vault], "/v1/platformbackup/backups/new1": made },
      (url, init) => (url === "/v1/platformbackup/backups" && init.method === "POST" ? json(201, made) : undefined),
    );
    open("/platform/backup");
    const row = (await screen.findByRole("cell", { name: "Good" })).closest("tr")!;
    expect(row.textContent).toContain("Good");
    expect(row.textContent).toContain("10 MiB");
    expect(row.textContent).toContain("10 s");
    expect(row.textContent).toContain("on schedule");
    fireEvent.click(await enabled("Back up now"));
    expect(screen.getByText(/The last one took 10 s/)).toBeTruthy();
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Back up now" }));
    await waitFor(() => expect(sent("POST")?.url).toBe("/v1/platformbackup/backups"));
    await waitFor(() => expect(window.location.pathname).toBe("/backup/new1"));
  });

  it("shows a backup's parts and deletes it through an approval", async () => {
    mockFetch({ "/v1/platformbackup/backups/p2": point("p2") }, (url, init) =>
      url === "/v1/platformbackup/backups/p2" && init.method === "DELETE" ? new Response(null, { status: 204, headers: { "Serendip-Approval-Id": "ap9" } }) : undefined,
    );
    open("/platform/backup/p2");
    await screen.findByText("Secrets: the secrets store's files");
    expect(screen.getByText("Host: Serendip's store, keys and settings")).toBeTruthy();
    fireEvent.click(await enabled("More"));
    const item = screen.getByRole("menuitem", { name: /^Delete backup/ });
    await waitFor(() => expect(item.getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(item);
    fireEvent.click(await enabled("Delete platform backup"));
    await waitFor(() => expect(sent("DELETE")?.url).toBe("/v1/platformbackup/backups/p2"));
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/ap9"));
  });

  it("offers nothing that writes to someone who isn't an Owner", async () => {
    mockFetch({ "/v1/platformbackup/policy": policy({ kit: confirmed }), "/v1/backupvaults": [vault] }, undefined, [{ actions: ["*/read"] }]);
    open("/platform/backup");
    await screen.findByText("Saved");
    fireEvent.click(await enabled("More"));
    for (const i of screen.getAllByRole("menuitem")) expect(i.getAttribute("aria-disabled")).toBe("true");
    expect((screen.getByRole("button", { name: "Back up now" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "Make it again" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

const review = (paused = true) => ({
  paused,
  version: 7,
  restore: { recoveryPoint: "rp1", backupAt: at, fromInstall: "a".repeat(32), restoredAt: "2026-12-21T09:00:00Z", version: 7, ...(paused ? {} : { resumedAt: "2026-12-21T09:30:00Z", resumedBy: "person:ana", images: [{ component: "c1", image: "registry/shop:abc", commit: "abc", since: at, state: "Rebuilt" }] }) },
  cannotKnow: "Everything is as it was at 2026-12-21 03:00 UTC, when the backup was made.",
  approvals: [{ id: "ap5", verb: "delete", target: { kind: "Deployment", id: "d1" }, targetName: "web", phase: "Approved", requestedBy: "person:bo", requestedAt: at, cancellable: true }],
  lostNodes: [{ kind: "Node", id: "n1", name: "old-node" }],
  endedByRestore: [],
  rebuild: [{ deployment: "d1", name: "web", component: "c1" }],
  volumes: [
    { id: "v1", name: "data", lastBackup: { id: "b1", finishedAt: at }, default: "restore" },
    { id: "v2", name: "cache" },
  ],
  missingReleases: [],
});

describe("Paused after a restore", () => {
  it("says so on every page, and links to the review", async () => {
    mockFetch({ "/v1/platform/restore": review() });
    open("/projects");
    const link = await screen.findByRole("link", { name: "Review the restore" });
    expect(link.closest(".banner")?.textContent).toContain("Paused after a restore");
  });

  it("shows no banner on an install that wasn't restored", async () => {
    mockFetch({});
    open("/projects");
    await waitFor(() => expect(calls.some((c) => c.url === "/v1/platform/restore")).toBe(true));
    expect(screen.queryByText(/Paused after a restore/)).toBeNull();
  });

  it("asks a choice for a volume without a backup, cancels an approval, and resumes on the review's version", async () => {
    const routes: Record<string, unknown> = { "/v1/platform/restore": review() };
    mockFetch(routes, (url) => {
      if (url === "/v1/platform/restore/approvals/ap5/cancel") return json(200, review());
      if (url === "/v1/platform/restore/resume") {
        routes["/v1/platform/restore"] = review(false);
        return json(200, review(false));
      }
      return undefined;
    });
    open("/platform/restore");
    await screen.findByText(/when the backup was made/);
    expect(screen.getByText(/Node old-node/)).toBeTruthy();
    fireEvent.click(await enabled("Cancel"));
    fireEvent.click(await enabled("Cancel the approval"));
    await waitFor(() => expect(sent("POST")?.url).toBe("/v1/platform/restore/approvals/ap5/cancel"));
    // The volume without a backup has no choice made for it, so the resume waits.
    expect((screen.getByLabelText("data") as HTMLSelectElement).value).toBe("restore");
    expect((screen.getByLabelText("cache") as HTMLSelectElement).value).toBe("");
    await waitFor(() => expect(screen.getByText("Choose for cache first.")).toBeTruthy());
    fireEvent.change(screen.getByLabelText("cache"), { target: { value: "later" } });
    fireEvent.click(await enabled("Resume Serendip"));
    fireEvent.click(await enabled("Resume"));
    await waitFor(() => expect(sent("POST")?.url).toBe("/v1/platform/restore/resume"));
    expect(sent("POST")?.body).toEqual({ version: 7, volumes: { v1: { choice: "restore" }, v2: { choice: "later" } } });
    // The banner goes at once, not at its next poll a minute later.
    await waitFor(() => expect(screen.queryByRole("link", { name: "Review the restore" })).toBeNull());
  });

  it("shows where each image is after the resume", async () => {
    mockFetch({ "/v1/platform/restore": review(false) });
    open("/platform/restore");
    await screen.findByText("Built again");
    expect(screen.queryByRole("button", { name: "Resume Serendip" })).toBeNull();
  });
});
