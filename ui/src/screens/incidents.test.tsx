import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { Incident } from "../api/types";
import { closesWithoutResolving, countByStatus, fieldChangeText, incidentsOf, matchesStatus, needsPostmortem, nextSteps, resolveRequest, timelineText } from "../lib/incidents";
import { overviewOf } from "../test-overview";

// Spec 028 T010: the Incidents page, an Incident's page (take, resolve,
// close, reopen, edit, Alerts, the postmortem, comments, the timeline),
// the links from Alerts and Components, and the rule form's incident
// settings. The server decides every rule; these tests check the console
// sends what it says and shows what the server answers.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const problem = (status: number, title: string, errors: Array<{ field: string; detail: string }>) =>
  new Response(JSON.stringify({ title, status, errors }), { status, headers: { "Content-Type": "application/problem+json" } });

type Perms = Array<{ actions: string[]; notActions?: string[] }>;
const owner: Perms = [{ actions: ["*"] }];
/** Incident Responder (core/policy): Reader plus working Incidents, no deletes. */
const responder: Perms = [{ actions: ["*/read", "serendip/incidents/write", "serendip/incidents/comments/write"], notActions: ["serendip/components/logs/read", "serendip/components/traces/read"] }];
/** Reader: reads, no comments. */
const reader: Perms = [{ actions: ["*/read"] }];

interface Call {
  method: string;
  url: string;
  body: unknown;
}
let calls: Call[];

function mockFetch(routes: Record<string, unknown>, perms: Perms = owner) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "", permissions: perms });
      const keyed = routes[`${method} ${url}`];
      if (keyed instanceof Response) return keyed.clone();
      if (keyed !== undefined) return json(200, keyed);
      if (method === "GET" && url in routes) {
        const v = routes[url];
        return v instanceof Response ? v.clone() : json(200, v);
      }
      return method === "GET" ? json(200, []) : json(200, {});
    }),
  );
}

async function enabled(name: string, within_: HTMLElement = document.body): Promise<HTMLElement> {
  let b: HTMLElement | undefined;
  await waitFor(() => {
    b = within(within_).getAllByRole("button", { name }).find((x) => !(x as HTMLButtonElement).disabled);
    expect(b).toBeTruthy();
  });
  return b!;
}
/** Something under the page's More, once the caller's roles are known. */
async function fromMore(name: string) {
  fireEvent.click(await screen.findByRole("button", { name: "More" }));
  const item = await screen.findByRole("menuitem", { name });
  await waitFor(() => expect(item.getAttribute("aria-disabled")).toBeNull());
  fireEvent.click(item);
}
const sent = (method: string, url: string) => calls.find((c) => c.method === method && c.url === url);

const goTo = (path: string) => window.history.replaceState(null, "", path);

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-11-29T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 3, ...(ownerRefs ? { ownerRefs } : {}) });
const ready = [{ type: "Ready", status: "True", reason: "Deployed", lastTransitionTime: at }];
const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const env = { metadata: meta("e1", "development", "Environment", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} };
const app = { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: { conditions: ready } };
const web = { metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]), spec: { image: "nginx:1.27" }, status: { conditions: ready } };

const incAlert = { alertId: "a1", ruleId: "r1", componentId: "c1", applicationId: "app1", environmentId: "e1", severity: "critical", summary: "web is out of memory", state: "firing", startedAt: at, joinedAt: at };

function incident(over: { spec?: Partial<Incident["spec"]>; status?: Partial<Incident["status"]> } = {}): Incident {
  return {
    metadata: { ...meta("i1", "INC-7", "Incident", [{ kind: "Project", id: "p1" }]) },
    spec: { title: "web is out of memory", severity: "high", status: "new", ...over.spec },
    status: {
      number: 7,
      openedAt: at,
      openedBy: "AlertRule/r1",
      alerts: [incAlert as never],
      affected: [
        { kind: "Component", id: "c1" },
        { kind: "Application", id: "app1" },
        { kind: "Environment", id: "e1" },
      ],
      ...over.status,
    },
  };
}
const resolvedAlert = { ...incAlert, state: "resolved", resolvedAt: at };

