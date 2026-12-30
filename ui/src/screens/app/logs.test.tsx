import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../../App";
import { forgetShared } from "../../api/shared";
import { lineKey, toEntries } from "../../lib/logs";
import { overviewOf } from "../../test-overview";

// An app's Logs page (spec 035 T045): live and stored lines in one list,
// what happened between them, filters in the address, and why it failed.

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const now = Date.now();
const ago = (s: number) => new Date(now - s * 1000).toISOString();
const meta = (id: string, name: string, kind: string, owner?: [string, string]) => ({ id, name, kind, createdAt: ago(9000), updatedAt: ago(9000), resourceVersion: 1, ...(owner ? { ownerRefs: [{ kind: owner[0], id: owner[1] }] } : {}) });
const ready = [{ type: "Ready", status: "True", reason: "Deployed", lastTransitionTime: ago(9000) }];
const project = { metadata: meta("p1", "shop", "Project"), spec: {}, status: {} };
const envs = [{ metadata: meta("e1", "development", "Environment", ["Project", "p1"]), spec: {}, status: {} }];
const app = { metadata: meta("a1", "storefront", "Application", ["Project", "p1"]), spec: {}, status: { conditions: ready } };
const web = { metadata: meta("c1", "web", "Component", ["Application", "a1"]), spec: { source: { repository: "https://example.com/web.git", autoBuild: true } }, status: { conditions: ready } };
const dep = { metadata: meta("d1", "web", "Deployment", ["Environment", "e1"]), spec: { component: "c1" }, status: { conditions: ready } };
const build = { metadata: meta("b1", "web-1", "Build", ["Component", "c1"]), spec: {}, status: { phase: "Failed", started: true, startedAt: ago(100), finishedAt: ago(60), commit: "abcdef1234" } };

type Line = { time: string; instance: string; line: string };
const line = (s: number, text: string, instance = "web-1"): Line => ({ time: ago(s), instance, line: text });

let calls: string[];
let push: (items: unknown[]) => void;
const base: Record<string, unknown> = {
  "/v1/session": { actor: "person:pat", method: "session" },
  "/v1/readiness": { observability: { ready: true, reason: "Ready", since: ago(9000) } },
  "/v1/applications/a1": app,
  "/v1/components/c1": web,
  "/v1/components?ownerId=a1": [web],
  "/v1/projects/p1": project,
  "/v1/environments?ownerId=p1": envs,
  "/v1/deployments": [dep],
  "/v1/projects/p1/overview": overviewOf(project, envs, [app], [web], [dep]),
  "/v1/deployments/d1/events": { events: [] },
  "/v1/deployments/d1/runtime": { objects: [] },
};

function mock({ live = [], routes = {}, search = () => ({ lines: [] }), follow, perms = [{ actions: ["*"] }] }: { live?: Line[]; routes?: Record<string, unknown>; search?: (q: URLSearchParams) => unknown; follow?: () => Response; perms?: unknown }) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push(url);
      if (url.startsWith("/v1/authorization/permissions?scope=")) return json(200, { scope: "", permissions: perms });
      if (url.startsWith("/v1/deployments/d1/logs/search?")) return json(200, search(new URL(`http://x${url}`).searchParams));
      if (url.includes("/deployments/d1/logs?follow=true")) {
        if (follow) return follow();
        const body = new ReadableStream({
          start(c) {
            push = (items) => c.enqueue(new TextEncoder().encode(items.map((x) => JSON.stringify(x) + "\n").join("")));
            push(live);
            init?.signal?.addEventListener("abort", () => c.error(new DOMException("aborted", "AbortError")));
          },
        });
        return new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson" } });
      }
      if (url.startsWith("/v1/deployments/d1/logs?")) return json(200, { lines: live, truncated: false });
      const all = { ...base, ...routes };
      if (url in all) return json(200, all[url]);
      if (url.startsWith("/v1/insights/delivery")) return json(404, { title: "not found", status: 404 });
      return json(200, []);
    }),
  );
}

