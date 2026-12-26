import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { CloseIcon, WarningIcon } from '../../icons';
import { Button } from '../Button';
import { useToastAnnouncement } from '../Toast';
import './Dialog.css';

/** What a dialog does when confirmed. While the dialog is busy, its button shows it. */
export interface DialogAction {
  /** A verb and its object: "Delete scenario". */
  label: string;
  onClick: () => void;
  /** It destroys something: the button is red and the dialog opens on Cancel. */
  danger?: boolean | undefined;
  /** Why it cannot run now, said beside the buttons. */
  disabledReason?: string | undefined;
}

export interface DialogProps {
  open: boolean;
  /** Called when the user closes the dialog (Esc, the close button, the backdrop, Discard). */
  onClose: () => void;
  /** The heading; text, or a node when it carries a mark such as an unsaved-changes dot. */
  title: ReactNode;
  size?: 'sm' | 'md' | 'lg' | 'full';
  /** The dialog has unsaved changes: closing asks first, inside the same dialog. */
  dirty?: boolean;
  /** What the guard calls the changes, as in "Discard your changes to plc-1?". */
  dirtyName?: string;
  /**
   * Offers "Save and close" in the guard, as its main action. The dialog leaves the guard and calls
   * it; the consumer saves (setting `busy`) and closes on success.
   */
  onSaveAndClose?: () => void;
  /** Saving: closing is refused and the note says what is happening. */
  busy?: boolean;
  busyNote?: string;
  /** The one thing the dialog does, beside Cancel; without it there is only Close. */
  action?: DialogAction | undefined;
  /** What not doing it is called, where Cancel is unclear: "Keep running". */
  cancel?: string | undefined;
  /**
   * Buttons of another shape in place of `action`: text only, the main one last; null for none, as
   * around an enlarged figure. As a function it receives the guarded close, for Cancel: it asks
   * before discarding changes and waits while busy.
   */
  footer?: ReactNode | ((requestClose: () => void) => ReactNode);
  children: ReactNode;
  /** A drawer slides in from the end edge and opens on its title; Drawer sets it. */
  variant?: 'dialog' | 'drawer';
  /** A line under the title, such as a status and a type; drawers only. */
  meta?: ReactNode;
}

const FOCUSABLE = 'input, select, textarea, button, [href], [tabindex]:not([tabindex="-1"])';

/**
 * A modal dialog on the native element: focus stays inside, the page behind is inert, and focus
 * returns to the trigger on close. Opening focuses the element marked data-autofocus (Cancel in a
 * confirmation), else the first field of the body, else the first footer button.
 */
