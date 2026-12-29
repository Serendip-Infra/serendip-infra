/** Leaves the console for another page, in place of this one: Back doesn't return here. */
export function leaveFor(to: string) {
  window.location.replace(to);
}
