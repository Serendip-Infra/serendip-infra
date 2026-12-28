// Spec 035 T004: the console's addresses, old and new.
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import addresses from "../../specs/035-hardening-and-console-gaps/testdata/t001-addresses.txt?raw";
import { App } from "./App";
import { applicationPath, componentPath, keepEnvironment, placeOf, projectPath } from "./lib/addresses";
import { modern, rememberProject } from "./lib/oldAddresses";
import { href, Link } from "./lib/router";
import { find, routes } from "./routes";

const meta = (id: string, kind: string, owner?: [string, string]) => ({ id, name: id, kind, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [], labels: {}, annotations: {}, generation: 1, resourceVersion: 1, createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z" });
const res = (id: string, kind: string, owner?: [string, string]) => ({ metadata: meta(id, kind, owner), spec: {}, status: { conditions: [] } });
const docs: Record<string, unknown> = {
  "/v1/setup": { state: "done" },
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/projects/p1": res("p1", "Project"),
  "/v1/projects/p2": res("p2", "Project"),
  "/v1/applications/a1": res("a1", "Application", ["Project", "p1"]),
  "/v1/applications/loose": res("loose", "Application"),
  "/v1/components/c1": res("c1", "Component", ["Application", "a1"]),
  "/v1/components/other": res("other", "Component", ["Application", "a2"]),
  "/v1/environments/e1": res("e1", "Environment", ["Project", "p1"]),
  "/v1/environments?ownerId=p1": [res("e1", "Environment", ["Project", "p1"])],
};
let asked: string[];
beforeEach(() => {
  asked = [];
  vi.stubGlobal("scrollTo", () => {});
  vi.spyOn(console, "error").mockImplementation(() => {}); // pages fed almost nothing
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      asked.push(url);
      if (url.startsWith("/v1/authorization/permissions")) return new Response(JSON.stringify({ scope: "/", permissions: [{ actions: ["*"] }] }));
      if (url in docs) return new Response(JSON.stringify(docs[url]));
      if (/^\/v1\/(applications|projects|components|environments|secrets|volumes|recoverypoints)\/[^/?]+$/.test(url)) return new Response(JSON.stringify({ title: "not found", status: 404 }), { status: 404 });
      return new Response("[]");
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
const here = () => window.location.pathname + window.location.search;
async function open(path: string, want = path) {
  window.history.replaceState(null, "", path);
  render(<App />);
  await waitFor(() => expect(here()).toBe(want));
}

const ids: Record<string, string> = { project: "p1", app: "a1", comp: "c1", env: "e1", deployment: "d1" };
const listed = addresses
  .split(/\r?\n/)
  .filter((l) => l && !l.startsWith("#"));
const fill = (l: string) => l.replace(/\{(\w+)\}/g, (_, k: string) => ids[k] ?? `${k}1`);

const comp = "/projects/p1/applications/a1/components/c1";
/** Where an old address leads now. Those not here stayed as they were. */
const moved: Record<string, string> = {
  "/projects/{project}?tab=costs": "/projects/p1/costs",
  "/projects/{project}?tab=insights": "/projects/p1/delivery",
  "/applications/templates": "/templates",
  "/applications/templates/{template}": "/templates/template1",
  "/applications/templates/{template}/create": "/templates/template1/create",
  "/applications/{app}": "/projects/p1/applications/a1",
  "/applications/{app}/topology": "/projects/p1/applications/a1/topology",
  "/applications/{app}/components/new": "/projects/p1/applications/a1/components/new",
  "/applications/{app}/components/{comp}": comp,
  "/applications/{app}/components/{comp}?tab=deploy": `${comp}/deployments`,
  "/applications/{app}/components/{comp}?tab=runtime": `${comp}/logs`,
  "/applications/{app}/components/{comp}?tab=builds": `${comp}/builds`,
  "/applications/{app}/components/{comp}?tab=observability": `${comp}/metrics`,
  "/applications/{app}/components/{comp}/edit": `${comp}/configuration`,
  "/applications/{app}/components/{comp}/deployments/{deployment}/configure": `${comp}/deployments/d1/configure`,
  "/access?scope=Project/{project}": "/projects/p1/access",
  "/access?scope=Application/{app}": "/projects/p1/applications/a1/access",
  "/access?scope=Component/{comp}": `${comp}/access`,
  "/access?scope=Environment/{env}": "/projects/p1/access?env=e1",
  "/access?scope=Project/{project}&principalType=workload&principal={deployment}": "/projects/p1/access?principalType=workload&principal=d1",
  "/platform": "/settings/platform",
  "/platform/backup": "/backup",
  "/platform/backup/{platformBackup}": "/backup/platformBackup1",
  "/platform/restore": "/backup/restore",
  "/secrets?owner={project}": "/projects/p1/secrets",
};

describe("every address the console had", () => {
  it("is in T001's list, and each move is of one of them", () => {
    expect(listed.length).toBeGreaterThan(60);
    for (const old of Object.keys(moved)) expect(listed).toContain(old);
  });

  it.each(listed)("%s", async (line) => {
    const want = moved[line] ?? fill(line);
    await open(fill(line), want);
    expect(find(routes, want.split("?")[0]!)).toBeTruthy();
    await waitFor(() => expect(screen.getByRole("main").textContent).not.toBe(""));
    expect(screen.queryByText("Page not found")).toBeNull();
  });
});

describe("an address that isn't true", () => {
  it.each([
    ["an environment the caller can't read", "/projects/p1?env=hidden"],
    ["another Project's application", "/projects/p2/applications/a1"],
    ["another application's component", "/projects/p1/applications/a1/components/other"],
    ["nothing at all", "/projects/p1/nonsense"],
    ["a broken escape", "/nonsense/%E0%A4%A"],
  ])("answers not found for %s", async (_what, path) => {
    await open(path);
    expect(await screen.findByText("Page not found")).toBeTruthy();
    expect(here()).toBe(path);
  });
});

describe("an application made without a Project", () => {
  it("still opens where it was", async () => {
    await open("/applications/loose");
    expect(await screen.findByRole("heading", { level: 1, name: "loose" })).toBeTruthy();
    expect(here()).toBe("/applications/loose");
  });
});

describe("the environment", () => {
  const at = (path: string, search = "") => ({ path, query: new URLSearchParams(search) });

  it.each([
    ["stays inside the Project", projectPath("p1", "costs"), "/projects/p1/costs?env=e1"],
    ["stays with a component", componentPath("p1", "a1", "c1", "logs"), `${comp}/logs?env=e1`],
    ["stays with other parameters and a place on the page", "/projects/p1/costs?x=1#top", "/projects/p1/costs?x=1&env=e1#top"],
    ["can be changed", "/projects/p1?env=e2", "/projects/p1?env=e2"],
    ["can be let go", "/projects/p1?env=", "/projects/p1"],
    ["never follows to another Project", projectPath("p2"), "/projects/p2"],
    ["never follows out of the Project", "/alerts", "/alerts"],
  ])("%s", (_what, to, want) => {
    expect(keepEnvironment(to, at("/projects/p1/secrets", "env=e1"))).toBe(want);
  });

  it("is in the link itself, so it can be copied and opened in a new tab", () => {
    window.history.replaceState(null, "", "/projects/p1?env=e1");
    render(<Link to={applicationPath("p1", "a1")}>a1</Link>);
    expect(screen.getByRole("link").getAttribute("href")).toBe("/projects/p1/applications/a1?env=e1");
  });
});

describe("links", () => {
  it("use the new address at once where the Project is known", async () => {
    expect(modern("/applications/a9?tab=x")).toBe("/applications/a9?tab=x");
    rememberProject("a9", "p1");
    expect(modern("/applications/a9/components/c 1?tab=deploy")).toBe("/projects/p1/applications/a9/components/c%201/deployments");
    // An app's Secrets page is its Variables now.
    expect(modern("/applications/a9/components/c1/secrets")).toBe("/projects/p1/applications/a9/components/c1/variables");
    expect(modern(`${comp}/secrets?env=e1`)).toBe(`${comp}/variables?env=e1`);
    window.history.replaceState(null, "", comp);
    expect(href("/applications/a1/topology")).toBe("/projects/p1/applications/a1/topology");
  });

  it("say which place an address is", () => {
    expect(placeOf(`${comp}/deployments/d1`)).toEqual({ project: "p1", application: "a1", component: "c1", section: "deployments/d1" });
    expect(placeOf("/projects/p1/applications")).toEqual({ project: "p1", section: "applications" });
    expect(placeOf("/projects/new")).toBeUndefined();
    expect(placeOf("/alerts/a1")).toBeUndefined();
  });

  it("load their page's code before the click", async () => {
    const first = find(routes, "/alerts")!.route.area!;
    const early = vi.spyOn(first, "prefetch");
    render(<Link to="/alerts">Alerts</Link>);
    fireEvent.focus(screen.getByRole("link"));
    expect(early).toHaveBeenCalledTimes(1);
  });
});
