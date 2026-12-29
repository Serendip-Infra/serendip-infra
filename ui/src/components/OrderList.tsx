import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { moveTo, takeFrom, type Order } from "../lib/promotion";
import { Icon } from "./Icon";
import { EnvironmentName } from "./Small";

export interface OrderItem {
  id: string;
  name: string;
  production?: boolean | undefined;
}
export interface Ordered {
  order: Order;
  rows: string[];
}
interface Drag {
  id: string;
  from: Ordered;
  heights: number[];
  startY: number;
  dy: number;
}

/** Where what's dragged lands, counting those whose middle it has passed, and how far each row has moved out of its way. */
export function landing(heights: number[], at: number, dy: number): { index: number; shift: number[] } {
  const top = heights.slice(0, at).reduce((a, h) => a + h, 0) + dy;
  const others = heights.map((h, i) => ({ h, i })).filter((x) => x.i !== at);
  let index = 0;
  let y = 0;
  for (const { h } of others) {
    if (y + h / 2 >= top) break;
    y += h;
    index++;
  }
  return { index, shift: heights.map((_, i) => (i === at ? dy : i < at && i >= index ? heights[at]! : i > at && i <= index ? -heights[at]! : 0)) };
}

/**
 * OrderList is the order versions move through the environments, as a list
 * of stops: drag one by its handle, or press the arrow keys on it, and it
 * takes versions from the one above. What each takes from is a field in its
 * row, which follows the dragging and can be chosen too, as one environment
 * may lead to several.
 */
