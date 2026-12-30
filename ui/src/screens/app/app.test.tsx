import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetShared } from "../../api/shared";
import { App } from "../../App";
import type { Condition, RuntimeObject } from "../../api/types";
import { cellState, projectNeeds } from "../../lib/attention";
import { goBackTo, problemOf } from "../../lib/rollout";
import { overviewOf } from "../../test-overview";

// An app's own pages (spec 035 T009), with journey 2's checks (J2-1 to J2-5).

const json = (status: number, body: unknown) => new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const at = new Date(Date.now() - 14 * 60_000).toISOString();
const meta = (id: string, name: string, kind: string, owner?: [string, string]) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 4, ...(owner ? { ownerRefs: [{ kind: owner[0], id: owner[1] }] } : {}) });
const ready = (status: Condition["status"] = "True", reason = "Deployed", message = ""): Condition => ({ type: "Ready", status, reason, message, lastTransitionTime: at });
const project = { metadata: meta("p1", "shop", "Project"), spec: { pipeline: { paths: [{ from: "dev", to: ["stg"] }, { from: "stg", to: ["prod"] }] } }, status: {} };
const envs = ["dev:development", "stg:staging", "prod:production"].map((x) => meta(x.split(":")[0]!, x.split(":")[1]!, "Environment", ["Project", "p1"])).map((metadata) => ({ metadata, spec: {}, status: {} }));
const app = { metadata: meta("a1", "storefront", "Application", ["Project", "p1"]), spec: {}, status: {} };
const comp = { metadata: meta("web", "web", "Component", ["Application", "a1"]), spec: { image: "nginx:1.27" }, status: { conditions: [ready()] } };
interface Dep {
  metadata: ReturnType<typeof meta>;
  spec: Record<string, unknown>;
  status: Record<string, unknown>;
}
const deployment = (env: string, status: Record<string, unknown>, spec: Record<string, unknown> = {}): Dep => ({ metadata: meta(`d-${env}`, "web", "Deployment", ["Environment", env]), spec: { component: "web", ...spec }, status: { conditions: [ready()], ...status } });
const numbers = { r28: 28, r29: 29, r30: 30, r31: 31, r32: 32 };

let deployments: Dep[];
let docs: Record<string, unknown>;
let perms: (scope: string) => unknown;
let sent: Array<{ method: string; url: string; body: any }>;
let refuse: (() => Response) | undefined;
const owner = [{ actions: ["*"], dataActions: ["*"] }];
const reader = [{ actions: ["*/read"] }];

