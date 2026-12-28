import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { CheckIcon, CloseIcon, FailIcon, InfoIcon, type IconComponent } from '../../icons';
import { Button } from '../Button';
import './Toast.css';

export type ToastTone = 'info' | 'success' | 'danger';

export interface ToastAction {
  label: string;
  icon?: IconComponent;
  onClick: () => void;
}

export interface ToastInput {
  tone?: ToastTone;
  text: string;
  /** A second line: the cause and what to do. */
  detail?: string;
  /** One action, such as Undo or Show log. A toast with an action stays until it is closed. */
  action?: ToastAction;
  icon?: IconComponent;
}

interface Toast extends ToastInput {
  /** Playing its exit; removed when the animation ends. */
  leaving?: boolean;
  id: number;
  sticky: boolean;
}

const ToastContext = createContext<((toast: ToastInput) => () => void) | null>(null);
const ToastAnnouncementContext = createContext<{ polite: string; urgent: string }>({
  polite: '',
  urgent: '',
});

/** Latest toast announcements, mirrored inside open modal dialogs while the page behind is inert. */
export function useToastAnnouncement(): { polite: string; urgent: string } {
  return useContext(ToastAnnouncementContext);
}

/** Shows a toast and returns what closes it; errors and toasts with an action stay until they are closed. */
export function useToast(): (toast: ToastInput) => () => void {
  const show = useContext(ToastContext);
  if (!show) throw new Error('useToast needs a ToastProvider above it');
  return show;
}

const MAX_VISIBLE = 3;
const HIDE_MS = 6000;
/** The longest a leaving toast stays, in case its exit animation never ends. */
const LEAVE_MAX_MS = 900;
const ICON: Record<ToastTone, IconComponent> = { info: InfoIcon, success: CheckIcon, danger: FailIcon };

export interface ToastProviderProps {
  /** The user's setting "Keep notifications until I close them". */
  keepAll?: boolean;
  children: ReactNode;
}

/** The toast region of the app: a corner list, announced through live regions, never focused. */
export function ToastProvider({ keepAll = false, children }: ToastProviderProps) {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [expanded, setExpanded] = useState(false);
  const [polite, setPolite] = useState('');
  const [urgent, setUrgent] = useState('');
  const nextId = useRef(1);
  const listRef = useRef<HTMLOListElement>(null);

  useEffect(() => {
    const list = listRef.current;
    if (!list || toasts.length === 0) return;
    // Re-open in the top layer on every new toast so it stays above any open modal dialog.
    if (list.matches(':popover-open')) list.hidePopover();
    list.showPopover();
    return () => {
      if (list.matches(':popover-open')) list.hidePopover();
    };
  }, [toasts]);

  const remove = useCallback((id: number) => {
    setToasts((list) => list.filter((t) => t.id !== id));
  }, []);
  const leave = useCallback((id: number) => {
    setToasts((list) => list.map((t) => (t.id === id ? { ...t, leaving: true } : t)));
  }, []);

  const show = useCallback(
    (input: ToastInput) => {
      const tone = input.tone ?? 'info';
      const sticky = keepAll || tone === 'danger' || input.action !== undefined;
      const id = nextId.current++;
      setToasts((list) => [...list, { ...input, tone, id, sticky }]);
      // A new toast folds the list again, so the newest three are the ones in view.
      setExpanded(false);
      // Clear first, so the same text is announced again.
      const say = tone === 'danger' ? setUrgent : setPolite;
      say('');
      window.setTimeout(() => {
        say(input.detail ? `${input.text} ${input.detail}` : input.text);
      }, 50);
      return () => {
        leave(id);
      };
    },
    [keepAll, leave],
  );

  const hidden = expanded ? 0 : Math.max(0, toasts.length - MAX_VISIBLE);
  const value = useMemo(() => show, [show]);
  const announcement = useMemo(() => ({ polite, urgent }), [polite, urgent]);

  return (
    <ToastContext.Provider value={value}>
      <ToastAnnouncementContext.Provider value={announcement}>
        {children}
        <section aria-label="Notifications">
          {toasts.length > 0 && (
            <ol ref={listRef} className="hs-toasts" popover="manual">
              {hidden > 0 && (
                <li>
                  <Button
                    className="hs-toast__more"
                    label={`Show ${String(hidden)} more`}
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      setExpanded(true);
                    }}
                  />
                </li>
              )}
              {toasts.slice(hidden).map((t) => (
                <ToastItem key={t.id} toast={t} onLeave={leave} onGone={remove} />
              ))}
            </ol>
          )}
          <div className="hs-visually-hidden" aria-live="polite">
            {polite}
          </div>
          <div className="hs-visually-hidden" role="alert">
            {urgent}
          </div>
        </section>
      </ToastAnnouncementContext.Provider>
    </ToastContext.Provider>
  );
}