export function Dialog({
  open,
  onClose,
  title,
  size = 'md',
  dirty = false,
  dirtyName,
  onSaveAndClose,
  busy = false,
  busyNote,
  action,
  cancel = action ? 'Cancel' : 'Close',
  footer,
  children,
  variant = 'dialog',
  meta,
}: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const noteId = useId();
  const [guard, setGuard] = useState(false);
  const [scrolled, setScrolled] = useState(false);
  const toastAnnouncement = useToastAnnouncement();

  // The element that had focus before opening, so focus can return there even when the page
  // unmounts the dialog instead of closing it (`{x && <Dialog open />}`).
  const opener = useRef<HTMLElement | null>(null);
  // Set while the component closes the element itself, to tell that apart from the browser closing it.
  const closingRef = useRef(false);
  // Whether the last press began on the backdrop: a text selection dragged out of the dialog ends
  // there too, and must not close it.
  const pressedOutside = useRef(false);
  useEffect(
    () => () => {
      const back = opener.current;
      const lost = document.activeElement === null || document.activeElement === document.body;
      if (back?.isConnected && (lost || ref.current?.contains(document.activeElement))) back.focus();
    },
    [],
  );

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) {
      setGuard(false);
      opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      d.showModal();
      // A drawer shows an object first, so it opens on its title; a dialog opens on its first field.
      const target =
        d.querySelector<HTMLElement>('[data-autofocus]') ??
        (variant === 'drawer' ? d.querySelector<HTMLElement>('.hs-dialog__title') : null) ??
        bodyRef.current?.querySelector<HTMLElement>(FOCUSABLE) ??
        d.querySelector<HTMLElement>('.hs-dialog__footer button');
      target?.focus();
    } else if (!open && d.open) {
      closingRef.current = true;
      d.close();
    }
  }, [open, variant]);

  useEffect(() => {
    const body = bodyRef.current;
    if (!open || !body) return;
    const syncFocusable = () => {
      const overflows = body.scrollHeight > body.clientHeight + 1 || body.scrollWidth > body.clientWidth + 1;
      if (overflows) body.tabIndex = 0;
      else body.removeAttribute('tabindex');
    };
    syncFocusable();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(syncFocusable);
    ro.observe(body);
    return () => {
      ro.disconnect();
    };
  }, [open, children]);

  useEffect(() => {
    if (guard) ref.current?.querySelector<HTMLElement>('.hs-dialog__guard button')?.focus();
  }, [guard]);

  const requestClose = () => {
    if (busy) return;
    if (dirty) setGuard(true);
    else onClose();
  };

  // The reason is in the note, not in the button's own: the button stays the same element, so it
  // keeps the focus when the reason goes.
  const blocked = !busy && action?.disabledReason !== undefined;
  const note = busy ? busyNote : action?.disabledReason;
  const buttons = (
    <>
      <Button
        label={cancel}
        aria-disabled={busy ? true : undefined}
        onClick={requestClose}
        {...(action?.danger && { 'data-autofocus': true })}
      />
      {action && (
        <Button
          label={action.label}
          variant={action.danger ? 'danger' : 'primary'}
          busy={busy}
          aria-disabled={blocked ? true : undefined}
          aria-describedby={blocked ? noteId : undefined}
          onClick={action.onClick}
        />
      )}
    </>
  );

  return (
    <dialog
      ref={ref}
      className={
        variant === 'drawer'
          ? 'hs-dialog hs-drawer'
          : `hs-dialog${size === 'md' ? '' : ` hs-dialog--${size}`}`
      }
      aria-labelledby={titleId}
      aria-busy={busy ? true : undefined}
      onClose={() => {
        if (closingRef.current) {
          closingRef.current = false;
          return;
        }
        // The browser may close the element without a cancelable cancel event (a repeated Esc, or
        // Esc before any user activation): reopen it when closing must ask or wait, else report it.
        const d = ref.current;
        if (d && (dirty || busy)) {
          d.showModal();
          if (dirty && !busy) setGuard(true);
        } else onClose();
      }}
      onCancel={(e) => {
        // A file field inside sends its own cancel, when its file chooser is dismissed.
        if (e.target !== e.currentTarget) return;
        // Esc: never close directly; the guard or the busy rule decides.
        e.preventDefault();
        if (guard) setGuard(false);
        else requestClose();
      }}
      onPointerDown={(e) => {
        pressedOutside.current = e.target === e.currentTarget;
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget && pressedOutside.current) requestClose();
      }}
    >
      <div className="hs-dialog__header">
        <h2 className="hs-dialog__title" id={titleId} tabIndex={variant === 'drawer' ? -1 : undefined}>
          {title}
        </h2>
        <Button label="Close" variant="ghost" size="sm" iconOnly icon={CloseIcon} onClick={requestClose} />
      </div>
      {meta && <div className="hs-drawer__meta">{meta}</div>}
      <div
        ref={bodyRef}
        className={`hs-dialog__body${scrolled ? ' is-scrolled' : ''}`}
        onScroll={(e) => {
          setScrolled(e.currentTarget.scrollTop > 0);
        }}
      >
        {children}
      </div>
      {guard ? (
        <div className="hs-dialog__guard" role="alert">
          <p>
            <WarningIcon className="hs-icon" aria-hidden />
            {onSaveAndClose
              ? dirtyName
                ? `Save your changes to ${dirtyName} before closing?`
                : 'Save your changes before closing?'
              : dirtyName
                ? `Discard your changes to ${dirtyName}?`
                : 'Discard your changes?'}
          </p>
          <div className="hs-dialog__guard-actions">
            <Button
              label="Keep editing"
              onClick={() => {
                setGuard(false);
              }}
            />
            <Button
              label="Discard"
              variant="danger"
              onClick={() => {
                setGuard(false);
                onClose();
              }}
            />
            {onSaveAndClose && (
              <Button
                label="Save and close"
                variant="primary"
                onClick={() => {
                  setGuard(false);
                  onSaveAndClose();
                }}
              />
            )}
          </div>
        </div>
      ) : footer === null && !busy ? null : (
        <div className="hs-dialog__footer">
          {note && (
            <p className="hs-dialog__footer-note" id={noteId} role="status">
              {note}
            </p>
          )}
          {footer === undefined ? buttons : typeof footer === 'function' ? footer(requestClose) : footer}
        </div>
      )}
      {open && (
        <>
          <div className="hs-visually-hidden" aria-live="polite" aria-atomic="true">
            {toastAnnouncement.polite}
          </div>
          <div className="hs-visually-hidden" aria-live="assertive" aria-atomic="true">
            {toastAnnouncement.urgent}
          </div>
        </>
      )}
    </dialog>
  );
}
