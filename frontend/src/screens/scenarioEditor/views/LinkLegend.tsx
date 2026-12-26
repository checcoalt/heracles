import { ConditionedIcon, AlteredIcon } from '../../../icons';
import { PinMark } from '../topology/NodePin';
import type { LinkMark } from '../topology/TopologyScene';
import type { Medium } from '../topology/types';
import { ViewCard } from './ViewCard';

export interface LinkLegendProps {
  /** The link media on the canvas; only these are listed. */
  media: readonly Medium[];
  /** Whether grouped signal wires are on the canvas. */
  signals?: boolean;
  /** The marks of the links on the canvas. */
  marks?: readonly LinkMark[];
  onClose: () => void;
}

const MEDIUM_LABEL: Record<Medium, string> = { ethernet: 'Ethernet', wifi: 'Wi-Fi', can: 'CAN bus' };
const ORDER: readonly Medium[] = ['ethernet', 'wifi', 'can'];

/** A short sample of a link, drawn with the canvas's own link styles. */
function Sample({ kind }: { kind: Medium | 'signal' }) {
  return (
    <svg className="sc-legend__sample" width={40} height={12} aria-hidden>
      {kind === 'signal' ? (
        <path d="M2 6 H38" className="sc-topo-link sc-topo-link--signal" />
      ) : (
        <g className={`sc-topo-link sc-topo-link--${kind}`}>
          <path d="M2 6 H38" />
          {kind === 'can' && <path d="M2 6 H38" className="sc-topo-link__core" />}
        </g>
      )}
    </svg>
  );
}

/**
 * What the canvas's lines and pins mean, in the bottom-left corner: each link medium on the
 * canvas with its color and line, signal wires, and the pin states.
 */
export function LinkLegend({ media, signals = false, marks = [], onClose }: LinkLegendProps) {
  const shown = ORDER.filter((m) => media.includes(m));
  return (
    <ViewCard title="Legend" corner="bottom-start" onClose={onClose}>
      <ul className="sc-legend">
        {shown.map((m) => (
          <li key={m} className="sc-legend__row">
            <Sample kind={m} />
            {MEDIUM_LABEL[m]}
          </li>
        ))}
        {signals && (
          <li className="sc-legend__row">
            <Sample kind="signal" />
            Signals
          </li>
        )}
        {marks.includes('conditioned') && (
          <li className="sc-legend__row">
            <span className="sc-legend__pin">
              <span className="sc-topo-scene__mark">
                <ConditionedIcon className="hs-icon" aria-hidden />
              </span>
            </span>
            Conditioned link
          </li>
        )}
        {marks.includes('altered') && (
          <li className="sc-legend__row">
            <span className="sc-legend__pin">
              <span className="sc-topo-scene__mark sc-topo-scene__mark--altered">
                <AlteredIcon className="hs-icon" aria-hidden />
              </span>
            </span>
            Changed while running
          </li>
        )}
        {shown.length === 0 && !signals && <li className="sc-legend__none">No links yet.</li>}
      </ul>
      <ul className="sc-legend sc-legend--pins">
        <li className="sc-legend__row">
          <span className="sc-legend__pin">
            <PinMark medium="ethernet" linked />
          </span>
          Linked interface
        </li>
        <li className="sc-legend__row">
          <span className="sc-legend__pin">
            <PinMark medium="ethernet" linked={false} />
          </span>
          Free interface
        </li>
        <li className="sc-legend__row">
          <span className="sc-legend__pin">
            <PinMark medium="signal" linked />
          </span>
          Signal group
        </li>
      </ul>
    </ViewCard>
  );
}
