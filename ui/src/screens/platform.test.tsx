import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { formatRequest } from "../components/ApiEquivalent";
import { overviewOf } from "../test-overview";

// Spec 020's console: the Deploy and Runtime tabs, the configuration form
// from schemas, topology, the Platform and Packages pages, and greyed-out
// Build and Observability sections.

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

let calls: Array<{ url: string; init: RequestInit }>;

type Perms = Array<{ actions: string[]; notActions?: string[] }>;
const owner: Perms = [{ actions: ["*"] }];
const reader: Perms = [{ actions: ["*/read"] }];

/** routes answer GETs by URL; permissions come from permsAt(scope); other may answer anything else. */
function mockFetch(routes: Record<string, unknown>, permsAt: (scope: string) => Perms = () => owner, other?: (url: string, init: RequestInit) => Response | undefined) {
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
        return json(200, { scope, permissions: permsAt(scope) });
      }
      if (method === "GET" && url in routes) return json(200, routes[url]);
      if (method === "GET" && url === "/v1/readiness") return json(200, {});
      return json(200, []);
    }),
  );
}

const goTo = (path: string) => window.history.replaceState(null, "", path);

/** The enabled button of that name: Guarded shows a disabled one while permissions load. */
const enabled = (name: string, inside: HTMLElement = document.body) =>
  waitFor(() => {
    const b = within(inside).getAllByRole("button", { name }).find((x) => !(x as HTMLButtonElement).disabled);
    if (!b) throw new Error(`no enabled ${name} button yet`);
    return b;
  });

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-10-23T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({
  id,
  name,
  kind,
  createdAt: at,
  updatedAt: at,
  resourceVersion: 4,
  ...(ownerRefs ? { ownerRefs } : {}),
});
const ready = [{ type: "Ready", status: "True", reason: "Deployed", lastTransitionTime: at }];

const project = { metadata: meta("p1", "shop", "Project"), spec: { pipeline: { paths: [{ from: "e1", to: ["e2"] }, { from: "e2", to: ["e3"] }] } }, status: {} };
const envs = [
  { metadata: meta("e3", "production", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: { availability: "single-instance" } },
  { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
  { metadata: meta("e2", "staging", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} },
];
const app = { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: { conditions: ready } };
const comp = { metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]), spec: { image: "nginx:1.27" }, status: { conditions: ready } };
const devDeploy = {
  metadata: meta("d1", "web", "Deployment", [{ kind: "Environment", id: "e1" }]),
  spec: { component: "c1" },
  status: { conditions: ready, release: "web-3", history: ["web-2", "web-1"] },
};
const stgDeploy = {
  metadata: meta("d2", "web", "Deployment", [{ kind: "Environment", id: "e2" }]),
  spec: { component: "c1", release: "web-2", overrides: { env: { MODE: "staging" } } },
  status: { conditions: ready, release: "web-2" },
};
const otherDeploy = { ...devDeploy, metadata: meta("d9", "api", "Deployment", [{ kind: "Environment", id: "e1" }]), spec: { component: "c9" } };

const base = {
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/applications/app1": app,
  "/v1/components/c1": comp,
  "/v1/projects/p1": project,
  "/v1/environments?ownerId=p1": envs,
  "/v1/deployments": [devDeploy, stgDeploy, otherDeploy],
  "/v1/deployments/d1": devDeploy,
  "/v1/projects/p1/overview": overviewOf(project, envs, [app], [comp], [devDeploy, stgDeploy, otherDeploy], { "web-1": 1, "web-2": 2, "web-3": 3 }),
};

/** Opens More, and gives the entry of that name. */
const inMore = async (name: string, at = 0) => {
  fireEvent.click((await screen.findAllByRole("button", { name: "More" }))[at]!);
  return screen.findByRole("menuitem", { name: new RegExp(`^${name}`) });
};

