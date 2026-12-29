/**
 * scrollable is the ref of a box that may scroll sideways, such as a table on
 * a phone. While it does, and nothing in it takes the focus, Tab stops at
 * it, so the arrow keys can scroll it. Otherwise it's no stop of its own.
 */
export function scrollable(box: HTMLElement | null) {
  if (!box || typeof ResizeObserver === "undefined") return;
  const look = () => {
    const reach = box.scrollWidth > box.clientWidth && !box.querySelector("a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled)");
    if (reach) box.tabIndex = 0;
    else box.removeAttribute("tabindex");
  };
  const ro = new ResizeObserver(look);
  ro.observe(box);
  for (const inside of box.children) ro.observe(inside);
  return () => ro.disconnect();
}
