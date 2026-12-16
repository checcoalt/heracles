import { useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';
import { WarningIcon, type IconComponent } from '../../icons';
import { Skeleton } from '../EmptyState';
import './ListRow.css';

export interface ListProps {
  /** The list's name for assistive technology: "Scenarios". */
  label: string;
  children: ReactNode;
}

/** A bordered list of ListRow items; its rows share the columns and one height. */
export function List({ label, children }: ListProps) {
  return (
    <div className="hs-list-frame">
      <ul className="hs-list" aria-label={label}>
        {children}
      </ul>
    </div>
  );
}

/**
 * Marks the element as cut while its text runs past its box, so its end fades out; with `tip`, the
 * full text becomes its tooltip while it is cut.
 */
function useClampMark<T extends HTMLElement>(text: unknown, tip?: string) {
  const ref = useRef<T>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const mark = () => {
      const cut = el.scrollHeight > el.clientHeight + 1 || el.scrollWidth > el.clientWidth + 1;
      el.classList.toggle('is-clamped', cut);
      if (tip === undefined) return;
      if (cut) el.dataset.tip = tip;
      else delete el.dataset.tip;
    };
    const observer = new ResizeObserver(mark);
    observer.observe(el);
    mark();
    return () => {
      observer.disconnect();
    };
  }, [text, tip]);
  return ref;
}

export interface ListRowProps {
  title: string;
  /** Opens the item. The title is the link, and a click anywhere on the row follows it. */
  /** The item's address. With `onOpen` too, a plain click calls `onOpen` (app routing) and the
   * address still serves new tabs, copying and middle clicks. */
  href?: string;
  onOpen?: () => void;
  icon?: IconComponent;
  /** After the title on its line: an identifier, a source mark. */
  meta?: ReactNode;
  /** Under the title, two lines at most; the second fades out when the text goes on. */
  description?: string;
  /** Text that replaces the description while it matters: progress, an error. Two lines at most. */
  detail?: ReactNode;
  /** One control after the detail text, such as Show log. */
  detailAction?: ReactNode;
  /**
   * The detail is an error (danger color) or a problem to fix (warning color, after a warning
   * icon that carries the tone without color).
   */
  detailTone?: 'neutral' | 'warning' | 'danger';
  /** The data column; on narrow rows dataCompact replaces it, under the title. */
  data?: ReactNode;
  dataCompact?: ReactNode;
  status?: ReactNode;
  /** The last change, usually a RelativeTime; it is the first column to leave. */
  time?: ReactNode;
  /**
   * Row actions, the menu last. On very narrow rows only the menu stays, so the menu must also
   * hold the other actions.
   */
  actions?: ReactNode;
}

/**
 * One item of a list: icon, title, description, data, status, time and actions. The row adapts to
 * its own width: time leaves first, then data turns compact under the title, then only title,
 * status and the menu stay.
 */
export function ListRow({
  title,
  href,
  onOpen,
  icon: Icon,
  meta,
  description,
  detail,
  detailTone = 'neutral',
  detailAction,
  data,
  dataCompact,
  status,
  time,
  actions,
}: ListRowProps) {
  const titleRef = useClampMark<HTMLElement>(title, title);
  const descRef = useClampMark<HTMLParagraphElement>(description);
  const metaRef = useClampMark<HTMLSpanElement>(meta);
  const detailRef = useClampMark<HTMLSpanElement>(detail);
  const open =
    href !== undefined ? (
      <a
        className="hs-row__open"
        ref={titleRef as RefObject<HTMLAnchorElement>}
        href={href}
        onClick={
          onOpen &&
          ((e) => {
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            onOpen();
          })
        }
      >
        {title}
      </a>
    ) : onOpen ? (
      <button
        type="button"
        className="hs-row__open"
        ref={titleRef as RefObject<HTMLButtonElement>}
        onClick={onOpen}
      >
        {title}
      </button>
    ) : (
      <span className="hs-row__title" ref={titleRef}>
        {title}
      </span>
    );
  return (
    <li className="hs-row">
      <div className="hs-row__grid">
        {Icon && (
          <span className="hs-row__icon" aria-hidden>
            <Icon className="hs-icon" />
          </span>
        )}
        <div className="hs-row__main">
          <div className="hs-row__head">
            {open}
            {meta && (
              <span className="hs-row__meta" ref={metaRef}>
                {meta}
              </span>
            )}
          </div>
          {detail ? (
            <div
              className={
                detailTone === 'neutral' ? 'hs-row__detail' : `hs-row__detail hs-row__detail--${detailTone}`
              }
            >
              {detailTone === 'warning' && <WarningIcon className="hs-icon" aria-hidden />}
              <span className="hs-row__detail-text" ref={detailRef}>
                {detail}
              </span>
              {detailAction}
            </div>
          ) : (
            description && (
              <p className="hs-row__description" ref={descRef}>
                {description}
              </p>
            )
          )}
          {(dataCompact ?? data) && <div className="hs-row__data-compact">{dataCompact ?? data}</div>}
        </div>
        {data && <div className="hs-row__data">{data}</div>}
        {status && <div className="hs-row__status">{status}</div>}
        {time && <div className="hs-row__time">{time}</div>}
        {actions && <div className="hs-row__actions">{actions}</div>}
      </div>
    </li>
  );
}

/** A placeholder row, shown only when the list takes longer than about a second. */
export function ListRowSkeleton() {
  return (
    <li className="hs-row hs-row--skeleton" aria-hidden>
      <div className="hs-row__grid">
        <span className="hs-row__icon" />
        <div className="hs-row__main">
          <Skeleton width={0.4} />
          <Skeleton width={0.7} />
        </div>
        <div className="hs-row__data">
          <Skeleton width={0.8} />
        </div>
        <div className="hs-row__status">
          <Skeleton width={0.6} />
        </div>
        <div className="hs-row__time">
          <Skeleton width={0.5} />
        </div>
      </div>
    </li>
  );
}
