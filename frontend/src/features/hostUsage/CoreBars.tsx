import { wholePercent } from '../../format/percent';
import type { CoreUsage } from './types';
import './CoreBars.css';

/** One bar per CPU core, as high as its share, and the busiest one in words; nothing without cores. */
export function CoreBars({ cores }: { cores: readonly CoreUsage[] }) {
  const [first] = cores;
  if (!first) return null;
  const busiest = cores.reduce((best, c) => (c.percent > best.percent ? c : best), first);
  return (
    <div className="sc-cores">
      <div className="sc-cores__bars" aria-hidden>
        {cores.map((c) => (
          <span
            key={c.index}
            className="sc-cores__bar"
            data-tip={`Core ${String(c.index)}: ${wholePercent(c.percent)}`}
          >
            <span className="sc-cores__fill" style={{ height: wholePercent(c.percent) }} />
          </span>
        ))}
      </div>
      <p className="sc-cores__caption">
        Busiest: core {busiest.index}, {wholePercent(busiest.percent)}
      </p>
    </div>
  );
}
