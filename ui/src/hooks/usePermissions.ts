// The caller's effective permissions at a scope, fetched once per page and
// refreshed every minute (spec 017 plan.md decision 11).
import { apiFetch } from "../api/client";
import type { PermissionsView, Scope } from "../api/types";
import { allows, scopeParam } from "../lib/permissions";
import { usePoll } from "./usePoll";

export interface Access {
  /** true or false once known; undefined while loading or after an error. */
  can: (action: string, data?: boolean) => boolean | undefined;
  /** They couldn't be read, so can() stays undefined for now. */
  failed?: boolean;
}

/** The same at several scopes at once, by ID: for a menu whose entries each need their own. */
export function usePermissionsAt(scopes: Scope[]): (id: string) => Access["can"] {
  const params = scopes.map(scopeParam);
  const perms = usePoll((s) => Promise.all(params.map((p) => apiFetch<PermissionsView>("GET", `/v1/authorization/permissions?scope=${encodeURIComponent(p)}`, undefined, s))), 60_000, `perms-at-${params.join()}`);
  return (id) => (action, data = false) => {
    const list = perms.data?.[scopes.findIndex((x) => x.id === id)]?.permissions;
    return Array.isArray(list) ? allows(list, action, data) : undefined;
  };
}

export function usePermissions(scope: Scope): Access {
  const param = scopeParam(scope);
  const perms = usePoll(
    (s) => apiFetch<PermissionsView>("GET", `/v1/authorization/permissions?scope=${encodeURIComponent(param)}`, undefined, s),
    60_000,
    `perms-${param}`,
  );
  const list = Array.isArray(perms.data?.permissions) ? perms.data.permissions : undefined;
  return { can: (action, data = false) => (list ? allows(list, action, data) : undefined), failed: !list && perms.error !== undefined };
}
