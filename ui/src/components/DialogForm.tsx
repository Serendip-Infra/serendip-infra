import type { FormEvent, ReactNode } from "react";
import { ApiEquivalent, type ApiRequest } from "./ApiEquivalent";
import { Dialog } from "./Dialog";

/**
 * DialogForm is a form in a dialog, always in the same order: its fields,
 * what went wrong, the request it sends, then Cancel and its one action.
 */
export function DialogForm({
  title,
  label = title,
  submit,
  busyLabel,
  busy,
  failure,
  request,
  onSubmit,
  onCancel,
  children,
}: {
  title: string;
  /** The form's own name, when the title doesn't tell two of them apart. */
  label?: string;
  submit: string;
  busyLabel: string;
  busy: boolean;
  failure?: ReactNode;
  request: ApiRequest;
  onSubmit: () => void;
  onCancel: () => void;
  children: ReactNode;
}) {
  return (
    <Dialog title={title} onClose={onCancel} busy={busy}>
      <form
        className="rows"
        noValidate
        aria-label={label}
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onSubmit();
        }}
      >
        {children}
        {failure}
        <ApiEquivalent request={request} />
        <div className="form-actions">
          <button type="button" className="button" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
          <button type="submit" className="button button--primary" disabled={busy}>
            {busy ? busyLabel : submit}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