const base: Record<string, unknown> = {
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/readiness": { observability: { ready: true, reason: "Ready", since: at } },
  "/v1/applications/app1": app,
  "/v1/applications": [app],
  "/v1/components/c1": web,
  "/v1/environments/e1": env,
  "/v1/alertrules/r1": { metadata: meta("r1", "web-memory", "AlertRule"), spec: { condition: { type: "restarts", restarts: { above: 3, windowMinutes: 5 } }, severity: "critical", summary: "web restarts" }, status: { active: true } },
  "/v1/components": [web],
  "/v1/environments": [env],
  "/v1/projects/p1": project,
  "/v1/projects": [project],
};

const timeline = {
  incidentId: "i1",
  from: "2026-11-28T10:00:00Z",
  to: at,
  related: [{ kind: "Component", id: "c2" }],
  entries: [
    { at: "2026-11-29T09:50:00Z", type: "change", actor: "person:sam", interface: "cli", resource: { kind: "Deployment", id: "d1" }, name: "web", relation: "affected", change: "updated", fields: [{ field: "spec.release" }] },
    { at: "2026-11-29T09:55:00Z", type: "change", resource: { kind: "Secret" }, change: "valueWritten", hidden: true, detail: "a resource you can't read" },
    { at, type: "opened", actor: "AlertRule/r1" },
    { at, type: "alertJoined", alertId: "a1", summary: "web is out of memory", severity: "critical" },
    { at, type: "changed", actor: "person:pat", fields: [{ field: "status", from: "new", to: "active" }, { field: "owner", to: "person:pat" }] },
  ],
};

const detail = (i: Incident, extra: Record<string, unknown> = {}) => ({
  ...base,
  "/v1/incidents/i1": i,
  "/v1/incidents/i1/timeline": timeline,
  "/v1/incidents/i1/comments": [],
  ...extra,
});

