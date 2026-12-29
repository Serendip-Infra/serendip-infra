// Spec 035 T003: one request per page, a lost connection, and recovery.
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { Suspense } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { apiFetch, apiList } from "../api/client";
import { connectionLost } from "../api/connection";
import { ErrorBoundary } from "../components/ErrorBoundary";
import { lazyNamed } from "../lib/lazy";
import { usePoll } from "./usePoll";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
let answer: (url: string, init: RequestInit) => Promise<Response>;
let calls: Array<{ url: string; init: RequestInit }>;

beforeEach(() => {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init: RequestInit = {}) => {
      calls.push({ url, init });
      return answer(url, init);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  sessionStorage.clear();
  document.head.innerHTML = "";
});

let polls: Record<string, ReturnType<typeof usePoll<string[]>>> = {};
function Nodes({ name, every = 60_000, path = "/v1/nodes" }: { name: string; every?: number; path?: string }) {
  const p = usePoll((s) => apiList<string>(path, s), every, `${name}-nodes`);
  polls[name] = p;
  return (
    <p>
      {name}: {p.error ? p.error.message : (p.data?.join(",") ?? "loading")}
    </p>
  );
}
const passes = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

describe("polls of one address", () => {
  it("make one request between them, each with its own copy", async () => {
    answer = async () => json(["n1", "n2"]);
    render(
      <>
        <Nodes name="a" />
        <Nodes name="b" every={15_000} />
        <Nodes name="c" path="/v1/projects" />
      </>,
    );
    expect(await screen.findByText("a: n1,n2")).toBeTruthy();
    expect(await screen.findByText("b: n1,n2")).toBeTruthy();
    expect(calls.map((c) => c.url)).toEqual(["/v1/nodes", "/v1/projects"]);
    expect(polls.a!.data).not.toBe(polls.b!.data);
  });

  it("keep sharing while they run, and say how old the answer is", async () => {
    vi.useFakeTimers({ now: new Date("2026-12-26T12:00:00Z") });
    answer = async () => json(["n1"]);
    render(
      <>
        <Nodes name="slow" />
        <Nodes name="fast" every={25_000} />
      </>,
    );
    await passes(0);
    expect(calls).toHaveLength(1);
    await passes(60_000); // fast asked at 25 s and 50 s; slow takes the one from 50 s
    expect(calls).toHaveLength(3);
    expect(polls.slow!.updatedAt?.toISOString()).toBe("2026-12-26T12:00:50.000Z");
  });

  it("stop the request only when the last one leaves", async () => {
    let signal: AbortSignal | undefined | null;
    answer = (_url, init) => {
      signal = init.signal;
      return new Promise((_, reject) => init.signal?.addEventListener("abort", () => reject(new DOMException("stopped", "AbortError"))));
    };
    const one = render(<Nodes name="a" />);
    const two = render(<Nodes name="b" />);
    expect(calls).toHaveLength(1);
    one.unmount();
    await act(async () => {});
    expect(signal!.aborted).toBe(false);
    two.unmount();
    await act(async () => {});
    expect(signal!.aborted).toBe(true);
    // Nobody inherits the stopped request.
    answer = async () => json(["fresh"]);
    render(<Nodes name="c" />);
    expect(await screen.findByText("c: fresh")).toBeTruthy();
  });

  it("ask again after a write, however recent the answer", async () => {
    let n = 1;
    answer = async (_url, init) => (init.method === "POST" ? json({}) : json([`v${n}`]));
    render(<Nodes name="a" />);
    expect(await screen.findByText("a: v1")).toBeTruthy();
    n = 2;
    await apiFetch("POST", "/v1/nodes", {});
    render(<Nodes name="b" />);
    expect(await screen.findByText("b: v2")).toBeTruthy();
  });

  it("ask again when a person does", async () => {
    let n = 1;
    answer = async () => json([`v${n}`]);
    render(<Nodes name="a" />);
    expect(await screen.findByText("a: v1")).toBeTruthy();
    n = 2;
    act(() => polls.a!.refresh());
    expect(await screen.findByText("a: v2")).toBeTruthy();
  });

  it("share a refusal only with who was waiting for it", async () => {
    answer = async () => json({ title: "forbidden", detail: "not you" }, 403);
    render(<Nodes name="a" />);
    expect(await screen.findByText(/a: .*not you/)).toBeTruthy();
    answer = async () => json(["n1"]);
    render(<Nodes name="b" />);
    expect(await screen.findByText("b: n1")).toBeTruthy();
  });

  it("leave a one-off read alone: it always asks", async () => {
    answer = async () => json(["n1"]);
    render(<Nodes name="a" />);
    await screen.findByText("a: n1");
    await apiList("/v1/nodes", new AbortController().signal);
    await apiList("/v1/nodes");
    expect(calls).toHaveLength(3);
  });
});

