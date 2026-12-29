// Whether the console reaches Serendip at all (spec 035 item 45). A lost
// connection is said once, at the top of the page, while the last known
// data stays (usePoll).
let lost = false;
const listeners = new Set<() => void>();

export function setConnectionLost(now: boolean) {
  if (now === lost) return;
  lost = now;
  listeners.forEach((fn) => fn());
}

export const connectionLost = () => lost;

export function onConnection(fn: () => void): () => void {
  listeners.add(fn);
  return () => void listeners.delete(fn);
}
