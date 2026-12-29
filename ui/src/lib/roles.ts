// A custom role's permissions as text to edit, one action a line (spec 035
// T035). The server checks them; this only says early what matches nothing.
import type { Permission } from "../api/types";
import { matches } from "./permissions";

/** GET /v1/authorization/actions: data ones go in a role's dataActions. */
export interface ActionInfo {
  name: string;
  data?: boolean;
}

export type BlockText = Record<keyof Permission, string>;

const lines = (text: string) => [...new Set(text.split(/[\s,]+/).filter(Boolean))];

export const blockText = (p: Permission): BlockText => ({
  actions: (p.actions ?? []).join("\n"),
  notActions: (p.notActions ?? []).join("\n"),
  dataActions: (p.dataActions ?? []).join("\n"),
  notDataActions: (p.notDataActions ?? []).join("\n"),
});

/** The block a role's document has. Empty lists are left out, as the server does. */
export function blockOf(t: BlockText): Permission {
  const out: Permission = {};
  for (const key of ["actions", "notActions", "dataActions", "notDataActions"] as const) {
    const list = lines(t[key]);
    if (list.length > 0) out[key] = list;
  }
  return out;
}

/** The block with one more action, in the list it belongs to. */
export function withAction(t: BlockText, a: ActionInfo): Partial<BlockText> {
  const key = a.data ? "dataActions" : "actions";
  return { [key]: [...lines(t[key]), a.name].join("\n") };
}

/**
 * What's written that matches no action there is: a typing mistake, most
 * likely. What a built-in role leaves out is no mistake: some of it is
 * never offered to people, such as what a machine's agent does.
 */
export function noSuchAction(p: Permission, known: ActionInfo[], leftOut: ReadonlySet<string> = new Set()): string[] {
  const none = (list: string[] | undefined, data: boolean) => (list ?? []).filter((x) => !known.some((a) => Boolean(a.data) === data && matches(x, a.name)));
  return [...none(p.actions, false), ...none(p.notActions, false).filter((x) => !leftOut.has(x)), ...none(p.dataActions, true), ...none(p.notDataActions, true)];
}

/** "serendip/components/logs/read" is "components/logs/read" in a list where all begin alike. */
export const shortAction = (name: string) => name.replace(/^serendip\//, "");
