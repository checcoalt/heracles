import { useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';
import { Facts } from '../../../components';
import { CheckIcon, SpinnerIcon, TickIcon, WarningIcon, type IconComponent } from '../../../icons';
import type { FactTone, PinFacts } from './interfaceFacts';

export interface PinCardProps {
  id: string;
  /** The interface or group name: "eth1", "Inputs". */
  name: string;
  facts: PinFacts;
  /** The pin it describes; the card opens away from the node, above a top pin. */
  anchor: RefObject<HTMLElement | null>;
  placement: 'above' | 'below';
  /** The pin's mark, in its medium color, repeated in the header. */
  mark: ReactNode;
  onPointerEnter?: () => void;
  onPointerLeave?: () => void;
}

const TONE: Record<FactTone, { icon: IconComponent | null; spin?: boolean }> = {
  neutral: { icon: TickIcon },
  success: { icon: CheckIcon },
  progress: { icon: SpinnerIcon, spin: true },
  warning: { icon: WarningIcon },
};

/** The gap between the pin and the card, and the notch's offset from the card's start edge. */
const GAP = 10;
const NOTCH = 18;

/**
 * The read-only card a pin shows on hover or focus: the medium, the link state, the fields the
 * interface sets, and what a double click does. It lives in the top layer, aligned on the pin,
 * above or below it and kept inside the window.
 */
export function PinCard({
  id,
  name,
  facts,
  anchor,
  placement,
  mark,
  onPointerEnter,
  onPointerLeave,
}: PinCardProps) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const card = ref.current;
    const pin = anchor.current;
    if (!card || !pin) return;
    if (!card.matches(':popover-open')) card.showPopover();
    const p = pin.getBoundingClientRect();
    const c = card.getBoundingClientRect();
    const above =
      placement === 'above' ? p.top - GAP - c.height >= 0 : p.bottom + GAP + c.height > innerHeight;
    const left = Math.min(Math.max(GAP, p.left + p.width / 2 - NOTCH), innerWidth - c.width - GAP);
    card.style.left = `${String(Math.round(left))}px`;
    card.style.top = `${String(Math.round(above ? p.top - GAP - c.height : p.bottom + GAP))}px`;
    card.dataset.side = above ? 'above' : 'below';
    card.style.setProperty('--sc-notch', `${String(Math.round(p.left + p.width / 2 - left))}px`);
    return () => {
      if (card.matches(':popover-open')) card.hidePopover();
    };
  }, [anchor, placement, facts]);

  const tone = TONE[facts.status.tone];
  const Icon = tone.icon;
  return (
    <div
      ref={ref}
      id={id}
      className="sc-topo-card"
      role="tooltip"
      popover="manual"
      onPointerEnter={onPointerEnter}
      onPointerLeave={onPointerLeave}
    >
      <div className="sc-topo-card__head">
        {mark}
        <span className="sc-topo-card__name">{name}</span>
        <span className="sc-topo-card__medium">{facts.medium}</span>
        <span className={`sc-topo-card__status sc-topo-card__status--${facts.status.tone}`}>
          {Icon && <Icon className={tone.spin ? 'hs-icon hs-spinner' : 'hs-icon'} aria-hidden />}
          {facts.status.word}
        </span>
      </div>
      {facts.rows.length > 0 && (
        <div className="sc-topo-card__body">
          <Facts
            rows={facts.rows.map(([k, v, t]) => [
              k,
              <span
                key={k}
                className={t ? `sc-topo-card__value sc-topo-card__value--${t}` : 'sc-topo-card__value'}
              >
                {v}
              </span>,
            ])}
          />
        </div>
      )}
      <div className="sc-topo-card__foot">{facts.foot}</div>
    </div>
  );
}