describe("the incidents page", () => {
  const list = [
    incident(),
    { ...incident({ spec: { status: "active", owner: "person:pat", severity: "medium", title: "api is slow" } }), metadata: meta("i2", "INC-6", "Incident", [{ kind: "Project", id: "p1" }]), status: { ...incident().status, number: 6 } },
    { ...incident({ spec: { status: "closed", classification: "falsePositive", title: "disk noise" } }), metadata: meta("i3", "INC-5", "Incident"), status: { ...incident().status, number: 5, alerts: [] } },
  ];

  it("shows open incidents by default, with counts by status", async () => {
    goTo("/incidents");
    mockFetch({ ...base, "/v1/incidents?limit=500": list });
    render(<App />);
    expect(await screen.findByRole("button", { name: "web is out of memory" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "api is slow" })).toBeTruthy();
    expect(screen.getByText("INC-7, high severity, shop")).toBeTruthy();
    expect(screen.queryByText(/disk noise/)).toBeNull();
    const status = screen.getByLabelText("Status") as HTMLSelectElement;
    expect([...status.options].map((o) => o.text)).toEqual(["Open (2)", "New (1)", "Active (1)", "Resolved (0)", "Closed (1)", "Any (3)"]);
    expect(screen.getByRole("link", { name: "Incidents" }).getAttribute("aria-current")).toBe("page");
  });

  it("asks the server for severity and the caller's own", async () => {
    goTo("/incidents?severity=high&owner=me");
    mockFetch({ ...base, "/v1/incidents?severity=high&owner=person%3Apat&limit=500": [list[0]] });
    render(<App />);
    expect(await screen.findByRole("button", { name: "web is out of memory" })).toBeTruthy();
  });

  it("opens one beside the list, to take it or to go to its page", async () => {
    goTo("/incidents");
    mockFetch({ ...detail(incident()), "/v1/incidents?limit=500": list });
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "web is out of memory" }));
    const panel = await screen.findByRole("complementary", { name: "Incident" });
    expect(within(panel).getByText("Nobody yet")).toBeTruthy();
    expect(within(panel).getByRole("link", { name: "Open incident" }).getAttribute("href")).toBe("/incidents/i1");
    expect(within(within(panel).getByRole("list", { name: "Its alerts" })).getByRole("link").getAttribute("href")).toBe("/alerts/a1");
    fireEvent.click(await enabled("Take it", panel));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/status")?.body).toEqual({ take: true }));
  });

  it("lists a Project's own, and opens one there without asking which Project", async () => {
    goTo("/projects/p1/incidents");
    mockFetch({ ...detail(incident()), "/v1/projects/p1/overview": overviewOf(project, [env], [app], [], []), "/v1/incidents?ownerId=p1&limit=500": [list[0]], "POST /v1/incidents": incident() });
    render(<App />);
    expect(await screen.findByRole("button", { name: "web is out of memory" })).toBeTruthy();
    fireEvent.click(await enabled("New incident"));
    const form = screen.getByRole("form", { name: "New incident" });
    expect(within(form).queryByLabelText("Project")).toBeNull();
    fireEvent.change(within(form).getByLabelText("Title"), { target: { value: "checkout fails" } });
    fireEvent.click(within(form).getByRole("button", { name: "Open incident" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents")?.body).toMatchObject({ metadata: { ownerRefs: [{ kind: "Project", id: "p1" }] } }));
  });

  it("lists the ones that affect an application, on its own page", async () => {
    goTo("/projects/p1/applications/app1/incidents");
    const other = { ...incident({ spec: { title: "not this one" } }), metadata: meta("i9", "INC-9", "Incident"), status: { ...incident().status, number: 9, alerts: [], affected: [{ kind: "Application", id: "app9" }] } };
    mockFetch({ ...base, "/v1/projects/p1/overview": overviewOf(project, [env], [app], [], []), "/v1/incidents?ownerId=p1&limit=500": [incident(), other] });
    render(<App />);
    expect(await screen.findByRole("button", { name: "web is out of memory" })).toBeTruthy();
    expect(screen.queryByText("not this one")).toBeNull();
    expect((screen.getByLabelText("Status") as HTMLSelectElement).options[0]!.text).toBe("Open (1)");
  });

  it("opens one by hand in a Project", async () => {
    goTo("/incidents");
    mockFetch({ ...detail(incident()), "/v1/incidents?limit=500": [], "POST /v1/incidents": incident() });
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "New incident" }));
    const form = screen.getByRole("form", { name: "New incident" });
    fireEvent.click(within(form).getByRole("button", { name: "Open incident" }));
    expect(within(form).getByText("Enter a title.")).toBeTruthy();
    await within(form).findByRole("option", { name: "shop" });
    fireEvent.change(within(form).getByLabelText("Title"), { target: { value: "checkout fails" } });
    fireEvent.change(within(form).getByLabelText("Severity"), { target: { value: "high" } });
    fireEvent.click(within(form).getByRole("button", { name: "Open incident" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents")).toBeTruthy());
    expect(sent("POST", "/v1/incidents")!.body).toEqual({ metadata: { ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: { title: "checkout fails", severity: "high" } });
    await waitFor(() => expect(window.location.pathname).toBe("/incidents/i1"));
  });
});

const approval = {
  metadata: meta("ap1", "delete-inc-7", "Approval"),
  spec: { action: { verb: "delete", target: { kind: "Incident", id: "i1" } }, reason: "" },
  status: {
    phase: "Executed",
    requestedBy: { actor: "person:pat", principal: { type: "person", id: "pat" } },
    requestedAt: at,
    expiresAt: at,
    targetName: "INC-7",
    blastRadius: [{ kind: "Incident", id: "i1", name: "INC-7" }],
    conditions: [],
  },
};

describe("an incident's page", () => {
  it("takes it", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident()));
    render(<App />);
    fireEvent.click(await enabled("Take it"));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/status")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/status")!.body).toEqual({ take: true });
  });

  it("refuses resolving while firing without a reason, then sends it with one", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident({ spec: { status: "active", owner: "person:pat" } })));
    render(<App />);
    fireEvent.click(await enabled("Resolve"));
    const form = screen.getByRole("form", { name: "Resolve INC-7" });
    expect(within(form).getByText(/An alert is still firing/)).toBeTruthy();
    fireEvent.change(within(form).getByLabelText("What stopped the impact"), { target: { value: "raised the memory limit" } });
    fireEvent.click(within(form).getByRole("button", { name: "Resolve" }));
    expect(within(form).getByText(/Say why it's resolved anyway/)).toBeTruthy();
    expect(sent("POST", "/v1/incidents/i1/status")).toBeUndefined();
    fireEvent.change(within(form).getByLabelText("Why resolve while it fires"), { target: { value: "the alert lags by 5 minutes" } });
    fireEvent.click(within(form).getByRole("button", { name: "Resolve" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/status")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/status")!.body).toEqual({ status: "resolved", resolution: { summary: "raised the memory limit", overrideReason: "the alert lags by 5 minutes" } });
  });

  it("shows the server's refusal with its fields", async () => {
    goTo("/incidents/i1");
    mockFetch({
      ...detail(incident({ spec: { status: "active" }, status: { alerts: [resolvedAlert as never] } })),
      "POST /v1/incidents/i1/status": problem(422, "invalid transition", [{ field: "resolution.overrideReason", detail: "an Alert is firing" }]),
    });
    render(<App />);
    fireEvent.click(await enabled("Resolve"));
    const form = screen.getByRole("form", { name: "Resolve INC-7" });
    expect(within(form).queryByLabelText("Why resolve while it fires")).toBeNull();
    fireEvent.change(within(form).getByLabelText("What stopped the impact"), { target: { value: "fixed" } });
    fireEvent.click(within(form).getByRole("button", { name: "Resolve" }));
    expect(await within(form).findByText("an Alert is firing", { exact: false })).toBeTruthy();
    expect(within(form).getByText("resolution.overrideReason")).toBeTruthy();
  });

  it("closes a resolved one with a classification, and holds a high true positive for its postmortem", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident({ spec: { status: "resolved", resolution: { summary: "fixed" } }, status: { alerts: [resolvedAlert as never] } })));
    render(<App />);
    fireEvent.click(await enabled("Close"));
    const form = screen.getByRole("form", { name: "Close INC-7" });
    expect(within(form).getByText(/closes only with a postmortem/)).toBeTruthy();
    fireEvent.click(within(form).getByRole("button", { name: "Close" }));
    expect(sent("POST", "/v1/incidents/i1/status")).toBeUndefined();
    fireEvent.change(within(form).getByLabelText("Classification"), { target: { value: "benignPositive" } });
    fireEvent.click(within(form).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/status")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/status")!.body).toEqual({ status: "closed", classification: "benignPositive" });
  });

  it("offers only a false or benign positive when closing an unresolved one", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident({ spec: { status: "active" } })));
    render(<App />);
    await fromMore("Close without resolving");
    const form = screen.getByRole("form", { name: "Close INC-7" });
    const opts = [...(within(form).getByLabelText("Classification") as HTMLSelectElement).options].map((o) => o.value);
    expect(opts).toEqual(["benignPositive", "falsePositive"]);
  });

  it("writes the postmortem once resolved, keeping the status untouched, and reopens a closed one", async () => {
    goTo("/incidents/i1");
    const closed = incident({ spec: { status: "closed", classification: "truePositive", resolution: { summary: "fixed" } }, status: { alerts: [resolvedAlert as never] } });
    mockFetch(detail(closed));
    render(<App />);
    fireEvent.click(await enabled("Write postmortem"));
    const form = screen.getByRole("form", { name: "Postmortem" });
    fireEvent.change(within(form).getByLabelText("Summary"), { target: { value: "web ran out of memory" } });
    fireEvent.change(within(form).getByLabelText("Root cause"), { target: { value: "a cache without a bound" } });
    fireEvent.click(within(form).getByRole("button", { name: "Add action" }));
    fireEvent.change(within(form).getByLabelText("Action 1"), { target: { value: "bound the cache" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save postmortem" }));
    await waitFor(() => expect(sent("PUT", "/v1/incidents/i1")).toBeTruthy());
    const body = sent("PUT", "/v1/incidents/i1")!.body as { metadata: { resourceVersion: number }; spec: Incident["spec"] };
    expect(body.metadata.resourceVersion).toBe(3);
    expect(body.spec.status).toBe("closed");
    expect(body.spec.classification).toBe("truePositive");
    expect(body.spec.postmortem).toEqual({ summary: "web ran out of memory", rootCause: "a cache without a bound", actions: [{ text: "bound the cache" }] });
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect(screen.queryByRole("menuitem", { name: "Edit" })).toBeNull();
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
    fireEvent.click(await enabled("Reopen"));
    fireEvent.click(within(screen.getByRole("form", { name: "Reopen INC-7" })).getByRole("button", { name: "Reopen" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/status")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/status")!.body).toEqual({ status: "active" });
  });

  it("edits title and severity through PUT, never the status", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident({ spec: { status: "active", owner: "person:pat" } })));
    render(<App />);
    await fromMore("Edit");
    const form = screen.getByRole("form", { name: "Edit INC-7" });
    fireEvent.change(within(form).getByLabelText("Severity"), { target: { value: "medium" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent("PUT", "/v1/incidents/i1")).toBeTruthy());
    expect((sent("PUT", "/v1/incidents/i1")!.body as { spec: unknown }).spec).toEqual({ title: "web is out of memory", severity: "medium", status: "active", owner: "person:pat" });
  });

  it("adds a firing Alert and removes one", async () => {
    goTo("/incidents/i1");
    const other = { metadata: meta("a2", "api-latency", "Alert", [{ kind: "AlertRule", id: "r2" }]), spec: { ruleId: "r2", componentId: "c1", severity: "warning", summary: "api is slow", fingerprint: "x" }, status: { state: "firing", startedAt: at, value: 1, threshold: 1 } };
    mockFetch(detail(incident({ spec: { status: "active" } }), { "/v1/alerts?state=firing": [other] }));
    render(<App />);
    fireEvent.click(await enabled("Add alerts"));
    const form = screen.getByRole("form", { name: "Add alerts" });
    fireEvent.click(await within(form).findByLabelText(/api is slow/));
    fireEvent.click(within(form).getByRole("button", { name: "Add" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/alerts")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/alerts")!.body).toEqual({ add: ["a2"] });
    calls.length = 0;
    fireEvent.click(await enabled("Remove web is out of memory"));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/alerts")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/alerts")!.body).toEqual({ remove: ["a1"] });
  });

  it("shows affected and related resources, and the timeline, hiding what the reader can't read", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident({ spec: { status: "active" } })));
    render(<App />);
    const affected = (await screen.findByText("What it affects (3)")).closest("details")!;
    expect(await within(affected).findByRole("link", { name: "Component web" })).toBeTruthy();
    expect(within(affected).getByRole("link", { name: "Application storefront" }).getAttribute("href")).toBe("/applications/app1");
    expect(await within(affected).findByText("Component c2")).toBeTruthy();
    const tl = (await screen.findByRole("heading", { name: "Timeline" })).closest("section")!;
    expect(await within(tl).findByText("Deployment web changed (spec.release)")).toBeTruthy();
    expect(within(tl).getByText("Secret value written: a resource you can't read")).toBeTruthy();
    expect(within(tl).getByText(/Status: New → Active/)).toBeTruthy();
    expect(within(tl).getByText(/Owner: nothing → pat/)).toBeTruthy();
    expect(within(tl).getByText("sam (cli)")).toBeTruthy();
  });

  it("comments as plain text, edits only the caller's own", async () => {
    goTo("/incidents/i1");
    const comments = [
      { metadata: meta("k1", "comment", "IncidentComment", [{ kind: "Incident", id: "i1" }]), spec: { text: "<b>not bold</b>\nline two" }, status: { author: "person:pat" } },
      { metadata: meta("k2", "comment", "IncidentComment", [{ kind: "Incident", id: "i1" }]), spec: { text: "looking at it" }, status: { author: "agent:ops/bot" } },
    ];
    mockFetch(detail(incident({ spec: { status: "active" } }), { "/v1/incidents/i1/comments": comments }));
    render(<App />);
    const section = (await screen.findByRole("heading", { name: "Comments" })).closest("section")!;
    const text = await within(section).findByText(/<b>not bold<\/b>/);
    expect(text.querySelector("b")).toBeNull();
    expect(within(section).getAllByRole("button", { name: "Edit" })).toHaveLength(1);
    fireEvent.change(within(section).getByLabelText("Add a comment"), { target: { value: "raised the limit" } });
    fireEvent.click(await enabled("Comment", section));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/comments")).toBeTruthy());
    expect(sent("POST", "/v1/incidents/i1/comments")!.body).toEqual({ text: "raised the limit" });
  });

  it("lets an Incident Responder work it but not delete", async () => {
    goTo("/incidents/i1");
    const comments = [{ metadata: meta("k1", "comment", "IncidentComment", [{ kind: "Incident", id: "i1" }]), spec: { text: "hi" }, status: { author: "person:pat" } }];
    mockFetch(detail(incident({ spec: { status: "active" } }), { "/v1/incidents/i1/comments": comments }), responder);
    render(<App />);
    await enabled("Resolve");
    expect(await screen.findByLabelText("Add a comment")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect(await screen.findByText("Your roles here don't allow deleting incidents.")).toBeTruthy();
    expect(screen.getByText("Your roles here don't allow deleting comments.")).toBeTruthy();
  });

  it("lets a Reader read but not comment or work it", async () => {
    goTo("/incidents/i1");
    mockFetch(detail(incident({ spec: { status: "active" } })), reader);
    render(<App />);
    expect(await screen.findByText("Your roles here don't allow commenting.")).toBeTruthy();
    expect(screen.getAllByText("Your roles here don't allow working this incident.").length).toBeGreaterThan(0);
  });

  it("deletes through an Approval, with its comments", async () => {
    goTo("/incidents/i1");
    mockFetch({ ...detail(incident({ spec: { status: "closed", classification: "falsePositive" } })), "DELETE /v1/incidents/i1?cascade=true": new Response(null, { status: 204, headers: { "Serendip-Approval-Id": "ap1" } }), "/v1/approvals/ap1": approval });
    render(<App />);
    await fromMore("Delete incident");
    const confirm = screen.getByRole("dialog", { name: /^Delete [\w ]+ INC-7\?$/ });
    expect(within(confirm).getByText(/Its alerts stay/)).toBeTruthy();
    fireEvent.click(await enabled("Delete incident", confirm));
    await waitFor(() => expect(sent("DELETE", "/v1/incidents/i1?cascade=true")).toBeTruthy());
    await waitFor(() => expect(window.location.pathname).toBe("/approvals/ap1"));
  });
});

