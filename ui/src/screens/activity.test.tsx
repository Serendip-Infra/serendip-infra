import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { ActivityEntry, ActivityList } from "../api/types";
import { withNewest } from "../hooks/useActivity";
import { actorDetail, actorName, changedText, changeRows, changeText, decisionWords, fieldText, interfaceText, knownFrom, rangeBounds, titleOf, valueText } from "../lib/activity";

// Spec 035 T023, J4 "Who changed this?": a deleted resource, a person who can
// read only one environment, a refused action, an agent's change for a person,
// a very long history. What may be read is the server's to decide; these check
// that the console asks for it, goes on through short pages, and says it right.

const id = (n: number) => `01a2b7e7-0000-7000-8000-${String(n).padStart(12, "0")}`;
const entry = (n: number, e: Partial<ActivityEntry> = {}): ActivityEntry => ({
  id: id(n),
  at: "2026-12-27T10:00:00Z",
  actor: "person:alex",
  actorType: "person",
  interface: "console",
  verb: "update",
  result: "done",
  resource: { kind: "Component", id: id(900), name: "web" },
  decision: `allow: Owner (${id(1)}) at /`,
  requestId: `req-${n}`,
  changes: [{ field: "spec.image", from: "web:1", to: "web:2" }],
  ...e,
});
const agents = entry(2, { actor: `agent:claude-code/${id(7)}`, actorType: "agent", sponsor: "person:sam", interface: "mcp (declared)" });
const refused = entry(3, { actor: "person:robin", result: "refused", decision: `deny: missing serendip/components/write at Component/${id(900)}`, changes: [] });
const deleted = entry(4, {
  verb: "delete",
  resource: { kind: "Secret", id: id(901), name: "db-password" },
  decision: `approved: ${id(50)} by policy (allow: Owner (${id(1)}) at /)`,
  changes: [
    { field: "name", from: "db-password" },
    { field: "spec.newField", hidden: true },
  ],
});
const none = knownFrom([]);

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
let calls: string[];
function serve(activity: (url: URL) => ActivityList | ActivityEntry | Response, routes: Record<string, unknown> = {}) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      const url = new URL(path, "http://serendip");
      if (url.pathname.startsWith("/v1/activity")) {
        calls.push(path);
        const a = activity(url);
        return a instanceof Response ? a : json(200, a);
      }
      if (url.pathname === "/v1/authorization/permissions") return json(200, { scope: "", permissions: [{ actions: ["*/read"] }] });
      // One resource, or a list of none.
      const single = /^\/v1\/\w+\/(\w+)$/.exec(url.pathname);
      return json(200, routes[path] ?? (single ? { metadata: { id: single[1], name: single[1], ownerRefs: [{ kind: "Project", id: "p1" }, { kind: "Application", id: "a1" }] }, spec: {}, status: {} } : []));
    }),
  );
}
const one = (list: ActivityEntry[]) => (url: URL) => list.find((e) => url.pathname.endsWith(e.id)) ?? { entries: list };
const goTo = (path: string) => window.history.replaceState(null, "", path);
const query = () => new URLSearchParams(window.location.search);
const last = () => new URL(calls.filter((c) => c.startsWith("/v1/activity?")).at(-1)!, "http://serendip").searchParams;

