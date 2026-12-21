import { useEffect, useId, useRef, useState, type CSSProperties } from 'react';
import type { PinFacts } from './interfaceFacts';
import { PinCard } from './PinCard';
import type { Medium, WifiRole } from './types';
import './Topology.css';

/** The drag state a pin shows while a link is being drawn. */
export type PinTarget = 'valid' | 'invalid';

export interface NodePinProps {
  /** A network medium, or a signal group. */
  medium: Medium | 'signal';
  role?: WifiRole;
  linked: boolean;
  /** "eth1", "Inputs". */
  name: string;
  /** The accessible name: "eth1, Ethernet, linked to sw-1 eth1". */
  label: string;
  facts: PinFacts;
  /** Where the card opens: away from the node. */
  placement: 'above' | 'below';
  /** While a link is dragged: can this pin take it. */
  target?: PinTarget;
  /** A signal group's count, written beside the diamond. */
  count?: number;
  /** The side the count sits on. */
  countSide?: 'start' | 'end';
  /** Position in the node, set by the node. */
  style?: CSSProperties;
  /** Double click or Enter: configure the interface. */
  onOpen?: () => void;
}

/** The hover delay before the card opens; focus opens it at once. */
const HOVER_DELAY = 300;
/** Grace period when leaving the pin so the pointer can cross the gap onto the card (WCAG 1.4.13). */
const HOVER_GRACE = 150;

/** The pin's mark: a circle per medium, a dashed ring for a monitor radio, a diamond for signals. */
export function PinMark({ medium, role, linked }: Pick<NodePinProps, 'medium' | 'role' | 'linked'>) {
  const cls = `sc-topo-mark sc-topo-mark--${medium}${linked ? ' is-linked' : ''}`;
  return (
    <svg className={cls} viewBox="-6 -6 12 12" aria-hidden>
      {medium === 'signal' ? (
        <rect x="-3.5" y="-3.5" width="7" height="7" transform="rotate(45)" />
      ) : role === 'monitor' ? (
        <circle r="4.25" className="sc-topo-mark__monitor" />
      ) : (
        <circle r="4.25" />
      )}
    </svg>
  );
}

/**
 * One connection point of a node: an interface circle in its medium color, or a signal diamond
 * with its count. A 24 px target around a 10 px mark. Hover (after 300 ms) or focus opens its card;
 * double click or Enter configures it.
 */
export function NodePin({
  medium,
  role,
  linked,
  name,
  label,
  facts,
  placement,
  target,
  count,
  countSide = 'end',
  style,
  onOpen,
}: NodePinProps) {
  const ref = useRef<HTMLButtonElement>(null);
  const cardId = useId();
  const [open, setOpen] = useState(false);
  const timer = useRef<number>(undefined);
  const leaveTimer = useRef<number>(undefined);
  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
      window.clearTimeout(leaveTimer.current);
    },
    [],
  );
  const show = (now: boolean) => {
    window.clearTimeout(timer.current);
    window.clearTimeout(leaveTimer.current);
    if (now) setOpen(true);
    else
      timer.current = window.setTimeout(() => {
        setOpen(true);
      }, HOVER_DELAY);
  };
  const hide = () => {
    window.clearTimeout(timer.current);
    window.clearTimeout(leaveTimer.current);
    setOpen(false);
  };
  const scheduleHide = () => {
    window.clearTimeout(timer.current);
    window.clearTimeout(leaveTimer.current);
    leaveTimer.current = window.setTimeout(() => {
      setOpen(false);
    }, HOVER_GRACE);
  };
  const cancelHide = () => {
    window.clearTimeout(leaveTimer.current);
  };
  // Escape dismisses the hover card even while the tabIndex={-1} pin button does not hold focus.
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        window.clearTimeout(timer.current);
        window.clearTimeout(leaveTimer.current);
        setOpen(false);
      }
    };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);
  const classes = [
    'sc-topo-pin',
    open && 'is-open',
    target === 'valid' && 'is-valid',
    target === 'invalid' && 'is-invalid',
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <>
      <button
        ref={ref}
        type="button"
        // A pointer target: the keyboard links with L and opens interfaces from the node's dialog.
        tabIndex={-1}
        data-pin={name}
        data-medium={medium}
        className={classes}
        style={style}
        aria-label={label}
        aria-describedby={open ? cardId : undefined}
        onPointerEnter={() => {
          show(false);
        }}
        onPointerLeave={scheduleHide}
        onFocus={() => {
          show(true);
        }}
        onBlur={hide}
        onDoubleClick={onOpen}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            onOpen?.();
          } else if (e.key === 'Escape') hide();
        }}
      >
        <PinMark medium={medium} {...(role ? { role } : {})} linked={linked} />
        {count !== undefined && (
          <span className={`sc-topo-pin__count sc-topo-pin__count--${countSide}`} aria-hidden>
            {count}
          </span>
        )}
      </button>
      {open && (
        <PinCard
          id={cardId}
          name={name}
          facts={facts}
          anchor={ref}
          placement={placement}
          mark={<PinMark medium={medium} {...(role ? { role } : {})} linked={linked} />}
          onPointerEnter={cancelHide}
          onPointerLeave={scheduleHide}
        />
      )}
    </>
  );
}
