// The design system's shared pieces (spec 035 T002).
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ActionConfirm } from "./ActionConfirm";
import { countOf } from "./Delete";
import { Actions, More } from "./Menu";
import { SidePanel, WithPanel } from "./SidePanel";
import { Expand, Initials, say, Segmented, Toast } from "./Small";
import { LoadingState } from "./States";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("More", () => {
  const items = () => [
    { label: "Delete app", danger: true, onSelect: vi.fn() },
    { label: "Restart", onSelect: vi.fn() },
    { label: "Edit", to: "/edit" },
    { label: "Stop", onSelect: vi.fn(), reason: "Only an Owner can." },
  ];
  const open = () => fireEvent.click(screen.getByRole("button", { name: "More" }));

  it("shows its actions on request, deleting last", () => {
    render(<More items={items()} />);
    expect(screen.queryByRole("menu")).toBeNull();
    open();
    expect(screen.getAllByRole("menuitem").map((i) => i.firstChild?.textContent)).toEqual(["Restart", "Edit", "Stop", "Delete app"]);
  });

  it("works with the keyboard alone, and gives focus back", () => {
    render(<More items={items()} />);
    open();
    const menu = screen.getByRole("menu");
    const [first, second, , last] = screen.getAllByRole("menuitem");
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(document.activeElement).toBe(second);
    fireEvent.keyDown(menu, { key: "End" });
    expect(document.activeElement).toBe(last);
    fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(menu, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "More" }));
  });

  it("keeps an action that can't be used, with why", () => {
    const all = items();
    render(<More items={all} />);
    open();
    const stop = screen.getByRole("menuitem", { name: /Stop/ });
    expect(stop.getAttribute("aria-disabled")).toBe("true");
    expect(within(stop).getByText("Only an Owner can.")).toBeTruthy();
    fireEvent.click(stop);
    expect(all[3]!.onSelect).not.toHaveBeenCalled();
  });

  it("closes on a click elsewhere, and runs what's picked once", () => {
    const all = items();
    render(<More items={all} />);
    open();
    fireEvent.pointerDown(document.body);
    expect(screen.queryByRole("menu")).toBeNull();
    open();
    fireEvent.click(screen.getByRole("menuitem", { name: "Restart" }));
    expect(all[1]!.onSelect).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("isn't there with nothing in it", () => {
    render(<Actions main={<button type="button">Deploy</button>} />);
    expect(screen.getAllByRole("button")).toHaveLength(1);
  });
});

describe("ActionConfirm", () => {
  const props = { label: "Restart web", request: { method: "POST" as const, path: "/v1/x" }, confirm: "Restart", busyLabel: "Restarting…", onDone: () => undefined };

  it("is a dialog that Escape closes", () => {
    const onCancel = vi.fn();
    render(
      <ActionConfirm {...props} onCancel={onCancel}>
        <p>It stops first.</p>
      </ActionConfirm>,
    );
    const d = screen.getByRole("dialog", { name: "Restart web" });
    fireEvent(d, new Event("cancel", { cancelable: true }));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it("is part of the page with inline", () => {
    render(
      <ActionConfirm {...props} inline onCancel={() => undefined}>
        <p>It stops first.</p>
      </ActionConfirm>,
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("group", { name: "Restart web" })).toBeTruthy();
  });
});

describe("SidePanel", () => {
  const show = (at: number) => {
    const onMove = vi.fn();
    const onClose = vi.fn();
    render(
      <WithPanel
        panel={
          <SidePanel label="Alert details" at={at} total={3} onMove={onMove} onClose={onClose} fullPage="/alerts/a2">
            <p>CPU is high</p>
          </SidePanel>
        }
      >
        <p>the list</p>
      </WithPanel>,
    );
    return { onMove, onClose };
  };
  const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;

  it("moves through the list and leads to the full page", () => {
    const { onMove } = show(1);
    expect(screen.getByText("the list")).toBeTruthy();
    expect(screen.getByText("2 of 3")).toBeTruthy();
    fireEvent.click(button("Previous"));
    fireEvent.click(button("Next"));
    expect(onMove.mock.calls).toEqual([[0], [2]]);
    expect(screen.getByRole("link", { name: "Open as a page" }).getAttribute("href")).toBe("/alerts/a2");
  });

  it("stops at both ends, and doesn't guess a place it doesn't know", () => {
    show(0);
    expect(button("Previous").disabled).toBe(true);
    cleanup();
    show(2);
    expect(button("Next").disabled).toBe(true);
    cleanup();
    show(-1);
    expect(button("Previous").disabled && button("Next").disabled).toBe(true);
    expect(screen.queryByText(/ of 3/)).toBeNull();
  });

  it("closes with Escape, but not from under a dialog", () => {
    const { onClose } = show(1);
    const d = document.body.appendChild(document.createElement("dialog"));
    d.setAttribute("open", "");
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    d.remove();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe("small pieces", () => {
  it.each([
    ["Build", 1, "1 build"],
    ["Environment", 2, "2 environments"],
    ["Component", 2, "2 apps"],
    ["BackupPolicy", 2, "2 backup policies"],
    ["SMTPServer", 1, "1 smtp server"],
  ])("counts %s, %d as %s", (kind, n, want) => {
    expect(countOf(kind, n)).toBe(want);
  });

  it("says which view is shown", () => {
    const onChange = vi.fn();
    render(
      <Segmented
        label="Show"
        value="total"
        options={[
          { value: "total", label: "Total" },
          { value: "day", label: "Per day" },
        ]}
        onChange={onChange}
      />,
    );
    expect(screen.getByRole("button", { name: "Total" }).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "Per day" }));
    expect(onChange).toHaveBeenCalledWith("day");
  });

  it.each([
    ["Pat Silva", "person", "PS", "initials"],
    ["pat", "person", "PA", "initials"],
    ["", "other", "?", "initials"],
    ["claude", "agent", "AI", "initials initials--agent"],
    ["reconciler", "serendip", "S", "initials initials--serendip"],
  ] as const)("draws %s (%s) as %s", (name, kind, text, cls) => {
    render(<Initials name={name} kind={kind} />);
    expect(screen.getByText(text).className).toBe(cls);
  });

  it("keeps detail closed until it's asked for", () => {
    render(
      <Expand title="Technical details">
        <p>uid 42</p>
      </Expand>,
    );
    expect((screen.getByText("Technical details").closest("details") as HTMLDetailsElement).open).toBe(false);
  });

  it("says what loads to a screen reader", () => {
    render(<LoadingState what="projects" />);
    expect(screen.getByRole("status").textContent).toBe("Loading projects…");
  });

  it("says a thing once, then goes", () => {
    vi.useFakeTimers();
    const { container } = render(<Toast />);
    act(() => say("Saved"));
    expect(container.textContent).toBe("Saved");
    act(() => vi.advanceTimersByTime(4_100));
    expect(container.textContent).toBe("");
  });
});
