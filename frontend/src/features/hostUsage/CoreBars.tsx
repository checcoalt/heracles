import type { CoreUsage } from '../../hooks/useHostUsage';
import './CoreBars.css';

const pct = (n: number) => `${String(Math.round(n))}%`;

/** One bar per CPU core, as high as its share, and the busiest one in words; nothing without cores. */
export function CoreBars({ cores }: { cores: readonly CoreUsage[] }) {
  const [first] = cores;
  if (!first) return null;
  const busiest = cores.reduce((best, c) => (c.percent > best.percent ? c : best), first);
  return (
    <div className="sc-cores">
      <div className="sc-cores__bars" aria-hidden>
        {cores.map((c) => (
          <span key={c.index} className="sc-cores__bar" title={`Core ${String(c.index)}: ${pct(c.percent)}`}>
            <span className="sc-cores__fill" style={{ height: pct(c.percent) }} />
          </span>
        ))}
      </div>
      <p className="sc-cores__caption">
        Busiest: core {busiest.index}, {pct(busiest.percent)}
      </p>
    </div>
  );
}
