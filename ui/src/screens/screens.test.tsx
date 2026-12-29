import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { leaveFor } from "../lib/leave";
import { App } from "../App";
import { usePoll } from "../hooks/usePoll";

type Handler = (url: string, init: RequestInit) => Response | Promise<Response>;

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

let calls: Array<{ url: string; init: RequestInit }>;

function mockFetch(handler: Handler) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, init });
      return handler(url, init);
    }),
  );
}

function goTo(path: string) {
  window.history.replaceState(null, "", path);
}

vi.mock("../lib/leave", () => ({ leaveFor: vi.fn() }));

beforeEach(() => {
  vi.mocked(leaveFor).mockClear();
  goTo("/");
  vi.stubGlobal("scrollTo", () => {}); // jsdom doesn't implement it
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const session = { actor: "person:admin", method: "session" };

describe("session gate", () => {
  it("sends a signed-out person to sign in, keeping where they were", async () => {
    goTo("/applications/abc?tab=x");
    mockFetch(() => json(401, { title: "unauthorized", status: 401 }));
    render(<App />);
    await vi.waitFor(() => expect(leaveFor).toHaveBeenCalledExactlyOnceWith("/auth/login?return=" + encodeURIComponent("/applications/abc?tab=x")));
  });

  it("shows the sign-in error by its fixed code only", async () => {
    goTo("/signin?error=%3Cscript%3Ealert(1)%3C%2Fscript%3E");
    mockFetch(() => json(401, {}));
    render(<App />);
    expect(await screen.findByText(/couldn't be verified/)).toBeTruthy();
    expect(document.body.innerHTML).not.toContain("<script>alert");
    // It waits for the person, so a sign-in that fails each time can't go round.
    expect(leaveFor).not.toHaveBeenCalled();
    expect(screen.getByRole("link", { name: "Try again" }).getAttribute("href")).toBe("/auth/login?return=%2F");
  });

  it("sends every request with the CSRF header and no credentials in JS", async () => {
    mockFetch((url) => (url === "/v1/session" ? json(200, session) : json(200, url === "/v1/readiness" ? {} : [])));
    render(<App />);
    await screen.findByRole("heading", { level: 1, name: "One thing needs you" });
    for (const c of calls) {
      const h = c.init.headers as Record<string, string>;
      expect(h["X-Serendip-Csrf"]).toBe("1");
      expect(Object.keys(h).map((k) => k.toLowerCase())).not.toContain("authorization");
      expect(c.init.credentials).toBe("same-origin");
    }
  });

  it("falls back to sign-in when a later request finds the session over", async () => {
    let ended = false;
    mockFetch((url) => {
      if (url === "/v1/session") return json(200, session);
      if (ended) return json(401, { title: "unauthorized", status: 401 });
      return json(200, url === "/v1/readiness" ? {} : []);
    });
    render(<App />);
    await screen.findByRole("heading", { level: 1, name: "One thing needs you" });
    ended = true;
    fireEvent.click(screen.getByRole("link", { name: "Templates" })); // one that has to ask
    await vi.waitFor(() => expect(leaveFor).toHaveBeenCalledWith(expect.stringContaining("/auth/login?return=%2F")));
  });
});

describe("errors", () => {
  it("shows a 503's title, a retry note and the request ID", async () => {
    goTo("/applications");
    mockFetch((url) =>
      url === "/v1/session"
        ? json(200, session)
        : url === "/v1/applications"
          ? json(503, { title: "capability not ready", status: 503, detail: "the application platform is still being set up", instance: "req-123" })
          : json(200, []),
    );
    render(<App />);
    expect(await screen.findByText("Capability not ready")).toBeTruthy();
    expect(screen.getByText(/keeps retrying/)).toBeTruthy();
    expect(screen.getByText("req-123")).toBeTruthy();
  });

  it("says when Serendip can't be reached", async () => {
    goTo("/applications");
    mockFetch((url) => (url === "/v1/session" ? json(200, session) : Promise.reject(new TypeError("Failed to fetch"))));
    render(<App />);
    expect(await screen.findByText("Can't reach Serendip")).toBeTruthy();
  });
});

function Poller({ onLoad }: { onLoad: (s: AbortSignal) => Promise<number> }) {
  const p = usePoll(onLoad, 1_000, "k");
  return <span>{p.data ?? "none"}</span>;
}

describe("usePoll", () => {
  it("stops polling while the tab is hidden and resumes when shown", async () => {
    vi.useFakeTimers();
    let hidden = false;
    vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
    const load = vi.fn(async () => 1);
    render(<Poller onLoad={load} />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(load).toHaveBeenCalledTimes(1);
    hidden = true;
    document.dispatchEvent(new Event("visibilitychange"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(load).toHaveBeenCalledTimes(1);
    hidden = false;
    document.dispatchEvent(new Event("visibilitychange"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(load).toHaveBeenCalledTimes(2);
  });

  it("aborts the request in flight when the screen goes away", async () => {
    let seen: AbortSignal | undefined;
    const load = (s: AbortSignal) => {
      seen = s;
      return new Promise<number>(() => {});
    };
    const { unmount } = render(<Poller onLoad={load} />);
    await waitFor(() => expect(seen).toBeDefined());
    unmount();
    expect(seen!.aborted).toBe(true);
  });
});
