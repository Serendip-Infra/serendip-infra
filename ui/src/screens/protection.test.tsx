import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { DirectChange, ProtectionView } from "../api/protection";
import { protectionWords } from "./Protection";

// Spec 035 T029: Settings › Protection: what the cluster does now, changing
// it, and what was changed around Serendip.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const at = "2026-12-28T00:41:37Z";
const cond = (type: string, status: "True" | "False" | "Unknown", reason: string, message = "") => ({ type, status, reason, message, lastTransitionTime: at });
const view = (mode: "enforce" | "report", over: Partial<ProtectionView["status"]> = {}): ProtectionView => ({
  mode,
  generation: 3,
  updatedBy: "admin",
  updatedAt: at,
  status: {
    observedGeneration: 3,
    inCluster: mode,
    conditions: [cond("Protected", mode === "enforce" ? "True" : "False", mode === "enforce" ? "Enforced" : "ReportOnly"), cond("Identity", "True", "OwnName"), cond("PlatformAPIClosed", "True", "Closed")],
    ...over,
  },
});

let calls: Array<{ url: string; init: RequestInit }>;
function mockFetch(routes: Record<string, unknown>, actions = ["*"], put?: Response) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      if (init.method === "PUT" && put) return put;
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: decodeURIComponent(url.split("=")[1]!), permissions: [{ actions }] });
      if ((init.method ?? "GET") === "GET" && url in routes) return routes[url] instanceof Response ? (routes[url] as Response).clone() : json(200, routes[url]);
      if (url === "/v1/readiness") return json(200, {});
      return json(200, []);
    }),
  );
}
const setting = "/v1/platform/protection";
const put = () => calls.find((c) => c.init.method === "PUT");

beforeEach(() => {
  window.history.replaceState(null, "", "/settings/protection");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("protectionWords", () => {
  const c = (reason: string, status: "True" | "False" | "Unknown" = "False") => ({ conditions: [cond("Protected", status, reason)] });
  it.each([
    ["enforced", view("enforce"), "ok", "Refused"],
    ["only warning, as set", view("report"), "warn", "Only warned about"],
    ["never looked at", { ...view("enforce"), status: {} }, "unknown", "Not checked yet"],
    ["just changed", view("enforce", { observedGeneration: 2, inCluster: "report" }), "progress", "Applying the change"],
    ["removed", view("enforce", { inCluster: "missing", ...c("Missing") }), "error", "Not in place"],
    ["loosened", view("enforce", { inCluster: "changed", ...c("Changed") }), "error", "Altered in the cluster"],
    ["the cluster doesn't answer", view("enforce", c("ClusterUnreachable", "Unknown")), "unknown", "Can't tell"],
    ["no such rules", view("enforce", { inCluster: "notAvailable", ...c("NotAvailable") }), "unknown", "Not available here"],
    ["not allowed", view("enforce", { inCluster: "missing", ...c("NotAllowed") }), "error", "Couldn't be applied"],
    ["another mode than set", view("report", { inCluster: "enforce" }), "error", "Not as set"],
  ] as Array<[string, ProtectionView, string, string]>)("%s", (_name, v, kind, word) => {
    expect(protectionWords(v)).toEqual({ kind, word });
  });
});

describe("the Protection page", () => {
  it("turns it on for an Owner, on the generation it was asked for", async () => {
    mockFetch({ [setting]: view("report"), [`${setting}/changes`]: { changes: [] } }, ["*"], json(202, view("enforce", { observedGeneration: 2 })));
    render(<App />);
    expect(await screen.findByText("Only warned about")).toBeTruthy();
    expect(await screen.findByText("None found.")).toBeTruthy();
    fireEvent.click(await screen.findByRole("button", { name: "Refuse them" }));
    const dialog = screen.getByRole("dialog", { name: "Refuse changes around Serendip" });
    expect(put()).toBeUndefined();
    fireEvent.click(within(dialog).getByRole("button", { name: "Refuse them" }));
    await waitFor(() => expect(put()).toBeDefined());
    expect(put()!.url).toBe(setting);
    expect(JSON.parse(put()!.init.body as string)).toEqual({ mode: "enforce", generation: 3 });
  });

  it("is held back from anyone else", async () => {
    mockFetch({ [setting]: view("enforce"), [`${setting}/changes`]: { changes: [] } }, ["*/read"]);
    render(<App />);
    expect(await screen.findByText("Only an Owner of the whole platform can change this.")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Only warn" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("says what's wrong, in the server's words", async () => {
    const v = view("enforce", { conditions: [cond("Protected", "True", "Enforced", "fine"), cond("Identity", "False", "NotItsOwn", "the cluster knows Serendip as admin"), cond("PlatformAPIClosed", "False", "Open", "pod api-1 is open")] });
    mockFetch({ [setting]: v, [`${setting}/changes`]: { changes: [] } });
    render(<App />);
    expect(await screen.findByText("Not its own")).toBeTruthy();
    const alerts = screen.getAllByRole("alert").map((a) => a.textContent);
    expect(alerts).toEqual(expect.arrayContaining(["the cluster knows Serendip as admin", "pod api-1 is open"]));
    expect(alerts).not.toContain("fine");
  });

  it("lists the changes, and leads only to what still exists", async () => {
    const change = (kind: string, name: string, over: Partial<DirectChange> = {}): DirectChange => ({ object: { kind, namespace: "ns", name }, tool: "kubectl-patch", at, fields: ["spec.state"], ...over });
    const meta = (id: string, name: string, owner?: [string, string]) => ({ metadata: { id, name, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [] }, spec: {}, status: {} });
    mockFetch({
      [setting]: view("report"),
      [`${setting}/changes`]: {
        changes: [
          change("ReleaseBinding", "web-dev", { resource: { kind: "Deployment", id: "d1", name: "web", exists: true } }),
          change("Component", "old-1", { resource: { kind: "Component", id: "gone", name: "old", exists: false }, fields: ["a", "b", "c"], moreFields: 2 }),
          change("DeploymentPipeline", "by-hand"),
        ],
      },
      "/v1/environments": [meta("e1", "development", ["Project", "p1"])],
      "/v1/applications": [meta("a1", "shop", ["Project", "p1"])],
      "/v1/components": [meta("c1", "web", ["Application", "a1"])],
      "/v1/deployments": [{ ...meta("d1", "web", ["Environment", "e1"]), spec: { component: "c1" } }],
    });
    render(<App />);
    const table = await screen.findByRole("table", { name: "What was changed around Serendip" });
    const link = await within(table).findByRole("link");
    expect(link.textContent).toBe("app web in development");
    expect(link.getAttribute("href")).toBe("/projects/p1/applications/a1/components/c1?env=e1");
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows[1]!.textContent).toContain("(deleted in Serendip)");
    expect(rows[1]!.textContent).toContain("5 fields");
    expect(rows[1]!.textContent).toContain("and 2 more");
    expect(rows[2]!.textContent).toContain("DeploymentPipeline by-hand");
  });

  it("still shows the setting when the changes can't be read", async () => {
    mockFetch({ [setting]: view("enforce"), [`${setting}/changes`]: json(502, { title: "bad gateway", detail: "the cluster's record of changes couldn't be read" }) });
    render(<App />);
    expect(await screen.findByText("Refused")).toBeTruthy();
    expect(await screen.findByText("the cluster's record of changes couldn't be read")).toBeTruthy();
  });
});