describe("deploy tab", () => {
  it("draws the pipeline in order, with each Environment's release", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(base);
    render(<App />);
    const pipeline = await screen.findByRole("list", { name: "Pipeline of shop" });
    const stages = within(pipeline).getAllByRole("heading", { level: 3 }).map((h) => h.textContent);
    expect(stages).toEqual(["development", "staging", "production"]);
    expect(await within(pipeline).findByText("Version 3")).toBeTruthy();
    expect(within(pipeline).getByText("web-3")).toBeTruthy();
    expect(within(pipeline).getByText("1 variable")).toBeTruthy();
    // Production takes releases only by promotion; new ones enter at development.
    expect(within(pipeline).getByText("Nothing runs here yet. Promote a version from staging.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Deployments", current: "page" })).toBeTruthy();
  });

  it("promotes with exactly the request it shows", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(base, () => owner, (_url, init) => (init.method === "POST" ? json(200, stgDeploy) : undefined));
    render(<App />);
    fireEvent.click(await enabled("Promote to staging"));
    const confirm = await screen.findByRole("dialog", { name: "Promote to staging" });
    expect(within(confirm).getByText("Run version 3 of web in staging, instead of version 2? It's what development runs now.")).toBeTruthy();
    expect(within(confirm).getByText("staging keeps its own settings.")).toBeTruthy();
    const shown = within(confirm).getByText(/POST \/v1\/deployments\/d1\/promote/).textContent;
    fireEvent.click(within(confirm).getByRole("button", { name: "Promote to staging" }));
    await waitFor(() => expect(calls.some((c) => c.init.method === "POST")).toBe(true));
    const sent = calls.find((c) => c.init.method === "POST")!;
    expect(sent.url).toBe("/v1/deployments/d1/promote");
    expect(JSON.parse(sent.init.body as string)).toEqual({ to: "e2" });
    expect(shown).toBe(formatRequest({ method: "POST", path: sent.url, body: { to: "e2" } }));
  });

  it("rolls back to a release from history with a PUT", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(base, () => owner, (_url, init) => (init.method === "PUT" ? json(200, devDeploy) : undefined));
    render(<App />);
    fireEvent.click(await inMore("Roll back"));
    const confirm = await screen.findByRole("dialog", { name: "Roll back development" });
    fireEvent.change(await within(confirm).findByLabelText("Version"), { target: { value: "web-1" } });
    fireEvent.click(within(confirm).getByRole("button", { name: "Roll back" }));
    await waitFor(() => expect(calls.some((c) => c.init.method === "PUT")).toBe(true));
    const sent = calls.find((c) => c.init.method === "PUT")!;
    expect(sent.url).toBe("/v1/deployments/d1");
    expect(JSON.parse(sent.init.body as string).spec.release).toBe("web-1");
    expect(JSON.parse(sent.init.body as string).metadata.resourceVersion).toBe(4);
  });

  it("undeploys through an approval", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(base, () => owner, (url, init) =>
      init.method === "DELETE" ? json(204, undefined, { "Serendip-Approval-Id": "ap1" }) : url === "/v1/approvals/ap1" ? json(404, { title: "not found", status: 404 }) : undefined,
    );
    render(<App />);
    fireEvent.click(await inMore("Remove from development"));
    const confirm = await screen.findByRole("dialog", { name: /^Delete [\w ]+ web in development\?$/ });
    expect(within(confirm).getByText(/The app itself stays/)).toBeTruthy();
    fireEvent.click(await enabled("Delete deployment", confirm));
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/ap1"));
    expect(calls.find((c) => c.init.method === "DELETE")!.url).toBe("/v1/deployments/d1");
  });

  it("shows a Reader every action disabled, with why", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch(base, () => reader);
    render(<App />);
    await screen.findByRole("list", { name: "Pipeline of shop" });
    expect((await screen.findAllByText("Your roles don't allow deploying to staging.")).length).toBe(1);
    const menuitem = await inMore("Remove from development");
    expect(menuitem.getAttribute("aria-disabled")).toBe("true");
    expect(menuitem.textContent).toContain("Your roles here don't allow removing it.");
    expect(screen.getByRole("menuitem", { name: /^Restart/ }).textContent).toContain("Not available yet.");
    expect(screen.getByRole("menuitem", { name: /^Settings here/ }).textContent).toContain("don't allow changing this deployment");
    fireEvent.click(menuitem);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("says so when the application isn't in a Project", async () => {
    goTo("/applications/app1/components/c1?tab=deploy");
    mockFetch({ ...base, "/v1/applications/app1": { ...app, metadata: meta("app1", "storefront", "Application") } });
    render(<App />);
    expect(await screen.findByText("Not in a Project")).toBeTruthy();
  });
});

const schemas = {
  environment: { type: "object", properties: { replicas: { type: "integer", minimum: 1 }, logLevel: { type: "string", enum: ["debug", "info"] } } },
  traits: { autoscale: { type: "object", properties: { max: { type: "integer" } } } },
};

