// What's typed to become a Secret's value (spec 035 T034). It lives in the
// form's state until it's sent, and goes nowhere else: not in an address,
// storage, a poll's cache, an error or the request shown. Only
// components/SecretPeek reads one (ui/CLAUDE.md).
import type { ApiRequest } from "../components/ApiEquivalent";
import { fileNameOK } from "./secretFiles";
import { secretKeyOK } from "./secretEnv";

export const writeValue = "serendip/secrets/value/write";

/** What a value with one part calls it, and what Serendip's own settings look for (core/reconcile SecretString). */
export const usualKey = "value";

export interface ValueRow {
  /** React's key for the row. */
  rowKey: number;
  key: string;
  value: string;
}

/** What a variable gets for key: "value" also means the only part there is (core/reconcile secretValueAt). */
export function valueAt(data: Record<string, unknown>, key: string): unknown {
  if (Object.hasOwn(data, key)) return data[key];
  const parts = Object.values(data);
  return key === usualKey && parts.length === 1 ? parts[0] : undefined;
}

let next = 15000;
export const valueRow = (key: string): ValueRow => ({ rowKey: next++, key, value: "" });

export const valuePath = (id: string) => `/v1/secrets/${encodeURIComponent(id)}/value`;

/** The value as sent. A key such as "__proto__" stays a key. */
export const valueBody = (rows: ValueRow[]) => ({ data: Object.fromEntries(rows.map((r) => [r.key, r.value])) });

/** The same request for "Same request through the API": its keys, never what was typed. A Secret not made yet has no ID. */
export const shownValueRequest = (id: string | undefined, rows: ValueRow[]): ApiRequest => ({ method: "POST", path: id ? valuePath(id) : "/v1/secrets/{its ID}/value", body: valueBody(rows.map((r) => ({ ...r, value: "(hidden)" }))) });

export interface RowErrors {
  key?: string;
  value?: string;
}

/** What's wrong with each row, by its rowKey. Empty when it can be sent. */
export function valueErrors(rows: ValueRow[]): Record<number, RowErrors> {
  const out: Record<number, RowErrors> = {};
  rows.forEach((r, i) => {
    const e: RowErrors = {};
    if (!secretKeyOK(r.key)) e.key = "Enter a key, such as password.";
    else if (rows.findIndex((x) => x.key === r.key) < i) e.key = "This key is already above.";
    if (r.value === "") e.value = "Enter the value.";
    if (e.key || e.value) out[r.rowKey] = e;
  });
  return out;
}

/** Said beside a value that was probably pasted with something extra. It's kept as typed all the same. */
export function strayEnds(value: string): string | undefined {
  if (value === "" || value.trim() === value) return undefined;
  // A key or certificate file ends in a line break, and should.
  if (/^-----BEGIN [^]*-----END [^-]+-----\r?\n$/.test(value)) return undefined;
  return "It starts or ends with a space or line break, which is kept.";
}

/** Why name can't be a new Secret's. Whether it's taken, the server says. */
export const secretNameError = (name: string) => (fileNameOK(name) ? undefined : "Use letters, digits, '.', '_' and '-', not starting with '.'.");
