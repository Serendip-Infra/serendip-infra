// Spec 035 T033: the terminal's page. xterm itself needs a browser: testdata/t033-live.mjs.
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../../App";
import type { ShellScreenEvents } from "../../lib/shellScreen";
import { leave } from "../../lib/passwordAgain";
import { overviewOf } from "../../test-overview";

const fake = vi.hoisted(() => ({ on: undefined as ShellScreenEvents | undefined, shown: "", stopped: 0, disposed: 0, aloud: false }));
vi.mock("../../lib/shellScreen", () => ({
  openShellScreen: async (_box: HTMLElement, on: ShellScreenEvents) => {
    fake.on = on;
    return {
      size: () => ({ cols: 100, rows: 30 }),
      write: (b: Uint8Array) => void (fake.shown += new TextDecoder().decode(b)),
      focus: () => {},
      readAloud: (v: boolean) => void (fake.aloud = v),
      stop: () => void fake.stopped++,
      dispose: () => void fake.disposed++,
    };
  },
}));

const at = "2026-12-28T09:00:00Z";
const meta = (id: string, name: string, owner?: [string, string]) => ({ id, name, createdAt: at, updatedAt: at, resourceVersion: 1, ownerRefs: owner ? [{ kind: owner[0], id: owner[1] }] : [] });
const project = { metadata: meta("p1", "shop"), spec: {}, status: {} };
const envs = [{ metadata: meta("dev", "development", ["Project", "p1"]), spec: {}, status: {} }];
const app = { metadata: meta("a1", "storefront", ["Project", "p1"]), spec: {}, status: {} };
const comp = { metadata: meta("web", "web", ["Application", "a1"]), spec: { image: "nginx" }, status: {} };
const deployments = [{ metadata: meta("d1", "web", ["Environment", "dev"]), spec: { component: "web" }, status: { release: "r1", conditions: [] } }];
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
const T = "/v1/deployments/d1/terminals";

let sent: Array<{ method: string; url: string; body: any }>;
let actions: string[];
let listed: () => Response;
let opening: () => Response | Promise<Response>;
let out: ReadableStreamDefaultController<Uint8Array>;
const line = (o: object) => act(async () => out.enqueue(new TextEncoder().encode(`${JSON.stringify(o)}\n`)));

