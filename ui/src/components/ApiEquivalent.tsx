// Interface parity made visible (constitution 7, spec 016): the exact request
// a screen sends, so a person, a script or an AI can repeat it. Only method,
// path and JSON body are shown; headers (and so credentials) never are.

export interface ApiRequest {
  method: "GET" | "POST" | "PUT" | "DELETE";
  path: string;
  body?: unknown;
}

/** Several are shown in the order they're sent. */
export function formatRequest(req: ApiRequest | ApiRequest[]): string {
  if (Array.isArray(req)) return req.map(formatRequest).join("\n\n");
  const line = `${req.method} ${req.path}`;
  if (req.body === undefined) return line;
  return `${line}\nContent-Type: application/json\n\n${JSON.stringify(req.body, null, 2)}`;
}

/** summary names it when it isn't the screen's own request (what Apply would send). */
export function ApiEquivalent({ request, open = false, summary = Array.isArray(request) && request.length > 1 ? "Same requests through the API" : "Same request through the API" }: { request: ApiRequest | ApiRequest[]; open?: boolean; summary?: string }) {
  return (
    <details className="api-eq" open={open}>
      <summary>{summary}</summary>
      <pre translate="no">{formatRequest(request)}</pre>
    </details>
  );
}
