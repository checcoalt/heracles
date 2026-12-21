import { useEffect, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';
import { Button, Facts, InlineCode, categoryLabel, colorCategory } from '../../components';
import { CloseIcon, PlusIcon } from '../../icons';
import { PinMark } from './topology/NodePin';
import type { WifiRole } from './topology/types';
import type { LibraryType, NodeRuntime } from './types';
import './TypeCard.css';

export interface TypeCardProps {
  id: string;
  type: LibraryType;
  /** The names of the nodes of this type already on the canvas. */
  usage: readonly string[];
  /** The scenario is deployed: the card says why nothing can be added instead of offering it. */
  locked: boolean;
  /** The library row the card describes; the card opens beside the library, level with it. */
  anchor: RefObject<HTMLElement | null>;
  /** Close button (focus goes back to the row) or a click elsewhere (focus stays where it went). */
  onClose: (returnFocus: boolean) => void;
  onAdd: () => void;
}

const RUNTIME: Record<NodeRuntime, string> = {
  container: 'Container',
  vm: 'Virtual machine',
  hardware: 'Hardware',
  bus: 'Shared bus',
};

const MEDIUM = { ethernet: 'Ethernet', wifi: 'Wi-Fi', can: 'CAN' } as const;

const ROLE: Record<WifiRole, string> = {
  ap: 'access point',
  station: 'station',
  mesh: 'mesh',
  monitor: 'monitor',
};

/** The gap between the library and the card, and the notch's offset from the card's top edge. */
const GAP = 10;
const NOTCH = 22;

/** "Not on the canvas yet.", or "2 nodes: " before the names. */
function usageLead(n: number): string {
  if (n === 0) return 'Not on the canvas yet.';
  return `${String(n)} ${n === 1 ? 'node' : 'nodes'}: `;
}

/** Places the card beside the library, level with the row, kept inside the window. */
function place(card: HTMLElement, row: HTMLElement): void {
  const pane = row.closest('.hs-pane') ?? row;
  const r = row.getBoundingClientRect();
  const c = card.getBoundingClientRect();
  const middle = r.top + r.height / 2;
  const left = Math.min(pane.getBoundingClientRect().right + GAP, innerWidth - c.width - GAP);
  const top = Math.min(Math.max(GAP, middle - NOTCH), innerHeight - c.height - GAP);
  card.style.left = `${String(Math.round(Math.max(GAP, left)))}px`;
  card.style.top = `${String(Math.round(Math.max(GAP, top)))}px`;
  card.style.setProperty('--sc-notch', `${String(Math.round(middle - Math.max(GAP, top)))}px`);
}

/**
 * The card a library type opens on click or Enter: what the type is, how it runs, what a new node
 * starts with, where it is already used, and Add to canvas. A non-modal dialog in the top layer,
 * beside the library and pointing at its row; it shows only the fields the type sets.
 */
export function TypeCard({ id, type, usage, locked, anchor, onClose, onAdd }: TypeCardProps) {
  const ref = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const card = ref.current;
    const row = anchor.current;
    if (!card || !row) return;
    if (!card.matches(':popover-open')) card.showPopover();
    const follow = () => {
      place(card, row);
    };
    follow();
    // The library scrolls under the card and the window resizes: the card follows its row.
    addEventListener('resize', follow);
    addEventListener('scroll', follow, true);
    return () => {
      removeEventListener('resize', follow);
      removeEventListener('scroll', follow, true);
      if (card.matches(':popover-open')) card.hidePopover();
    };
  }, [anchor, type]);

  // A new card takes focus, so a keyboard user reads it and tabs to Add to canvas.
  useEffect(() => {
    ref.current?.focus();
  }, [type.id]);

  // A press anywhere but the card and its row closes it; the rows replace it on their own.
  useEffect(() => {
    const onDown = (e: PointerEvent) => {
      const t = e.target;
      if (!(t instanceof Node) || ref.current?.contains(t) || anchor.current?.contains(t)) return;
      if (t instanceof Element && t.closest('.sc-ed-type')) return;
      onClose(false);
    };
    document.addEventListener('pointerdown', onDown);
    return () => {
      document.removeEventListener('pointerdown', onDown);
    };
  }, [anchor, onClose]);

  const category = colorCategory(type.category);
  const origin = type.origin ?? (category === 'custom' ? 'custom' : 'builtin');
  const runs: (readonly [string, ReactNode])[] = [];
  if (type.runtime) runs.push(['Runtime', RUNTIME[type.runtime]]);
  if (type.source) runs.push([type.source.label, <InlineCode key="source">{type.source.value}</InlineCode>]);
  if (type.needs && type.needs.length > 0) runs.push(['Needs', type.needs.join(', ')]);
  const interfaces = type.interfaces ?? [];
  const signals = type.signals ?? [];

  return (
    <div
      ref={ref}
      id={id}
      className="sc-ed-tcard"
      role="dialog"
      aria-label={type.name}
      popover="manual"
      tabIndex={-1}
    >
      <div className="sc-ed-tcard__head">
        <span className={`sc-ed-tcard__tile sc-topo-cat--${category}`}>
          <type.icon className="hs-icon" aria-hidden />
        </span>
        <div className="sc-ed-tcard__title">
          <h3 className="sc-ed-tcard__name">{type.name}</h3>
          <p className="sc-ed-tcard__meta">
            <span className={`sc-ed-tcard__dot sc-topo-cat--${category}`} aria-hidden />
            {categoryLabel(type.category)}
            <span className="sc-ed-tcard__sep" aria-hidden>
              |
            </span>
            {origin === 'custom' ? 'My nodes' : 'Built in'}
          </p>
        </div>
        <Button
          label="Close"
          variant="ghost"
          size="sm"
          iconOnly
          icon={CloseIcon}
          onClick={() => {
            onClose(true);
          }}
        />
      </div>

      <div className="sc-ed-tcard__body">
        {type.description ? (
          <p className="sc-ed-tcard__text">{type.description}</p>
        ) : (
          <p className="sc-ed-tcard__text sc-ed-tcard__text--muted">
            No description yet. Add one in My nodes.
          </p>
        )}

        {runs.length > 0 && (
          <section className="sc-ed-tcard__section" aria-labelledby={`${id}-runs`}>
            <h4 className="sc-ed-tcard__label" id={`${id}-runs`}>
              Runs as
            </h4>
            <Facts rows={runs} />
          </section>
        )}

        {interfaces.length + signals.length > 0 && (
          <section className="sc-ed-tcard__section" aria-labelledby={`${id}-starts`}>
            <h4 className="sc-ed-tcard__label" id={`${id}-starts`}>
              Starts with
            </h4>
            <ul className="sc-ed-tcard__chips">
              {interfaces.map((i) => (
                <li key={i.name} className="sc-ed-tcard__chip">
                  <PinMark medium={i.medium} {...(i.role ? { role: i.role } : {})} linked={false} />
                  {/* One flex item, so the role's comma sits right after the name */}
                  <span>
                    <code>{i.name}</code>
                    {i.medium === 'wifi' && i.role && `, ${ROLE[i.role]}`}
                    <span className="hs-visually-hidden">, {MEDIUM[i.medium]}</span>
                  </span>
                </li>
              ))}
              {signals.map((g) => (
                <li key={g.name} className="sc-ed-tcard__chip">
                  <PinMark medium="signal" linked={false} />
                  {g.name}, {g.count === undefined ? 'any' : String(g.count)}
                  <span className="hs-visually-hidden"> signals</span>
                </li>
              ))}
            </ul>
          </section>
        )}

        <section className="sc-ed-tcard__section" aria-labelledby={`${id}-usage`}>
          <h4 className="sc-ed-tcard__label" id={`${id}-usage`}>
            In this scenario
          </h4>
          <p className="sc-ed-tcard__text">
            {usageLead(usage.length)}
            {usage.map((n, i) => (
              <span key={n}>
                {i > 0 && ', '}
                <InlineCode>{n}</InlineCode>
              </span>
            ))}
          </p>
        </section>
      </div>

      <div className="sc-ed-tcard__foot">
        {locked ? (
          <p className="sc-ed-tcard__reason">Stop the scenario to add nodes.</p>
        ) : (
          <>
            <p className="sc-ed-tcard__hint">Or drag it onto the canvas.</p>
            <Button label="Add to canvas" variant="primary" size="sm" icon={PlusIcon} onClick={onAdd} />
          </>
        )}
      </div>
    </div>
  );
}