beforeEach(() => {
  Object.assign(fake, { on: undefined, shown: "", stopped: 0, disposed: 0, aloud: false });
  sent = [];
  actions = ["*"];
  listed = () => json(200, { instances: [{ name: "web-1", containers: ["main"] }] });
  opening = () => json(201, { id: "s1", instance: "web-1", container: "main" });
  vi.stubGlobal("scrollTo", () => {});
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      if (url.startsWith(T)) sent.push({ method, url, body: init.body ? JSON.parse(init.body as string) : undefined });
      if (url === T) return method === "GET" ? listed() : opening();
      if (url === `${T}/s1/output`) return new Response(new ReadableStream<Uint8Array>({ start: (c) => void (out = c) }));
      if (url.startsWith(T)) return new Response(null, { status: 204 });
      if (url === "/v1/session") return json(200, { actor: "person:pat", method: "session" });
      if (url === "/v1/setup") return json(200, { state: "done" });
      if (url.startsWith("/v1/authorization/permissions")) return json(200, { permissions: [{ actions }] });
      const docs: Record<string, unknown> = { "/v1/projects": [project], "/v1/projects/p1": project, "/v1/projects/p1/overview": overviewOf(project, envs, [app], [comp], deployments, { r1: 1 }), "/v1/environments?ownerId=p1": envs, "/v1/applications/a1": app, "/v1/components/web": comp, "/v1/readiness": {} };
      return json(200, docs[url] ?? []);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
function page() {
  window.history.replaceState(null, "", "/projects/p1/applications/a1/components/web/terminal?env=dev");
  render(<App />);
}
const press = async (name: string) => fireEvent.click(await screen.findByRole("button", { name }));
const posted = (part: string) => sent.filter((s) => s.method === "POST" && s.url === T + part).map((s) => s.body);

describe("the terminal's page", () => {
  it("asks for nothing when the person's roles don't allow it", async () => {
    actions = ["*/read"];
    page();
    expect(await screen.findByRole("heading", { name: "You can't open a terminal here" })).toBeTruthy();
    expect(screen.getByText(/Terminal User or Owner/)).toBeTruthy();
    expect(sent).toEqual([]);
  });

  it("says why when the environment doesn't allow it, and where that's set", async () => {
    listed = () => json(403, { title: "forbidden", status: 403, detail: "This environment doesn't allow terminals. An Owner can change that in its settings." });
    page();
    expect(await screen.findByRole("heading", { name: "No terminals in development" })).toBeTruthy();
    expect(screen.getByText(/An Owner can change that/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "Project settings" }).getAttribute("href")).toBe("/projects/p1/settings?env=dev");
  });

  it("says when nothing runs", async () => {
    listed = () => json(409, { title: "nothing is running", status: 409, detail: "The instance is no longer running." });
    page();
    expect(await screen.findByRole("heading", { name: "Nothing is running" })).toBeTruthy();
  });

  it("says what is recorded and what stays before it opens, and asks only for a real choice", async () => {
    page();
    const button = await screen.findByRole("button", { name: "Open terminal" });
    expect(screen.getByText("That you open it is recorded. What you type and see isn't.")).toBeTruthy();
    expect(screen.getByText(/runs as another user or with a cleared environment/)).toBeTruthy();
    expect(screen.queryByLabelText("Instance")).toBeNull();
    expect(screen.queryByLabelText("Container")).toBeNull();
    expect(button).toBeTruthy();
    expect(posted("")).toEqual([]);
  });

  it("opens the chosen instance and container at the screen's size, and passes both ways", async () => {
    listed = () => json(200, { instances: [{ name: "web-2", containers: ["main", "helper"] }, { name: "web-1", containers: ["main", "helper"] }] });
    page();
    const instance = (await screen.findByLabelText("Instance")) as HTMLSelectElement;
    expect([...instance.options].map((o) => o.text)).toEqual(["2", "1"]); // web-2 and web-1
    fireEvent.change(instance, { target: { value: "web-1" } });
    fireEvent.change(screen.getByLabelText("Container"), { target: { value: "helper" } });
    await press("Open terminal");
    expect(await screen.findByText("Connected")).toBeTruthy();
    expect(posted("")).toEqual([{ instance: "web-1", container: "helper", cols: 100, rows: 30 }]);
    await line({ output: btoa("hello") });
    await waitFor(() => expect(fake.shown).toBe("hello"));
    fake.on!.input(new TextEncoder().encode("ls"), false);
    await waitFor(() => expect(posted("/s1/input")).toEqual([{ seq: 1, data: btoa("ls") }]));
    fake.on!.leave();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Close terminal" }));
    fireEvent.click(screen.getByRole("button", { name: "Screen reader mode" }));
    expect(fake.aloud).toBe(true);
  });

  it("asks before the tab is closed, only while it's open", async () => {
    const closes = () => !window.dispatchEvent(new Event("beforeunload", { cancelable: true }));
    page();
    await press("Open terminal");
    await screen.findByText("Connected");
    expect(closes()).toBe(true);
    await line({ end: "exited", message: "The shell ended." });
    await screen.findByText("The shell ended.");
    expect(closes()).toBe(false);
  });

  it("says why it ended, keeps what it showed, and opens again", async () => {
    page();
    await press("Open terminal");
    await screen.findByText("Connected");
    await line({ end: "idle", message: "Nothing was typed for 10 minutes." });
    expect(await screen.findByText("Nothing was typed for 10 minutes.")).toBeTruthy();
    expect([fake.stopped, fake.disposed]).toEqual([1, 0]);
    await press("Open again");
    await screen.findByText("Connected");
    expect(posted("")).toHaveLength(2);
    expect(fake.disposed).toBe(1);
  });

  it("says that an image has no shell, and goes back", async () => {
    page();
    await press("Open terminal");
    await screen.findByText("Connected");
    await line({ end: "noShell", message: "This image has no shell, so a terminal can't be opened in it." });
    expect(await screen.findByText(/This image has no shell/)).toBeTruthy();
    await press("Back");
    expect(await screen.findByRole("button", { name: "Open terminal" })).toBeTruthy();
  });

  it("says why it couldn't be opened", async () => {
    opening = () => json(429, { title: "too many requests", status: 429, detail: "you have 2 terminals open, the most one person can have; close one first" });
    page();
    await press("Open terminal");
    expect(await screen.findByText(/you have 2 terminals open/)).toBeTruthy();
  });

  it("asks for the password first, comes back here, and says why when that wasn't enough", async () => {
    const went = vi.spyOn(leave, "to").mockImplementation(() => {});
    opening = () => json(403, { type: "urn:serendip:problem:confirm-sign-in", title: "enter your password again", status: 403, detail: "Your password wasn't confirmed. Try again." });
    page();
    await press("Open terminal");
    const here = "/projects/p1/applications/a1/components/web/terminal?env=dev";
    await waitFor(() => expect(went).toHaveBeenCalledWith(`/auth/confirm?return=${encodeURIComponent(here)}`));
    expect(screen.queryByText(/wasn't confirmed/)).toBeNull();
    // Back from there: nothing opens by itself, since opening is recorded.
    cleanup();
    sent = [];
    page();
    await screen.findByRole("button", { name: "Open terminal" });
    expect(posted("")).toEqual([]);
    await press("Open terminal");
    expect(await screen.findByText(/wasn't confirmed/)).toBeTruthy();
    expect(went).toHaveBeenCalledTimes(1);
    went.mockRestore();
  });

  it("stays open through a passing error of the page around it", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      page();
      await press("Open terminal");
      await screen.findByText("Connected");
      const real = globalThis.fetch;
      let failed = 0;
      vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => (url === "/v1/components/web" ? (failed++, json(503, { title: "not ready", status: 503 })) : real(url, init))));
      await act(() => vi.advanceTimersByTimeAsync(12_000));
      expect(failed).toBeGreaterThan(0);
      expect(screen.getByText("Connected")).toBeTruthy();
      expect(fake.disposed).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("closes on the server, and when the page is left while it opens", async () => {
    page();
    await press("Open terminal");
    await press("Close terminal");
    await waitFor(() => expect(posted("/s1/close")).toEqual([{}]));
    cleanup();
    sent = [];
    let answer = (_: Response) => {};
    opening = () => new Promise((r) => (answer = r));
    page();
    await press("Open terminal");
    await waitFor(() => expect(posted("")).toHaveLength(1));
    cleanup();
    answer(json(201, { id: "s1", instance: "web-1", container: "main" }));
    await waitFor(() => expect(posted("/s1/close")).toEqual([{}]));
    expect(sent.some((s) => s.url.endsWith("/output"))).toBe(false);
  });
});
