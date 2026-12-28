/** The colours a person chose: the computer's setting unless they said otherwise. public/theme.js applies it before the first paint. */
export type Theme = "system" | "light" | "dark";
const KEY = "serendip-theme";
const known = (v: unknown): Theme => (v === "light" || v === "dark" ? v : "system");

export function chosenTheme(): Theme {
  try {
    return known(localStorage.getItem(KEY));
  } catch {
    return "system"; // the browser keeps nothing for this site
  }
}

function apply(theme: Theme) {
  if (theme === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = theme;
}

export function chooseTheme(theme: Theme) {
  apply(theme);
  try {
    if (theme === "system") localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, theme);
  } catch {
    // It holds until the page is loaded again.
  }
}

/** Another tab's choice reaches this one too. Answers how to stop. */
export function followOtherTabs(changed: (theme: Theme) => void): () => void {
  const on = (e: StorageEvent) => {
    if (e.key !== KEY && e.key !== null) return; // null: everything was cleared
    const theme = known(e.newValue);
    apply(theme);
    changed(theme);
  };
  window.addEventListener("storage", on);
  return () => window.removeEventListener("storage", on);
}

/** What draws its own colours (the terminal) hears of every change: the choice's, and the computer's. Answers how to stop. */
export function onColours(changed: () => void): () => void {
  const dark = typeof window.matchMedia === "function" ? window.matchMedia("(prefers-color-scheme: dark)") : undefined;
  dark?.addEventListener("change", changed);
  const seen = new MutationObserver(changed);
  seen.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
  return () => {
    dark?.removeEventListener("change", changed);
    seen.disconnect();
  };
}
