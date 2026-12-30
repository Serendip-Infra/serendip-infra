// Small shared pieces of spec 035's design system (ui/DESIGN.md).
import { useEffect, useState, type ReactNode } from "react";
import { Icon } from "./Icon";

/** Expand holds detail that isn't needed at first, opened in place. Never put one inside another. */
export function Expand({ title, open = false, lazy = false, children }: { title: string; open?: boolean; /** What's inside reads something, so it isn't there until it's opened. */ lazy?: boolean; children: ReactNode }) {
  const [opened, setOpened] = useState(open);
  return (
    <details className="expand" open={open} onToggle={(e) => e.currentTarget.open && setOpened(true)}>
      <summary>{title}</summary>
      <div className="expand-body">{(!lazy || opened) && children}</div>
    </details>
  );
}

/** Segmented switches how the same thing is shown, in place. */
export function Segmented<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: Array<{ value: T; label: string }>; onChange: (v: T) => void }) {
  return (
    <div className="segmented" role="group" aria-label={label}>
      {options.map((o) => (
        <button key={o.value} type="button" aria-pressed={o.value === value} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** An environment's name, set apart when it's marked as production. The mark is said too when the name doesn't say it. */
export function EnvironmentName({ name, production }: { name: string; production?: boolean | undefined }) {
  if (!production) return name;
  return (
    <span className="env-production" title="This is production">
      {name}
      {name !== "production" && <span className="visually-hidden"> (production)</span>}
    </span>
  );
}

export type ActorKind = "person" | "agent" | "serendip" | "other";

/** Initials beside a name: a person's are round, an agent's and Serendip's square. The name itself is always written too. */
export function Initials({ name, kind }: { name: string; kind: ActorKind }) {
  const words = name.split(/[\s._@-]+/).filter(Boolean);
  const text = kind === "agent" ? "AI" : kind === "serendip" ? "S" : ((words[0]?.[0] ?? "?") + (words[1]?.[0] ?? words[0]?.[1] ?? "")).toUpperCase();
  return (
    <span className={kind === "agent" || kind === "serendip" ? `initials initials--${kind}` : "initials"} aria-hidden="true">
      {text}
    </span>
  );
}

/** Copies text, and says so. */
export function copyText(text: string, done: string) {
  // Without HTTPS a browser has no clipboard at all.
  const copied = navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject(new Error("no clipboard"));
  void copied.then(
    () => say(done),
    () => say("The browser didn't allow copying"),
  );
}

const listeners = new Set<(text: string) => void>();

/** Says something once, briefly, at the bottom of the page: "Saved". Never for a problem, which stays on the page. */
export function say(text: string) {
  listeners.forEach((fn) => fn(text));
}

/** Toast shows what say() was given, for four seconds. The frame holds one. */
export function Toast() {
  const [shown, setShown] = useState<{ text: string; n: number }>();
  useEffect(() => {
    const fn = (text: string) => setShown((s) => ({ text, n: (s?.n ?? 0) + 1 }));
    listeners.add(fn);
    return () => void listeners.delete(fn);
  }, []);
  useEffect(() => {
    if (!shown) return;
    const id = setTimeout(() => setShown(undefined), 4_000);
    return () => clearTimeout(id);
  }, [shown]);
  return (
    <div aria-live="polite" className="toasts">
      {shown && (
        <div className="toast" key={shown.n}>
          <Icon name="check" size={16} />
          {shown.text}
        </div>
      )}
    </div>
  );
}
