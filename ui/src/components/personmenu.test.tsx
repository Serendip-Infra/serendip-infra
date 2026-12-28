// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import first from "../../public/theme.js?raw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { onColours } from "../lib/theme";
import { PersonMenu } from "./PersonMenu";

const root = document.documentElement;
const clear = () => {
  localStorage.clear();
  delete root.dataset.theme;
};
beforeEach(clear);
afterEach(() => {
  cleanup();
  clear();
});
const open = (onSignOut = () => {}) => {
  render(<PersonMenu person="ana" onSignOut={onSignOut} />);
  fireEvent.click(screen.getByRole("button", { name: /ana$/ }));
};
const pressed = () => screen.getAllByRole("button", { pressed: true }).map((b) => b.textContent);

describe("the person's menu", () => {
  it("keeps the theme chosen, and forgets it for the computer's", () => {
    open();
    expect(pressed()).toEqual(["System"]);
    fireEvent.click(screen.getByRole("button", { name: "Dark" }));
    expect([root.dataset.theme, localStorage.getItem("serendip-theme"), pressed()]).toEqual(["dark", "dark", ["Dark"]]);
    fireEvent.click(screen.getByRole("button", { name: "System" }));
    expect([root.dataset.theme, localStorage.getItem("serendip-theme")]).toEqual([undefined, null]);
  });
  it("follows another tab", () => {
    open();
    act(() => void window.dispatchEvent(new StorageEvent("storage", { key: "serendip-theme", newValue: "light" })));
    expect([root.dataset.theme, pressed()]).toEqual(["light", ["Light"]]);
  });
  it("closes with Escape, back on its button, and signs out", () => {
    const out = vi.fn();
    open(out);
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(out).toHaveBeenCalledOnce();
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    expect(screen.queryByText("Sign out")).toBeNull();
    expect(document.activeElement?.getAttribute("aria-expanded")).toBe("false");
  });
  it("works where the browser keeps nothing", () => {
    const no = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("denied");
    });
    open();
    fireEvent.click(screen.getByRole("button", { name: "Dark" }));
    expect(root.dataset.theme).toBe("dark");
    no.mockRestore();
  });
  it("is applied by the page's first script, which takes only what it knows", () => {
    const run = new Function(first);
    localStorage.setItem("serendip-theme", "pink");
    run();
    expect(root.dataset.theme).toBeUndefined();
    localStorage.setItem("serendip-theme", "dark");
    run();
    expect(root.dataset.theme).toBe("dark");
  });
  it("tells what draws its own colours", async () => {
    const changed = vi.fn();
    const stop = onColours(changed);
    root.dataset.theme = "dark";
    await vi.waitFor(() => expect(changed).toHaveBeenCalledOnce());
    stop();
  });
});
