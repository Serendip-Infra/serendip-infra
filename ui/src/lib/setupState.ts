// App's setup check (spec 033), apart from the wizard's rules in setup.ts,
// so the first load carries only this.
import type { SetupState } from "../api/setup";

/** The states in which the console shows the wizard instead of signing in. */
export function wizardState(s: SetupState | undefined): boolean {
  return s === "notSetUp" || s === "installing" || s === "restoring";
}