describe("configuration form", () => {
  const routes = { ...base, "/v1/deployments/d2": stgDeploy, "/v1/environments/e2": envs[2], "/v1/components/c1/schemas": schemas };

  it("is generated from the schemas, and refuses an invalid value without sending", async () => {
    goTo("/applications/app1/components/c1/deployments/d2/configure");
    mockFetch(routes);
    render(<App />);
    expect((await screen.findByLabelText("logLevel (optional)")).tagName).toBe("SELECT");
    expect(screen.getByText("Only in staging. Promoting a version here keeps these settings.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "staging", current: "page" })).toBeTruthy();
    expect(screen.getByLabelText("max (optional)")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("replicas (optional)"), { target: { value: "0" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText("At least 1.")).toBeTruthy();
    expect(calls.some((c) => c.init.method === "PUT")).toBe(false);
  });

  it("sends the overrides it shows", async () => {
    goTo("/applications/app1/components/c1/deployments/d2/configure");
    mockFetch(routes, () => owner, (_url, init) => (init.method === "PUT" ? json(200, stgDeploy) : undefined));
    render(<App />);
    fireEvent.change(await screen.findByLabelText("replicas (optional)"), { target: { value: "2" } });
    fireEvent.change(screen.getByLabelText("max (optional)"), { target: { value: "5" } });
    const shown = screen.getByText(/PUT \/v1\/deployments\/d2/).textContent;
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(calls.some((c) => c.init.method === "PUT")).toBe(true));
    const sent = calls.find((c) => c.init.method === "PUT")!;
    const body = JSON.parse(sent.init.body as string);
    expect(body.spec.overrides).toEqual({ env: { MODE: "staging" }, config: { replicas: 2 }, traits: { autoscale: { max: 5 } } });
    expect(shown).toBe(formatRequest({ method: "PUT", path: "/v1/deployments/d2", body }));
    await waitFor(() => expect(window.location.pathname).toMatch(/\/components\/c1\/deployments$/));
  });
});

describe("what the platform runs", () => {
  const runtime = {
    ...base,
    "/v1/deployments/d1/runtime": { objects: [{ kind: "Deployment", name: "web-dev-1a2b", health: "Healthy" }, { kind: "Pod", name: "web-dev-1a2b-x", health: "Degraded", message: "CrashLoopBackOff" }] },
  };

  it("is on the app's page, read when it's opened, with the newest events first", async () => {
    goTo("/projects/p1/applications/app1/components/c1?env=e1");
    const events = Array.from({ length: 14 }, (_, i) => ({ time: at, type: "Normal", reason: `Reason${i}`, message: "m", objectKind: "Pod", objectName: "p" }));
    mockFetch({ ...runtime, "/v1/deployments/d1/events": { events } });
    render(<App />);
    const what = await screen.findByText("What the platform runs");
    expect(calls.some((c) => c.url.endsWith("/events"))).toBe(false);
    fireEvent.click(what);
    expect(await screen.findByText("web-dev-1a2b")).toBeTruthy();
    expect(screen.getByText("Degraded")).toBeTruthy();
    expect(await screen.findByText("Reason9")).toBeTruthy();
    expect(screen.queryByText("Reason10")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Show all 14 events" }));
    expect(await screen.findByText("Reason13")).toBeTruthy();
  });
});

describe("unavailable features", () => {
  const packages = { packages: [{ provider: "openchoreo-workflow-plane", capability: "build", description: "Builds images", available: false }] };
  const withBuild = (reason: string, isReady = false) => (url: string) =>
    url === "/v1/readiness" ? json(200, { build: { ready: isReady, reason, since: at } }) : url === "/v1/packages" ? json(200, packages) : undefined;

  it.each([
    ["Unavailable", "Not available yet", /isn't available in this version/],
    ["NotInstalled", "Not installed", /which isn't installed/],
    ["Installing", "Installing", /is installing/],
    ["InstallFailed", "Not ready", /installed but not ready/],
  ])("greys out Builds when the package reads %s", async (reason, word, why) => {
    goTo("/applications/app1/components/c1?tab=builds");
    mockFetch(base, () => owner, withBuild(reason));
    render(<App />);
    expect(await screen.findByText(word)).toBeTruthy();
    expect(screen.getByText(why).textContent).toContain("openchoreo-workflow-plane");
  });
});

describe("builds tab", () => {
  const source = { repository: "https://github.com/org/web.git", autoBuild: true };
  const srcComp = {
    ...comp,
    spec: { image: "", source },
    status: { conditions: [...ready, { type: "AutoBuild", status: "False", reason: "Unreachable", message: "auto-build can't reach the repository; retrying", lastTransitionTime: at }] },
  };
  const commit = "a".repeat(40);
  const running = {
    metadata: meta("b2", "build-20261023-100500", "Build", [{ kind: "Component", id: "c1" }]),
    spec: {},
    status: { phase: "Running", started: true, commit, startedAt: at, source: { repository: source.repository }, steps: [{ name: "checkout", phase: "Succeeded" }, { name: "build-push", phase: "Running" }] },
  };
  const old = {
    metadata: meta("b1", "build-20261023-090000", "Build", [{ kind: "Component", id: "c1" }]),
    spec: {},
    status: { phase: "Succeeded", started: true, commit: "b".repeat(40), startedAt: at, finishedAt: "2026-10-23T10:01:20Z", image: "localhost:5000/serendip/cmp-x@sha256:1" },
  };
  const readyBuild = (url: string) => (url === "/v1/readiness" ? json(200, { build: { ready: true, reason: "Ready", since: at } }) : undefined);
  const routes = (builds: unknown[]) => ({
    ...base,
    "/v1/components/c1": srcComp,
    "/v1/components/c1/builds": builds,
    "/v1/builds/b2/events": { events: [{ time: at, type: "Normal", reason: "Started", objectKind: "Pod", objectName: "build-x", message: "Started container" }] },
  });
  const line = (instance: string, text: string, time = at) => ({ time, instance, line: text });
  const ndjson = (items: unknown[]) => new Response(items.map((x) => JSON.stringify(x) + "\n").join(""), { status: 200, headers: { "Content-Type": "application/x-ndjson" } });
  const newest = [line("checkout", `checked out ${commit}`), line("build-push", "STEP 1/3: FROM alpine")];
  /** Everything a build's page reads: its lines, live or not, and the app's deploys. */
  const answers = (lines: unknown[] = newest, records: unknown[] = []) => (url: string) =>
    url.startsWith("/v1/deliveries?") ? json(200, { records }) : /\/logs\?follow=true/.test(url) ? ndjson([...lines, { end: "ended" }]) : /\/logs\?/.test(url) ? json(200, { lines, truncated: false }) : readyBuild(url);
  const page = "/projects/p1/applications/app1/components/c1/builds/b2";
  const press = async (name: RegExp) => fireEvent.click(await screen.findByRole("button", { name }));

  it.each([
    ["checkout", "The code couldn't be fetched.", true],
    ["build-push", "The image couldn't be built. The end of that stage says why.", false],
  ])("says plainly what failed at %s, and where to fix it", async (step, says, fix) => {
    goTo(page);
    mockFetch(routes([{ ...running, status: { ...running.status, phase: "Failed", steps: [{ name: step, phase: "Failed", message: "main: Error (exit code 128)" }] } }]), () => owner, answers([]));
    render(<App />);
    expect(await screen.findByText(says)).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Open configuration" }) !== null).toBe(fix);
  });

  const lost = (more: string[], source: object = { repository: "https://git.example/shop.git" }) => ({
    builds: [{ ...running, status: { ...running.status, phase: "Failed", source, steps: [{ name: "build-push", phase: "Failed", message: "main: Error (exit code 1)" }] } }],
    lines: ["there's no Dockerfile in .", ...more].map((l) => line("build-push", l)),
    comp: { ...srcComp, spec: { ...srcComp.spec, source: { repository: "https://git.example/shop.git" }, ports: [{ name: "http", port: 3000, expose: true }] } },
  });
  async function openLost(l: ReturnType<typeof lost>, puts: unknown[] = []) {
    goTo(page);
    mockFetch({ ...routes(l.builds), "/v1/components/c1": l.comp }, () => owner, (url, init) => {
      if (init?.method === "PUT") puts.push([url, JSON.parse(String(init.body))]);
      return answers(l.lines)(url);
    });
    render(<App />);
    return within(await screen.findByRole("region", { name: "Result" }));
  }

  it("names a missing Dockerfile, and builds the folder that's picked", async () => {
    const puts: Array<[string, { spec: { source: unknown } }]> = [];
    const panel = await openLost(lost(["found one in: api", "found one in: web/app", "Error: exit status 1"]), puts);
    expect(await panel.findByText("There's no Dockerfile in the repository's top folder.")).toBeTruthy();
    const folder = await panel.findByLabelText("Folder to build");
    expect(within(folder).getAllByRole("option").map((o) => o.textContent)).toEqual(["Choose a folder", "api", "web/app"]);
    const go = panel.getByRole("button", { name: "Build this folder" }) as HTMLButtonElement;
    expect(go.disabled).toBe(true);
    fireEvent.change(folder, { target: { value: "web/app" } });
    fireEvent.click(go);
    expect(await panel.findByText("Changed. A new build is starting.")).toBeTruthy();
    expect(puts).toHaveLength(1);
    expect(puts[0]![0]).toBe("/v1/components/c1");
    expect(puts[0]![1].spec.source).toEqual({ repository: "https://git.example/shop.git", path: "web/app" });
  });

  it("offers no folder for a build of code the app has moved on from, nor when none was found", async () => {
    let panel = await openLost(lost(["found one in: api"], { repository: "https://git.example/old.git" }));
    expect(await panel.findByText("There's no Dockerfile in the repository's top folder.")).toBeTruthy();
    expect(panel.queryByLabelText("Folder to build")).toBeNull();
    cleanup();
    panel = await openLost(lost([]));
    expect(await panel.findByRole("link", { name: "Set the folder" })).toBeTruthy();
  });

  it("says when the repository has no Dockerfile at all", async () => {
    const panel = await openLost(lost(["there's no Dockerfile anywhere in the repository"]));
    expect(await panel.findByText("This repository has no Dockerfile, so it can't be built yet.")).toBeTruthy();
    expect(panel.queryByLabelText("Folder to build")).toBeNull();
  });

  it("offers to run a repository of web pages as a plain website", async () => {
    const puts: Array<[string, { spec: { source: unknown } }]> = [];
    const panel = await openLost(lost(["there's no Dockerfile anywhere in the repository", "found a page: home.html", "found a page: splash.html"]), puts);
    const page = (await panel.findByLabelText("Home page")) as HTMLSelectElement;
    expect(page.value).toBe("home.html");
    fireEvent.change(page, { target: { value: "splash.html" } });
    fireEvent.click(panel.getByRole("button", { name: "Build as a website" }));
    expect(await panel.findByText("Changed. A new build is starting.")).toBeTruthy();
    expect(puts[0]![1].spec).toMatchObject({ source: { homePage: "splash.html" }, ports: [{ name: "http", port: 0, expose: true }] });
    expect(puts[0]![1].spec.source).toEqual({ repository: "https://git.example/shop.git", homePage: "splash.html" });
  });

  const record = (build: string, environment: string, outcome = "ready") => ({ id: `r-${build}-${environment}`, deployment: "d", component: { id: "c1", name: "web" }, environment, build: { id: build, link: "" }, source: "live", outcome, requestedAt: at, readyAt: at, counted: true });

  it("lists builds newest first: the code, where it went, its state and time", async () => {
    goTo("/projects/p1/applications/app1/components/c1/builds");
    const failed = { ...old, metadata: { ...old.metadata, id: "b0" }, status: { ...old.status, phase: "Failed" } };
    mockFetch(routes([running, old, failed]), () => owner, answers(newest, [record("b1", "e2", "failed"), record("b1", "e1")]));
    render(<App />);
    await screen.findByText("development, staging (failed)");
    const rows = screen.getAllByRole("row").slice(1).map((r) => r.textContent!);
    // It isn't there yet: development is what takes new versions.
    expect(rows[0]).toMatch(/^main@aaaaaaaTo developmentBuilding/);
    expect(rows[1]).toMatch(/^bbbbbbbdevelopment, staging \(failed\)Succeeded.*1 min 20 s$/);
    expect(rows[2]).toMatch(/^bbbbbbbNot deployedFailed/);
    expect(screen.getByText(/auto-build can't reach the repository/)).toBeTruthy();
    await press(/^main@aaaaaaa$/);
    expect(await screen.findByRole("heading", { name: "Build main@aaaaaaa" })).toBeTruthy();
  });

  it("shows a running build's stages, the running one open and live, and all lines on request", async () => {
    goTo(page);
    mockFetch(routes([running]), () => owner, answers());
    render(<App />);
    expect(await screen.findByText("STEP 1/3: FROM alpine")).toBeTruthy();
    const state = (name: RegExp) => screen.getByRole("button", { name }).getAttribute("aria-expanded");
    expect(state(/^Fetch the code.*Done$/)).toBe("false");
    expect(state(/^Build the image.*Running$/)).toBe("true");
    expect(state(/^Store the image.*Waiting$/)).toBe("false");
    await press(/^Deploy.*Waiting$/);
    expect(screen.getByText("It goes to development.")).toBeTruthy();
    expect(screen.queryByText(`checked out ${commit}`)).toBeNull();
    await press(/^Fetch the code/);
    expect(screen.getByText(`checked out ${commit}`)).toBeTruthy();
    await press(/^Show full log$/);
    const all = screen.getByRole("log", { name: "Log lines" });
    expect(all.textContent).toContain("checked out");
    expect(all.textContent).toContain("STEP 1/3");
    fireEvent.change(screen.getByLabelText("Find in these lines"), { target: { value: "step" } });
    expect(screen.getByRole("log", { name: "Log lines" }).textContent).not.toContain("checked out");
    const follow = calls.find((c) => c.url.includes("/v1/builds/b2/logs?follow=true"))!;
    expect((follow.init.headers as Record<string, string>)["X-Serendip-Csrf"]).toBe("1");
  });

  it("follows a build past the server's longest stream without repeating a line", async () => {
    goTo(page);
    const b = line("build-push", "line b", "2026-10-23T10:00:01Z");
    let n = 0;
    mockFetch(routes([running]), () => owner, (url) => (url.includes("follow=true") ? ndjson(n++ === 0 ? [newest[1], { end: "maxDuration" }] : [newest[1], b, { end: "ended" }]) : answers()(url)));
    render(<App />);
    expect(await screen.findByText("line b")).toBeTruthy();
    expect(screen.getAllByText("STEP 1/3: FROM alpine")).toHaveLength(1);
  });

  it("reads what the stream didn't bring once the build ends", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      goTo(page);
      const r: Record<string, unknown> = routes([running]);
      mockFetch(r, () => owner, (url) => (/logs\?tail/.test(url) ? json(200, { lines: [...newest, line("build-push", "storing the image"), line("build-push", "the very last line")], truncated: false }) : answers()(url)));
      render(<App />);
      expect(await screen.findByText("STEP 1/3: FROM alpine")).toBeTruthy();
      r["/v1/components/c1/builds"] = [{ ...running, status: { ...running.status, phase: "Failed", finishedAt: at, steps: [{ name: "checkout", phase: "Succeeded" }, { name: "build-push", phase: "Failed" }] } }];
      await vi.advanceTimersByTimeAsync(6_000);
      expect(await screen.findByText("the very last line")).toBeTruthy();
      expect(screen.getByRole("button", { name: /^Store the image.*Failed$/ })).toBeTruthy();
      await press(/^Build the image.*Done$/);
      expect(screen.getAllByText("STEP 1/3: FROM alpine")).toHaveLength(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("doesn't say where builds went when the records are cut", async () => {
    goTo("/projects/p1/applications/app1/components/c1/builds");
    mockFetch(routes([old]), () => owner, (url) => (url.startsWith("/v1/deliveries?") ? json(200, { records: [], truncated: true }) : answers()(url)));
    render(<App />);
    expect(await screen.findByText("Succeeded")).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/deliveries?"))).toBe(true));
    expect(screen.queryByText("No deploy recorded")).toBeNull();
  });

  it("opens a failed deploy by itself, and says where", async () => {
    goTo(page);
    const done = { ...running, status: { ...running.status, phase: "Succeeded", finishedAt: at, steps: [{ name: "checkout", phase: "Succeeded" }, { name: "build-push", phase: "Succeeded" }] } };
    mockFetch(routes([done]), () => owner, answers([...newest, line("build-push", "storing the image"), line("build-push", "Copying blob")], [record("b2", "e1"), { ...record("b2", "e2", "failed"), readyAt: undefined, failedAt: at }]));
    render(<App />);
    const deploy = await screen.findByRole("button", { name: /^Deploy.*Failed$/ });
    expect(deploy.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("staging", { selector: "dt" })).toBeTruthy();
    expect(await screen.findByRole("button", { name: /^Build the image.*Done$/ })).toBeTruthy();
    await press(/^Store the image.*Done$/);
    expect(screen.getByText("Copying blob")).toBeTruthy();
  });

  it("starts a build at a commit with exactly the request it shows, and refuses a short one", async () => {
    goTo("/applications/app1/components/c1?tab=builds");
    mockFetch(routes([]), () => owner, (url, init) => (init.method === "POST" ? json(201, { ...running, spec: { commit } }) : readyBuild(url)));
    render(<App />);
    fireEvent.click(await enabled("Start build"));
    const dialog = await screen.findByRole("dialog", { name: "Start a build" });
    const field = within(dialog).getByLabelText("Commit (optional)");
    fireEvent.change(field, { target: { value: "abc123" } });
    expect(screen.getByText(/Enter the full commit ID/)).toBeTruthy();
    expect((within(dialog).getByRole("button", { name: "Start build" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(field, { target: { value: commit } });
    expect(screen.getAllByText(`POST /v1/components/c1/builds`, { exact: false }).length).toBeGreaterThan(0);
    fireEvent.click(await enabled("Start build", dialog));
    await waitFor(() => expect(calls.some((c) => c.init.method === "POST")).toBe(true));
    const sent = calls.find((c) => c.init.method === "POST")!;
    expect(sent.url).toBe("/v1/components/c1/builds");
    expect(JSON.parse(sent.init.body as string)).toEqual({ commit });
  });

  it("cancels a running build", async () => {
    goTo("/projects/p1/applications/app1/components/c1/builds?item=b2");
    mockFetch(routes([running]), () => owner, (url, init) => (init.method === "POST" ? json(200, { ...running, spec: { cancel: true } }) : answers()(url)));
    render(<App />);
    fireEvent.click(await enabled("Cancel build"));
    const confirm = await screen.findByRole("dialog", { name: "Cancel this build" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Cancel build" }));
    await waitFor(() => expect(calls.some((c) => c.init.method === "POST" && c.url === "/v1/builds/b2/cancel")).toBe(true));
  });

  it("says logs expired for an old run, rather than an error", async () => {
    goTo("/projects/p1/applications/app1/components/c1/builds?item=b1");
    mockFetch(routes([old]), () => owner, (url) =>
      url.startsWith("/v1/builds/b1/") ? json(410, { title: "logs expired", detail: "expired", status: 410 }) : answers()(url),
    );
    render(<App />);
    expect((await screen.findAllByText(/Logs expired: a build's logs and events are kept for an hour/)).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: "Show full log" })).toBeNull();
  });

  it("shows runs to a Reader but not their logs", async () => {
    goTo("/projects/p1/applications/app1/components/c1/builds?item=b2");
    mockFetch(routes([running]), () => [{ actions: ["*/read"], notActions: ["serendip/components/logs/read"] }], answers());
    render(<App />);
    expect(await screen.findByText(/the Log Reader role/)).toBeTruthy();
    expect(screen.getByRole("button", { name: /^Fetch the code.*Done$/ })).toBeTruthy();
    expect(calls.some((c) => c.url.includes("/logs"))).toBe(false);
  });

  it("says an image component has no builds", async () => {
    goTo("/applications/app1/components/c1?tab=builds");
    mockFetch(base, () => owner, readyBuild);
    render(<App />);
    expect(await screen.findByText(/runs a ready-made image, so it has no builds/)).toBeTruthy();
  });
});

describe("packages page", () => {
  const requirements = {
    idleMemoryMiB: 46,
    idleCPUMillicores: 20,
    peakMemoryMiB: 900,
    peakCPUMillicores: 1800,
    measuredOn: "simulated T470 (2 cores, 16 GB), 2026-10-30",
    results: "profiles/edge-1/bench/results/2026-10-30-spec022-simulated-t470",
    note: "Fits beside edge-1; a build slows everything else for its duration.",
  };
  const removal = "Build history stays, but run logs and the stored images built from source are deleted.";
  const pkgs = {
    packages: [
      { provider: "openchoreo-observability-plane", capability: "observability", description: "Stored logs; heavy on a 16 GB machine", available: false, requirements: null, installable: false, notInstallable: "package openchoreo-observability-plane isn't available in this build yet" },
      { provider: "test-pkg", capability: "build", description: "A test package", available: true, requirements, removal, installable: true },
    ],
  };

  it("states the measured cost, and 'not measured' with no number otherwise", async () => {
    goTo("/packages");
    mockFetch({ "/v1/session": base["/v1/session"], "/v1/packages": pkgs });
    render(<App />);
    const measured = (await screen.findByText("A test package.")).closest("section")!;
    expect(within(measured).getByText("Idle: 46 MiB of memory and 0.02 CPU cores.")).toBeTruthy();
    expect(within(measured).getByText("While a build runs: up to 900 MiB of memory and 1.8 CPU cores.")).toBeTruthy();
    expect(within(measured).getByText(/Measured on simulated T470 .*2026-10-30-spec022-simulated-t470/)).toBeTruthy();
    expect(within(measured).getByText(requirements.note)).toBeTruthy();
    const unmeasured = screen.getByText("Stored logs; heavy on a 16 GB machine.").closest("section")!;
    expect(within(unmeasured).getByText(/^Not measured yet/)).toBeTruthy();
    // No number for an unmeasured package: no MiB, no cores, no millicores.
    expect(unmeasured.textContent).not.toMatch(/\d+\s*(MiB|GiB|CPU cores|millicores|m CPU)/);
    expect(within(unmeasured).queryByText(/^Idle:/)).toBeNull();
  });

  it("offers install only where it can work, restating the cost before the request", async () => {
    goTo("/packages");
    mockFetch({ "/v1/session": base["/v1/session"], "/v1/packages": pkgs }, () => owner, (_url, init) =>
      init.method === "POST" ? json(201, { metadata: meta("pi1", "test-pkg", "ProviderInstance"), spec: {}, status: {} }) : undefined,
    );
    render(<App />);
    expect(await screen.findByText("Stored logs; heavy on a 16 GB machine.")).toBeTruthy();
    expect(screen.getByText("Not available in this version of Serendip yet.")).toBeTruthy();
    fireEvent.click(await enabled("Install package: Builds from source"));
    const confirm = await screen.findByRole("dialog", { name: "Install Builds from source" });
    expect(within(confirm).getByText("Idle: 46 MiB of memory and 0.02 CPU cores.")).toBeTruthy();
    fireEvent.click(within(confirm).getByRole("button", { name: "Install package" }));
    await waitFor(() => expect(calls.some((c) => c.init.method === "POST")).toBe(true));
    const sent = calls.find((c) => c.init.method === "POST")!;
    expect(sent.url).toBe("/v1/provider-instances");
    expect(JSON.parse(sent.init.body as string)).toEqual({ metadata: { name: "test-pkg" }, spec: { capabilityId: "build", providerId: "test-pkg" } });
  });

  it("refuses install, saying why, for an available package whose cost isn't measured", async () => {
    goTo("/packages");
    const unmeasured = {
      packages: [{ provider: "test-pkg", capability: "build", description: "A test package", available: true, requirements: null, installable: false, notInstallable: "package test-pkg can't be installed until its resource cost is measured" }],
    };
    mockFetch({ "/v1/session": base["/v1/session"], "/v1/packages": unmeasured });
    render(<App />);
    expect(await screen.findByText("Package test-pkg can't be installed until its resource cost is measured.")).toBeTruthy();
    expect(screen.queryAllByRole("button", { name: /^Install package/ }).every((b) => (b as HTMLButtonElement).disabled)).toBe(true);
  });

  it("doesn't offer installing to someone who may not", async () => {
    goTo("/packages");
    mockFetch({ "/v1/session": base["/v1/session"], "/v1/packages": pkgs }, () => reader);
    render(<App />);
    expect(await screen.findByText("A test package.")).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.url.startsWith("/v1/authorization/permissions"))).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryAllByRole("button", { name: /^Install package/ }).filter((b) => !(b as HTMLButtonElement).disabled)).toHaveLength(0);
  });

  it("removes an installed package through an approval, saying what's lost", async () => {
    goTo("/packages");
    const inst = { metadata: meta("pi1", "test-pkg", "ProviderInstance"), spec: { capabilityId: "build", providerId: "test-pkg" }, status: {} };
    mockFetch({ "/v1/session": base["/v1/session"], "/v1/packages": pkgs, "/v1/provider-instances": [inst], "/v1/provider-instances/pi1": inst });
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "More for Builds from source" }));
    const item = screen.getByRole("menuitem", { name: /^Remove package/ });
    await waitFor(() => expect(item.getAttribute("aria-disabled")).toBeNull());
    fireEvent.click(item);
    const confirm = await screen.findByRole("dialog", { name: /^Delete [\w ]+ test-pkg\?$/ });
    expect(within(confirm).getByText(removal)).toBeTruthy();
    // A package owns its built-in alert rules (spec 024), so it cascades.
    expect(within(confirm).getByText(/DELETE \/v1\/provider-instances\/pi1\?cascade=true/)).toBeTruthy();
  });
});

describe("platform and topology", () => {
  it("shows the platform's services, a broken one first with its reason, and the types and traits", async () => {
    goTo("/platform");
    mockFetch(
      {
        "/v1/session": base["/v1/session"],
        "/v1/platform": {
          runtimes: [{ name: "default", ready: true }],
          componentTypes: [{ name: "deployment/serendip-service", environment: schemas.environment, allowedTraits: ["autoscale"] }],
          traits: [],
        },
      },
      () => owner,
      (url) =>
        url === "/v1/readiness"
          ? json(200, {
              gateway: { ready: true, reason: "Ready", since: at },
              secrets: { ready: false, reason: "Unreachable", message: "the secrets store doesn't answer", since: at },
              tracing: { ready: false, reason: "NotInstalled", since: at },
            })
          : undefined,
    );
    render(<App />);
    const services = await screen.findByRole("table", { name: "Services" });
    // The old address still leads here.
    expect(window.location.pathname).toBe("/settings/platform");
    const rows = within(services).getAllByRole("row").slice(1).map((r) => r.textContent);
    expect(rows).toEqual(["SecretsNot readyThe secrets store doesn't answer.", "GatewayReady"]);
    expect(await screen.findByText("deployment/serendip-service")).toBeTruthy();
    expect(screen.getByText("replicas (optional), logLevel (optional)")).toBeTruthy();
    expect(screen.getByText("Traits (0)")).toBeTruthy();
  });

  it("draws an Application's declared calls, with the same facts in a table", async () => {
    goTo("/applications/app1/topology");
    mockFetch({
      ...base,
      "/v1/applications/app1/topology": {
        components: [
          { id: "c1", name: "web", ports: [] },
          { id: "c2", name: "api", ports: [{ name: "http", port: 8080 }] },
        ],
        dependencies: [{ from: "c1", to: "c2", port: "http", env: "API_URL" }],
      },
    });
    render(<App />);
    expect(await screen.findByRole("img", { name: /2 components and 1 declared calls/ })).toBeTruthy();
    expect(screen.getByText("API_URL")).toBeTruthy();
    expect(screen.getByRole("link", { name: "api" }).getAttribute("href")).toBe("/projects/p1/applications/app1/components/c2");
    expect(screen.getByText(/not traffic that was seen/)).toBeTruthy();
  });
});
