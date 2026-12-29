import { ApiError } from "../api/client";
import { currentLocation } from "./router";

// Before the server gives the console a secret's value, the person enters
// their password again (spec 035 T054, api/confirm.go). That takes the
// browser away from the page; what was pressed is remembered over the trip,
// never a value.

/** Whether the server's answer is "enter your password again first". */
export const needsPassword = (err: unknown): boolean => err instanceof ApiError && err.type === "urn:serendip:problem:confirm-sign-in";

/** Sends the browser on; a test puts its own here. */
export const leave = { to: (address: string) => window.location.assign(address) };

const key = "serendip.password-again";
/** An older one is from a trip that was given up. */
const freshFor = 5 * 60_000;

/** Goes to the password page, and comes back to this one. */
export function askPassword(pressed: string): void {
  const { path, query } = currentLocation();
  try {
    sessionStorage.setItem(key, JSON.stringify({ pressed, at: Date.now() }));
  } catch {
    // Without it, it's pressed once more on the way back.
  }
  leave.to(`/auth/confirm?return=${encodeURIComponent(query.size > 0 ? `${path}?${query}` : path)}`);
}

/** Whether this was pressed before the trip just made. Says so once. */
export function backFor(pressed: string): boolean {
  try {
    const was = JSON.parse(sessionStorage.getItem(key) ?? "null") as { pressed?: unknown; at?: unknown } | null;
    if (was?.pressed !== pressed) return false;
    sessionStorage.removeItem(key);
    return typeof was.at === "number" && Date.now() - was.at < freshFor;
  } catch {
    return false;
  }
}
