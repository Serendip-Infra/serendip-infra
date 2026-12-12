// Honest topology wording (constitution 6). More machines never claims
// high availability: what each layer survives is GET /v1/availability's
// answer (spec 031), shown on the Nodes page.
export function topologySentence(nodeCount: number): string {
  if (nodeCount <= 1) return "Single node. Nothing protects this install from a node failure.";
  return `${nodeCount} nodes in the cluster. More machines alone don't make it survive losing one: see Nodes for what each layer survives.`;
}

/** The plain fact, for the Overview; the banner carries the warning. */
export function nodeCountSentence(nodeCount: number): string {
  if (nodeCount === 0) return "No nodes registered yet.";
  return nodeCount === 1 ? "1 node registered." : topologySentence(nodeCount);
}

export function isSingleNode(nodeCount: number): boolean {
  return nodeCount <= 1;
}
