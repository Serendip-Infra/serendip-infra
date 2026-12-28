import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import type { IncidentMessage } from "../api/types";
import { answerProblem, streamed } from "../lib/investigations";

// Spec 029 T016: the chat card on an Incident's page. The server decides
// everything; these check the card streams, cancels, says when no runner
// is there, and shows what Apply sends before it sends it.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const ndjson = (lines: unknown[], open = false) =>
  new Response(
    new ReadableStream({
      start: (c) => {
        c.enqueue(new TextEncoder().encode(lines.map((x) => JSON.stringify(x) + "\n").join("")));
        if (!open) c.close();
      },
    }),
    { status: 200, headers: { "Content-Type": "application/x-ndjson" } },
  );

type Perms = Array<{ actions: string[]; notActions?: string[] }>;
const responder: Perms = [{ actions: ["*/read", "serendip/incidents/write", "serendip/incidents/investigations/write", "serendip/incidents/investigations/access/action"] }];
const reader: Perms = [{ actions: ["*/read"] }];

interface Call {
  method: string;
  url: string;
  body: unknown;
}
let calls: Call[];
type Route = unknown | (() => Response);

function mockFetch(routes: Record<string, Route>, perms: Perms = responder) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "", permissions: perms });
      const r = routes[`${method} ${url}`] ?? (method === "GET" ? routes[url] : undefined);
      if (typeof r === "function") return (r as () => Response)();
      if (r !== undefined) return json(200, r);
      return method === "GET" ? json(200, []) : json(200, {});
    }),
  );
}
const sent = (method: string, url: string) => calls.find((c) => c.method === method && c.url === url);
const goTo = (path: string) => window.history.replaceState(null, "", path);

