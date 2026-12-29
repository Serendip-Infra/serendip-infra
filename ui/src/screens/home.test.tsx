// Spec 035 T007: Home says whether anything needs a person, honestly
// (journey J8), then shows the Projects and the platform's essentials.
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";

const at = "2026-12-26T09:00:00Z";
const res = (id: string, name: string, owner?: [string, string], spec: object = {}, status: object = {}) => ({
  metadata: { id, name, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [], labels: {}, annotations: {}, generation: 1, resourceVersion: 1, createdAt: at, updatedAt: at },
  spec,
  status: { conditions: [], ...status },
});
const ready = (status: string, reason: string, message = "") => ({ conditions: [{ type: "Ready", status, reason, message, lastTransitionTime: at }] });
const service = (r: object) => ({ ready: true, reason: "Ready", since: at, ...r });

let docs: Record<string, unknown>;
let refuse: Record<string, number>;
beforeEach(() => {
  window.history.replaceState(null, "", "/");
  refuse = {};
  docs = {
    "/v1/setup": { state: "done" },
    "/v1/session": { actor: "person:pat", method: "session" },
    "/v1/projects": [res("p1", "shop", undefined, { pipeline: { paths: [{ from: "dev", to: ["prod"] }] } }, ready("True", "Ready"))],
    "/v1/environments": [res("prod", "production", ["Project", "p1"]), res("dev", "development", ["Project", "p1"])],
    "/v1/applications": [res("a1", "storefront", ["Project", "p1"])],
    "/v1/components": [res("c1", "api", ["Application", "a1"])],
    "/v1/deployments": [res("d1", "api", ["Environment", "dev"], { component: "c1" }, ready("True", "Deployed"))],
    "/v1/nodes": [res("n1", "laptop", undefined, {}, { phase: "Joined", conditions: [{ type: "Healthy", status: "True", reason: "Ok", lastTransitionTime: at }] })],
    "/v1/readiness": { gateway: service({}), build: service({ ready: false, reason: "NotInstalled", message: "not installed" }) },
    "/v1/availability": { layers: [], environment: "single-instance", platformBackup: { status: "True", reason: "Ok", message: "", lastGood: at } },
    "/v1/costs?scope=%2F": { currency: "EUR", cost: { amount: 12.4, label: "entered", partial: true } },
  };
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (refuse[url] === 0) throw new TypeError("failed to fetch");
      if (refuse[url]) return new Response(JSON.stringify({ title: "no", status: refuse[url] }), { status: refuse[url] });
      if (url.startsWith("/v1/authorization/permissions")) return new Response(JSON.stringify({ scope: "/", permissions: [{ actions: ["*"] }] }));
      return new Response(JSON.stringify(docs[url] ?? []));
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
const title = (name: string | RegExp) => screen.findByRole("heading", { level: 1, name });
const main = () => within(screen.getByRole("main"));
const failing = () => {
  docs["/v1/deployments"] = [res("d1", "api", ["Environment", "prod"], { component: "c1" }, ready("False", "DeployFailed", "image not found"))];
};

describe("Home", () => {
  it("says all is good when nothing needs a person", async () => {
    render(<App />);
    await title("All good");
    expect(main().queryAllByRole("link", { name: /failing|waits|isn't ready/ })).toEqual([]);
    await waitFor(() => expect(document.title).toBe("All good | Serendip")); // set just after the heading
  });

  it("puts the worst first, each leading to where it's dealt with", async () => {
    failing();
    docs["/v1/approvals?phase=Pending&limit=100"] = [res("ap1", "x"), res("ap2", "y")];
    docs["/v1/incidents?limit=100"] = [
      res("i1", "i", undefined, { title: "web answers slowly", severity: "medium", status: "active" }, { number: 7, openedAt: at }),
      res("i2", "j", undefined, { title: "an old one", severity: "high", status: "closed" }, { number: 3, openedAt: at }),
    ];
    render(<App />);
    await title("3 things need you");
    const list = main().getAllByRole("list")[0]!;
    expect(within(list).getAllByRole("link").map((a) => [a.querySelector(".need-title")!.textContent, a.getAttribute("href")])).toEqual([
      ["api is failing in production", "/projects/p1/applications/a1/components/c1?env=prod"],
      ["web answers slowly", "/incidents/i1"],
      ["2 requests wait for a decision", "/approvals"],
    ]);
  });

  it("names a service that broke, but not one nobody installed or set up", async () => {
    docs["/v1/readiness"] = { "application-platform": service({ ready: false, reason: "ProviderNotReady", message: "the cluster doesn't answer" }), build: service({ ready: false, reason: "NotInstalled" }), inference: service({ ready: false, reason: "noRunner", message: "tier tooSmall; no runner connected" }) };
    render(<App />);
    await title("One thing needs you");
    const row = main().getByRole("link", { name: /application platform service isn't ready/ });
    expect(row.textContent).toContain("the cluster doesn't answer");
  });

  it("says an unhealthy machine, one that asks to join, and a missed backup", async () => {
    docs["/v1/nodes"] = [
      res("n1", "laptop", undefined, {}, { phase: "Joined", conditions: [{ type: "Healthy", status: "False", reason: "DiskFull", message: "The disk is full", lastTransitionTime: at }] }),
      res("n2", "mini", undefined, {}, { phase: "Requested" }),
    ];
    docs["/v1/availability"] = { layers: [], environment: "single-instance", platformBackup: { status: "False", reason: "Late", message: "The last one is 3 days old" } };
    render(<App />);
    await title("3 things need you");
    expect(main().getByRole("link", { name: /laptop is unhealthy/ }).textContent).toContain("The disk is full");
    expect(main().getByRole("link", { name: /own backup needs you/ }).getAttribute("href")).toBe("/backup");
    expect(main().getByRole("link", { name: /mini asks to join/ })).toBeTruthy();
    expect(main().getByRole("link", { name: "0 of 1 healthy" })).toBeTruthy();
  });

  it("says when Serendip was never backed up", async () => {
    docs["/v1/availability"] = { layers: [], environment: "single-instance", platformBackup: { status: "Unknown", reason: "NeverBackedUp", message: "never backed up" } };
    render(<App />);
    await title("One thing needs you");
    expect(main().getByRole("link", { name: /never been backed up/ }).getAttribute("href")).toBe("/backup");
  });

  it("says when the server has no cluster", async () => {
    docs["/v1/readiness"] = {};
    render(<App />);
    await title("One thing needs you");
    expect(main().getByRole("link", { name: /Serendip has no cluster/ })).toBeTruthy();
  });

  it("never says all is good when something couldn't be checked", async () => {
    refuse["/v1/deployments"] = 500;
    refuse["/v1/incidents?limit=100"] = 0;
    render(<App />);
    await title("Not everything could be checked");
    expect(main().getByText("Couldn't check: apps, incidents. Trying again.")).toBeTruthy();
    // And claims nothing about the environments either.
    expect(main().getByRole("link", { name: /shop/ }).textContent).not.toMatch(/running|nothing deployed/);
  });

  it("leaves out what the person may not read, without calling it a problem", async () => {
    for (const url of ["/v1/nodes", "/v1/readiness", "/v1/availability", "/v1/costs?scope=%2F"]) refuse[url] = 403;
    render(<App />);
    await title("All good");
    expect(main().queryByRole("heading", { name: "Platform" })).toBeNull();
    expect(main().queryByText(/Couldn't check/)).toBeNull();
  });

  it("welcomes a new install with one thing to do", async () => {
    for (const url of ["/v1/projects", "/v1/environments", "/v1/applications", "/v1/components", "/v1/deployments"]) docs[url] = [];
    render(<App />);
    await title("Welcome to Serendip");
    expect(main().getAllByRole("link", { name: "New project" })).toHaveLength(1);
  });

  it("shows more than five behind one step", async () => {
    docs["/v1/deployments"] = Array.from({ length: 7 }, (_, n) => res(`d${n}`, `app${n}`, ["Environment", "dev"], { component: `gone${n}` }, ready("False", "DeployFailed")));
    render(<App />);
    await title("7 things need you");
    expect(within(main().getAllByRole("list")[0]!).getAllByRole("link")).toHaveLength(5);
    expect(main().getByText("Show 2 more")).toBeTruthy();
  });

  it("counts many open incidents as one thing, so they don't bury the rest", async () => {
    failing();
    docs["/v1/incidents?limit=100"] = Array.from({ length: 9 }, (_, n) => res(`i${n}`, `i${n}`, undefined, { title: `trouble ${n}`, severity: n === 4 ? "high" : "low", status: "new" }, { number: n + 1, openedAt: `2026-12-2${n % 7}T09:00:00Z` }));
    render(<App />);
    await title("2 things need you");
    const row = main().getByRole("link", { name: /^9 open incidents/ });
    expect(row.getAttribute("href")).toBe("/incidents");
    expect(row.textContent).toContain("Newest: trouble 6");
  });

  it("says a firing alert, once: not again when its incident is listed", async () => {
    const alert = (id: string, summary: string, incidentId?: string) => res(id, id, undefined, { ruleId: "r", componentId: "c1", severity: "warning", summary }, { state: "firing", startedAt: at, incidentId });
    docs["/v1/alerts?state=firing&limit=100"] = [alert("al1", "Latency is high"), alert("al2", "In an incident", "i1"), alert("al3", "In one that can't be read", "gone")];
    docs["/v1/incidents?limit=100"] = [res("i1", "i", undefined, { title: "web answers slowly", severity: "medium", status: "active" }, { number: 7, openedAt: at })];
    render(<App />);
    await title("3 things need you");
    expect(main().getByRole("link", { name: /Latency is high/ }).getAttribute("href")).toBe("/alerts/al1");
    expect(main().getByRole("link", { name: /can't be read/ })).toBeTruthy();
    expect(main().queryByRole("link", { name: /In an incident/ })).toBeNull();
  });

  it("says a certificate in trouble, in the list instead of the banner", async () => {
    docs["/v1/platform/certificates"] = { certificates: [{ name: "console", conditions: [{ type: "Expiring", status: "True" }] }] };
    render(<App />);
    await title("One thing needs you");
    expect(main().getByRole("link", { name: /certificate is about to end/ }).getAttribute("href")).toBe("/settings/domain");
    expect(screen.getAllByText(/is near its end/)).toHaveLength(1);
  });

  it("gives the platform in a few facts, and says plainly what one machine means", async () => {
    render(<App />);
    await title("All good");
    expect(main().getByRole("link", { name: "1, healthy" }).getAttribute("href")).toBe("/nodes");
    expect(await main().findByRole("link", { name: "At least 12.40 EUR" })).toBeTruthy();
    expect(main().getByText("Single node. Nothing protects this install from a node failure.")).toBeTruthy();
    expect(main().getByText("Platform services: 1 of 2 ready")).toBeTruthy();
  });
});

describe("the Project cards", () => {
  it("show each environment in promotion order, in words as well as colour", async () => {
    failing();
    render(<App />);
    await title("One thing needs you");
    const card = main().getByRole("link", { name: /^shop/ });
    expect(card.getAttribute("href")).toBe("/projects/p1");
    await waitFor(() => expect(card.textContent).toBe("shop development: nothing deployedproduction: failing"));
  });

  it("offer what a person sees of a Project they can't read", async () => {
    docs["/v1/projects"] = [];
    render(<App />);
    const card = await screen.findByRole("link", { name: /Shared with you/ });
    expect(card.getAttribute("href")).toBe("/projects/p1");
    expect(screen.queryByText("No projects yet")).toBeNull();
  });
});
