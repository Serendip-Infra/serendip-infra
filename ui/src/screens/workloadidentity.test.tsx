import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { forgetShared } from "../api/shared";
import { overviewOf } from "../test-overview";

// Spec 036 T013: a Deployment's identity and secret files on its configure
// form and stage view, the Component's secret files, the Workload
// principal on the Access screen, the Secret page's location, writer and
// access log, the workload audit switch, and the secret-files package's
// users and refresh settings. No value is ever fetched.

const json = (status: number, body: unknown) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: Array<{ url: string; init: RequestInit }>;
type Perms = Record<string, Array<{ actions?: string[]; dataActions?: string[] }>>;

/** routes answer GETs; perms names each scope's permissions (default: everything). */
function mockFetch(routes: Record<string, unknown>, other?: (url: string, init: RequestInit) => Response | undefined, perms: Perms = {}) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      const method = init.method ?? "GET";
      const answer = other?.(url, init);
      if (answer) return answer;
      if (url.startsWith("/v1/authorization/permissions?scope=")) {
        const scope = decodeURIComponent(url.slice(url.indexOf("=") + 1));
        return json(200, { scope, permissions: perms[scope] ?? [{ actions: ["*"] }] });
      }
      if (method === "GET" && url in routes) return json(200, routes[url]);
      if (method === "GET" && url === "/v1/readiness") return json(200, {});
      if (url.startsWith("/v1/costs") || url.startsWith("/v1/insights")) return json(404, { title: "not found", status: 404 });
      return json(200, []);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);
const noValueReads = () => expect(calls.some((c) => c.url.includes("/value"))).toBe(false);
const sent = (method: string, path?: string) => {
  const c = calls.find((x) => x.init.method === method && (!path || x.url === path));
  return c ? JSON.parse(c.init.body as string) : undefined;
};

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-13T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({
  id,
  name,
  kind,
  createdAt: at,
  updatedAt: at,
  resourceVersion: 8,
  ...(ownerRefs ? { ownerRefs } : {}),
});
const cond = (type: string, status: string, reason: string, message?: string) => ({ type, status, reason, ...(message ? { message } : {}), lastTransitionTime: at });

const project = { metadata: meta("p1", "shop", "Project"), spec: { pipeline: { paths: [{ from: "e1", to: ["e2"] }] } }, status: {} };
const envs = [
  { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
  { metadata: meta("e2", "staging", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
];
const app = { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} };
const comp = {
  metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]),
  spec: { image: "nginx:1.27", secretFiles: { files: [{ name: "tls.key", secret: "s1", key: "key" }] } },
  status: { conditions: [cond("Ready", "True", "Deployed")] },
};
const devDeploy = {
  metadata: meta("d1", "web", "Deployment", [{ kind: "Environment", id: "e1" }]),
  spec: { component: "c1", identity: { type: "SystemAssigned" }, overrides: { secretFiles: { files: [{ name: "extra", secret: "s1", key: "k2" }] } } },
  status: {
    conditions: [
      cond("Ready", "False", "SecretFilesNotDelivered"),
      cond("IdentityReady", "True", "Ready", "the identity reaches 1 Secret(s)"),
      cond("SecretFilesDelivered", "False", "NotAuthorized", "the identity has no role on Secret db (key k2)"),
    ],
    release: "web-3",
    identity: { principalId: "wp1", platformIdentity: "ns/web-identity" },
    secretFiles: { valueChangedAt: at },
  },
};
const stgDeploy = {
  metadata: meta("d2", "web", "Deployment", [{ kind: "Environment", id: "e2" }]),
  spec: { component: "c1" },
  status: { conditions: [cond("Ready", "True", "Deployed")], release: "web-3" },
};
const secret = {
  metadata: meta("s1", "db", "Secret", [{ kind: "Project", id: "p1" }]),
  spec: { path: "db" },
  status: {
    conditions: [cond("Reachable", "True", "ValueExists")],
    lastSyncedAt: at,
    providerPath: "secret/data/s1/db",
    valueVersion: 5,
    lastWrittenBy: { type: "workload" },
  },
};

const routes: Record<string, unknown> = {
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/projects/p1": project,
  "/v1/environments?ownerId=p1": envs,
  "/v1/environments": envs,
  "/v1/environments/e1": envs[0],
  "/v1/environments/e2": envs[1],
  "/v1/applications/app1": app,
  "/v1/applications": [app],
  "/v1/projects": [project],
  "/v1/components": [comp],
  "/v1/components/c1": comp,
  "/v1/components/c1/schemas": { environment: {}, traits: {} },
  "/v1/deployments": [devDeploy, stgDeploy],
  "/v1/deployments/d1": devDeploy,
  "/v1/deployments/d2": stgDeploy,
  "/v1/projects/p1/overview": overviewOf(project, envs, [app], [comp], [devDeploy, stgDeploy]),
  "/v1/secrets": [secret],
  "/v1/secrets/s1": secret,
};

