import { useState, type ReactNode } from "react";
import { apiFetch, ApiError, isShown, type NetworkError } from "../api/client";
import { ApiEquivalent, type ApiRequest } from "./ApiEquivalent";
import { FormFailure } from "./RequestError";
import { Notice } from "./States";

/**
 * ActionConfirm asks before a change that isn't a delete (deploy, promote,
 * roll back, install), saying what it does and showing the exact request
 * it sends. Deletes go through DeleteConfirm instead. With refusals, a
 * 409 is the server's refusal and shows its own reason (spec 031's node
 * verbs: the primary, unacknowledged volumes), not a stale-edit message.
 */
export function ActionConfirm<T>({
  label,
  request,
  confirm,
  busyLabel,
  children,
  onDone,
  onCancel,
  refusals = false,
  disabled = false,
  send,
}: {
  label: string;
  request: ApiRequest;
  confirm: string;
  busyLabel: string;
  children: ReactNode;
  onDone: (result: T) => void;
  onCancel: () => void;
  refusals?: boolean;
  /** Holds the confirm back while the form's own fields are invalid. */
  disabled?: boolean;
  /** Sends it instead of the request as shown: for a retry past a status change (putSpec), or a body that mustn't be shown whole. */
  send?: () => Promise<T>;
}) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();

  async function run() {
    setBusy(true);
    setFailure(undefined);
    try {
      onDone(await (send ? send() : apiFetch<T>(request.method, request.path, request.body)));
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <div className="panel rows" role="group" aria-label={label}>
      {children}
      {failure &&
        (refusals && failure instanceof ApiError && failure.status === 409 ? (
          <Notice tone="danger">
            <p>{failure.detail ?? failure.title}</p>
          </Notice>
        ) : (
          <FormFailure error={failure} />
        ))}
      <div className="form-actions">
        <button type="button" className="button button--primary" onClick={run} disabled={busy || disabled}>
          {busy ? busyLabel : confirm}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={request} />
    </div>
  );
}