beforeEach(() => {
  deployments = [deployment("dev", { release: "r31", history: ["r30", "r29"], releasedAt: at }), deployment("stg", { release: "r30", history: ["r29"], releasedAt: at }, { release: "r30" })];
  docs = {};
  sent = [];
  perms = () => owner;
  refuse = undefined;
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = String(input);
      const method = init.method ?? "GET";
      if (method !== "GET") {
        sent.push({ method, url, body: init.body ? JSON.parse(init.body as string) : undefined });
        return refuse?.() ?? json(200, deployments[0]);
      }
      if (url in docs) return json(200, docs[url]);
      if (url === "/v1/session") return json(200, { actor: "person:pat", method: "session" });
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { permissions: perms(decodeURIComponent(url.split("=")[1]!)) });
      if (url === "/v1/projects") return json(200, [project]);
      if (url === "/v1/projects/p1") return json(200, project);
      if (url === "/v1/projects/p1/overview") return json(200, overviewOf(project, envs, [app], [comp], deployments, numbers));
      if (url === "/v1/environments?ownerId=p1") return json(200, envs);
      if (url === "/v1/applications/a1") return json(200, app);
      if (url === "/v1/components/web") return json(200, comp);
      if (url === "/v1/deployments") return json(200, deployments);
      const one = deployments.find((d) => url === `/v1/deployments/${d.metadata.id}`);
      if (one) return json(200, one);
      if (url.endsWith("/runtime")) return json(200, { objects: [] });
      return json(200, url === "/v1/readiness" ? {} : []);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const base = "/projects/p1/applications/a1/components/web";
function open(path: string) {
  window.history.replaceState(null, "", path);
  render(<App />);
}
const enabled = (name: string | RegExp, inside: HTMLElement = document.body) =>
  waitFor(() => {
    const b = within(inside).getAllByRole("button", { name }).find((x) => !(x as HTMLButtonElement).disabled);
    if (!b) throw new Error(`no enabled ${name} yet`);
    return b;
  });
const pod = (name: string, health: string, message?: string): RuntimeObject => ({ kind: "Pod", name, health, ...(message ? { message } : {}) });
const crash = "CrashLoopBackOff: back-off 5m0s restarting failed container=main; restarts: 6; last exit: Error (exit 1)";

describe("an app in one environment", () => {
  it("says what runs there and offers the next step", async () => {
    deployments[0]!.status.endpoints = [{ name: "http", url: "http://web.dev.test" }];
    docs["/v1/deployments/d-dev/runtime"] = { objects: [pod("web-aa-1", "Healthy")] };
    open(`${base}?env=dev`);
    expect(await screen.findByText("1 of 1 ready")).toBeTruthy();
    expect(screen.getByText("In development")).toBeTruthy();
    expect(screen.getByText("Version", { selector: "dt" }).nextElementSibling!.textContent).toBe("31");
    expect(screen.getByRole("link", { name: "web.dev.test" }).getAttribute("href")).toBe("http://web.dev.test");
    expect(await enabled("Promote to staging")).toBeTruthy();
    const others = screen.getByRole("table", { name: "Other environments" });
    expect(within(others).getAllByRole("row").slice(1).map((r) => r.textContent)).toEqual([expect.stringMatching(/^stagingRunningVersion 30/), "productionNot deployed"]);
  });

  it("shows the one environment there is without asking which", async () => {
    docs["/v1/projects/p1/overview"] = overviewOf(project, envs.slice(0, 1), [app], [comp], deployments.slice(0, 1), numbers);
    open(base);
    expect(await screen.findByText("In development")).toBeTruthy();
    expect(screen.queryByRole("table", { name: /nvironments$/ })).toBeNull();
  });

  it("offers to add another environment when there's nowhere to promote to", async () => {
    docs["/v1/projects/p1/overview"] = overviewOf(project, envs.slice(0, 1), [app], [comp], deployments.slice(0, 1), numbers);
    docs["/v1/environments?ownerId=p1"] = envs.slice(0, 1);
    docs["/v1/projects/p1"] = { ...project, spec: {} };
    open(base);
    fireEvent.click(await enabled("Promote"));
    const form = await screen.findByRole("form", { name: "Add environment" });
    expect(within(form).getByText("development is this project's only environment. Add another to promote web to it.")).toBeTruthy();
    expect((within(form).getByLabelText("Promote from") as HTMLSelectElement).value).toBe("dev");
  });

  it("doesn't call an environment the only one for someone who may just not see the others", async () => {
    docs["/v1/projects/p1/overview"] = overviewOf(project, envs.slice(0, 1), [app], [comp], deployments.slice(0, 1), numbers);
    perms = (scope) => [{ actions: scope.startsWith("Environment") ? ["*"] : ["*/read"] }];
    open(base);
    await screen.findByText("In development");
    await screen.findAllByRole("link", { name: "Logs" });
    await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([u]) => String(u).includes("permissions?scope=Project"))).toBe(true));
    expect(screen.queryByRole("button", { name: "Promote" })).toBeNull();
  });

  it("follows the environment switch, and says so nowhere", async () => {
    open(`${base}?env=dev`);
    await screen.findByText("In development");
    expect(screen.queryByText("This page covers all environments.")).toBeNull();
  });

  it("doesn't offer promoting what's already there", async () => {
    deployments[1] = deployment("stg", { release: "r31" }, { release: "r31" });
    open(`${base}?env=dev`);
    await screen.findByRole("table", { name: "Other environments" });
    expect(screen.queryByRole("button", { name: /Promote/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect((await screen.findByRole("menuitem", { name: /^Promote to staging/ })).textContent).toContain("It already runs this version.");
  });

  const withOrder = (paths: Array<{ from: string; to: string[] }>) => {
    const p = { ...project, spec: { pipeline: { paths } } };
    docs["/v1/projects"] = [p];
    docs["/v1/projects/p1"] = p;
  };

  it("offers every environment that comes next", async () => {
    withOrder([{ from: "dev", to: ["stg", "prod"] }]);
    open(`${base}?env=dev`);
    fireEvent.click(await enabled("Promote to"));
    await waitFor(() => expect(screen.getAllByRole("menuitem").map((x) => [x.textContent, x.getAttribute("aria-disabled")])).toEqual([["staging", null], ["production", null]]));
    fireEvent.click(screen.getByRole("menuitem", { name: "production" }));
    expect(await screen.findByRole("dialog", { name: "Promote to production" })).toBeTruthy();
  });

  it("says in the menu where someone's roles don't let them promote", async () => {
    withOrder([{ from: "dev", to: ["stg", "prod"] }]);
    perms = (scope) => [{ actions: scope === "Environment/prod" ? ["*/read"] : ["*"] }];
    open(`${base}?env=dev`);
    fireEvent.click(await enabled("Promote to"));
    await waitFor(() => expect(screen.getAllByRole("menuitem").map((x) => x.textContent)).toEqual(["staging", "productionYour roles don't allow deploying there."]));
  });

  it("offers any other environment when there's no order", async () => {
    withOrder([]);
    open(`${base}?env=stg`);
    const button = await enabled("Promote to");
    expect(button.className).toBe("button"); // none is the next step
    fireEvent.click(button);
    expect(screen.getAllByRole("menuitem").map((x) => x.textContent!.replace("Checking your access…", ""))).toEqual(["development", "production"]);
  });

  it("offers the other one when the first is up to date", async () => {
    withOrder([{ from: "dev", to: ["stg", "prod"] }]);
    deployments[1] = deployment("stg", { release: "r31" }, { release: "r31" });
    open(`${base}?env=dev`);
    expect(await enabled("Promote to production")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Promote to staging" })).toBeNull();
  });

  it.each([`${base}?env=prod`, `${base}/deployments`])("says what to do in an environment nothing promotes to (%s)", async (path) => {
    withOrder([{ from: "dev", to: ["stg"] }]);
    open(path);
    expect(await screen.findByText("Nothing can run here until production is in the project's order.")).toBeTruthy();
    fireEvent.click(await enabled("Change the order"));
    expect(await screen.findByRole("dialog", { name: "Change the order" })).toBeTruthy();
  });

  it("rolls back a version that works too", async () => {
    open(`${base}?env=dev`);
    await enabled("Promote to staging");
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Roll back" }));
    expect(await screen.findByRole("dialog", { name: "Roll back development" })).toBeTruthy();
  });

  it("says why there's nothing to roll back to", async () => {
    deployments[0] = deployment("dev", { release: "r31" });
    open(`${base}?env=dev`);
    await enabled("Promote to staging");
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect((await screen.findByRole("menuitem", { name: /^Roll back/ })).textContent).toContain("No earlier version has run here.");
  });

  // J2-4
  it("says a new version didn't start, why, and that the one before still runs", async () => {
    deployments[1] = deployment("stg", { release: "r29", rollingOut: "r30", conditions: [ready("False", "DeployFailed", "ResourcesDegraded: Primary workload Deployment/cmp-x is degraded")] }, { release: "r30" });
    docs["/v1/deployments/d-stg/runtime"] = { objects: [pod("web-old-1", "Healthy"), pod("web-new-1", "Degraded", crash)] };
    docs["/v1/deployments/d-stg/logs?tailLines=5&previous=true"] = { lines: [{ time: at, instance: "i", line: "Connecting to db:5432" }, { time: at, instance: "i", line: "Error: connection refused (db:5432)" }, { time: at, instance: "i", line: " " }] };
    open(`${base}?env=stg`);
    const box = await screen.findByRole("region", { name: "What's wrong" });
    await within(box).findByText("Version 30 didn't start. It stops right after starting, with code 1. It has restarted 6 times.");
    expect((await within(box).findByRole("link", { name: "Why did it fail?" })).getAttribute("href")).toMatch(/\/logs\?(.*&)?why=1/);
    expect(await within(box).findByText("Error: connection refused (db:5432)")).toBeTruthy();
    expect(box.textContent).toContain("Version 29 is still running. Started 14 min");
    // The platform's own words wait in the details.
    expect(box.textContent).not.toContain("ResourcesDegraded");
    fireEvent.click(await enabled("Roll back to version 29"));
    const dialog = await screen.findByRole("dialog", { name: "Roll back staging" });
    fireEvent.click(await enabled("Roll back", dialog));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ method: "PUT", url: "/v1/deployments/d-stg", body: { spec: { component: "web", release: "r29" } } });
    expect(await screen.findByText("Requested")).toBeTruthy();
  });

  it("doesn't read the logs of someone who may not", async () => {
    perms = () => [{ actions: ["*/read"], notActions: ["serendip/components/logs/read"] }];
    deployments[1] = deployment("stg", { conditions: [ready("False", "DeployFailed")], rollingOut: "r30" }, { release: "r30" });
    docs["/v1/deployments/d-stg/runtime"] = { objects: [pod("web-new-1", "Degraded", crash)] };
    open(`${base}?env=stg`);
    await screen.findByText(/It stops right after starting/);
    expect(vi.mocked(fetch).mock.calls.some(([u]) => String(u).includes("/logs"))).toBe(false);
  });

  it("shows a version on its way while the one before answers", async () => {
    deployments[1] = deployment("stg", { release: "r30", rollingOut: "r31" }, { release: "r31" });
    open(`${base}?env=stg`);
    expect(await screen.findByText("Moving to version 31. Version 30 runs until it's ready.")).toBeTruthy();
    expect(screen.getAllByText("In progress").length).toBeGreaterThan(0);
  });

  it("says how to get it there when it isn't", async () => {
    open(`${base}?env=prod`);
    expect(await screen.findByText("Not running in production yet")).toBeTruthy();
    expect(await enabled("Promote to production")).toBeTruthy();
  });

  it("says why an app can't get somewhere from here, and how to change that", async () => {
    deployments = [deployment("dev", { release: "r31", releasedAt: at })];
    open(`${base}?env=prod`);
    expect(await screen.findByText("production gets versions from staging, and web doesn't run there.")).toBeTruthy();
    fireEvent.click(await enabled("Change the order"));
    const dialog = await screen.findByRole("dialog", { name: "Change the order" });
    fireEvent.keyDown(within(dialog).getByRole("button", { name: "Move production" }), { key: "ArrowUp" });
    fireEvent.click(await enabled("Save order", dialog));
    await waitFor(() => expect(sent.at(-1)).toMatchObject({ method: "PUT", url: "/v1/projects/p1", body: { spec: { pipeline: { paths: [{ from: "dev", to: ["prod"] }, { from: "prod", to: ["stg"] }] } } } }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByRole("button", { name: /^Deploy to/ })).toBeNull();
    cleanup();
    open(`${base}?env=dev`);
    fireEvent.click(await enabled("More"));
    expect((await screen.findByRole("menuitem", { name: /Promote to production/ })).textContent).toContain("The project's order lets only staging promote there.");
  });

  it("offers to put it back where versions come from", async () => {
    deployments = [deployment("prod", { release: "r30", releasedAt: at }, { release: "r30" })];
    open(`${base}?env=stg`);
    expect(await enabled("Deploy to development")).toBeTruthy();
  });

  it("deploys an app that runs nowhere", async () => {
    deployments = [];
    open(base);
    fireEvent.click(await enabled("Deploy to development"));
    const dialog = await screen.findByRole("dialog", { name: "Deploy to development" });
    fireEvent.click(await enabled("Deploy", dialog));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ method: "POST", url: "/v1/deployments", body: { metadata: { name: "web", ownerRefs: [{ kind: "Environment", id: "dev" }] }, spec: { component: "web" } } });
  });
});

