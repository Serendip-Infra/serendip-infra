import { afterEach, expect, it, vi } from "vitest";
import { scrollable } from "./scrollable";

afterEach(() => vi.unstubAllGlobals());

it("is a Tab stop only while it scrolls and nothing in it is one", () => {
  let look = () => {};
  vi.stubGlobal("ResizeObserver", class { constructor(f: () => void) { look = f; } observe() {} disconnect() {} });
  const box = document.createElement("div");
  box.innerHTML = "<table></table>";
  let wide = 900;
  Object.defineProperty(box, "scrollWidth", { get: () => wide });
  Object.defineProperty(box, "clientWidth", { value: 390 });
  scrollable(box);
  look();
  expect(box.getAttribute("tabindex")).toBe("0");
  box.innerHTML = '<a href="/x">x</a>';
  look();
  expect(box.hasAttribute("tabindex")).toBe(false);
  box.innerHTML = "<table></table>";
  wide = 390;
  look();
  expect(box.hasAttribute("tabindex")).toBe(false);
});