beforeEach(() => {
  goTo("/activity");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("the list", () => {
  it("says what was done, by whom, and an agent for whom", async () => {
    serve(one([entry(1), agents, refused, deleted]));
    render(<App />);
    const table = await screen.findByRole("table", { name: "Activity, newest first" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows.map((r) => within(r).getByRole("button").textContent)).toEqual(["Changed app web", "Changed app web", "Tried to change app web", "Deleted secret db-password"]);
    expect(rows[1]!.textContent).toContain("claude-code");
    expect(rows[1]!.textContent).toContain("AI agent, for sam");
    expect(rows[1]!.querySelector(".initials--agent")).toBeTruthy();
    expect(rows[0]!.querySelector(".initials--agent, .initials--serendip")).toBeNull();
    expect(rows[2]!.textContent).toContain("Refused");
  });

  it("asks for Serendip's own only with the switch, and says where its status updates are", async () => {
    serve(one([entry(1)]));
    render(<App />);
    await screen.findByRole("table", { name: "Activity, newest first" });
    expect(last().has("includeSerendip")).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: "Show Serendip's own" }));
    await waitFor(() => expect(last().get("includeSerendip")).toBe("true"));
    expect(screen.getByText(/status updates show only for one thing/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Hide Serendip's own" })).toBeTruthy();
  });

  it("sends each filter, together with the others", async () => {
    serve(one([entry(1)]));
    render(<App />);
    await screen.findByRole("table", { name: "Activity, newest first" });
    const pick = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
    pick("Who", "agent");
    pick("What", "Component");
    pick("Result", "refused");
    pick("Through", "mcp");
    pick("When", "week");
    await waitFor(() => expect(last().get("from")).toBeTruthy());
    const q = last();
    expect([q.get("actorType"), q.get("kind"), q.get("result"), q.get("interface")]).toEqual(["agent", "Component", "refused", "mcp"]);
    expect(Date.now() - Date.parse(q.get("from")!)).toBeGreaterThan(6.9 * 86_400_000);
  });

  it.each([
    ["/projects/p1/activity", "Project/p1"],
    ["/projects/p1/applications/a1/activity", "Application/a1"],
    ["/projects/p1/applications/a1/components/c1/activity", "Component/c1"],
    ["/projects/p1/secrets/s1/activity", "Secret/s1"],
    ["/nodes/n1/activity", "Node/n1"],
  ])("%s asks for its own scope", async (path, scope) => {
    goTo(path);
    serve(one([entry(1)]), { "/v1/projects/p1/overview": { id: "p1", name: "shop", environments: [], applications: [], components: [], deployments: [], attention: { firingAlerts: 0, openIncidents: 0, alerts: [], incidents: [] } } });
    render(<App />);
    await screen.findByRole("table", { name: "Activity, newest first" });
    expect(last().get("scope")).toBe(scope);
    expect(within(screen.getByRole("navigation", { name: "Menu" })).getByRole("link", { name: "Activity" }).getAttribute("aria-current")).toBe("page");
  });

  it("shows someone who may read nothing here an empty page, without a hint of more", async () => {
    serve(() => ({ entries: [] }));
    render(<App />);
    expect(await screen.findByText("No activity yet")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /older|further/ })).toBeNull();
  });
});

describe("a long history", () => {
  it("goes on by itself through short and empty pages, to the end", async () => {
    const pages: Record<string, ActivityList> = { "": { entries: [], next: "a" }, a: { entries: [entry(1)], next: "b" }, b: { entries: [], next: "c" }, c: { entries: [entry(2)] } };
    serve((url) => pages[url.searchParams.get("after") ?? ""]!);
    render(<App />);
    await waitFor(() => expect(screen.getAllByRole("button", { name: "Changed app web" })).toHaveLength(2));
    expect(screen.queryByRole("button", { name: /Show older/ })).toBeNull();
  });

  it("stops at a full page until older ones are asked for, and repeats none", async () => {
    const fifty = (from: number) => Array.from({ length: 50 }, (_, i) => entry(from + i));
    serve((url) => (url.searchParams.get("after") ? { entries: [entry(50), ...fifty(51)] } : { entries: fifty(1), next: "a" }));
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Show older" }));
    await waitFor(() => expect(screen.getAllByRole("button", { name: "Changed app web" })).toHaveLength(100));
    expect(calls.filter((c) => c.includes("after="))).toHaveLength(1);
  });

  it("asks before looking on for ever", async () => {
    let n = 0;
    serve(() => ({ entries: [], next: `n${n++}` }));
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Look further back" }, { timeout: 5_000 }));
    const before = n;
    await waitFor(() => expect(n).toBeGreaterThan(before));
    expect(screen.queryByText("No activity yet")).toBeNull();
  });

  it("starts again when Serendip restarted and its positions are gone", async () => {
    let restarted = false;
    serve((url) => {
      if (url.searchParams.get("after") === "old") {
        restarted = true;
        return new Response(JSON.stringify({ title: "Bad request", status: 400 }), { status: 400, headers: { "Content-Type": "application/problem+json" } });
      }
      return restarted ? { entries: [entry(1), entry(2)] } : { entries: [entry(1)], next: "old" };
    });
    render(<App />);
    await waitFor(() => expect(screen.getAllByRole("button", { name: "Changed app web" })).toHaveLength(2));
  });

  it("adds what's new on top, and starts again rather than skip any", () => {
    const held = { path: "p", entries: [entry(2), entry(1)], next: "x", goal: 50, looks: 0 };
    expect(withNewest(held, { entries: [entry(2), entry(1)] })).toBe(held);
    const more = withNewest(held, { entries: [entry(3), entry(2)], next: "y" });
    expect([more.entries.map((e) => e.id), more.next]).toEqual([[id(3), id(2), id(1)], "x"]);
    const gap = withNewest(held, { entries: [entry(9), entry(8)], next: "y" });
    expect([gap.entries.map((e) => e.id), gap.next]).toEqual([[id(9), id(8)], "y"]);
  });
});

