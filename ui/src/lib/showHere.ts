import { withQuery } from "./oldAddresses";
import { currentLocation, navigate } from "./router";

/** Changes what the page shows, in its address, so a link or a reload shows the same. "" clears. */
export function showHere(changes: Record<string, string>) {
  const { path, query: q } = currentLocation();
  // An empty env means all of them: without it, the switch's choice is kept.
  for (const [k, v] of Object.entries(changes)) {
    if (v || k === "env") q.set(k, v);
    else q.delete(k);
  }
  navigate(withQuery(path, q), { replace: true });
}
