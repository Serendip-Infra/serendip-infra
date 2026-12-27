import { withQuery } from "./oldAddresses";
import { navigate } from "./router";

/** Changes what the page shows, in its address, so a link or a reload shows the same. "" clears. */
export function showHere(changes: Record<string, string>) {
  const q = new URLSearchParams(window.location.search);
  // An empty env means all of them: without it, the switch's choice is kept.
  for (const [k, v] of Object.entries(changes)) {
    if (v || k === "env") q.set(k, v);
    else q.delete(k);
  }
  navigate(withQuery(window.location.pathname, q), { replace: true });
}
