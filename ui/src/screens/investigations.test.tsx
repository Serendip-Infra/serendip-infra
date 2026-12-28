import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { Investigation, Recommendation } from "../api/types";
import { applyState, latestDraft, offerClusterAccess, withDraft } from "../lib/investigations";

// Spec 029 T015: the Investigation panel on an Incident's page, the
// postmortem draft in the editor, and the AI settings page. The server
// decides every request; these tests check the console shows what it
// answered and sends what it says.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

type Perms = Array<{ actions: string[]; notActions?: string[] }>;
const owner: Perms = [{ actions: ["*"] }];
/** Incident Responder (core/policy): Reader plus working Incidents and investigations. */
const responder: Perms = [{ actions: ["*/read", "serendip/incidents/write", "serendip/incidents/investigations/write", "serendip/incidents/investigations/run", "serendip/incidents/investigations/access/action"] }];
const reader: Perms = [{ actions: ["*/read"] }];
/** Contributor: everything but access management and the AI settings' writes. */
const contributor: Perms = [{ actions: ["*"], notActions: ["serendip/ai/connection/write", "serendip/ai/settings/write"] }];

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
      if (keyed !== undefined) return keyed instanceof Response ? keyed.clone() : json(200, keyed);
      if (method === "GET" && url in routes) return json(200, routes[url]);
      return method === "GET" ? json(200, []) : json(200, {});
    }),
  );
}
const sent = (method: string, url: string) => calls.find((c) => c.method === method && c.url === url);
async function enabled(name: string | RegExp, scope: HTMLElement = document.body): Promise<HTMLElement> {
  let b: HTMLElement | undefined;
  await waitFor(() => {
    b = within(scope).getAllByRole("button", { name }).find((x) => !(x as HTMLButtonElement).disabled);
    expect(b).toBeTruthy();
  });
  return b!;
}
const goTo = (path: string) => window.history.replaceState(null, "", path);

