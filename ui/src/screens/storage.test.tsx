import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { overviewOf } from "../test-overview";

// Spec 032 T013: volumes on the Component and Deployment forms and pages,
// the Volumes pages (volumes, backups, vaults, policies, restores), and
// what approvals and node actions say about apps' volumes.

const json = (status: number, body: unknown) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: Array<{ url: string; init: RequestInit }>;

function mockFetch(routes: Record<string, unknown>, write?: (url: string, init: RequestInit) => Response | undefined, perms: Record<string, Array<{ actions: string[] }>> = {}) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const method = init.method ?? "GET";
      if (method !== "GET") return write?.(url, init) ?? json(500, { title: "unexpected write", status: 500 });
      if (url.startsWith("/v1/authorization/permissions?scope=")) {
        const scope = decodeURIComponent(url.slice(url.indexOf("=") + 1));
        // As the API does: a backup holds no role assignments of its own.
        if (scope.startsWith("RecoveryPoint/")) return json(400, { title: "invalid", status: 400 });
        return json(200, { scope, permissions: perms[scope] ?? [{ actions: ["*"] }] });
      }
      if (url in routes) return json(200, routes[url]);
      if (url === "/v1/readiness") return json(200, {});
      if (url.startsWith("/v1/costs") || url.startsWith("/v1/insights")) return json(404, { title: "not found", status: 404 });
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
/** The button once it's enabled (permissions have loaded). */
const enabled = (name: string) =>
  waitFor(() => {
    const b = screen.getByRole("button", { name }) as HTMLButtonElement;
    expect(b.disabled).toBe(false);
    return b;
  });
const choose = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-19T10:00:00Z";
const GiB = 1024 ** 3;
const meta = (id: string, name: string, kind: string, owner?: [string, string]) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 8, ...(owner ? { ownerRefs: [{ kind: owner[0], id: owner[1] }] } : {}) });
const cond = (type: string, status: string, reason: string, message?: string) => ({ type, status, reason, ...(message ? { message } : {}), lastTransitionTime: at });

const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const envs = [
  { metadata: meta("e1", "development", "Environment", ["Project", "p1"]), spec: {}, status: {} },
  { metadata: meta("e2", "staging", "Environment", ["Project", "p1"]), spec: {}, status: {} },
];
const app = { metadata: meta("app1", "storefront", "Application", ["Project", "p1"]), spec: {}, status: {} };
const comp = {
  metadata: meta("c1", "web", "Component", ["Application", "app1"]),
  spec: { image: "nginx:1.27", ports: [{ name: "http", port: 80 }], volumes: [{ name: "data", mountPath: "/data", sizeBytes: GiB }] },
  status: { conditions: [cond("Ready", "True", "Deployed")] },
};
const dep = {
  metadata: meta("d1", "web", "Deployment", ["Environment", "e1"]),
  spec: { component: "c1", overrides: { volumes: [{ name: "data", sizeBytes: 2 * GiB }] } },
  status: { conditions: [cond("Ready", "True", "Deployed")], release: "web-3" },
};
const vol = {
  metadata: meta("v1", "web-data", "Volume", ["Environment", "e1"]),
  spec: { sizeBytes: 2 * GiB, component: "c1", environment: "e1", name: "data" },
  status: { claim: "x-0", attachedTo: "d1", nodes: ["n1"], protection: { copies: 1 }, sizeEnforced: false, conditions: [cond("Bound", "True", "Bound")] },
};
const unattached = { ...vol, status: { ...vol.status, attachedTo: undefined } };
const loose = { ...unattached, metadata: meta("v2", "old-data", "Volume", ["Environment", "e1"]), spec: { ...vol.spec, component: "c9", name: "old" } };
const vault = {
  metadata: meta("b1", "offsite", "BackupVault"),
  spec: { endpoint: "https://s3.example.com", bucket: "backups", accessKeySecretId: "s1", secretKeySecretId: "s2", encryptionKeySecretId: "s3" },
  status: { keyConfirmed: true, keyConfirmation: { at, by: "person:pat" }, conditions: [cond("Ready", "True", "Verified")] },
};
const point = (id: string, spec = {}, status = {}) => ({
  metadata: meta(id, `web-data-${id}`, "RecoveryPoint", ["Project", "p1"]),
  spec: { volume: "v1", vault: "b1", consistency: "stop", component: "c1", environment: "e1", volumeName: "data", ...spec },
  status: { phase: "Succeeded", startedAt: at, sizeBytes: 29, files: 1, consistent: true, settled: true, ...status },
});
const policy = {
  metadata: meta("bp1", "data-backups", "BackupPolicy", ["Volume", "v1"]),
  spec: { vault: "b1", keep: 7, consistency: "live", schedule: { frequency: "daily", at: "02:30", timeZone: "UTC" } },
  status: { nextRun: "2026-12-21T02:30:00Z", conditions: [cond("Ready", "True", "OnTime")] },
};

