import { useId, useRef, useState, type KeyboardEvent } from "react";
import { apiList } from "../api/client";
import type { Application, Component, Project } from "../api/types";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { applicationPath, componentPath, projectPath, type Place } from "../lib/addresses";
import { entryPath, kindOf, menus, settingsTabs, type MenuKind } from "../lib/menus";
import { action, peopleActions } from "../lib/permissions";
import { ownerOf } from "../lib/pipeline";
import { navigate } from "../lib/router";
import { useModal } from "./Dialog";

interface Item {
  label: string;
  /** Where it is, to tell two of one name apart. */
  hint: string;
  to: string;
}

/** Pages that are in no menu: lists across all Projects, and the settings. */
const more: Item[] = [
  { label: "All app groups", hint: "Platform", to: "/applications" },
  { label: "All secrets", hint: "Platform", to: "/secrets" },
  { label: "All volumes", hint: "Platform", to: "/volumes" },
  { label: "Backup vaults", hint: "Platform", to: "/volumes?tab=vaults" },
  { label: "Access control", hint: "The whole platform", to: "/access?scope=/" },
  { label: "Your account", hint: "You", to: "/account" },
  { label: "Notifications", hint: "Settings", to: "/settings/notifications" },
  { label: "AI", hint: "Settings", to: "/settings/ai" },
  { label: "Secrets settings", hint: "Settings", to: "/settings/secrets" },
  { label: "Domain and certificates", hint: "Settings", to: "/settings/domain" },
  { label: "Protection", hint: "Settings", to: "/settings/protection" },
  { label: "Platform services", hint: "Settings", to: "/settings/platform" },
];

const most = 10;

/** The items that hold every word typed, those that start with it first. */
export function search(items: Item[], text: string): Item[] {
  const words = text.toLowerCase().split(/\s+/).filter(Boolean);
  const rank = (i: Item) => (words[0] && i.label.toLowerCase().startsWith(words[0]) ? 0 : 1);
  return items.filter((i) => words.every((w) => `${i.label} ${i.hint}`.toLowerCase().includes(w))).sort((a, b) => rank(a) - rank(b));
}

/**
 * QuickMenu (Ctrl+K) goes to any page, Project, app or common action by
 * typing (spec 035 item 44). It lists only what the caller can read.
 */
export function QuickMenu({ place, opens, onClose }: { place: Place | undefined; opens: (path: string) => boolean; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  useModal(ref);
  const id = useId();
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "quick-projects");
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 60_000, "quick-apps");
  const comps = usePoll((s) => apiList<Component>("/v1/components", s), 60_000, "quick-comps");
  const root = usePermissions({});
  const here = usePermissions(place ? { kind: "Project", id: place.project } : {});

  const pages = (kind: MenuKind, p: Place | undefined, hint: string): Item[] =>
    [...menus[kind].flat(), ...(settingsTabs[kind]?.slice(1) ?? [])]
      .map((e) => ({ label: e.label, hint, to: entryPath(e, p) }))
      .filter((i) => opens(i.to));
  const nameOf = (list: { metadata: { id: string; name: string } }[] | undefined, id: string) => list?.find((x) => x.metadata.id === id)?.metadata.name ?? "";

  const items: Item[] = [];
  if (place) items.push(...pages(kindOf(place), place, "Here"));
  if (place && here.can(action("Application", "write"))) items.push({ label: "New app", hint: "Create", to: projectPath(place.project, "applications/new") });
  if (root.can(action("Project", "write"))) items.push({ label: "New project", hint: "Create", to: "/projects/new" });
  if (root.can(peopleActions.write)) items.push({ label: "Add a person", hint: "Create", to: "/people/new" });
  for (const p of projects.data ?? []) items.push({ label: p.metadata.name, hint: "Project", to: projectPath(p.metadata.id) });
  const typing = text.trim().includes(" ");
  for (const c of comps.data ?? []) {
    const app = ownerOf(c.metadata, "Application");
    const owner = apps.data?.find((a) => a.metadata.id === app);
    const project = owner && ownerOf(owner.metadata, "Project");
    if (!app || !project) continue;
    // Its group only says something when another app here has the same name.
    const twin = comps.data!.some((x) => x !== c && x.metadata.name === c.metadata.name && apps.data!.some((a) => a.metadata.id === ownerOf(x.metadata, "Application") && ownerOf(a.metadata, "Project") === project));
    const hint = [nameOf(projects.data, project), twin && owner.metadata.name].filter(Boolean).join(" / ");
    items.push({ label: c.metadata.name, hint, to: componentPath(project, app, c.metadata.id) });
    // "api logs": a second word reaches one of its pages.
    if (typing) items.push(...pages("component", { project, application: app, component: c.metadata.id, section: "" }, hint).slice(1).map((i) => ({ ...i, label: `${c.metadata.name} ${i.label.toLowerCase()}` })));
  }
  for (const a of apps.data ?? []) {
    const project = ownerOf(a.metadata, "Project");
    if (project) items.push({ label: a.metadata.name, hint: `Group in ${nameOf(projects.data, project)}`, to: applicationPath(project, a.metadata.id) });
  }
  items.push(...pages("platform", undefined, "Platform"), ...more);

  const found = search(items, text).slice(0, most);
  const chosen = Math.min(at, found.length - 1);

  function go(i: Item | undefined) {
    if (!i) return;
    onClose();
    navigate(i.to);
  }
  function keys(e: KeyboardEvent) {
    if (e.key === "ArrowDown") setAt((chosen + 1) % Math.max(1, found.length));
    else if (e.key === "ArrowUp") setAt((chosen - 1 + found.length) % Math.max(1, found.length));
    else if (e.key === "Enter") go(found[chosen]);
    else return;
    e.preventDefault();
  }
  return (
    <dialog
      ref={ref}
      className="dialog quick"
      aria-label="Go to"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => e.target === ref.current && onClose()}
    >
      <input
        className="quick-input"
        role="combobox"
        aria-label="Go to a page, project or app"
        aria-expanded="true"
        aria-controls={id}
        aria-activedescendant={found.length > 0 ? `${id}-${chosen}` : undefined}
        placeholder="Go to a page, project or app"
        autoComplete="off"
        spellCheck={false}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setAt(0);
        }}
        onKeyDown={keys}
      />
      <ul id={id} className="quick-list" role="listbox" aria-label="Results">
        {found.map((i, n) => (
          <li key={`${i.to} ${i.label}`} id={`${id}-${n}`} role="option" aria-selected={n === chosen} className="quick-item" onPointerMove={() => n !== chosen && setAt(n)} onClick={() => go(i)}>
            <span>{i.label}</span>
            <span className="field-hint">{i.hint}</span>
          </li>
        ))}
      </ul>
      {found.length === 0 && (
        <p className="quick-none" role="status">
          Nothing by that name.
        </p>
      )}
    </dialog>
  );
}