describe("an entry", () => {
  it("opens beside the list with what changed, and its address can be sent", async () => {
    serve(one([entry(1), agents]));
    render(<App />);
    fireEvent.click((await screen.findAllByRole("button", { name: "Changed app web" }))[1]!);
    const panel = await screen.findByRole("complementary", { name: "Entry" });
    expect(query().get("item")).toBe(id(2));
    await waitFor(() => expect(panel.textContent).toContain("web:1 → web:2"));
    expect(panel.textContent).toContain("AI assistant (MCP)");
    expect(panel.textContent).toContain("Owner on the platform");
    expect(within(panel).getByRole("link", { name: "Open as a page" }).getAttribute("href")).toBe(`/activity/${id(2)}`);
    // Only what this entry is about: also where Serendip's status updates are.
    fireEvent.click(within(panel).getByRole("button", { name: "Only this" }));
    await waitFor(() => expect(last().get("scope")).toBe(`Component/${id(900)}`));
    fireEvent.click(await screen.findByRole("button", { name: "Show everything" }));
    expect(query().has("about")).toBe(false);
    expect(await screen.findAllByRole("button", { name: "Changed app web" })).toHaveLength(2);
  });

  it("says why it was refused", async () => {
    goTo(`/activity/${id(3)}`);
    serve(one([refused]));
    render(<App />);
    expect(await screen.findByRole("heading", { level: 1, name: "Tried to change app web" })).toBeTruthy();
    expect(screen.getByText("serendip/components/write")).toBeTruthy();
    expect(screen.queryByText("What changed")).toBeNull();
  });

  it("of a deleted thing says what it was, with no link to it and no hidden value", async () => {
    goTo(`/activity?item=${id(4)}`);
    serve(one([deleted]));
    render(<App />);
    const panel = await screen.findByRole("complementary", { name: "Entry" });
    await waitFor(() => expect(within(panel).getByText("What it was")).toBeTruthy());
    expect(within(panel).getByText("Not shown")).toBeTruthy();
    expect(within(panel).queryByRole("link", { name: "Open secret" })).toBeNull();
    expect(within(panel).getByRole("link", { name: "Own roles, recorded as an approval" }).getAttribute("href")).toBe(`/approvals/${id(50)}`);
  });

  it("of a value that was read shows no changes", async () => {
    const read = entry(5, { verb: "read", resource: { kind: "Secret", id: id(901), name: "db-password" }, changes: [] });
    goTo(`/activity/${id(5)}`);
    serve(one([read]));
    render(<App />);
    expect(await screen.findByRole("heading", { level: 1, name: "Read the value of secret db-password" })).toBeTruthy();
    expect(screen.getByText("The value itself is never recorded.")).toBeTruthy();
    expect(screen.queryByText(/No details|What changed/)).toBeNull();
  });

  it("that can't be read says so, like one that doesn't exist", async () => {
    goTo(`/activity/${id(6)}`);
    serve(() => new Response(JSON.stringify({ title: "Not found", status: 404 }), { status: 404, headers: { "Content-Type": "application/problem+json" } }));
    render(<App />);
    expect(await screen.findByRole("link", { name: "All activity" })).toBeTruthy();
  });
});

