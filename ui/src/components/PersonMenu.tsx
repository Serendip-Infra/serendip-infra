import { useEffect, useId, useRef, useState } from "react";
import { chooseTheme, chosenTheme, followOtherTabs, type Theme } from "../lib/theme";
import { Link } from "../lib/router";
import { Initials, Segmented } from "./Small";

const themes: Array<{ value: Theme; label: string }> = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

export interface LegalLinks {
  privacy?: string | undefined;
  terms?: string | undefined;
}

/** PersonMenu is who is signed in, at the menu's foot: their account, theme, signing out, and the operator's privacy and terms pages. */
export function PersonMenu({ person, links = {}, onSignOut }: { person: string; links?: LegalLinks; onSignOut: () => void }) {
  const [open, setOpen] = useState(false);
  const [theme, setTheme] = useState(chosenTheme);
  const root = useRef<HTMLDivElement>(null);
  const id = useId();

  useEffect(() => followOtherTabs(setTheme), []);
  useEffect(() => {
    if (!open) return;
    root.current?.querySelector<HTMLElement>("a")?.focus();
    const outside = (e: Event) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("focusin", outside);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("focusin", outside);
    };
  }, [open]);

  return (
    <div
      className="person"
      ref={root}
      onKeyDown={(e) => {
        if (e.key !== "Escape" || !open) return;
        e.nativeEvent.stopPropagation(); // the menu around it stays open
        setOpen(false);
        root.current?.querySelector<HTMLElement>("[aria-expanded]")?.focus();
      }}
    >
      {open && (
        <div className="person-menu" id={id}>
          <Link className="menu-item" to="/account" onClick={() => setOpen(false)}>
            Your account
          </Link>
          <div className="person-theme">
            <span aria-hidden="true">Theme</span>
            <Segmented
              label="Theme"
              value={theme}
              options={themes}
              onChange={(v) => {
                chooseTheme(v);
                setTheme(v);
              }}
            />
          </div>
          <button type="button" className="menu-item" onClick={onSignOut}>
            Sign out
          </button>
          {(["privacy", "terms"] as const).map(
            (k) =>
              // The server takes only https addresses; never trusted to be one here.
              links[k]?.startsWith("https://") && (
                <a key={k} className="menu-item" href={links[k]} target="_blank" rel="noopener noreferrer">
                  {k === "privacy" ? "Privacy" : "Terms"}
                </a>
              ),
          )}
        </div>
      )}
      <button type="button" className="person-button" aria-expanded={open} aria-controls={open ? id : undefined} onClick={() => setOpen(!open)} title={person}>
        {person && <Initials name={person} kind="person" />}
        <span className="side-person">
          {person ? <span className="visually-hidden">Signed in as </span> : "Your account"}
          {person}
        </span>
      </button>
    </div>
  );
}