const page = "/projects/p1/applications/a1/components/c1/logs?env=e1";
const open = (more = "") => {
  window.history.replaceState(null, "", page + more);
  render(<App />);
};
const log = () => screen.findByRole("log", { name: "Log lines" });
const query = () => new URLSearchParams(window.location.search);
let copied: string;

beforeEach(() => {
  forgetShared();
  copied = "";
  vi.stubGlobal("scrollTo", () => {});
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: (t: string) => ((copied = t), Promise.resolve()) } });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("an app's logs", () => {
  it("joins stored and live lines, shows each once and as text, and adds new ones", async () => {
    mock({ live: [line(10, "<script>alert(1)</script>")], search: () => ({ lines: [line(9.6, "<script>alert(1)</script>"), line(300, "from before")] }) });
    open();
    expect(await screen.findByText("from before")).toBeTruthy();
    expect((await screen.findAllByText("<script>alert(1)</script>")).length).toBe(1);
    expect(document.querySelector("script")).toBeNull();
    act(() => push([line(0, "just now")]));
    expect(await screen.findByText("just now")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Live" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("filters by words and level, keeps both in the address, and clears them", async () => {
    mock({ live: [line(10, "GET /cart 200"), line(9, "Error: cart is empty"), line(8, "Error: other")] });
    open();
    expect(await screen.findByText("GET /cart 200")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "cart" } });
    await waitFor(() => expect(screen.queryByText("Error: other")).toBeNull());
    fireEvent.change(screen.getByLabelText("Level"), { target: { value: "error" } });
    await waitFor(() => expect(document.querySelectorAll(".log-row").length).toBe(1));
    expect(document.querySelector("mark")!.textContent).toBe("cart");
    await waitFor(() => expect([query().get("q"), query().get("level")]).toEqual(["cart", "error"]));
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "nothing like it" } });
    fireEvent.click(await screen.findByRole("button", { name: "Clear the filters" }));
    expect(await screen.findByText("Error: other")).toBeTruthy();
    expect(query().get("level")).toBeNull();
  });

  it("says how far it read, reads older ones on request, and lets the server search the rest", async () => {
    let n = 0;
    mock({
      search: (q) => {
        if (q.get("q") === "rare") return { lines: [line(3000, "a rare thing")] };
        if (q.get("before") === "c4") return { lines: [line(2000, "the oldest")] };
        n++;
        return { lines: [line(n * 10, `page ${n}`)], next: `c${n}` };
      },
    });
    open();
    expect(await screen.findByText("page 4")).toBeTruthy();
    expect(screen.getByText(/^Read back to/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "rare" } });
    expect(await screen.findByText("rare")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "" } });
    fireEvent.click(await screen.findByRole("button", { name: "Read older lines" }));
    expect(await screen.findByText("the oldest")).toBeTruthy();
    await waitFor(() => expect(screen.queryByText(/^Read back to/)).toBeNull());
    // Every page of one read has the same range.
    const pages = calls.filter((u) => u.includes("/logs/search?") && !u.includes("q=")).map((u) => new URL(`http://x${u}`).searchParams);
    expect(new Set(pages.map((q) => `${q.get("from")}|${q.get("to")}`)).size).toBe(1);
  });

  it("copies a link that opens the same line, and says when that line is gone", async () => {
    const lines = [line(10, "GET / 200"), line(9, "Error: cart is empty")];
    mock({ live: lines });
    open();
    fireEvent.click(await screen.findByText("Error: cart is empty"));
    expect(screen.getByRole("button", { name: "Paused" })).toBeTruthy(); // reading one stops the list moving
    fireEvent.click(screen.getByRole("button", { name: "Copy link to this line" }));
    const link = new URL(copied);
    expect(copied).not.toContain("cart");
    cleanup();
    forgetShared();
    mock({ live: lines, search: () => ({ lines: [...lines].reverse() }) });
    window.history.replaceState(null, "", link.pathname + link.search);
    render(<App />);
    await waitFor(() => expect(document.querySelector('.log-row[aria-expanded="true"]')?.textContent).toContain("cart is empty"));
    cleanup();
    forgetShared();
    mock({ live: [], search: () => ({ lines: [line(12, "another")] }) });
    render(<App />);
    expect(await screen.findByText(/That line isn't kept any more/)).toBeTruthy();
  });

  it("copies the lines listed, or one of them, as text", async () => {
    const lines = [line(10, "GET / 200"), line(9, "Error: cart is empty"), line(9, "    at pay (cart.js:3)")];
    mock({ live: lines });
    open();
    await screen.findByText("Error: cart is empty");
    fireEvent.click(screen.getByRole("button", { name: "Copy logs" }));
    expect(copied).toBe([`${lines[0]!.time} web-1 GET / 200`, `${lines[1]!.time} web-1 Error: cart is empty`, "    at pay (cart.js:3)"].join("\n"));
    expect(await screen.findByText("2 lines copied")).toBeTruthy();
    // Only what the filters leave.
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "GET" } });
    await waitFor(() => expect(document.querySelectorAll(".log-row").length).toBe(1));
    fireEvent.click(screen.getByRole("button", { name: "Copy logs" }));
    expect(copied).toBe(`${lines[0]!.time} web-1 GET / 200`);
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "nothing like it" } });
    await screen.findByText("No lines match.");
    expect((screen.getByRole("button", { name: "Copy logs" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByLabelText("Find in logs"), { target: { value: "" } });
    fireEvent.click(await screen.findByRole("button", { name: /cart is empty/ }));
    fireEvent.click(screen.getByRole("button", { name: "Copy line" }));
    expect(copied).toBe(`${lines[1]!.time} web-1 Error: cart is empty\n    at pay (cart.js:3)`);
    // The page's own address needs no button.
    expect(screen.queryByRole("button", { name: /this view/ })).toBeNull();
  });

  it("opens the answer from the app's own page, and copies the reason", async () => {
    const built = line(61, "npm ERR! missing script: build", "builder");
    mock({ live: [line(10, "GET / 200")], routes: { "/v1/components/c1/builds": [build], "/v1/builds/b1/logs?tailLines=1000": { lines: [built] } } });
    open("&why=1");
    const panel = await screen.findByRole("complementary", { name: "Why it failed" });
    await within(panel).findByText("npm ERR! missing script: build");
    fireEvent.click(within(panel).getByRole("button", { name: "Copy the reason" }));
    expect(copied).toBe(`web in development: The last build failed.\nNothing was deployed.\n${built.time} builder npm ERR! missing script: build`);
    fireEvent.click(within(panel).getByRole("button", { name: /Close/ }));
    await waitFor(() => expect(query().has("why")).toBe(false));
    expect(screen.queryByRole("complementary", { name: "Why it failed" })).toBeNull();
  });

  it("finds a linked line that has more after it than is read at once", async () => {
    const wanted = line(200, "Error: cart is empty");
    mock({ live: [line(1, "GET / 200")] });
    open();
    const key = lineKey(toEntries([wanted])[0]!);
    cleanup();
    forgetShared();
    const soon = Date.parse(wanted.time) + 60_000;
    let n = 0;
    let burst = 0; // and a burst of lines right after it
    mock({ search: (q) => (Date.parse(q.get("to")!) < soon ? q.get("before") === "x5" ? { lines: [wanted] } : { lines: [line(190 - burst, "burst")], next: `x${++burst}` } : { lines: [line(50 + n, `busy ${n++}`)], next: `c${n}` }) });
    open(`&line=${key}&from=${ago(500)}&to=${ago(-100)}`);
    await waitFor(() => expect(document.querySelector('.log-row[aria-expanded="true"]')?.textContent).toContain("cart is empty"));
  });

  it("shows builds between the lines, and a build's own lines on request", async () => {
    mock({ live: [line(10, "GET / 200")], routes: { "/v1/components/c1/builds": [build], "/v1/builds/b1/logs?tailLines=1000": { lines: [line(61, "npm ERR! missing script: build", "builder")] } } });
    open();
    expect(await within(await log()).findByText(/The build of abcdef1 failed after 40 s/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Show its lines" }));
    expect(await screen.findByText("npm ERR! missing script: build")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Hide its lines" }));
    await waitFor(() => expect(screen.queryByText("npm ERR! missing script: build")).toBeNull());
  });

  it("answers why a build failed from the build's own lines, and asks AI only when told to", async () => {
    mock({ live: [line(10, "GET / 200")], routes: { "/v1/components/c1/builds": [build], "/v1/builds/b1/logs?tailLines=1000": { lines: [line(61, "npm ERR! missing script: build", "builder")] }, "/v1/ai": { runnerConnected: true } } });
    open();
    fireEvent.click(await screen.findByRole("button", { name: "Why did it fail?" }));
    const panel = await screen.findByRole("complementary", { name: "Why it failed" });
    fireEvent.click(await within(panel).findByText("npm ERR! missing script: build"));
    await waitFor(() => expect(document.querySelector('.log-row[aria-expanded="true"]')?.textContent).toContain("missing script"));
    fireEvent.click(await within(panel).findByRole("button", { name: "Ask AI to look into it" }));
    expect(await screen.findByText(/This opens an incident/)).toBeTruthy();
    const posts = () => vi.mocked(fetch).mock.calls.filter(([, i]) => i?.method === "POST");
    expect(posts().length).toBe(0);
    const answer = vi.mocked(fetch).getMockImplementation()!;
    const incident = { metadata: meta("i1", "inc-1", "Incident", ["Project", "p1"]), spec: { title: "web in development: The last build failed.", severity: "medium", status: "open" }, status: {} };
    vi.mocked(fetch).mockImplementation(async (url, init) => (init?.method === "POST" ? json(201, String(url) === "/v1/incidents" ? incident : { metadata: meta("v1", "v", "Investigation"), spec: { purpose: "diagnosis" }, status: { state: "queued" } }) : answer(url, init)));
    fireEvent.click(screen.getByRole("button", { name: "Ask AI" }));
    await waitFor(() => expect(posts().map(([u]) => u)).toEqual(["/v1/incidents", "/v1/incidents/i1/investigations"]));
    expect(JSON.parse(posts()[0]![1]!.body as string)).toEqual({ metadata: { ownerRefs: [{ kind: "Project", id: "p1" }] }, spec: { title: "web in development: The last build failed.", severity: "medium" } });
    expect(JSON.parse(posts()[1]![1]!.body as string).windowMinutes).toBe(60);
  });

  it("works without the package, from what runs now, and doesn't search", async () => {
    mock({ live: [line(10, "line 1")], routes: { "/v1/readiness": { observability: { ready: false, reason: "NotInstalled", since: ago(9000) } } } });
    open();
    expect(await screen.findByText("line 1")).toBeTruthy();
    expect(screen.getByText(/older lines need a package/)).toBeTruthy();
    expect(calls.some((u) => u.includes("/logs/search"))).toBe(false);
  });

  it("goes on by itself after the server's longest stream, without repeating lines", async () => {
    let n = 0;
    const a = line(10, "line a");
    const body = (items: unknown[]) => new Response(items.map((x) => JSON.stringify(x) + "\n").join(""), { status: 200, headers: { "Content-Type": "application/x-ndjson" } });
    mock({ follow: () => (n++ === 0 ? body([a, { end: "maxDuration" }]) : body([a, line(5, "line b"), { end: "ended" }])) });
    open();
    expect(await screen.findByText("line b")).toBeTruthy();
    expect(screen.getAllByText("line a").length).toBe(1);
  });

  it("says when too many are open live, and keeps the stored lines", async () => {
    mock({ follow: () => json(429, { title: "too many", status: 429 }), search: () => ({ lines: [line(20, "stored")] }) });
    open();
    expect(await screen.findByText(/logs open live in several places/)).toBeTruthy();
    expect(await screen.findByText("stored")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Paused" })).toBeTruthy();
  });

  it("reads nothing without the Log Reader role", async () => {
    mock({ perms: [{ actions: ["*/read"], notActions: ["serendip/components/logs/read"] }] });
    open();
    expect(await screen.findByText(/needs the Log Reader role/)).toBeTruthy();
    expect(calls.some((u) => u.includes("/logs"))).toBe(false);
  });
});