beforeEach(() => {
  goTo("/");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-03T10:00:00Z";
const meta = (id: string, name: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 3, ...(ownerRefs ? { ownerRefs } : {}) });
const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const app = { metadata: meta("app1", "storefront", "Application", [{ kind: "Project", id: "p1" }]), spec: {}, status: {} };
const web = { metadata: meta("c1", "web", "Component", [{ kind: "Application", id: "app1" }]), spec: { image: "nginx:1.27" }, status: {} };

function incident(status: "active" | "resolved" = "active") {
  return {
    metadata: meta("i1", "INC-7", "Incident", [{ kind: "Project", id: "p1" }]),
    spec: { title: "web is out of memory", severity: "high", status, owner: "person:pat" },
    status: { number: 7, openedAt: at, ...(status === "resolved" ? { resolvedAt: at } : {}) },
  };
}

const promote: Recommendation = {
  id: "rec1",
  title: "Promote the previous release back",
  rationale: "The new release doubled memory use.",
  addresses: ["rc1"],
  target: { kind: "Deployment", id: "d1" },
  action: { operation: "deployments_promote", args: { id: "d1", to: "e1" } },
  request: { method: "POST", path: "/v1/deployments/d1/promote", body: { to: "e1" } },
};

function diagnosis(over: { [K in keyof Investigation["status"]]?: Investigation["status"][K] | undefined } = {}, spec: Partial<Investigation["spec"]> = {}): Investigation {
  return {
    metadata: meta("inv1", "inv1", "Investigation", [{ kind: "Incident", id: "i1" }]) as Investigation["metadata"],
    spec: { purpose: "diagnosis", trigger: "onDemand", ...spec },
    status: {
      state: "succeeded",
      requestedBy: "person:pat",
      requestedAt: at,
      finishedAt: at,
      runner: { type: "watcher", name: "pat's laptop", principal: "person:pat" },
      path: [
        { n: 1, operation: "deployments_logs", target: { kind: "Deployment", id: "d1" }, status: 200, bytes: 4096, at },
        { n: 2, hidden: true, kind: "Secret" },
      ],
      report: {
        summary: "The web Deployment ran out of memory after the new release.",
        result: "rootCauseIdentified",
        rootCauses: [
          {
            id: "rc1",
            statement: "The new release leaks memory",
            confidence: "high",
            findings: [
              { read: 1, excerpt: "OOMKilled", note: "Killed three times" },
              { read: 1, excerpt: "heap grew", unverified: true },
              { read: 2, hidden: true, kind: "Secret" },
            ],
          },
        ],
        excludedCauses: [{ statement: "A noisy neighbour", reason: "The node had free memory." }],
        recommendations: [promote, { id: "rec2", title: "Add a memory alert", rationale: "Catch it sooner." }],
      },
      validation: [{ path: "recommendations[2].action", problem: "components_delete isn't an operation a recommendation may prepare; dropped" }],
      ...over,
    } as Investigation["status"],
  };
}

const page = (inc: unknown, invs: Investigation[], extra: Record<string, unknown> = {}) => ({
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/projects": [project],
  "/v1/applications": [app],
  "/v1/components": [web],
  "/v1/projects/p1": project,
  "/v1/incidents/i1": inc,
  "/v1/incidents/i1/timeline": { incidentId: "i1", from: at, to: at, entries: [] },
  "/v1/incidents/i1/investigations": invs,
  "/v1/incidents/i1/history": { incidentId: "i1", causes: [] },
  ...extra,
});

describe("the Investigation panel", () => {
  it("shows the report: causes, an unverified finding, a hidden one, what was dropped, and the path", async () => {
    mockFetch(page(incident(), [diagnosis()]));
    goTo("/incidents/i1");
    render(<App />);
    await screen.findByText("The web Deployment ran out of memory after the new release.");
    const causes = screen.getByRole("list", { name: "Likely causes" });
    expect(within(causes).getByText("The new release leaks memory")).toBeTruthy();
    expect(within(causes).getByText(/High confidence/)).toBeTruthy();
    expect(within(causes).getByText("Unverified")).toBeTruthy();
    expect(within(causes).getByText("A read of a Secret you can't see.")).toBeTruthy();
    expect(within(causes).getAllByRole("link", { name: "Read 1" })[0]!.getAttribute("href")).toBe("#inv-read-1");
    expect(screen.getByRole("list", { name: "Ruled out" }).textContent).toContain("The node had free memory.");
    expect(screen.getByRole("list", { name: "Dropped from the report" }).textContent).toContain("components_delete isn't an operation");
    expect(document.getElementById("inv-read-1")?.textContent).toContain("deployments_logs");
    expect(document.getElementById("inv-read-2")?.textContent).toContain("A read of a Secret you can't see");
    expect(screen.getByText(/pat's laptop/)).toBeTruthy();
  });

  it("shows what Apply sends before it sends anything, then applies as the caller", async () => {
    mockFetch(page(incident(), [diagnosis()], { "POST /v1/incidents/i1/investigations/inv1/recommendations/rec1/apply": { operation: "deployments_promote", method: "POST", path: "/v1/deployments/d1/promote", status: 200 } }));
    goTo("/incidents/i1");
    render(<App />);
    const recs = await screen.findByRole("list", { name: "Recommendations" });
    const card = within(recs).getAllByRole("listitem")[0]!;
    expect(within(card).getByText("What Apply sends")).toBeTruthy();
    expect(card.textContent).toContain("POST /v1/deployments/d1/promote");
    expect(card.textContent).toContain('"to": "e1"');
    fireEvent.click(await enabled("Apply", card));
    expect(sent("POST", "/v1/incidents/i1/investigations/inv1/recommendations/rec1/apply")).toBeUndefined();
    const confirm = within(card).getByRole("dialog", { name: "Apply Promote the previous release back" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/investigations/inv1/recommendations/rec1/apply")).toBeTruthy());
    await within(card).findByText(/answered 200/);
    // Advice only: no Apply.
    const advice = within(recs).getAllByRole("listitem")[1]!;
    expect(within(advice).queryByRole("button", { name: "Apply" })).toBeNull();
    expect(advice.textContent).toContain("Advice only");
  });

  it("offers a Reader no Apply, and no Accept they could use", async () => {
    mockFetch(page(incident(), [diagnosis()]), reader);
    goTo("/incidents/i1");
    render(<App />);
    const recs = await screen.findByRole("list", { name: "Recommendations" });
    await within(recs).findAllByText(/your roles don't include that/);
    expect(within(recs).queryByRole("button", { name: "Apply" })).toBeNull();
    const accept = screen.getByRole("button", { name: "Accept" }) as HTMLButtonElement;
    expect(accept.disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "Re-run" })?.hasAttribute("disabled")).toBe(true);
  });

  it("judges a cause and dismisses a recommendation", async () => {
    mockFetch(page(incident(), [diagnosis({ judgements: { rootCauses: {}, recommendations: {} } })]), responder);
    goTo("/incidents/i1");
    render(<App />);
    fireEvent.click(await enabled("Accept: The new release leaks memory"));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/investigations/inv1/judge")?.body).toEqual({ rootCauses: { rc1: "accepted" } }));
    const recs = screen.getByRole("list", { name: "Recommendations" });
    fireEvent.click(await enabled("Dismiss", within(recs).getAllByRole("listitem")[1]!));
    await waitFor(() => expect(calls.filter((c) => c.url.endsWith("/judge")).map((c) => c.body)).toContainEqual({ recommendations: { rec2: "dismissed" } }));
  });

  it("starts an investigation, with cluster access only for someone who may allow it", async () => {
    mockFetch(page(incident(), [], { "POST /v1/incidents/i1/investigations": diagnosis({ state: "pending" }) }), responder);
    goTo("/incidents/i1");
    render(<App />);
    await screen.findByText(/AI can read the logs/);
    fireEvent.click(await enabled("Investigate"));
    const form = screen.getByRole("form", { name: "Start an investigation" });
    fireEvent.change(within(form).getByLabelText("Notes for the investigation"), { target: { value: "It started after the 10:00 release." } });
    fireEvent.click(within(form).getByLabelText(/Let it also read live state/));
    fireEvent.click(within(form).getByRole("button", { name: "Investigate" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/investigations")?.body).toEqual({ notes: "It started after the 10:00 release.", access: "cluster" }));
  });

  it("hides the cluster access choice from someone who can't allow it", async () => {
    const noAccess: Perms = [{ actions: ["*/read", "serendip/incidents/investigations/write"] }];
    mockFetch(page(incident(), []), noAccess);
    goTo("/incidents/i1");
    render(<App />);
    fireEvent.click(await enabled("Investigate"));
    const form = screen.getByRole("form", { name: "Start an investigation" });
    await waitFor(() => expect(within(form).queryByLabelText(/Let it also read live state/)).toBeNull());
  });

  it("offers Continue with cluster access when the server marked it, and cancels a running one", async () => {
    const marked = diagnosis({
      needsClusterAccess: true,
      unreadable: [{ read: 3, target: { kind: "Deployment", id: "d1" }, why: "needs cluster access", reason: "needsClusterAccess" }],
      report: { summary: "No cause from stored data.", result: "noRootCauseIdentified", outcome: "insufficientData" },
      validation: [],
    });
    mockFetch(page(incident(), [marked]), responder);
    goTo("/incidents/i1");
    render(<App />);
    await screen.findByText("There wasn't enough data to say.");
    expect(screen.getByRole("list", { name: "Cluster reads it was refused" }).textContent).toContain("Read 3");
    fireEvent.click(await enabled("Continue with cluster access"));
    const group = screen.getByRole("dialog", { name: "Continue with cluster access" });
    expect(group.textContent).toContain('"level": "cluster"');
    fireEvent.click(within(group).getByRole("button", { name: "Continue with cluster access" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/investigations/inv1/access")?.body).toEqual({ level: "cluster" }));

    cleanup();
    mockFetch(page(incident(), [diagnosis({ state: "running", report: undefined, finishedAt: undefined, validation: [] })]), responder);
    render(<App />);
    fireEvent.click(await enabled("Cancel investigation"));
    const cancel = screen.getByRole("dialog", { name: "Cancel the investigation" });
    fireEvent.click(within(cancel).getByRole("button", { name: "Cancel investigation" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/investigations/inv1/cancel")).toBeTruthy());
  });

  it("shows a failed run's reason in words", async () => {
    mockFetch(page(incident(), [diagnosis({ state: "failed", reason: "noRunner", report: undefined, validation: [] })]));
    goTo("/incidents/i1");
    render(<App />);
    await screen.findByText(/No runner took it in time/);
  });
});

describe("the postmortem draft", () => {
  const draftRun: Investigation = {
    ...diagnosis(),
    metadata: meta("inv2", "inv2", "Investigation", [{ kind: "Incident", id: "i1" }]) as Investigation["metadata"],
    spec: { purpose: "postmortem", trigger: "onDemand" },
    status: { ...diagnosis().status, report: { summary: "Drafted.", result: "rootCauseIdentified", draft: { summary: "A leak in release 42.", rootCause: "Unbounded cache." } } },
  };

  it("asks for a draft, then opens it in the editor; only Save writes the incident", async () => {
    mockFetch(page(incident("resolved"), []), responder);
    goTo("/incidents/i1");
    render(<App />);
    fireEvent.click(await enabled("Draft with AI"));
    const ask = screen.getByRole("dialog", { name: "Draft the postmortem with AI" });
    fireEvent.click(within(ask).getByRole("button", { name: "Draft with AI" }));
    await waitFor(() => expect(sent("POST", "/v1/incidents/i1/postmortem/draft")).toBeTruthy());

    cleanup();
    mockFetch(page(incident("resolved"), [draftRun]), responder);
    render(<App />);
    fireEvent.click(await enabled("Edit with the AI draft"));
    const form = screen.getByRole("form", { name: "Postmortem" });
    expect((within(form).getByLabelText("Summary") as HTMLTextAreaElement).value).toBe("A leak in release 42.");
    expect((within(form).getByLabelText("Root cause") as HTMLTextAreaElement).value).toBe("Unbounded cache.");
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    fireEvent.click(within(form).getByRole("button", { name: "Save postmortem" }));
    await waitFor(() => expect((sent("PUT", "/v1/incidents/i1")?.body as { spec: { postmortem: unknown } }).spec.postmortem).toEqual({ summary: "A leak in release 42.", rootCause: "Unbounded cache." }));
  });
});

describe("the AI settings page", () => {
  const status = {
    tier: "tooSmall",
    hardware: { memoryBytes: 8 * 2 ** 30, cpuMillis: 4000, gpus: 0, gpuMemoryBytes: 0 },
    runnerConnected: true,
    builtIn: { enabled: false },
    watchers: [{ name: "pat's laptop", principal: "p-1", actor: "person:pat", version: "0.29.0", lastSeen: at }],
    hint: "No local model is offered on this hardware (it needs a GPU with 6 GiB free).",
  };
  const conn = { metadata: { kind: "AIConnection", resourceVersion: 0 }, spec: { enabled: false }, status: {} };
  const settings = { metadata: { kind: "AISettings", resourceVersion: 0 }, spec: { mask: { emails: true, publicIPs: true, tokens: true } }, status: {} };
  const routes = {
    "/v1/session": { actor: "person:pat", method: "session" },
    "/v1/ai": status,
    "/v1/ai/connection": conn,
    "/v1/ai/settings": settings,
    "/v1/packages": { packages: [{ provider: "llamacpp", capability: "inference", description: "A local model", available: true, installable: false, notInstallable: "no node has a GPU with 6 GiB free" }] },
  };

  it("shows the tier, the watchers and the package, and lets an Owner change masking", async () => {
    mockFetch(routes);
    goTo("/settings/ai");
    render(<App />);
    await screen.findByText(/Too small for a local model/);
    expect(screen.getByText("pat's laptop")).toBeTruthy();
    await screen.findByText(/^No: it needs a GPU with 6 GiB free/);
    expect(screen.getByRole("link", { name: "AI" }).getAttribute("aria-current")).toBe("page");
    fireEvent.click(await enabled("Edit masking"));
    const form = screen.getByRole("form", { name: "Masking" });
    fireEvent.click(within(form).getByLabelText("Public IP addresses"));
    fireEvent.click(within(form).getByRole("button", { name: "Save masking" }));
    await waitFor(() => expect(sent("PUT", "/v1/ai/settings")?.body).toEqual({ metadata: { resourceVersion: 0 }, spec: { mask: { emails: true, publicIPs: false, tokens: true } } }));
  });

  it("sets and tests the connection", async () => {
    mockFetch(routes);
    goTo("/settings/ai");
    render(<App />);
    fireEvent.click(await enabled("Edit connection"));
    const form = screen.getByRole("form", { name: "AI connection" });
    fireEvent.click(within(form).getByLabelText(/On: the built-in runner/));
    fireEvent.change(within(form).getByLabelText("Endpoint"), { target: { value: "http://192.168.1.20:8080/v1" } });
    fireEvent.change(within(form).getByLabelText("Model"), { target: { value: "gemma" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save connection" }));
    await waitFor(() =>
      expect(sent("PUT", "/v1/ai/connection")?.body).toEqual({ metadata: { resourceVersion: 0 }, spec: { enabled: true, baseURL: "http://192.168.1.20:8080/v1", model: "gemma" } }),
    );
  });

  it("holds the writes back from someone who isn't an Owner at /", async () => {
    mockFetch(routes, contributor);
    goTo("/settings/ai");
    render(<App />);
    await screen.findByText(/Too small for a local model/);
    await waitFor(() => expect(screen.getAllByText("Only an Owner of the whole platform can change this.").length).toBe(2));
    expect((screen.getByRole("button", { name: "Edit masking" }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("investigation helpers", () => {
  it("fills a postmortem from a draft, keeping what the draft leaves out", () => {
    expect(withDraft({ summary: "mine", impact: "an hour" }, { summary: "drafted", rootCause: "cache" })).toEqual({ summary: "drafted", impact: "an hour", rootCause: "cache" });
    expect(withDraft(undefined, { summary: " " })).toEqual({});
  });

  it("finds the newest finished draft only", () => {
    const pm = (state: Investigation["status"]["state"], summary: string): Investigation => ({ ...diagnosis({ state, report: { summary, result: "rootCauseIdentified", draft: { summary } } }), spec: { purpose: "postmortem", trigger: "onDemand" } });
    expect(latestDraft([pm("running", "a"), pm("succeeded", "b"), pm("succeeded", "c")])?.draft.summary).toBe("b");
    expect(latestDraft([diagnosis()])).toBeUndefined();
  });

  it("offers cluster access only at stored", () => {
    expect(offerClusterAccess(diagnosis({ needsClusterAccess: true }))).toBe("continue");
    expect(offerClusterAccess(diagnosis({ needsClusterAccess: true }, { access: "cluster" }))).toBeUndefined();
    expect(offerClusterAccess(diagnosis({ state: "running", unreadable: [{ read: 1, why: "x", reason: "needsClusterAccess" }] }))).toBe("raise");
    expect(offerClusterAccess(diagnosis())).toBeUndefined();
  });

  it("says why a prepared action can't be applied", () => {
    expect(applyState(promote).kind).toBe("ready");
    expect(applyState({}).kind).toBe("advice");
    expect(applyState({ ...promote, request: { refused: "destructive" } })).toEqual({ kind: "refused", why: "destructive" });
    const { request: _, ...unbuilt } = promote;
    expect(applyState(unbuilt).kind).toBe("refused");
  });
});
