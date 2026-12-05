// The app's one dialog shell (MG-126, shared since MG-144): a panel over a
// dimmed page that takes focus when it opens, keeps Tab inside itself,
// closes on Escape, the close button or a click on the backdrop, and gives
// focus back to whatever had it when it closes.
import { X } from "lucide-react";
import { type KeyboardEvent, type ReactNode, type RefObject, useEffect, useId, useRef, useState } from "react";

import type { Failure } from "./api/result";
import { FailureNotice } from "./components";

const focusable =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * A modal dialog titled title. Render it only while it's open. Focus goes to
 * initialFocus when given (a form's first field), else to the panel.
 */
export function Dialog({
  title,
  onClose,
  initialFocus,
  children,
}: {
  title: ReactNode;
  onClose: () => void;
  initialFocus?: RefObject<HTMLElement | null>;
  children: ReactNode;
}) {
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    (initialFocus?.current ?? panel.current)?.focus();
    const body = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = body;
      if (opener && opener.isConnected) opener.focus();
    };
    // Only when it opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab" || !panel.current) return;
    const items = Array.from(panel.current.querySelectorAll<HTMLElement>(focusable));
    if (items.length === 0) return;
    const first = items[0];
    const last = items[items.length - 1];
    const at = document.activeElement;
    if (e.shiftKey && (at === first || at === panel.current)) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && at === last) {
      e.preventDefault();
      first.focus();
    }
  }

  return (
    <div
      className="modal-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div ref={panel} className="modal" role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1} onKeyDown={onKeyDown}>
        <div className="modal-head">
          <h2 id={titleId}>{title}</h2>
          <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
            <X size={18} strokeWidth={1.75} aria-hidden="true" />
          </button>
        </div>
        {children}
      </div>
    </div>
  );
}

/**
 * A yes-or-no question before something that can't be undone, or loses
 * work: what happens, then Cancel (focused first) and the action.
 */
export function ConfirmDialog({
  title,
  children,
  action,
  busyAction,
  danger,
  onClose,
  onConfirm,
}: {
  title: string;
  children: ReactNode;
  action: string;
  busyAction: string;
  danger?: boolean;
  onClose: () => void;
  /** Does it; resolves to why it failed, or undefined once done. */
  onConfirm: () => Promise<Failure | undefined>;
}) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<Failure>();
  const cancel = useRef<HTMLButtonElement>(null);

  async function go() {
    setBusy(true);
    setFailure(undefined);
    const f = await onConfirm();
    setBusy(false);
    setFailure(f);
  }

  return (
    <Dialog title={title} onClose={onClose} initialFocus={cancel}>
      <div className="stack">
        {children}
        <FailureNotice failure={failure} />
        <div className="modal-actions">
          <button ref={cancel} type="button" className="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="button" className={danger ? "button danger" : "button primary"} onClick={() => void go()} disabled={busy}>
            {busy ? busyAction : action}
          </button>
        </div>
      </div>
    </Dialog>
  );
}
