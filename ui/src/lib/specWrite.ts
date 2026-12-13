// Writing a resource's spec from a form (spec 036 T013). The store keeps
// one resourceVersion for spec and status together, so a Deployment that's
// rolling, or any resource a reconciler is reporting on, gets a new version
// while its form is open, though nobody changed what the form edits. A
// plain PUT then answers 409 "someone changed this". On a 409, putSpec
// reads the resource again: when its spec is still the one the form
// opened, it sends the same change once more on the fresh version.
// Otherwise someone did change it, and the 409 stands.
import { ApiError, apiFetch } from "../api/client";

interface Versioned<S> {
  metadata: { resourceVersion?: number };
  spec: S;
}

/** Whether two specs, as the server sent them, are the same. Its JSON is in a fixed order. */
const sameSpec = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** PUTs opened with spec in place of its own, retrying once past a status-only change. */
export async function putSpec<S, T extends Versioned<S>>(path: string, opened: T, spec: S): Promise<T> {
  try {
    return await apiFetch<T>("PUT", path, { ...opened, spec });
  } catch (err) {
    if (!(err instanceof ApiError) || err.status !== 409) throw err;
    const fresh = await apiFetch<T>("GET", path);
    if (!sameSpec(fresh.spec, opened.spec)) throw err;
    return await apiFetch<T>("PUT", path, { ...fresh, spec });
  }
}
