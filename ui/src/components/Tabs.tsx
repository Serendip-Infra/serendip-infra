import { Link } from "../lib/router";

/**
 * Tabs are links to sections of one page, kept in the address (?tab=), so
 * a tab can be bookmarked, shared and opened in a new tab like any link.
 * A tab with its own `to` is a sibling page instead (the settings pages).
 */
export function Tabs({ label, base, current, inside = false, tabs }: { label: string; base: string; current: string; /** They choose something within a page that's a tab itself. */ inside?: boolean; tabs: Array<{ id: string; label: string; to?: string }> }) {
  return (
    <nav className={inside ? "segmented segmented--links" : "tabs"} aria-label={label}>
      {tabs.map((t, i) => (
        <Link key={t.id} to={t.to ?? (i === 0 ? base : `${base}?tab=${t.id}`)} aria-current={current === t.id ? "page" : undefined}>
          {t.label}
        </Link>
      ))}
    </nav>
  );
}
