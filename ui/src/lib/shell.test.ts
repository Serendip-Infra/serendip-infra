// Spec 035 T033: a terminal's requests, and what makes xterm fit the CSP.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import xterm from "../../node_modules/@xterm/xterm/lib/xterm.mjs?raw";
import { fixXterm } from "../../scripts/xterm.ts";
import { joinShell } from "./shell";
import { strictDocument } from "./strictDocument";

const bytes = (s: string) => new TextEncoder().encode(s);
const b64 = (s: string) => btoa(s);

let posts: Array<{ part: string; body: any }>;
let answer: (part: string, body: any) => Response | Promise<Response>;
let out: ReadableStreamDefaultController<Uint8Array>;
let left: AbortController;
const line = (o: object) => out.enqueue(bytes(`${JSON.stringify(o)}\n`));
const done = () => new Response(null, { status: 204 });
const problem = (status: number) => new Response(JSON.stringify({ title: "no", status }), { status });
const flush = () => vi.advanceTimersByTimeAsync(0);

beforeEach(() => {
  vi.useFakeTimers();
  posts = [];
  answer = done;
  left = new AbortController();
  const body = new ReadableStream<Uint8Array>({ start: (c) => void (out = c) });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const part = url.split("/").pop()!;
      if (part === "output") {
        init.signal!.addEventListener("abort", () => out.error(new DOMException("", "AbortError")));
        return new Response(body);
      }
      expect((init.headers as Record<string, string>)["X-Serendip-Csrf"]).toBe("1");
      posts.push({ part, body: JSON.parse(init.body as string) });
      return answer(part, posts.at(-1)!.body);
    }),
  );
});
afterEach(() => {
  left.abort();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});
const join = (write: (b: Uint8Array) => Promise<void> | void = () => {}) => joinShell("d1", "s1", { size: () => ({ cols: 80, rows: 24 }), write }, left.signal);
const inputs = () => posts.filter((p) => p.part === "input").map((p) => p.body);

describe("a terminal's requests", () => {
  it("send what's typed one at a time, in order, and what came meanwhile together", async () => {
    const answers: Array<(r: Response) => void> = [];
    answer = () => new Promise((r) => answers.push(r));
    const s = join();
    for (const k of "ls\r") s.type(bytes(k), false);
    await flush();
    expect(inputs()).toEqual([{ seq: 1, data: b64("l") }]);
    answers[0]!(done());
    await flush();
    expect(inputs().slice(1)).toEqual([{ seq: 2, data: b64("s\r") }]);
  });

  it("mark what the screen answered by itself, without changing the order", async () => {
    const answers: Array<(r: Response) => void> = [];
    answer = () => new Promise((r) => (answers.length === 0 ? answers.push(r) : r(done())));
    const s = join();
    s.type(bytes("a"), false);
    s.type(bytes("b"), false);
    s.type(bytes("\x1b[1;1R"), true);
    s.type(bytes("c"), false);
    await flush();
    answers[0]!(done());
    await flush();
    expect(inputs()).toEqual([
      { seq: 1, data: b64("a") },
      { seq: 2, data: b64("b") },
      { seq: 3, data: b64("\x1b[1;1R"), answer: true },
      { seq: 4, data: b64("c") },
    ]);
  });

  it("cut a long paste", async () => {
    join().type(new Uint8Array(70_000).fill(120), false);
    await flush();
    expect(inputs().map((i) => [i.seq, atob(i.data).length])).toEqual([[1, 32768], [2, 32768], [3, 4464]]);
  });

  it("are sent again with the same number when no answer came, or the program takes nothing now", async () => {
    const said = [() => Promise.reject(new TypeError("network")), () => problem(502), () => problem(409), done];
    answer = () => said.shift()!();
    join().type(bytes("x"), false);
    await vi.advanceTimersByTimeAsync(3_100);
    expect(inputs()).toEqual(Array(4).fill({ seq: 1, data: b64("x") }));
  });

  it("send the size now and then, though it's the same", async () => {
    join();
    await vi.advanceTimersByTimeAsync(41_000);
    expect(posts).toEqual([1, 2].map((seq) => ({ part: "size", body: { seq, cols: 80, rows: 24 } })));
  });
});

describe("a terminal's end", () => {
  it("is the server's reason, after all of the output", async () => {
    const shown: number[] = [];
    const s = join((b) => void shown.push(...b));
    line({ output: btoa("\xff\x00ok") });
    line({ end: "idle", message: "Nothing was typed for 10 minutes." });
    expect(await s.ended).toEqual({ reason: "idle", message: "Nothing was typed for 10 minutes." });
    expect(shown).toEqual([255, 0, 111, 107]);
    s.type(bytes("x"), false);
    s.resized();
    await flush();
    expect(posts).toEqual([]);
  });

  it("is a lost connection when the output stops without a word", async () => {
    const s = join();
    out.close();
    expect((await s.ended).reason).toBe("lost");
  });

  it("comes when nothing gets through any more", async () => {
    answer = () => Promise.reject(new TypeError("network"));
    const s = join();
    await vi.advanceTimersByTimeAsync(70_000);
    expect((await s.ended).reason).toBe("lost");
  });

  it("leaves a refused key's reason to the output", async () => {
    answer = () => problem(410);
    const s = join();
    s.type(bytes("x"), false);
    await vi.advanceTimersByTimeAsync(20_000);
    line({ end: "notPermitted", message: "You need a role." });
    expect((await s.ended).reason).toBe("notPermitted");
    expect(inputs()).toHaveLength(1);
  });

  it("waits for a screen that's behind", async () => {
    let caughtUp = () => {};
    const shown: number[] = [];
    join((b) => (shown.push(b.length), new Promise((r) => (caughtUp = r))));
    line({ output: b64("one") });
    line({ output: b64("three") });
    await flush();
    expect(shown).toEqual([3]);
    caughtUp();
    await flush();
    expect(shown).toEqual([3, 5]);
  });
});

describe("xterm within the CSP", () => {
  it("is corrected in both places, and another version stops the build", () => {
    const fixed = fixXterm(xterm);
    expect(fixed).not.toBe(xterm);
    expect(() => fixXterm(fixed)).toThrow("expected exactly one");
  });

  it("gets style sheets that aren't elements, and gives them back", () => {
    class Sheet {
      css = "";
      replaceSync(css: string) {
        this.css = css;
      }
    }
    vi.stubGlobal("CSSStyleSheet", Sheet);
    Object.defineProperty(document, "adoptedStyleSheets", { value: [], writable: true, configurable: true });
    const doc = strictDocument();
    const style = doc.createElement("style");
    style.textContent = ".a{}";
    expect(style.tagName).toBe("I");
    expect((document.adoptedStyleSheets as unknown as Sheet[]).map((s) => s.css)).toEqual([".a{}"]);
    style.remove();
    expect(document.adoptedStyleSheets).toEqual([]);
    const span = doc.createElement("span");
    span.setAttribute("style", "color: red");
    expect(span.style.color).toBe("red");
  });
});