beforeEach(() => {
  goTo("/incidents/i1");
  vi.stubGlobal("scrollTo", () => {});
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = "2026-12-03T10:00:00Z";
const meta = (id: string, kind: string, ownerRefs?: Array<{ kind: string; id: string }>) => ({ id, name: id, kind, createdAt: at, updatedAt: at, resourceVersion: 3, ...(ownerRefs ? { ownerRefs } : {}) });
const incident = {
  metadata: meta("i1", "Incident", [{ kind: "Project", id: "p1" }]),
  spec: { title: "web is out of memory", severity: "high", status: "active" },
  status: { number: 7, openedAt: at },
};
const conv = (id: string, title: string, access?: "cluster") => ({ metadata: meta(id, "IncidentConversation", [{ kind: "Incident", id: "i1" }]), spec: { title, ...(access ? { access } : {}) }, status: { owner: "person:pat" } });
const C = "/v1/incidents/i1/conversations";
const M = `${C}/c1/messages`;

function msg(id: string, role: "user" | "assistant", text: string, status: Partial<IncidentMessage["status"]> = {}, extra: Partial<IncidentMessage> = {}): IncidentMessage {
  return {
    metadata: meta(id, "IncidentMessage", [{ kind: "IncidentConversation", id: "c1" }]) as IncidentMessage["metadata"],
    spec: { role, text },
    status: { state: "done", ...status },
    ...extra,
  };
}
const question = msg("q1", "user", "What changed before it began?");
const answer = msg(
  "a1",
  "assistant",
  "The release at 14:02 doubled memory use.",
  { runner: "watcher", path: [{ n: 1, operation: "deployments_logs", target: { kind: "Deployment", id: "d1" }, status: 200, bytes: 2048, at }] },
  { spec: { role: "assistant", text: "The release at 14:02 doubled memory use.", citations: [1], actions: [{ operation: "deployments_promote", args: { id: "d1", to: "e1" } }] }, requests: [{ method: "POST", path: "/v1/deployments/d1/promote", body: { to: "e1" } }] },
);

const page = (extra: Record<string, Route> = {}) => ({
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/projects/p1": { metadata: { id: "p1", name: "shop" }, spec: {}, status: {} },
  "/v1/incidents/i1": incident,
  "/v1/incidents/i1/timeline": { incidentId: "i1", from: at, to: at, entries: [] },
  "/v1/incidents/i1/history": { incidentId: "i1", causes: [] },
  [C]: [conv("c1", "About INC-7"), conv("c2", "Second look")],
  ...extra,
});

const card = async () => (await screen.findByRole("heading", { name: "Ask about this incident" })).closest("section") as HTMLElement;

describe("the chat card", () => {
  it("shows an answer with its sources and what Apply sends, then applies as the caller", async () => {
    mockFetch(page({ [M]: [question, answer], [`POST ${M}/a1/actions/1/apply`]: { operation: "deployments_promote", method: "POST", path: "/v1/deployments/d1/promote", status: 200 } }));
    render(<App />);
    const c = await card();
    await within(c).findByText("The release at 14:02 doubled memory use.");
    expect(within(c).getByRole("button", { name: "Second look" })).toBeTruthy();
    expect(within(c).getByRole("link", { name: "Read 1" }).getAttribute("href")).toBe("#chat-a1-read-1");
    expect(document.getElementById("chat-a1-read-1")?.textContent).toContain("deployments_logs");
    const acts = within(c).getByRole("list", { name: "Actions it prepared" });
    expect(acts.textContent).toContain("POST /v1/deployments/d1/promote");
    fireEvent.click(within(acts).getByRole("button", { name: "Apply" }));
    expect(sent("POST", `${M}/a1/actions/1/apply`)).toBeUndefined();
    fireEvent.click(within(within(acts).getByRole("dialog", { name: "Apply deployments_promote" })).getByRole("button", { name: "Apply" }));
    await within(acts).findByText(/answered 200/);
    expect(within(c).getByText(/Answered by a watcher/)).toBeTruthy();
  });

  it("streams an answer under way into the card", async () => {
    const final = msg("a2", "assistant", "It ran out of memory.", { runner: "builtIn" });
    mockFetch(page({ [M]: [question, msg("a2", "assistant", "", { state: "pending", runner: "builtIn" })], [`${M}/a2/stream`]: () => ndjson([{ delta: "It ran " }, { delta: "out of memory." }, { done: true, message: final }]) }));
    render(<App />);
    const c = await card();
    await within(c).findByText("It ran out of memory.");
    await waitFor(() => expect(within(c).queryByRole("button", { name: "Cancel" })).toBeNull());
    expect(within(c).getByText(/Answered by the built-in runner/)).toBeTruthy();
  });

  it("cancels an answer under way", async () => {
    const cancelled = msg("a2", "assistant", "It ran", { state: "cancelled", reason: "cancelled" });
    mockFetch(page({ [M]: [question, msg("a2", "assistant", "", { state: "streaming", runner: "watcher" })], [`${M}/a2/stream`]: () => ndjson([{ delta: "It ran" }], true), [`POST ${M}/a2/cancel`]: cancelled }));
    render(<App />);
    const c = await card();
    await within(c).findByText("It ran");
    expect((within(c).getByRole("button", { name: "Ask" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(within(c).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(sent("POST", `${M}/a2/cancel`)).toBeTruthy());
    await within(c).findByText("Cancelled.");
  });

  it("asks, and says plainly when no runner can answer", async () => {
    const noRunner = msg("a3", "assistant", "", { state: "failed", reason: "noRunner", message: "No runner is connected to answer" });
    const q = msg("q3", "user", "Is the database fine?");
    mockFetch(page({ [M]: [], [`POST ${M}`]: { question: q, answer: noRunner } }));
    render(<App />);
    const c = await card();
    const box = await within(c).findByLabelText("Your question");
    fireEvent.change(box, { target: { value: "Is the database fine?" } });
    fireEvent.click(within(c).getByRole("button", { name: "Ask" }));
    await waitFor(() => expect(sent("POST", M)?.body).toEqual({ text: "Is the database fine?" }));
    await within(c).findByText(/No AI is connected to answer/);
    expect(within(c).getByRole("link", { name: "AI settings" })).toBeTruthy();
  });

  it("lets its owner allow cluster reads, and holds it back from someone who can't", async () => {
    mockFetch(page({ [M]: [], [`POST ${C}/c1/access`]: conv("c1", "About INC-7", "cluster") }));
    render(<App />);
    let c = await card();
    fireEvent.click(await within(c).findByRole("button", { name: "Allow cluster reads" }));
    const confirm = within(c).getByRole("dialog", { name: "Allow cluster reads" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Allow cluster reads" }));
    await waitFor(() => expect(sent("POST", `${C}/c1/access`)?.body).toEqual({ level: "cluster" }));
    cleanup();

    mockFetch(page({ [M]: [] }), reader);
    render(<App />);
    c = await card();
    await waitFor(() => expect((within(c).getByRole("button", { name: "Allow cluster reads" }) as HTMLButtonElement).disabled).toBe(true));
    expect((within(c).getByRole("button", { name: "New conversation" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("starts a conversation", async () => {
    mockFetch(page({ [C]: [], [`POST ${C}`]: conv("c9", "About INC-7") }));
    render(<App />);
    const c = await card();
    await within(c).findByText(/Ask anything about it/);
    fireEvent.click(within(c).getByRole("button", { name: "New conversation" }));
    await waitFor(() => expect(sent("POST", C)).toBeTruthy());
  });
});

describe("chat helpers", () => {
  it("applies stream lines and words a failed answer", () => {
    const m = msg("a", "assistant", "", { state: "pending" });
    const one = streamed(m, { delta: "Hi" });
    expect(one.spec.text).toBe("Hi");
    expect(one.status.state).toBe("streaming");
    expect(streamed(one, { done: true, message: msg("a", "assistant", "Hi.") }).spec.text).toBe("Hi.");
    expect(answerProblem(msg("a", "assistant", "", { state: "failed", reason: "noRunner" }))).toBeUndefined();
    expect(answerProblem(msg("a", "assistant", "", { state: "failed", reason: "timeout" }))).toBe("It ran out of time.");
    expect(answerProblem(msg("a", "assistant", "x"))).toBeUndefined();
  });
});