describe("an app's overview", () => {
  it("says who last changed it and where, and leads to the entry", async () => {
    goTo("/projects/p1/applications/a1/components/c1");
    const promoted = entry(8, { actor: "agent:claude-code/x", actorType: "agent", resource: { kind: "Deployment", id: "d1", name: "web" }, changes: [{ field: "spec.release", from: "a", to: "b" }] });
    serve(one([promoted]), {
      "/v1/projects/p1/overview": {
        id: "p1", name: "shop", environments: [{ id: "e1", name: "staging" }], applications: [{ id: "a1", name: "shop" }], components: [{ id: "c1", name: "web", application: "a1" }],
        deployments: [{ id: "d1", name: "web", component: "c1", environment: "e1", release: "b", ready: null }], attention: { firingAlerts: 0, openIncidents: 0, alerts: [], incidents: [] },
      },
    });
    render(<App />);
    const link = await screen.findByRole("link", { name: "Changed the version of app web" });
    expect(link.parentElement!.textContent).toMatch(/^Last change: Changed the version of app web in staging, by claude-code, /);
    expect(link.getAttribute("href")).toContain(`/activity?item=${id(8)}`);
    expect(last().get("scope")).toBe("Component/c1");
  });
});

describe("words", () => {
  const release = { kind: "Deployment", id: id(800), name: "web" };
  it.each<[Partial<ActivityEntry>, string]>([
    [{ verb: "create", resource: release }, "Deployed app web"],
    [{ resource: release, changes: [{ field: "spec.release", from: "a", to: "b" }] }, "Changed the version of app web"],
    [{ verb: "delete", resource: release }, "Removed app web from where it ran"],
    [{ verb: "create", resource: { kind: "RoleAssignment" }, result: "refused" }, "Tried to give access"],
    [{ resource: { kind: "Investigation", id: id(3), name: "investigation" } }, "Changed investigation"],
    [{ verb: "create", resource: { kind: "RoleAssignment", id: id(3), name: id(3) } }, "Gave access"],
    [{ resource: { kind: "Secret", id: id(3), name: "db" }, changes: [{ field: "status.valueVersion", to: 2 }] }, "Set the value of secret db"],
    [{ verb: "create", result: "needsApproval", resource: { kind: "Approval", id: id(3), name: "restore Volume/files" } }, "Asked to restore volume files"],
    [{ resource: { kind: "Approval", id: id(3), name: `delete Project/${id(77)}` }, changes: [{ field: "status.phase", from: "Pending", to: "Approved" }] }, "Approved the request to delete project"],
  ])("%j", (e, want) => expect(titleOf(entry(1, e), none)).toBe(want));

  it("name actors as people do", () => {
    expect([actorName("person:alex"), actorName("person:alex", "person:alex"), actorName("system:reconciler"), actorName("node:n1"), actorName("ci")]).toEqual(["alex", "You", "Serendip", "Serendip on n1", "ci"]);
    expect(actorDetail(entry(1, { actorType: "agent", sponsor: id(5) }))).toBe("AI agent");
    expect(interfaceText(entry(1, { interface: "cli (declared)" }))).toBe("Command line");
  });

  it("give names and numbers for IDs", () => {
    const k = knownFrom([], {
      id: "p1", environments: [{ id: id(10), name: "staging" }], applications: [], components: [],
      deployments: [{ id: id(800), name: "web", component: id(900), environment: id(10), release: "web-1a", version: 3, ready: null }],
      attention: { firingAlerts: 0, openIncidents: 0, alerts: [], incidents: [] },
    });
    expect(valueText("owners", `Environment/${id(10)}`, k)).toBe("environment staging");
    expect(changeText({ field: "spec.release", from: "web-0", to: "web-1a" }, "update", k)).toBe("web-0 → version 3");
    expect(changeText({ field: "spec.env.TOKEN", hidden: true }, "update", k)).toBe("Changed, not shown");
    expect([fieldText("spec.env.TOKEN"), fieldText("spec.ports[http].port"), fieldText("spec.source.homePage"), fieldText("spec.thresholds[1].percent")]).toEqual(["Variable TOKEN", "Port http: number", "Home page", "Threshold 1: percent"]);
  });

  it("say in a line what an update changed", () => {
    const c = (...fields: string[]) => changedText(entry(1, { changes: fields.map((field) => ({ field, hidden: true })) }), none);
    expect(c("spec.image", "status.conditions")).toBe("Image");
    expect(c("spec.image", "spec.env.A", "spec.env.B")).toBe("Image, Variable A and 1 more");
    expect(c("spec.secretFiles.files[db].name", "spec.secretFiles.files[db].key", "spec.secretFiles.files[db].secret")).toBe("Secret file db");
    expect([changedText(entry(1, { statusOnly: true }), none), changedText(entry(1, { verb: "create" }), none)]).toEqual(["Status only", ""]);
  });

  it("say a promotion order as an order", () => {
    const k = { ...none, names: new Map([["d", "development"], ["s", "staging"], ["p", "production"]]) };
    const at = (n: number, end: "from" | "to", c: { from?: string; to?: string }) => ({ field: `spec.pipeline.paths[${n}].${end}`, ...c });
    const of = (...changes: ActivityEntry["changes"] & object) => entry(1, { resource: { kind: "Project", id: "p1", name: "shop" }, changes });
    const row = of(at(1, "from", { to: "d" }), at(1, "to", { to: "s" }), at(2, "from", { to: "s" }), at(2, "to", { to: "p" }));
    expect([titleOf(row, k), changedText(row, k)]).toEqual(["Changed the promotion order of project shop", "development → staging → production"]);
    // One leads to two.
    expect(changedText(of(at(1, "from", { to: "d" }), at(1, "to", { to: "s" }), at(1, "to", { to: "p" })), k)).toBe("development → staging, development → production");
    const gone = of(at(1, "from", { from: "d" }), at(1, "to", { from: "s" }));
    expect([titleOf(gone, k), changeRows(gone.changes!, "update", k)]).toEqual(["Removed the promotion order of project shop", [["The order before", "development → staging"]]]);
    // Only what differs is known, so nothing is made up about the rest.
    const part = of(at(1, "to", { from: "p" }), at(1, "to", { to: "s" }), at(2, "to", { from: "x" }));
    expect(changedText(part, k)).toBe("");
    expect(changeRows(part.changes!, "update", k)).toEqual([["Step 1 leads to", "now staging, no longer production"], ["Step 2 leads to", "no longer another environment"]]);
    expect(changeRows([{ field: "spec.pipeline.paths[1].to", hidden: true }], "update", k)).toEqual([["Promotion order", "Changed, not shown"]]);
  });

  it("say what was set, removed or switched, and a name once", () => {
    const port = (part: string, to: unknown) => ({ field: `spec.ports[http].${part}`, to });
    expect(changeRows([port("name", "http"), port("port", 80), port("expose", true)], "update", none)).toEqual([["Port http: number", "Set to 80"], ["Port http: open to your network", "no → yes"]]);
    expect(changeRows([port("name", "http")], "update", none)).toEqual([["Port http: name", "Set to http"]]);
    expect(changeRows([{ field: "spec.source.branch", from: "main" }], "update", none)).toEqual([["Branch", "Removed, was main"]]);
  });

  it("explain the decision, or leave it to the details", () => {
    expect(decisionWords(entry(1, { decision: `approved: ${id(5)} by person:sam; requested by agent:x/y` }), none)).toEqual({ text: "Approved by sam", approval: id(5) });
    expect(decisionWords(refused, none)).toEqual({ text: "No role that allows it on an app", missing: "serendip/components/write" });
    expect(decisionWords(entry(1, { decision: "allow: serendip/x at Y/1" }), none)).toBeUndefined();
  });

  it("take chosen days as the reader's own, the last one included", () => {
    const b = rangeBounds("days", "2026-12-01", "2026-12-01", new Date());
    expect(Date.parse(b.to!) - Date.parse(b.from!)).toBe(86_400_000);
    expect(rangeBounds("days", "", "", new Date())).toEqual({});
  });
});