describe("moving a version on", () => {
  // J2-1
  it("offers only the next environment, and shows the server's reason for a refusal", async () => {
    refuse = () => json(400, { title: "validation failed", status: 400, detail: "pipeline: release r31 isn't running in an Environment that promotes here" });
    open(`${base}/deployments`);
    const stages = await screen.findByRole("list", { name: "Pipeline of shop" });
    const dev = (await within(stages).findByRole("heading", { name: "development" })).closest("li")!;
    fireEvent.click(await enabled("Promote to staging", dev));
    expect(within(dev).queryByRole("button", { name: "Promote to production" })).toBeNull();
    const dialog = await screen.findByRole("dialog", { name: "Promote to staging" });
    fireEvent.click(await enabled("Promote to staging", dialog));
    expect(await within(dialog).findByText(/isn't running in an Environment that promotes here/)).toBeTruthy();
  });

  // J2-2
  it("sends nothing when the target changed since it was opened, and says what runs there now", async () => {
    open(`${base}?env=dev`);
    fireEvent.click(await enabled("Promote to staging"));
    const dialog = await screen.findByRole("dialog", { name: "Promote to staging" });
    expect(within(dialog).getByText("Run version 31 of web in staging, instead of version 30? It's what development runs now.")).toBeTruthy();
    deployments[1] = deployment("stg", { release: "r32" }, { release: "r32" });
    fireEvent.click(await enabled("Promote to staging", dialog));
    expect(await within(dialog).findByText("staging changed while this was open: it has version 32 now. Nothing was sent. Check, then promote again.")).toBeTruthy();
    expect(sent).toHaveLength(0);
    // It shows the new state, and going on is a choice made knowing it.
    expect(within(dialog).getByText(/instead of version 32\?/)).toBeTruthy();
    fireEvent.click(await enabled("Promote to staging", dialog));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual({ method: "POST", url: "/v1/deployments/d-dev/promote", body: { to: "stg" } });
  });

  it("is done when the target has this very version by now, on its way or running", async () => {
    for (const now of [deployment("stg", { release: "r31" }, { release: "r31" }), deployment("stg", { release: "r30" }, { release: "r31" })]) {
      const before = deployments[1]!;
      open(`${base}?env=dev`);
      fireEvent.click(await enabled("Promote to staging"));
      const dialog = await screen.findByRole("dialog", { name: "Promote to staging" });
      deployments[1] = now;
      fireEvent.click(await enabled("Promote to staging", dialog));
      expect(await screen.findByText("staging already has version 31")).toBeTruthy();
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(sent).toHaveLength(0);
      deployments[1] = before;
      cleanup();
      forgetShared();
    }
  });

  it("sends nothing when what's promoted changed either", async () => {
    open(`${base}?env=dev`);
    fireEvent.click(await enabled("Promote to staging"));
    const dialog = await screen.findByRole("dialog", { name: "Promote to staging" });
    deployments[0] = deployment("dev", { release: "r32" });
    fireEvent.click(await enabled("Promote to staging", dialog));
    expect(await within(dialog).findByText(/^development changed while this was open: it has version 32 now/)).toBeTruthy();
    expect(sent).toHaveLength(0);
  });

  // J2-3
  it("says why it can't be promoted into an environment they can't change", async () => {
    perms = (scope) => (scope === "Environment/stg" ? reader : owner);
    open(`${base}?env=dev`);
    expect(await screen.findByText("Your roles don't allow deploying to staging.")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Promote to staging" }) as HTMLButtonElement).disabled).toBe(true);
  });

  // J2-5: a rollback in the first environment holds new versions back until they're let in again.
  it("says a rolled back environment stays put, and lets new versions in again", async () => {
    deployments[0] = deployment("dev", { release: "r30", history: ["r31", "r29"] }, { release: "r30", overrides: { env: { A: "1" } } });
    open(`${base}/deployments`);
    const dev = (await screen.findByRole("heading", { name: "development" })).closest("li")!;
    expect(await within(dev).findByText("Stays on this version. New ones don't come in by themselves.")).toBeTruthy();
    fireEvent.click(within(dev).getByRole("button", { name: "More" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Run the newest version" }));
    const dialog = await screen.findByRole("dialog", { name: "Run the newest version in development" });
    fireEvent.click(await enabled("Run the newest", dialog));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.body.spec).toEqual({ component: "web", overrides: { env: { A: "1" } } });
  });

  it("sends nothing over someone else's change to the same deployment", async () => {
    open(`${base}/deployments`);
    const dev = (await screen.findByRole("heading", { name: "development" })).closest("li")!;
    fireEvent.click(await within(dev).findByRole("button", { name: "More" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Roll back" }));
    const dialog = await screen.findByRole("dialog", { name: "Roll back development" });
    await within(dialog).findByLabelText("Version");
    expect(within(dialog).getAllByRole("option").map((o) => o.textContent)).toEqual(["Version 30", "Version 29"]);
    refuse = () => json(409, { title: "resource version conflict", status: 409 });
    deployments[0] = deployment("dev", { release: "r31", history: ["r30", "r29"] }, { release: "r31" });
    fireEvent.click(await enabled("Roll back", dialog));
    expect(await within(dialog).findByText(/Someone changed this|resource version conflict/)).toBeTruthy();
    expect(sent).toHaveLength(1); // its spec changed too, so it isn't sent again
  });
});

describe("an app nothing can reach", () => {
  const silent = { type: "Answering", status: "False" as const, reason: "NothingListening", message: "Nothing answers on port 8080. The image says it listens on 80.", lastTransitionTime: at };
  it("says so, and leads to where the port is changed", async () => {
    deployments[0]!.status.conditions = [ready("True", "Deployed"), silent];
    open(`${base}?env=dev`);
    const box = await screen.findByRole("region", { name: "What's wrong" });
    expect(box.textContent).toContain("Nothing answers on port 8080. The image says it listens on 80.");
    expect(within(box).getByRole("link", { name: "Change the port" }).getAttribute("href")).toContain(`${base}/configuration`);
  });
  it("changes to the port its image names in one press", async () => {
    deployments[0]!.status.conditions = [ready("True", "Deployed"), { ...silent, message: "Nothing answers on port 8080." }];
    const withPort = { ...comp, spec: { image: "nginx:1.27", ports: [{ name: "http", port: 8080, expose: true }, { name: "admin", port: 9000 }] } };
    docs["/v1/components/web"] = withPort;
    docs["/v1/projects/p1/imagePorts?image=nginx%3A1.27"] = { state: "read", ports: [80] };
    open(`${base}?env=dev`);
    fireEvent.click(await enabled("Use port 80"));
    expect(await screen.findByText("Changed. A new version is on its way.")).toBeTruthy();
    expect(sent).toEqual([{ method: "PUT", url: "/v1/components/web", body: { ...withPort, spec: { image: "nginx:1.27", ports: [{ name: "http", port: 80, expose: true }, { name: "admin", port: 9000 }] } } }]);
  });
  it("saves nothing when the app was changed meanwhile", async () => {
    deployments[0]!.status.conditions = [ready("True", "Deployed"), silent];
    const before = { ...comp, spec: { image: "nginx:1.27", ports: [{ name: "http", port: 8080, expose: true }] } };
    docs["/v1/components/web"] = before;
    docs["/v1/projects/p1/imagePorts?image=nginx%3A1.27"] = { state: "read", ports: [80] };
    open(`${base}?env=dev`);
    const button = await enabled("Use port 80");
    docs["/v1/components/web"] = { ...before, spec: { ...before.spec, image: "other:1" } };
    fireEvent.click(button);
    expect(await screen.findByText(/nothing was saved/)).toBeTruthy();
    expect(sent).toEqual([]);
  });
  it("doesn't offer that for a version that was promoted here", async () => {
    deployments[1]!.status.conditions = [ready("True", "Deployed"), silent];
    docs["/v1/components/web"] = { ...comp, spec: { image: "nginx:1.27", ports: [{ name: "http", port: 8080, expose: true }] } };
    docs["/v1/projects/p1/imagePorts?image=nginx%3A1.27"] = { state: "read", ports: [80] };
    open(`${base}?env=stg`);
    expect(await screen.findByRole("link", { name: "Change the port" })).toBeTruthy();
    await new Promise((r) => setTimeout(r, 200));
    expect(screen.queryByRole("button", { name: "Use port 80" })).toBeNull();
  });
  it("doesn't count as running elsewhere", () => {
    const cell = { id: "d", name: "web", component: "web", environment: "dev", release: "r1", ready: ready("True", "Deployed") };
    expect(cellState(cell)).toMatchObject({ kind: "ok" });
    expect(cellState({ ...cell, answering: silent })).toEqual({ kind: "error", word: "not answering" });
    const o = overviewOf(project, envs.slice(0, 1), [app], [comp], [deployment("dev", { conditions: [ready("True", "Deployed"), silent] })], numbers);
    expect(projectNeeds(o)).toMatchObject([{ kind: "error", title: "web is not answering in development", detail: silent.message }]);
    expect(problemOf({ ...cell, answering: silent, rollingOut: { release: "r2" } }, undefined)).toBeUndefined();
    // A new version on its way comes first.
    expect(cellState({ ...cell, answering: silent, rollingOut: { release: "r2" } })).toMatchObject({ kind: "progress" });
  });
});

describe("what's wrong, in words", () => {
  const failing = { id: "d", name: "web", component: "web", environment: "dev", release: "r1", version: 1, rollingOut: { release: "r2" }, ready: ready("False", "DeployFailed", "ResourcesDegraded: x") };
  it.each([
    [crash, "It stops right after starting, with code 1. It has restarted 6 times."],
    ["CrashLoopBackOff: back-off; restarts: 3; last exit: OOMKilled (exit 137)", "It runs out of memory and is stopped. It has restarted 3 times."],
    ['ImagePullBackOff: Back-off pulling image "nginx:1.27-alpne": ErrImagePull: rpc error: code = NotFound desc = not found', "The image nginx:1.27-alpne doesn't exist."],
    ['ErrImagePull: failed to pull image "reg.test/x:1": 401 Unauthorized', "The image reg.test/x:1 can't be downloaded without signing in to its registry."],
    ["CreateContainerConfigError: secret not found", "It can't start with its current configuration."],
    ["", "It starts, but isn't ready to answer."],
  ])("%s", (message, what) => {
    expect(problemOf(failing, [pod("web-new-1", "Degraded", message)])).toMatchObject({ what, meanwhile: "Nothing is running meanwhile." });
  });

  it.each([
    ["Unschedulable: 0/1 nodes are available: 1 Insufficient cpu.", "There's no room for it: no machine has enough processor free. It starts once there is."],
    ["Unschedulable: 0/2 nodes are available: 1 Insufficient cpu, 1 Insufficient memory.", "There's no room for it: no machine has enough processor or memory free. It starts once there is."],
    ["Unschedulable: 0/1 nodes are available: 1 node(s) had untolerated taint.", "No machine can take it now. It starts once one can."],
  ])("says there's no room while it's still on its way (%s)", (message, what) => {
    const starting = { ...failing, ready: ready("False", "Progressing", "is progressing") };
    expect(problemOf(starting, [pod("web-new-1", "Progressing", message)])).toMatchObject({ what, crashed: false });
    expect(problemOf(starting, [pod("web-new-1", "Progressing")])).toBeUndefined();
  });

  it("says a new version waits for room, not that it failed", async () => {
    deployments[1] = deployment("stg", { release: "r30", rollingOut: "r31", conditions: [ready("False", "Progressing", "is progressing")] }, { release: "r31" });
    docs["/v1/deployments/d-stg/runtime"] = { objects: [pod("web-old-1", "Healthy"), pod("web-new-1", "Progressing", "Unschedulable: 0/1 nodes are available: 1 Insufficient memory.")] };
    open(`${base}?env=stg`);
    const box = await screen.findByRole("region", { name: "What's wrong" });
    expect(within(box).queryByRole("link", { name: "Why did it fail?" })).toBeNull(); // it waits, it didn't fail
    expect(box.textContent).toMatch(/^Version 31 hasn't started yet. There's no room for it: no machine has enough memory free. It starts once there is.Version 30 is still running. The wait started/);
  });

  it("claims the old version runs only when an instance of another version does", () => {
    expect(problemOf(failing, [pod("web-new-1", "Degraded", crash), pod("web-new-2", "Healthy")])!.meanwhile).toBe("Nothing is running meanwhile.");
    expect(problemOf(failing, [pod("web-new-1", "Degraded", crash), pod("web-old-1", "Healthy")])!.meanwhile).toBe("Version 1 is still running.");
    // Nothing is known about its instances, so nothing is claimed.
    expect(problemOf(failing, undefined)).toEqual({ what: "It didn't start.", crashed: false });
  });

  it("uses Serendip's own words when it wrote them", () => {
    const own = { ...failing, ready: ready("False", "Unsupported", "release r2 was made before secret variables; deploy a new one") };
    expect(problemOf(own, undefined)!.what).toBe("Release r2 was made before secret variables; deploy a new one.");
  });

  it("goes back to the last version that ran first", () => {
    expect(goBackTo({ ...failing, history: [{ release: "r0" }] }).map((r) => r.release)).toEqual(["r1", "r0"]);
    expect(goBackTo({ ...failing, rollingOut: { release: "r0" }, history: [{ release: "r0" }] }).map((r) => r.release)).toEqual(["r1"]);
  });
});