export function OrderList({ items, value, onChange, disabled = false, actions }: { items: OrderItem[]; /** Absent: there's no order, only the environments. */ value: Ordered | undefined; onChange?: ((v: Ordered) => void) | undefined; disabled?: boolean; actions?: ((id: string) => ReactNode) | undefined }) {
  const list = useRef<HTMLOListElement>(null);
  const [drag, setDrag] = useState<Drag>();
  const [said, setSaid] = useState("");
  const live = useRef<{ drag: Drag; onChange: (v: Ordered) => void } | undefined>(undefined);
  const refocus = useRef<string | undefined>(undefined);
  const can = onChange !== undefined && !disabled && value !== undefined && items.length > 1;
  const nameOf = (id: string) => items.find((i) => i.id === id)?.name ?? "another environment";
  const describe = (v: Ordered, id: string) => `${nameOf(id)}: ${v.rows.indexOf(id) + 1} of ${v.rows.length}. ${v.order[id]!.length > 0 ? `Versions come from ${v.order[id]!.map(nameOf).join(" or ")}.` : "New versions start here."}`;

  // A row that moved keeps the focus on its handle.
  useEffect(() => {
    if (refocus.current) [...(list.current?.querySelectorAll<HTMLElement>("[data-grip]") ?? [])].find((g) => g.dataset.grip === refocus.current)?.focus();
    refocus.current = undefined;
  });

  function start(e: ReactPointerEvent, id: string) {
    if (!can || e.button !== 0 || !list.current) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).focus();
    const first: Drag = { id, from: value!, heights: [...list.current.children].map((r) => r.getBoundingClientRect().height), startY: e.clientY, dy: 0 };
    live.current = { drag: first, onChange: onChange! };
    setDrag(first);
    const move = (ev: PointerEvent) => {
      const d = live.current!.drag;
      const at = d.from.rows.indexOf(id);
      const above = d.heights.slice(0, at).reduce((a, h) => a + h, 0);
      const under = d.heights.slice(at + 1).reduce((a, h) => a + h, 0);
      const now = { ...d, dy: Math.min(under, Math.max(-above, ev.clientY - d.startY)) };
      live.current!.drag = now;
      setDrag(now);
      live.current!.onChange(moveTo(d.from.order, d.from.rows, id, landing(d.heights, at, now.dy).index));
    };
    const end = (undo: boolean) => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", drop);
      window.removeEventListener("pointercancel", cancel);
      window.removeEventListener("keydown", key, true);
      const d = live.current!.drag;
      const at = d.from.rows.indexOf(id);
      const v = undo ? d.from : moveTo(d.from.order, d.from.rows, id, landing(d.heights, at, d.dy).index);
      live.current!.onChange(v);
      live.current = undefined;
      setDrag(undefined);
      setSaid(describe(v, id));
      refocus.current = id;
    };
    const drop = () => end(false);
    const cancel = () => end(true);
    const key = (ev: KeyboardEvent) => {
      if (ev.key !== "Escape") return;
      ev.preventDefault(); // it ends the dragging, not the dialog around it
      ev.stopPropagation();
      end(true);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", drop);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", key, true);
  }
  // Leaving the page while dragging.
  useEffect(() => () => void (live.current && window.dispatchEvent(new Event("pointercancel"))), []);

  function step(id: string, by: number) {
    const to = value!.rows.indexOf(id) + by;
    if (to < 0 || to >= value!.rows.length) return;
    const v = moveTo(value!.order, value!.rows, id, to);
    refocus.current = id;
    onChange!(v);
    setSaid(describe(v, id));
  }

  // While dragging the rows stay where they were in the page, and only look moved.
  const rows = drag?.from.rows ?? value?.rows ?? items.map((i) => i.id);
  const shift = drag && landing(drag.heights, rows.indexOf(drag.id), drag.dy).shift;
  return (
    <>
      <ol className="order" aria-label="Environments" ref={list}>
        {rows.map((id, i) => {
          const item = items.find((x) => x.id === id);
          if (!item) return null;
          const from = value?.order[id] ?? [];
          const place = value?.rows.indexOf(id) ?? i;
          const outside = value !== undefined && from.length === 0 && place > 0;
          const joined = value !== undefined && place > 0 && from.includes(value.rows[place - 1]!);
          const cls = ["order-row", value ? "order-row--stop" : "", joined ? "order-row--joined" : "", drag ? "order-row--moving" : "", drag?.id === id ? "order-row--held" : ""].filter(Boolean).join(" ");
          return (
            <li key={id} className={cls} style={shift ? { transform: `translateY(${shift[i]}px)` } : undefined}>
              <span className="order-name">
                <EnvironmentName name={item.name} production={item.production} />
              </span>
              {value && (
                <span className="order-from">
                  {from.length === 0 && !outside ? (
                    "New versions start here"
                  ) : onChange ? (
                    <>
                      <span aria-hidden="true">from</span>
                      <select className="input" aria-label={`Promote to ${item.name} from`} value={from.join()} disabled={disabled} onChange={(e) => onChange(takeFrom(value.order, value.rows, id, e.target.value))}>
                        {outside && <option value="">Choose one</option>}
                        {from.length > 1 && <option value={from.join()}>{from.map(nameOf).join(" or ")}</option>}
                        {items.filter((o) => o.id !== id).map((o) => (
                          <option key={o.id} value={o.id}>
                            {o.name}
                          </option>
                        ))}
                      </select>
                    </>
                  ) : outside ? (
                    "Nothing can run here yet"
                  ) : (
                    `from ${from.map(nameOf).join(" or ")}`
                  )}
                </span>
              )}
              {actions && <span className="order-actions">{actions(id)}</span>}
              {can && (
                <button
                  type="button"
                  className="order-grip"
                  data-grip={id}
                  aria-label={`Move ${item.name}`}
                  title="Drag to move, or press the up and down arrows"
                  onPointerDown={(e) => start(e, id)}
                  onKeyDown={(e) => {
                    const by = { ArrowUp: -1, ArrowDown: 1 }[e.key];
                    if (!by) return;
                    e.preventDefault();
                    step(id, by);
                  }}
                >
                  <Icon name="grip" size={20} />
                </button>
              )}
            </li>
          );
        })}
      </ol>
      <p className="visually-hidden" role="status">
        {said}
      </p>
    </>
  );
}