const routes: Record<string, unknown> = {
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/projects/p1": project,
  "/v1/environments": envs,
  "/v1/environments?ownerId=p1": envs,
  "/v1/environments/e1": envs[0],
  "/v1/applications": [app],
  "/v1/applications/app1": app,
  "/v1/components": [comp],
  "/v1/components/c1": comp,
  "/v1/components/c1/dependencies": { calls: [], calledBy: [] },
  "/v1/components/c1/schemas": { environment: {}, traits: {} },
  "/v1/deployments": [dep],
  "/v1/deployments/d1": dep,
  "/v1/projects/p1/overview": overviewOf(project, envs, [app], [comp], [dep]),
  "/v1/volumes": [vol, loose],
  "/v1/volumes/v1": vol,
  "/v1/volumes/v2": loose,
  "/v1/backupvaults": [vault],
  "/v1/backupvaults/b1": vault,
};

describe("volumes on the forms", () => {
  const directories = () => screen.getAllByLabelText("Directory", { selector: "input[id^=vol-]" });

  it("keeps a Component's volumes when it's edited, and adds one", async () => {
    mockFetch(routes, () => json(200, comp));
    open("/applications/app1/components/c1/edit");
    fireEvent.click(await screen.findByRole("button", { name: "Add volume" }));
    expect((directories()[0] as HTMLInputElement).value).toBe("/data");
    fireEvent.change(screen.getAllByLabelText("Volume name")[1]!, { target: { value: "logs" } });
    fireEvent.change(directories()[1]!, { target: { value: "/data/logs" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText("This overlaps volume data, at /data.")).toBeTruthy();
    expect(sent("PUT")).toBeUndefined();
    fireEvent.change(directories()[1]!, { target: { value: "/logs" } });
    fireEvent.change(screen.getAllByLabelText("Size")[1]!, { target: { value: "512" } });
    fireEvent.change(screen.getAllByLabelText("Unit")[1]!, { target: { value: "MiB" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT")!.body.spec.volumes).toEqual([...comp.spec.volumes, { name: "logs", mountPath: "/logs", sizeBytes: 512 * 1024 ** 2 }]);
  });

  it("shows why the server refused a change, not that someone else made one", async () => {
    mockFetch(routes, () => json(409, { title: "conflict", status: 409, detail: "Deployment web: the Component declares no volume data; change its overrides first" }));
    open("/applications/app1/components/c1/edit");
    fireEvent.click(await screen.findByRole("button", { name: "Remove volume data from this form" }));
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText(/change its overrides first/)).toBeTruthy();
    expect(screen.queryByText(/Someone changed this/)).toBeNull();
  });

  it("keeps an Environment's own size, and changes it", async () => {
    mockFetch(routes, () => json(200, dep));
    open("/applications/app1/components/c1/deployments/d1/configure");
    const size = (await screen.findByLabelText("Size of data")) as HTMLInputElement;
    expect(size.value).toBe("2");
    fireEvent.change(size, { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT")!.body.spec.overrides).toEqual({ volumes: [{ name: "data", sizeBytes: 3 * GiB }] });
  });
});

describe("volumes on the Component's pages", () => {
  it("lists each Environment's volume", async () => {
    mockFetch(routes);
    open("/projects/p1/applications/app1/components/c1/volumes");
    const t = await screen.findByRole("table", { name: "Each environment's volumes" });
    expect(within(t).getByRole("link", { name: "data" }).getAttribute("href")).toBe("/volumes/v1");
    expect(await within(t).findByText("development")).toBeTruthy();
    expect(within(t).getByText("Its files are lost")).toBeTruthy();
    expect(within(t).getByText("Never backed up")).toBeTruthy();
  });

  it("lists the volumes a Component's delete erases", async () => {
    const api = { ...comp, metadata: meta("c2", "api", "Component", ["Application", "app1"]) };
    mockFetch({
      ...routes,
      "/v1/graph/Component/c1/dependents": [{ Kind: "Deployment", ID: "d1" }, { Kind: "Volume", ID: "v1" }],
      "/v1/components?ownerId=app1": [comp, api],
      "/v1/components/c1/dependencies": { calls: [], calledBy: [{ from: "c2", to: "c1", port: 80, env: "WEB_URL" }] },
    });
    open("/applications/app1/components/c1");
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: /^Delete app/ }).getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(screen.getByRole("menuitem", { name: "Delete app" }));
    const panel = await screen.findByRole("dialog", { name: /^Delete [\w ]+ web\?$/ });
    expect(await within(panel).findByText("web-data")).toBeTruthy();
    // J10-1: what no backup can bring back is named. J10-2: so is what calls it.
    expect((await within(panel).findByText(/Never backed up: web-data/)).parentElement!.textContent).toBe("Never backed up: web-data. Its files can't be brought back.");
    expect(await within(panel).findByText("api calls it, and will stop getting an answer.")).toBeTruthy();
    expect(within(panel).getByText(/The volume's files are erased/)).toBeTruthy();
  });

  it("says the files stay after an undeploy", async () => {
    mockFetch(routes);
    open("/applications/app1/components/c1?tab=deploy");
    expect(await screen.findByText("Volume data")).toBeTruthy();
    fireEvent.click((await screen.findAllByRole("button", { name: "More" }))[0]!);
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove from development" }));
    expect(await screen.findByText(/so do its volumes there, with their files/)).toBeTruthy();
  });

  it("shows the files kept where nothing runs", async () => {
    mockFetch({ ...routes, "/v1/deployments": [], "/v1/volumes": [unattached] });
    open("/applications/app1/components/c1?tab=deploy");
    expect(await screen.findByText(/Deploying here attaches them again/)).toBeTruthy();
  });
});

describe("the Volumes page", () => {
  it("keeps volumes not in use apart, and says which files exist only once", async () => {
    mockFetch({ ...routes, "/v1/volumes": [{ ...vol, status: { ...vol.status, lastBackup: at } }, loose] });
    open("/volumes");
    const used = await screen.findByRole("table", { name: "Volumes in use" });
    expect(within(used).getByRole("link", { name: "data" })).toBeTruthy();
    expect(await within(used).findByText("web in development")).toBeTruthy();
    const un = screen.getByRole("table", { name: "Volumes not in use" });
    expect(within(un).getByRole("link", { name: "old" }).getAttribute("href")).toBe("/volumes/v2");
    expect(screen.getByText(/old has never been backed up\. If their files are lost/)).toBeTruthy();
  });

  it("shows a Project's own, in one environment or all, and opens one inside it", async () => {
    const elsewhere = { ...vol, metadata: meta("v8", "x", "Volume", ["Environment", "e8"]), spec: { ...vol.spec, environment: "e8", name: "elsewhere" } };
    const staging = { ...vol, metadata: meta("v7", "y", "Volume", ["Environment", "e2"]), spec: { ...vol.spec, environment: "e2", name: "stagingdata" } };
    mockFetch({ ...routes, "/v1/volumes": [vol, staging, elsewhere] });
    open("/projects/p1/volumes");
    expect(await screen.findByRole("link", { name: "stagingdata" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "data" }).getAttribute("href")).toBe("/projects/p1/volumes/v1");
    expect(screen.queryByText("elsewhere")).toBeNull();
    expect(screen.queryByRole("link", { name: "Backup vaults" })).toBeNull();
    fireEvent.change(screen.getByLabelText("Environment"), { target: { value: "e1" } });
    await waitFor(() => expect(screen.queryByText("stagingdata")).toBeNull());
    expect(await screen.findByRole("link", { name: "data" })).toBeTruthy();
  });

  it("lists backups, also of a volume that's gone", async () => {
    mockFetch({ ...routes, "/v1/recoverypoints": [point("r1"), point("r2", { volume: "gone" }, { consistent: false })] });
    open("/volumes?tab=backups");
    expect(await screen.findByText("Good, consistent")).toBeTruthy();
    expect(screen.getByText("Good, but may be inconsistent")).toBeTruthy();
    expect(await screen.findAllByText(/The volume is gone/)).toHaveLength(1);
  });
});

describe("one volume", () => {
  it("backs up only once a person picks what happens to the app", async () => {
    mockFetch(routes, () => json(201, point("r1", {}, { phase: "Queued" })));
    open("/volumes/v1");
    expect(await screen.findByText(/The size isn't a limit/)).toBeTruthy();
    expect(window.location.pathname).toBe("/projects/p1/volumes/v1");
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getByRole("menuitem", { name: /^Delete volume.*An app uses it/ }).getAttribute("aria-disabled")).toBe("true");
    fireEvent.click(await enabled("Back up now"));
    const panel = await screen.findByRole("dialog", { name: "Back up now" });
    const go = within(panel).getByRole("button", { name: "Back up now" }) as HTMLButtonElement;
    await waitFor(() => expect((within(panel).getByLabelText("Backup vault") as HTMLSelectElement).value).toBe("b1"));
    expect(go.disabled).toBe(true);
    fireEvent.click(within(panel).getByRole("radio", { name: /Stop the app/ }));
    fireEvent.click(go);
    await waitFor(() => expect(sent("POST")).toEqual({ url: "/v1/volumes/v1/backups", body: { vault: "b1", consistency: "stop" } }));
  });

  it("doesn't offer a vault whose key nobody confirmed", async () => {
    mockFetch({ ...routes, "/v1/backupvaults": [{ ...vault, status: { ...vault.status, keyConfirmed: false } }] });
    open("/volumes/v1");
    fireEvent.click(await enabled("Back up now"));
    expect(await screen.findByText(/can't be used: Nobody has confirmed they saved the key/)).toBeTruthy();
  });

  it("recommends a schedule and applies it only when saved", async () => {
    mockFetch(routes, () => json(201, policy));
    open("/volumes/v1");
    fireEvent.click(await enabled("Back up on a schedule"));
    expect(await screen.findByText(/Every day at 02:30, keeping 7, is recommended/)).toBeTruthy();
    expect((screen.getByRole("button", { name: "Save schedule" }) as HTMLButtonElement).disabled).toBe(true);
    choose("Time zone", "Europe/Amsterdam");
    fireEvent.click(screen.getByRole("radio", { name: /Keep the app running/ }));
    expect(sent("POST")).toBeUndefined();
    fireEvent.click(await enabled("Save schedule"));
    await waitFor(() => expect(sent("POST")).toBeDefined());
    expect(sent("POST")).toEqual({
      url: "/v1/backuppolicies",
      body: { metadata: { ownerRefs: [{ kind: "Volume", id: "v1" }] }, spec: { vault: "b1", schedule: { frequency: "daily", at: "02:30", timeZone: "Europe/Amsterdam" }, keep: 7, consistency: "live" } },
    });
  });

  it("shows the next run, and how many backups a lower keep deletes", async () => {
    const scheduled = ["r1", "r2", "r3"].map((id) => point(id, { policy: "bp1" }));
    mockFetch({ ...routes, "/v1/backuppolicies": [policy], "/v1/recoverypoints?volume=v1": [...scheduled, point("r4")] }, () => json(200, policy));
    open("/volumes/v1");
    expect(await screen.findByText("Next")).toBeTruthy();
    expect(screen.getByText("Every day at 02:30 (UTC)")).toBeTruthy();
    fireEvent.click(await enabled("Change schedule"));
    expect(screen.queryByText(/deletes the oldest/)).toBeNull();
    choose("Backups to keep", "1");
    expect(screen.getByText(/This volume has 3 scheduled backups. Keeping 1 deletes the oldest 2/)).toBeTruthy();
    fireEvent.click(await enabled("Save schedule"));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT")!.url).toBe("/v1/backuppolicies/bp1");
    expect(sent("PUT")!.body.spec).toEqual({ ...policy.spec, keep: 1 });
    expect(sent("PUT")!.body.metadata.resourceVersion).toBe(8);
  });

  it("asks for an approval to restore over it, and opens it", async () => {
    const asked = { metadata: meta("a1", "a1", "Approval"), spec: { action: { verb: "restore", target: { kind: "Volume", id: "v1" }, recoveryPoint: "r1" } }, status: { phase: "Pending", requestedBy: { actor: "person:pat" }, requestedAt: at } };
    mockFetch({ ...routes, "/v1/approvals/a1": asked, "/v1/recoverypoints": [point("r1"), point("r2", {}, { phase: "Failed" })] }, () => json(201, asked));
    open("/volumes/v1");
    fireEvent.click(await screen.findByRole("button", { name: "More" }));
    await waitFor(() => expect(screen.getByRole("menuitem", { name: /^Restore a backup/ }).getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(screen.getByRole("menuitem", { name: "Restore a backup" }));
    const select = (await screen.findByLabelText("Backup")) as HTMLSelectElement;
    expect(select.options).toHaveLength(2); // the failed one isn't offered
    fireEvent.change(select, { target: { value: "r1" } });
    expect(screen.getByText(/What's there now was never backed up/)).toBeTruthy();
    fireEvent.click(await enabled("Restore over this volume"));
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/a1"));
    expect(sent("POST")).toEqual({ url: "/v1/approvals", body: { action: { verb: "restore", target: { kind: "Volume", id: "v1" }, recoveryPoint: "r1" } } });
  });

  it("shows a failed restore with its reason", async () => {
    const why = "the app isn't ready on the restored files";
    const failed = { ...vol, status: { ...vol.status, restore: { id: "x", recoveryPoint: "r1", requestedAt: at, phase: "Failed" }, conditions: [cond("Bound", "True", "Bound"), cond("Restored", "False", "AppNotReady", why)] } };
    mockFetch({ ...routes, "/v1/volumes/v1": failed });
    open("/volumes/v1");
    expect((await screen.findAllByText(`The restore failed: ${why}`)).length).toBeGreaterThan(0);
  });
});

describe("one backup", () => {
  it("restores to a new volume, and says it waits for a deploy", async () => {
    const made = { ...vol, metadata: meta("v3", "web-data", "Volume") };
    mockFetch({ ...routes, "/v1/recoverypoints/r1": point("r1"), "/v1/volumes/v3": made }, () => json(201, made));
    open("/volumes/backups/r1");
    fireEvent.click(await enabled("Restore to a new volume"));
    // Where it came from has the volume already.
    expect(await screen.findByText(/has this volume in development already/)).toBeTruthy();
    fireEvent.change(within(screen.getByRole("dialog")).getByLabelText("Environment"), { target: { value: "e2" } });
    expect(await screen.findByText(/isn't deployed to staging, so the restore waits until it is/)).toBeTruthy();
    fireEvent.click(within(screen.getByRole("dialog", { name: "Restore to a new volume" })).getByRole("button", { name: "Restore to a new volume" }));
    await waitFor(() => expect(sent("POST")).toEqual({ url: "/v1/recoverypoints/r1/restore", body: { component: "c1", environment: "e2", name: "data" } }));
    await waitFor(() => expect(window.location.pathname).toBe("/projects/p1/volumes/v3"));
  });
});

describe("backup vaults", () => {
  it("finds a lost cluster's backups and adds the chosen ones to a Project", async () => {
    const source = { project: "shop", application: "storefront", component: "web", environment: "development", volume: "data", mountPath: "/data" };
    const found = [
      { volume: "old1", source, backups: 3, recorded: 0, oldest: at, newest: at },
      { volume: "old2", backups: 0, recorded: 0, reason: "WrongKey", message: "its backups were made with another encryption key" },
      { volume: "v1", source: { ...source, environment: "staging" }, backups: 2, recorded: 2, oldest: at, newest: at },
    ];
    const live: Record<string, unknown> = { ...routes, "/v1/projects": [project] };
    mockFetch(live, () => {
      const v = { ...vault, status: { ...vault.status, search: { requestedAt: at, phase: "Succeeded", found, settled: true } } };
      live["/v1/backupvaults/b1"] = v;
      return json(202, v);
    });
    open("/volumes/vaults/b1");
    fireEvent.click(await enabled("Look for backups"));
    expect(await screen.findByText("shop / storefront / web, development, volume data at /data")).toBeTruthy();
    expect(sent("POST")).toEqual({ url: "/v1/backupvaults/b1/search", body: {} });
    expect(screen.getByText("its backups were made with another encryption key")).toBeTruthy();
    expect(screen.getByText("0 of 3")).toBeTruthy();
    expect(screen.getByText("All of them")).toBeTruthy();

    fireEvent.click(await enabled("Add to a Project"));
    expect((screen.getByRole("button", { name: "Add to the Project" }) as HTMLButtonElement).disabled).toBe(true);
    const boxes = screen.getAllByRole("checkbox");
    expect(boxes.length).toBe(1); // not the unreadable one, nor the one that's all here
    fireEvent.click(boxes[0] as HTMLElement);
    await screen.findByRole("option", { name: "shop" });
    choose("Project", "p1");
    fireEvent.click(await enabled("Add to the Project"));
    await waitFor(() => expect(sent("POST")).toEqual({ url: "/v1/backupvaults/b1/search", body: { project: "p1", volumes: ["old1"] } }));
  });

  it("says where a backup found in a vault came from, and claims nothing it can't know", async () => {
    const p = point("r9", { volume: "old1", component: "gone", environment: "gone" }, { consistent: undefined, foundAt: at, source: { project: "lost", component: "web", environment: "prod", volume: "data" } });
    mockFetch({ ...routes, "/v1/recoverypoints/r9": p });
    open("/volumes/backups/r9");
    expect(await screen.findByText("lost / web, prod, volume data")).toBeTruthy();
    expect(screen.getByText("It isn't known whether the app was stopped")).toBeTruthy();
    expect(screen.getByText("Not recorded in the vault")).toBeTruthy();
  });

  const key = "ABCD-EFGH-IJKL";

  it("creates one from Secrets' names, once its fields are right", async () => {
    const secret = (id: string, name: string) => ({ metadata: meta(id, name, "Secret"), spec: { path: name }, status: {} });
    mockFetch({ ...routes, "/v1/secrets": [secret("s1", "s3-access"), secret("s2", "s3-secret")] }, () => json(201, vault));
    open("/volumes/vaults/new");
    await screen.findAllByText("s3-access (s3-access)");
    fireEvent.click(screen.getByRole("button", { name: "Create backup vault" }));
    expect(await screen.findByText(/Enter the server's address only/)).toBeTruthy();
    expect(sent("POST")).toBeUndefined();
    choose("Name", "offsite");
    choose("Endpoint", "https://s3.example.com");
    choose("Bucket", "backups");
    choose("Access key", "s1");
    choose("Secret key", "s2");
    fireEvent.click(await enabled("Create backup vault"));
    await waitFor(() =>
      expect(sent("POST")).toEqual({ url: "/v1/backupvaults", body: { metadata: { name: "offsite" }, spec: { endpoint: "https://s3.example.com", bucket: "backups", accessKeySecretId: "s1", secretKeySecretId: "s2" } } }),
    );
    expect(calls.some((c) => c.url.includes("/value"))).toBe(false);
  });

  it("shows the key once, and confirms it without repeating what was typed", async () => {
    const { encryptionKeySecretId: _none, ...noKey } = vault.spec;
    const live: Record<string, unknown> = { ...routes, "/v1/backupvaults/b1": { ...vault, spec: noKey, status: { keyConfirmed: false } } };
    mockFetch(live, (url) => {
      const confirmed = url.endsWith("/confirmkey");
      const v = confirmed ? vault : { ...vault, status: { keyConfirmed: false } };
      live["/v1/backupvaults/b1"] = v;
      return confirmed ? json(200, v) : json(201, { vault: v, key });
    });
    open("/volumes/vaults/b1");
    fireEvent.click(await enabled("Create encryption key"));
    fireEvent.click(await screen.findByRole("button", { name: "Show the key" }));
    expect(await screen.findByText(key)).toBeTruthy();
    expect(screen.getByRole("group", { name: "Confirm the key is saved" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull(); // it would cover the key
    choose("The key's last characters", "FGH-IJKL");
    expect(document.body.textContent!.split("FGH-IJKL")).toHaveLength(2); // only in the key itself
    fireEvent.click(await enabled("Confirm it's saved"));
    expect(await screen.findByText(/pat confirmed on/)).toBeTruthy();
    expect(sent("POST")).toEqual({ url: "/v1/backupvaults/b1/confirmkey", body: { lastCharacters: "FGH-IJKL" } });
    expect(document.body.textContent).not.toContain(key);
  });

  it("offers no change to somebody who may only read it", async () => {
    mockFetch(routes, undefined, { "/": [{ actions: ["*/read"] }], "BackupVault/b1": [{ actions: ["*/read"] }] });
    open("/volumes/vaults/b1");
    expect(await screen.findByText("Only an Owner of the whole platform may change a backup vault.")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Edit" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("approvals and nodes", () => {
  const approval = (action: object, preview: object) => ({
    metadata: meta("a1", "a1", "Approval"),
    spec: { action },
    status: { phase: "Pending", requestedBy: { actor: "agent:am/x" }, requestedAt: at, targetName: "n1", preview },
  });

  it("names the apps whose data a remove loses", async () => {
    const appVolumes = [
      { id: "v1", volume: "pvc-1", name: "data", component: { id: "c1", name: "web" }, environment: { id: "e1", name: "production" }, lastBackup: at },
      { id: "v2", volume: "pvc-2", name: "old", component: { id: "c2", name: "db" }, environment: { id: "e1", name: "production" } },
      { volume: "pvc-3" },
    ];
    mockFetch({ ...routes, "/v1/approvals/a1": approval({ verb: "remove", target: { kind: "Node", id: "n1" } }, { volumes: ["pvc-1", "pvc-2", "pvc-3"], appVolumes }) });
    open("/approvals/a1");
    const items = within((await screen.findByText("Apps' data on this node only")).parentElement!).getAllByRole("listitem");
    expect(items[0]!.textContent).toMatch(/^data of web in production, last backed up .*\(pvc-1\)$/);
    expect(items[1]!.textContent).toBe("old of db in production, never backed up (pvc-2)");
    expect(items[2]!.textContent).toBe("An app's volume you may not read (pvc-3)");
  });

  it("decides a restore at its volume, not at the platform", async () => {
    const a = approval({ verb: "restore", target: { kind: "Volume", id: "v1" }, recoveryPoint: "r1" }, { restore: { recoveryPoint: { id: "r1", name: "web-data-r1" } } });
    mockFetch({ ...routes, "/v1/approvals/a1": a }, undefined, { "/": [{ actions: [] }], "Volume/v1": [{ actions: ["*"] }] });
    open("/approvals/a1");
    await enabled("Approve");
    expect(screen.getByRole("link", { name: "web-data-r1" }).getAttribute("href")).toBe("/volumes/backups/r1");
  });

  it("lets a person decide an assistant's backup delete, by their roles on its Project", async () => {
    const a = approval({ verb: "delete", target: { kind: "RecoveryPoint", id: "r1" } }, {});
    mockFetch({ ...routes, "/v1/approvals/a1": { ...a, status: { ...a.status, ownerChain: [{ kind: "Project", id: "p1" }] } } }, undefined, { "/": [{ actions: [] }], "Project/p1": [{ actions: ["*"] }] });
    open("/approvals/a1");
    await enabled("Approve");
  });

  it("names them on the node's page before a remove is asked for", async () => {
    const node = { metadata: meta("n9", "t470", "Node"), spec: { role: "worker" }, status: { phase: "Joined", clusterName: "n1", conditions: [] } };
    mockFetch({ ...routes, "/v1/nodes/n9": node, "/v1/nodes": [node] });
    open("/nodes/n9");
    fireEvent.click(await enabled("More"));
    const remove = screen.getByRole("menuitem", { name: /^Remove machine/ });
    await waitFor(() => expect(remove.getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(remove);
    expect(await screen.findByText(/Removing it loses them/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "web-data" }).getAttribute("href")).toBe("/volumes/v1");
  });
});