describe("a Deployment's identity on its configure form", () => {
  it("turns one on and sends SystemAssigned", async () => {
    goTo("/applications/app1/components/c1/deployments/d2/configure");
    mockFetch(routes, (_u, init) => (init.method === "PUT" ? json(200, stgDeploy) : undefined));
    render(<App />);
    const box = await screen.findByRole("checkbox", { name: "Give it its own identity here" });
    expect((box as HTMLInputElement).checked).toBe(false);
    fireEvent.click(box);
    expect(screen.getByText(/Its principal ID is made when you save/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT").spec.identity).toEqual({ type: "SystemAssigned" });
    noValueReads();
  });

  it("shows the principal, its status and an Access link, and warns before turning it off", async () => {
    goTo("/applications/app1/components/c1/deployments/d1/configure");
    mockFetch(routes, (_u, init) => (init.method === "PUT" ? json(200, devDeploy) : undefined));
    render(<App />);
    const group = await screen.findByRole("group", { name: "Identity" });
    expect(within(group).getByText("wp1")).toBeTruthy();
    expect(within(group).getByText("On, ready: the identity reaches 1 Secret(s)")).toBeTruthy();
    expect(within(group).getByRole("link", { name: "Assign it a role in the Project" }).getAttribute("href")).toBe("/projects/p1/access?principalType=workload&principal=wp1");
    fireEvent.click(within(group).getByRole("checkbox"));
    expect(within(group).getByText(/The identity goes, with every role it holds/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    const body = sent("PUT");
    expect(body.spec.identity).toEqual({ type: "None" });
    // The environment's own files are sent back as they were.
    expect(body.spec.overrides.secretFiles).toEqual({ files: [{ name: "extra", secret: "s1", key: "k2" }] });
    noValueReads();
  });
});

/** Opens the dialog that adds a file, and picks the Secret db in it. */
async function addFile(files: HTMLElement) {
  fireEvent.click(within(files).getByRole("button", { name: "Add secret file" }));
  const box = await screen.findByRole("dialog", { name: "Add secret file" });
  await within(box).findByRole("option", { name: "db" });
  fireEvent.change(within(box).getByLabelText("Secret"), { target: { value: "s1" } });
  return box;
}

describe("secret files on a Deployment", () => {
  it("adds one, refuses a reserved directory, and sends names only", async () => {
    goTo("/applications/app1/components/c1/deployments/d2/configure");
    mockFetch(routes, (_u, init) => (init.method === "PUT" ? json(200, stgDeploy) : undefined));
    render(<App />);
    const files = await screen.findByRole("group", { name: "Secret files for staging" });
    expect(within(files).getByText(/Everywhere: tls.key/)).toBeTruthy();
    expect(within(files).getByText(/need the app's identity/)).toBeTruthy();
    // Without the package, the form says files won't be delivered.
    expect(await within(files).findByText(/package isn't installed/)).toBeTruthy();
    const box = await addFile(files);
    fireEvent.change(within(box).getByLabelText("Key"), { target: { value: "password" } });
    fireEvent.change(within(box).getByLabelText("File name"), { target: { value: ".pw" } });
    fireEvent.click(within(box).getByRole("button", { name: "Add" }));
    expect(await within(box).findByText(/not starting with '.'/)).toBeTruthy();
    fireEvent.change(within(box).getByLabelText("File name"), { target: { value: "db.pw" } });
    fireEvent.click(within(box).getByRole("button", { name: "Add" }));
    expect(await within(files).findByRole("button", { name: "Remove secret file db.pw from this form" })).toBeTruthy();

    fireEvent.change(within(files).getByLabelText("Directory"), { target: { value: "/var/run/secrets/app" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await within(files).findByText(/reserved for the platform/)).toBeTruthy();
    expect(calls.some((c) => c.init.method === "PUT")).toBe(false);

    fireEvent.change(within(files).getByLabelText("Directory"), { target: { value: "/etc/app" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT").spec.overrides.secretFiles).toEqual({ mountPath: "/etc/app", files: [{ name: "db.pw", secret: "s1", key: "password" }] });
    expect(sent("PUT").spec.identity).toBeUndefined();
    noValueReads();
  });

  it("removes one", async () => {
    goTo("/applications/app1/components/c1/deployments/d1/configure");
    mockFetch(routes, (_u, init) => (init.method === "PUT" ? json(200, devDeploy) : undefined));
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Remove secret file extra from this form" }));
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT").spec.overrides.secretFiles).toBeUndefined();
    expect(sent("PUT").spec.identity).toEqual({ type: "SystemAssigned" });
  });
});

describe("the stage view", () => {
  it("shows IdentityReady and SecretFilesDelivered, and counts the merged files", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(routes);
    render(<App />);
    expect(await screen.findByText("On, ready: the identity reaches 1 Secret(s)")).toBeTruthy();
    expect(screen.getByText("2 secret files, not delivered: the identity has no role on Secret db (key k2)")).toBeTruthy();
    // Staging has no identity, and still mounts the component's file.
    expect(screen.getByText("Off")).toBeTruthy();
    expect(screen.getByText(/1 secret file, /)).toBeTruthy();
    noValueReads();
  });
});

describe("secret files on a Component", () => {
  it("lists them for someone who may only read, and adds one on its form", async () => {
    goTo("/projects/p1/applications/app1/components/c1/configuration");
    mockFetch(routes, (url) => (url.startsWith("/v1/authorization/permissions?") ? json(200, { scope: "/", permissions: [{ actions: ["*/read"] }] }) : undefined));
    const { unmount } = render(<App />);
    const table = await screen.findByRole("table", { name: "Secret files" });
    expect(within(table).getByText("tls.key")).toBeTruthy();
    expect((await within(table).findByRole("link", { name: "db" })).getAttribute("href")).toBe("/secrets/s1");
    unmount();
    forgetShared(); // what this reader may do isn't what the next may

    goTo("/applications/app1/components/c1/edit");
    mockFetch(routes, (_u, init) => (init.method === "PUT" ? json(200, comp) : undefined));
    render(<App />);
    const files = await screen.findByRole("group", { name: "Secret files" });
    const box = await addFile(files);
    fireEvent.change(within(box).getByLabelText("Key"), { target: { value: "cert" } });
    fireEvent.change(within(box).getByLabelText("File name"), { target: { value: "tls.crt" } });
    fireEvent.click(within(box).getByRole("button", { name: "Add" }));
    await within(files).findByRole("button", { name: "Remove secret file tls.crt from this form" });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(sent("PUT")).toBeDefined());
    expect(sent("PUT").spec.secretFiles).toEqual({
      files: [
        { name: "tls.key", secret: "s1", key: "key" },
        { name: "tls.crt", secret: "s1", key: "cert" },
      ],
    });
    noValueReads();
  });
});

const roles = [
  { metadata: { id: "r-owner", name: "Owner", kind: "RoleDefinition" }, spec: { roleName: "Owner", permissions: [{ actions: ["*"] }] }, status: {}, builtIn: true, assignableToWorkloads: false },
  { metadata: { id: "r-officer", name: "Secrets Officer", kind: "RoleDefinition" }, spec: { roleName: "Secrets Officer", permissions: [] }, status: {}, builtIn: true, assignableToWorkloads: true },
  { metadata: { id: "r-user", name: "Secrets User", kind: "RoleDefinition" }, spec: { roleName: "Secrets User", permissions: [] }, status: {}, builtIn: true, assignableToWorkloads: true },
];
const workload = { type: "workload", id: "wp1", displayName: "web in development", firstSeen: at, lastSeen: at, deployment: "d1" };

describe("the Workload principal on the Access screen", () => {
  it("fills in the add form from a deployment's link, offers only Secrets roles, and assigns one", async () => {
    goTo("/projects/p1/access?principalType=workload&principal=wp1");
    const assignment = { metadata: meta("ra1", "", "RoleAssignment"), spec: { principal: { type: "workload", id: "wp1" }, roleDefinitionId: "r-user", scope: { kind: "Secret", id: "s1" } }, status: {}, inherited: false };
    mockFetch(
      {
        ...routes,
        "/v1/authorization/roleDefinitions": roles,
        "/v1/authorization/principals": [workload],
        "/v1/authorization/roleAssignments?scope=Project%2Fp1": [assignment],
      },
      (url, init) => (init.method === "POST" && url === "/v1/authorization/roleAssignments" ? json(201, assignment) : undefined),
    );
    render(<App />);
    // Shown by its app and environment, as an app.
    const row = (await screen.findByText("web in development")).closest("tr")!;
    expect(within(row).getByText(/^App/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "shop" }).getAttribute("href")).toBe("/projects/p1");

    const form = await screen.findByRole("form", { name: "Give access" });
    expect((within(form).getByLabelText("To") as HTMLSelectElement).value).toBe("workload");
    expect((within(form).getByLabelText("App") as HTMLInputElement).value).toBe("wp1");
    const options = within(within(form).getByLabelText("Role")).getAllByRole("option").map((o) => o.textContent);
    expect(options).toEqual(["Choose a role", "Secrets Officer", "Secrets User"]);
    fireEvent.change(within(form).getByLabelText("Role"), { target: { value: "r-user" } });
    fireEvent.click(within(form).getByRole("button", { name: "Give access" }));
    await waitFor(() => expect(sent("POST", "/v1/authorization/roleAssignments")).toBeDefined());
    expect(sent("POST", "/v1/authorization/roleAssignments").spec).toEqual({ principal: { type: "workload", id: "wp1" }, roleDefinitionId: "r-user", scope: { kind: "Project", id: "p1" } });
  });
});

const accessPage = {
  entries: [
    { time: at, operation: "write", outcome: "allowed", by: { type: "workload", principalId: "wp1", deployment: "d1" } },
    { time: at, operation: "read", outcome: "denied", by: { type: "workload", principalId: "wp9" } },
    { time: at, operation: "read", outcome: "allowed", by: { type: "serendip" } },
  ],
  next: "",
  audit: { state: "on", since: at },
};

describe("the Secret page", () => {
  it("opens in its Project with a menu of its own, says who wrote it and what uses it, never a value", async () => {
    goTo("/secrets/s1");
    mockFetch(routes, (url) => (url.startsWith("/v1/secrets/s1/accesslog?") ? json(200, accessPage) : undefined));
    render(<App />);
    expect(await screen.findByText("secret/data/s1/db")).toBeTruthy();
    expect(window.location.pathname).toBe("/projects/p1/secrets/s1");
    const menu = screen.getByRole("navigation", { name: "Menu" });
    expect(within(menu).getAllByRole("link").map((a) => a.textContent?.trim())).toEqual(["Serendip", "All secrets", "Overview", "Activity", "Access control", "Used by", "Reads"]);
    expect((await screen.findByRole("link", { name: "Project shop" })).getAttribute("href")).toBe("/projects/p1");
    expect(screen.getByText(/by an app \(inferred/)).toBeTruthy();
    fireEvent.click(within(menu).getByRole("link", { name: "Used by" }));
    const uses = await screen.findByRole("table", { name: "What uses it" });
    const rows = within(uses).getAllByRole("row").slice(1).map((x) => within(x).getAllByRole("cell").map((c) => c.textContent));
    expect(rows).toEqual([
      ["web", "the file tls.key", "Every environment, unless one has its own"],
      ["web", "the file extra", "Only development"],
    ]);
    noValueReads();
  });

  it("lists who read or wrote its value", async () => {
    goTo("/secrets/s1/reads");
    mockFetch(routes, (url) => (url.startsWith("/v1/secrets/s1/accesslog?") ? json(200, accessPage) : undefined));
    render(<App />);
    const log = await screen.findByRole("table", { name: "Reads" });
    expect(window.location.pathname).toBe("/projects/p1/secrets/s1/reads");
    expect(await within(log).findByText(/web in development/)).toBeTruthy();
    expect(within(log).getByText("wp9")).toBeTruthy();
    expect(within(log).getByText("Denied")).toBeTruthy();
    expect(within(log).getByText("Serendip")).toBeTruthy();
    expect(screen.getByText("Being recorded")).toBeTruthy();
    const read = calls.find((c) => c.url.startsWith("/v1/secrets/s1/accesslog?"))!;
    expect(read.url).toMatch(/from=.*&to=/);
    noValueReads();
  });

  it("says when the audit is off, so an empty log isn't read as nobody", async () => {
    goTo("/secrets/s1/reads");
    mockFetch(routes, (url) => (url.startsWith("/v1/secrets/s1/accesslog?") ? json(200, { entries: [], audit: { state: "off" } }) : undefined));
    render(<App />);
    expect(await screen.findByText(/Apps' own reads aren't recorded/)).toBeTruthy();
    expect(screen.getByText("No recorded reads in this time.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Secrets settings" }).getAttribute("href")).toBe("/settings/secrets");
  });

  it("explains a missing logs package, and doesn't read without Log Reader", async () => {
    goTo("/secrets/s1/reads");
    mockFetch(routes, (url) => (url.startsWith("/v1/secrets/s1/accesslog?") ? json(503, { title: "service unavailable", detail: "the observability package isn't installed" }) : undefined));
    const { unmount } = render(<App />);
    expect(await screen.findByText("the observability package isn't installed")).toBeTruthy();
    unmount();
    forgetShared(); // someone else signs in, on a newly loaded page

    mockFetch(routes, undefined, { "Secret/s1": [{ actions: ["serendip/secrets/read"] }] });
    render(<App />);
    expect(await screen.findByText(/Your roles here don't include reading logs/)).toBeTruthy();
    expect(calls.some((c) => c.url.includes("/accesslog"))).toBe(false);
  });

  it("shows an unexpected answer as an error, not a crash", async () => {
    goTo("/secrets/s1/reads");
    mockFetch(routes);
    render(<App />);
    expect(await screen.findByText(/didn't answer an access log/)).toBeTruthy();
  });
});

const settingsOff = { metadata: meta("ss1", "secrets", "SecretsSettings"), spec: { workloadAudit: false }, status: { conditions: [cond("WorkloadAuditApplied", "True", "Applied", "the secrets store's audit is off")] } };

describe("the workload audit switch", () => {
  it("turns it on for an Owner, showing the request", async () => {
    goTo("/settings/secrets");
    mockFetch({ ...routes, "/v1/secrets/settings": settingsOff, "/v1/secrets/status": { ready: true, encryptionAtRest: "on", reason: "Ready", message: "", podAccessRestricted: true } }, (url, init) =>
      init.method === "PUT" && url === "/v1/secrets/settings" ? json(200, { ...settingsOff, spec: { workloadAudit: true } }) : undefined,
    );
    render(<App />);
    expect(await screen.findByText("Can't connect")).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Start recording" }));
    const confirm = screen.getByRole("dialog", { name: "Start recording" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Start recording" }));
    await waitFor(() => expect(sent("PUT", "/v1/secrets/settings")).toBeDefined());
    expect(sent("PUT", "/v1/secrets/settings")).toEqual({ metadata: { resourceVersion: 8 }, spec: { workloadAudit: true } });
  });

  it("is held back from anyone else", async () => {
    goTo("/settings/secrets");
    mockFetch({ ...routes, "/v1/secrets/settings": settingsOff }, undefined, { "/": [{ actions: ["*/read"] }] });
    render(<App />);
    expect(await screen.findByText("Only an Owner of the whole platform can change this.")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Start recording" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

const filesPackage = {
  provider: "secretfiles",
  capability: "secretfiles",
  description: "Secret files",
  available: true,
  installable: true,
  requirements: { idleMemoryMiB: 25, idleCPUMillicores: 2, peakMemoryMiB: 32, peakCPUMillicores: 30, measuredOn: "kind", results: "t008-live.txt" },
  users: [{ kind: "Deployment", id: "d1", name: "web in development" }],
  settings: { rotation: { enabled: true, pollInterval: "2m" } },
};
const filesInstance = { metadata: meta("pi1", "secretfiles", "ProviderInstance"), spec: { capabilityId: "secretfiles", providerId: "secretfiles" }, status: {} };

describe("the secret-files package", () => {
  it("names its users and changes its file refresh", async () => {
    goTo("/packages");
    mockFetch({ ...routes, "/v1/packages": { packages: [filesPackage] }, "/v1/provider-instances": [filesInstance] }, (url, init) =>
      init.method === "PUT" && url === "/v1/packages/secretfiles" ? json(200, filesPackage) : undefined,
    );
    render(<App />);
    expect(await screen.findByText("web in development (Deployment)")).toBeTruthy();
    // A small package's idle CPU isn't rounded to nothing.
    expect(screen.getByText("Idle: 25 MiB of memory and 0.002 CPU cores.")).toBeTruthy();
    expect(screen.getByText(/On: a changed value reaches mounted files within 2m/)).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "More for Secrets as files" }));
    const item = screen.getByRole("menuitem", { name: /^Change settings/ });
    await waitFor(() => expect(item.getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(item);
    const form = screen.getByRole("form", { name: "Settings of Secrets as files" });
    fireEvent.change(within(form).getByLabelText("Read values again every"), { target: { value: "2 minutes" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save settings" }));
    expect(await within(form).findByText(/A whole number of seconds, minutes or hours/)).toBeTruthy();
    expect(calls.some((c) => c.init.method === "PUT")).toBe(false);
    fireEvent.change(within(form).getByLabelText("Read values again every"), { target: { value: "5m" } });
    fireEvent.click(within(form).getByRole("checkbox", { name: "Refresh mounted files" }));
    fireEvent.click(within(form).getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(sent("PUT", "/v1/packages/secretfiles")).toBeDefined());
    expect(sent("PUT", "/v1/packages/secretfiles")).toEqual({ settings: { rotation: { enabled: false, pollInterval: "5m" } } });
  });
});
