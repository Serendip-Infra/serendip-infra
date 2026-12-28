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
  /** Several are shown in the order they're sent; none when it only fills in another form. */
  request: ApiRequest | ApiRequest[];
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
          e.stopPropagation(); // opened from inside another form, it isn't that form's submit
          onSubmit();
        }}
      >
        {children}
        {failure}
        {(!Array.isArray(request) || request.length > 0) && <ApiEquivalent request={request} />}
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