describe("links to incidents", () => {
  const alert = (incidentId?: string) => ({
    metadata: meta("a1", "web-memory", "Alert", [{ kind: "AlertRule", id: "r1" }]),
    spec: { ruleId: "r1", componentId: "c1", environmentId: "e1", severity: "critical", summary: "web is out of memory", fingerprint: "x" },
    status: { state: "firing", startedAt: at, value: 95, threshold: 90, ...(incidentId ? { incidentId } : {}) },
  });

  it("an Alert links to its incident", async () => {
    goTo("/alerts/a1");
    mockFetch({ ...base, "/v1/alerts/a1": alert("i1"), "/v1/incidents/i1": incident() });
    render(<App />);
    expect((await screen.findByRole("link", { name: "INC-7: web is out of memory" })).getAttribute("href")).toBe("/incidents/i1");
  });

  it("an Alert in no incident opens one in its Project", async () => {
    goTo("/alerts/a1");
    mockFetch({ ...detail(incident()), "/v1/alerts/a1": alert(), "POST /v1/incidents": incident() });
    render(<App />);
    fireEvent.click(await enabled("Open an incident"));
    const form = screen.getByRole("form", { name: "New incident" });
    expect((within(form).getByLabelText("Severity") as HTMLSelectElement).value).toBe("high");
    fireEvent.click(within(form).getByRole("button", { name: "Open incident" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents")).toBeTruthy());
    expect(sent("POST", "/v1/incidents")!.body).toEqual({ metadata: { ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: { title: "web is out of memory", severity: "high" }, alertIds: ["a1"] });
  });

  it("a Component's overview lists the incidents affecting it", async () => {
    goTo("/applications/app1/components/c1");
    const other = { ...incident({ spec: { title: "not this one" } }), metadata: meta("i9", "INC-9", "Incident"), status: { ...incident().status, number: 9, alerts: [], affected: [{ kind: "Component", id: "c9" }] } };
    mockFetch({ ...base, "/v1/projects/p1/overview": overviewOf(project, [env], [app], [], []), "/v1/incidents?ownerId=p1&limit=500": [incident(), other] });
    render(<App />);
    const link = await screen.findByRole("link", { name: /web is out of memory.*INC-7/ });
    expect(link.getAttribute("href")).toBe("/incidents/i1");
    expect(screen.queryByText(/not this one/)).toBeNull();
  });
});

describe("the rule form's incident settings", () => {
  const rule = {
    metadata: meta("r1", "web-memory", "AlertRule", [{ kind: "Component", id: "c1" }]),
    spec: { environmentId: "e1", condition: { type: "restarts", restarts: { above: 3, windowMinutes: 5 } }, severity: "warning", summary: "web restarts", intervalMinutes: 1, incidents: { create: true, grouping: "rule", windowMinutes: 60 } },
    status: { active: true },
  };

  it("keeps them on edit, and checks the window", async () => {
    goTo("/projects/p1/applications/app1/components/c1/alerts");
    mockFetch({
      ...base,
      "/v1/packages": { packages: [{ provider: "openchoreo-observability-plane", capability: "observability", available: true }] },
      "/v1/environments?ownerId=p1": [env],
      "/v1/alertrules?ownerId=c1": [rule],
    });
    render(<App />);
    fireEvent.click(await enabled("Edit"));
    const form = screen.getByRole("form", { name: "Edit web-memory" });
    expect((within(form).getByLabelText("Open incidents") as HTMLSelectElement).value).toBe("yes");
    fireEvent.change(within(form).getByLabelText("Group within, minutes"), { target: { value: "2" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save rule" }));
    expect(await within(form).findByText(/5 to 10080/)).toBeTruthy();
    fireEvent.change(within(form).getByLabelText("Group within, minutes"), { target: { value: "120" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save rule" }));
    await waitFor(() => expect(sent("PUT", "/v1/alertrules/r1")).toBeTruthy());
    expect((sent("PUT", "/v1/alertrules/r1")!.body as { spec: { incidents: unknown } }).spec.incidents).toEqual({ create: true, grouping: "rule", windowMinutes: 120 });
  });
});

describe("incident words", () => {
  const i = (spec: Partial<Incident["spec"]>, alerts: unknown[] = [incAlert]) => incident({ spec, status: { alerts: alerts as never } });

  it("offers the next steps the server allows", () => {
    expect(nextSteps(i({ status: "new" }), "person:pat")).toEqual(["take", "resolve", "close"]);
    expect(nextSteps(i({ status: "active", owner: "person:pat" }), "person:pat")).toEqual(["resolve", "close"]);
    expect(nextSteps(i({ status: "resolved" }), "person:pat")).toEqual(["close"]);
    expect(nextSteps(i({ status: "closed" }), "person:pat")).toEqual(["reopen"]);
  });

  it("knows when a postmortem is needed and when closing skips resolving", () => {
    expect(needsPostmortem(i({ severity: "high" }), "truePositive")).toBe(true);
    expect(needsPostmortem(i({ severity: "high", postmortem: { summary: "s", rootCause: "r" } }), "truePositive")).toBe(false);
    expect(needsPostmortem(i({ severity: "medium" }), "truePositive")).toBe(false);
    expect(needsPostmortem(i({ severity: "high" }), "undetermined")).toBe(false);
    expect(closesWithoutResolving("falsePositive")).toBe(true);
    expect(closesWithoutResolving("truePositive")).toBe(false);
  });

  it("sends an override reason only while firing", () => {
    expect(resolveRequest(" done ", "lag", false)).toEqual({ status: "resolved", resolution: { summary: "done" } });
    expect(resolveRequest("done", " lag ", true)).toEqual({ status: "resolved", resolution: { summary: "done", overrideReason: "lag" } });
  });

  it("counts, filters and finds a Component's incidents", () => {
    const list = [i({ status: "new" }), i({ status: "active" }), i({ status: "closed" }, [])];
    expect(countByStatus(list)).toEqual({ new: 1, active: 1, resolved: 0, closed: 1 });
    expect(list.filter((x) => matchesStatus(x, "open"))).toHaveLength(2);
    expect(list.filter((x) => matchesStatus(x, ""))).toHaveLength(3);
    expect(incidentsOf(list, "Component", "c1")).toHaveLength(3);
    expect(incidentsOf(list, "Component", "c9")).toHaveLength(0);
  });

  it("says timeline lines in words", () => {
    expect(fieldChangeText({ field: "severity", from: "high", to: "medium" })).toBe("Severity: High → Medium");
    expect(fieldChangeText({ field: "postmortem" })).toBe("Postmortem changed");
    expect(timelineText({ at, type: "change", resource: { kind: "Application", id: "app1" }, change: "deleted" }, new Map([["app1", "storefront"]]))).toBe("Application storefront deleted");
    expect(timelineText({ at, type: "change", resource: { kind: "Component" }, change: "updated", hidden: true, detail: "a resource you can't read" })).toBe("Component changed: a resource you can't read");
    expect(timelineText({ at, type: "alertResolved", summary: "web is out of memory" })).toBe("Alert resolved: web is out of memory");
  });
});
