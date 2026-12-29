import { useEffect, useId, useRef, type ReactNode, type RefObject } from "react";

/** Opens a dialog element over the page while it's mounted, and gives focus back after. */
export function useModal(ref: RefObject<HTMLDialogElement | null>) {
  useEffect(() => {
    const el = ref.current;
    if (!el || el.open) return;
    const from = document.activeElement;
    if (typeof el.showModal === "function") el.showModal();
    else el.setAttribute("open", ""); // a test's DOM without modal dialogs
    return () => {
      if (typeof el.close === "function" && el.open) el.close();
      if (from instanceof HTMLElement && from.isConnected) from.focus();
    };
  }, [ref]);
}

/**
 * Dialog asks something before a change. It's the browser's own modal
 * dialog: focus stays inside, Escape closes it (unless busy), and focus
 * returns to what opened it.
 */
export function Dialog({ title, onClose, busy = false, children }: { title: string; onClose: () => void; busy?: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useModal(ref);
  return (
    <dialog
      ref={ref}
      className="dialog"
      aria-labelledby={id}
      onCancel={(e) => {
        e.preventDefault(); // the owner closes it, so its state and the page agree
        if (!busy) onClose();
      }}
    >
      <div className="dialog-body">
        <h2 className="dialog-title" id={id}>
          {title}
        </h2>
        {children}
      </div>
    </dialog>
  );
}
