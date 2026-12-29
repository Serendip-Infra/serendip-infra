import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ApiEquivalent, formatRequest } from "./ApiEquivalent";
import { SafeLink } from "./Data";
import { ReconciliationPath } from "./ReconciliationPath";
import { conditionKind, ReadyStatus, StatusText } from "./Status";
import { match } from "../lib/router";
import { logTime, LogView } from "./LogView";

afterEach(cleanup);

describe("StatusText", () => {
  it.each(["ok", "progress", "warn", "error", "unknown"] as const)("renders a word, not just colour (%s)", (kind) => {
    render(<StatusText kind={kind}>Word</StatusText>);
    const el = screen.getByText("Word");
    expect(el.className).toContain(`status--${kind}`);
    expect(el.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  });

  it("says when nothing has been reconciled", () => {
    render(<ReadyStatus conditions={undefined} />);
    expect(screen.getByText("Not reconciled yet")).toBeTruthy();
  });
});

describe("conditionKind", () => {
  const c = (status: "True" | "False" | "Unknown", reason?: string) => ({ type: "Ready", status, lastTransitionTime: "", ...(reason ? { reason } : {}) });
  it.each([
    [c("True", "Deployed"), "ok"],
    [c("False", "Progressing"), "progress"],
    [c("False", "WaitingForApplication"), "progress"],
    [c("False", "DeployFailed"), "error"],
    [c("False", "RouteRejected"), "error"],
    [c("False", "SomethingNew"), "warn"],
    [c("Unknown"), "unknown"],
  ] as const)("%o is %s", (cond, want) => {
    expect(conditionKind(cond)).toBe(want);
  });
});

describe("ApiEquivalent", () => {
  it("shows method, path and body, never a credential", () => {
    const text = formatRequest({ method: "POST", path: "/v1/applications", body: { metadata: { name: "storefront" } } });
    expect(text).toContain("POST /v1/applications");
    expect(text).toContain('"name": "storefront"');
    expect(text).not.toMatch(/authorization|bearer|cookie|csrf/i);
    render(<ApiEquivalent request={{ method: "GET", path: "/v1/components/x" }} />);
    expect(document.body.textContent).not.toMatch(/authorization|bearer|cookie/i);
  });
});

describe("SafeLink", () => {
  it.each([
    ["http://web.localhost:30080/", true],
    ["https://example.com/a", true],
    ["javascript:alert(1)", false],
    ["data:text/html,<script>alert(1)</script>", false],
    ["/relative/path", false],
    ["vbscript:msgbox", false],
  ])("%s links: %s", (href, linked) => {
    const { container } = render(<SafeLink href={href} />);
    const a = container.querySelector("a");
    expect(Boolean(a)).toBe(linked);
    if (a) expect(a.getAttribute("rel")).toContain("noopener");
    expect(container.textContent).toBe(href);
  });
});

describe("ReconciliationPath", () => {
  it("names each stage's state for screen readers", () => {
    render(
      <ReconciliationPath
        label="Reconciliation"
        stages={[
          { label: "Saved", state: "done" },
          { label: "Deployed", state: "active", detail: "1 of 1 starting" },
        ]}
      />,
    );
    expect(screen.getByRole("list", { name: "Reconciliation" }).textContent).toContain("Deployed: in progress");
  });
});

describe("match", () => {
  it.each([
    ["/applications/:id", "/applications/abc", { id: "abc" }],
    ["/applications/:id", "/applications/a%20b", { id: "a b" }],
    ["/applications/:id", "/applications", null],
    ["/applications/:id/components/:cid", "/applications/a/components/b", { id: "a", cid: "b" }],
    ["/", "/", {}],
  ])("%s ~ %s", (pattern, path, want) => {
    expect(match(pattern, path)).toEqual(want);
  });
});

describe("LogView", () => {
  it("shows a line's time in local time, like the charts, with the UTC timestamp as its title", () => {
    const time = "2026-11-14T14:37:53.411Z";
    render(<LogView lines={[{ time, instance: "i1", line: "hello" }]} label="Logs" />);
    const el = screen.getByText(logTime(time));
    expect(el.getAttribute("title")).toBe(time);
    const local = new Date(time).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", fractionalSecondDigits: 3 });
    expect(logTime(time)).toBe(local);
  });

  const many = (n: number, from = 0) => Array.from({ length: n }, (_, i) => ({ time: "2026-11-14T14:37:53.411Z", instance: "i1", line: `line ${from + i}` }));
  const drawn = () => [...document.querySelectorAll(".log-text")].map((x) => x.textContent);

  it("draws only the lines in view, newest at the end", () => {
    render(<LogView lines={many(5_000)} label="Logs" newestLast />);
    expect(drawn().length).toBeLessThan(100);
    expect(drawn().at(-1)).toBe("line 4999");
  });

  it("starts at the top when the newest come first, and draws what's scrolled to", () => {
    render(<LogView lines={many(5_000)} label="Logs" />);
    expect(drawn()[0]).toBe("line 0");
    const box = screen.getByRole("log");
    box.scrollTop = 20 * 2_000;
    fireEvent.scroll(box);
    expect(drawn()).toContain("line 2000");
    expect(drawn()).not.toContain("line 0");
    expect(drawn().length).toBeLessThan(100);
  });

  it("names instances by what tells them apart, and not at all when there's one", () => {
    const from = (instance: string, line: string) => ({ time: "2026-11-14T14:37:53.411Z", instance, line });
    const { rerender } = render(<LogView lines={[from("web-57f8-5bxtp", "a")]} label="Logs" />);
    expect(screen.queryByText(/5bxtp/)).toBeNull();
    rerender(<LogView lines={[from("web-57f8-5bxtp", "a"), from("web-57f8-x2k4q", "b")]} label="Logs" />);
    expect(screen.getByText("5bxtp").getAttribute("title")).toBe("web-57f8-5bxtp");
    rerender(<LogView lines={[from("api api-1-x", "a"), from("web web-1-a", "b"), from("web web-1-b", "c")]} label="Logs" />);
    for (const name of ["api", "web a", "web b"]) expect(screen.getByText(name)).toBeTruthy();
  });

  it("keeps a line's own row as older ones are dropped", () => {
    const lines = many(5_000);
    const { rerender } = render(<LogView lines={lines} label="Logs" following newestLast />);
    const row = screen.getByText("line 4990").closest(".log-line");
    rerender(<LogView lines={[...lines.slice(3), ...many(3, 5_000)]} label="Logs" following newestLast />);
    expect(screen.getByText("line 4990").closest(".log-line")).toBe(row);
    expect(drawn().at(-1)).toBe("line 5002");
  });

  it("keeps a time it can't read as it came, and shows nothing for none", () => {
    expect(logTime("not a time")).toBe("not a time");
    expect(logTime(undefined)).toBe("");
  });
});