describe("a lost connection", () => {
  it("keeps the last known data, and catches up at once when it's back", async () => {
    vi.useFakeTimers();
    answer = async () => json(["n1"]);
    render(
      <>
        <Nodes name="slow" every={40_000} />
        <Nodes name="fast" every={5_000} path="/v1/x" />
      </>,
    );
    await passes(0);
    answer = async () => {
      throw new TypeError("Failed to fetch");
    };
    await passes(41_000);
    expect(connectionLost()).toBe(true);
    expect(screen.getByText("slow: n1")).toBeTruthy();
    answer = async () => json(["n2"]);
    await passes(40_000); // fast is back within its 40 s back-off; slow doesn't wait out its own 60 s
    expect(connectionLost()).toBe(false);
    expect(screen.getByText("slow: n2")).toBeTruthy();
  });

  it("is shown where there's nothing to keep", async () => {
    answer = async () => {
      throw new TypeError("Failed to fetch");
    };
    render(<Nodes name="a" />);
    expect(await screen.findByText("a: Can't reach Serendip.")).toBeTruthy();
  });
});

describe("a page that fails", () => {
  const quiet = () => vi.spyOn(console, "error").mockImplementation(() => {});
  const entry = (src: string) => `<html><head><script type="module" src="${src}"></script></head></html>`;
  const page = (load: () => Promise<() => null>, reload: () => void) => {
    const Page = lazyNamed(load, reload);
    return (
      <>
        <nav>the menu</nav>
        <ErrorBoundary at="/x">
          <Suspense fallback="loading">
            <Page />
          </Suspense>
        </ErrorBoundary>
      </>
    );
  };
  const gone = () => Promise.reject(new TypeError("Failed to fetch dynamically imported module"));

  it("keeps the menu, and starts afresh somewhere else", () => {
    quiet();
    const Broken = () => {
      throw new Error("x is undefined");
    };
    const at = (path: string, child: React.ReactNode) => (
      <>
        <nav>the menu</nav>
        <ErrorBoundary at={path}>{child}</ErrorBoundary>
      </>
    );
    const { rerender } = render(at("/a", <Broken />));
    expect(screen.getByText("the menu")).toBeTruthy();
    expect(screen.getByText("This page stopped working")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reload the page" })).toBeTruthy();
    rerender(at("/b", <p>fine</p>));
    expect(screen.getByText("fine")).toBeTruthy();
  });

  it("reloads once after an upgrade, never in a loop", async () => {
    quiet();
    document.head.innerHTML = '<script type="module" src="/assets/index-old.js"></script>';
    answer = async () => new Response(entry("/assets/index-new.js"));
    const reload = vi.fn();
    render(page(gone, reload));
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    // The same again, as if the reload had changed nothing: it says so instead.
    cleanup();
    render(page(gone, reload));
    expect(await screen.findByText("This page couldn't be loaded")).toBeTruthy();
    expect(reload).toHaveBeenCalledTimes(1);
    expect(screen.getByText("the menu")).toBeTruthy();
  });

  it.each([
    ["the build is the same", async () => new Response(entry("/assets/index-old.js"))],
    ["Serendip can't be reached", async () => Promise.reject(new TypeError("Failed to fetch"))],
    ["the server answers an error", async () => new Response("", { status: 503 })],
  ])("doesn't reload when %s", async (_why, serve) => {
    quiet();
    document.head.innerHTML = '<script type="module" src="/assets/index-old.js"></script>';
    answer = serve;
    const reload = vi.fn();
    render(page(gone, reload));
    expect(await screen.findByText("This page couldn't be loaded")).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
  });
});