interface ToastItemProps {
  toast: Toast;
  /** Starts its exit, then says it ended. Both stay the same between renders: the timers depend on them. */
  onLeave: (id: number) => void;
  onGone: (id: number) => void;
}

/** One toast. A temporary one waits while the pointer or focus is on it. */
function ToastItem({ toast, onLeave, onGone }: ToastItemProps) {
  const ref = useRef<HTMLLIElement>(null);
  const { id } = toast;
  const onClose = useCallback(() => {
    onLeave(id);
  }, [onLeave, id]);

  // Leaving: freeze the height for the collapse, then drop the toast when its exit ends. The
  // timer covers an animation that never runs (reduced motion, a hidden tab).
  useEffect(() => {
    const li = ref.current;
    if (!toast.leaving || !li) return;
    li.style.setProperty('--hs-toast-h', `${String(li.offsetHeight)}px`);
    const finish = () => {
      window.clearTimeout(timer);
      onGone(id);
    };
    // Only the toast's own exit counts, not an animation inside it (a spinner).
    const done = (e: AnimationEvent) => {
      if (e.target === li && e.animationName === 'hs-toast-out') finish();
    };
    const timer = window.setTimeout(finish, LEAVE_MAX_MS);
    li.addEventListener('animationend', done);
    return () => {
      window.clearTimeout(timer);
      li.removeEventListener('animationend', done);
    };
  }, [toast.leaving, onGone, id]);
  useEffect(() => {
    if (toast.sticky || toast.leaving) return;
    const li = ref.current;
    if (!li) return;
    let left = HIDE_MS;
    let started = Date.now();
    let timer = window.setTimeout(onClose, left);
    const pause = () => {
      window.clearTimeout(timer);
      left -= Date.now() - started;
    };
    const resume = () => {
      if (li.matches(':hover, :focus-within')) return;
      started = Date.now();
      timer = window.setTimeout(onClose, Math.max(left, 1500));
    };
    const resumeLater = () => {
      window.setTimeout(resume, 0);
    };
    li.addEventListener('pointerenter', pause);
    li.addEventListener('focusin', pause);
    li.addEventListener('pointerleave', resume);
    li.addEventListener('focusout', resumeLater);
    return () => {
      window.clearTimeout(timer);
      li.removeEventListener('pointerenter', pause);
      li.removeEventListener('focusin', pause);
      li.removeEventListener('pointerleave', resume);
      li.removeEventListener('focusout', resumeLater);
    };
  }, [toast.sticky, toast.leaving, onClose]);

  const tone = toast.tone ?? 'info';
  const Icon = toast.icon ?? ICON[tone];
  const { action } = toast;
  return (
    <li
      ref={ref}
      className={['hs-toast', tone !== 'info' && `hs-toast--${tone}`, toast.leaving && 'is-leaving']
        .filter(Boolean)
        .join(' ')}
    >
      <Icon className="hs-icon" aria-hidden />
      <div className="hs-toast__content">
        <p className="hs-toast__text">
          {toast.text}
          {toast.detail && <span className="hs-toast__detail">{toast.detail}</span>}
        </p>
        {action && (
          <Button
            label={action.label}
            size="sm"
            {...(action.icon && { icon: action.icon })}
            onClick={() => {
              onClose();
              action.onClick();
            }}
          />
        )}
      </div>
      <Button label="Dismiss" variant="ghost" size="sm" iconOnly icon={CloseIcon} onClick={onClose} />
    </li>
  );
}
