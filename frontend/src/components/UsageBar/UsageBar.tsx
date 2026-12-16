import { Skeleton } from '../EmptyState';
import './UsageBar.css';
import { percent } from '../../format/percent';

/** A reclaimable or used part under this share of the bar is drawn as part of its sibling. */
const SLIVER = 0.015;

export interface UsageSegment {
  id: string;
  label: string;
  /** The amount used; null for a part that takes no measurable space (it shows in the legend only). */
  value: number | null;
  /** The share of value that could be freed; drawn hatched at the end of its segment. */
  reclaimable?: number;
  /** Replaces the legend's default detail ("18.6 GiB, 9.2 GiB reclaimable"). */
  detail?: string;
}

export interface UsageBarProps {
  /** Names the bar and the region: "Space used by Docker". */
  label: string;
  segments: readonly UsageSegment[];
  /** Turns an amount into text with its unit, such as formatBytes. */
  format: (n: number) => string;
  /** Makes each legend entry a button, such as one that opens the part's tab. */
  onSelect?: (id: string) => void;
  /** Loading shows placeholders in place of the amounts; the part names stay. */
  loading?: boolean;
}

/** The default legend detail of a segment. */
function detailOf(s: UsageSegment, format: (n: number) => string): string {
  if (s.detail) return s.detail;
  if (s.value === null) return '';
  return s.reclaimable ? `${format(s.value)}, ${format(s.reclaimable)} reclaimable` : format(s.value);
}

/**
 * How a total splits into parts: one row per part, with its name, its own bar on a scale shared by
 * every row, and its amount. Each bar can carry a reclaimable share, drawn hatched, so the rows
 * answer both "where does the space go" and "how much can be freed".
 */
export function UsageBar({ label, segments, format, onSelect, loading = false }: UsageBarProps) {
  const sized = segments.filter(
    (s): s is UsageSegment & { value: number } => s.value !== null && s.value > 0,
  );
  const total = sized.reduce((sum, s) => sum + s.value, 0);
  const max = sized.reduce((m, s) => Math.max(m, s.value), 0);
  const reclaimable = sized.reduce((sum, s) => sum + Math.min(s.reclaimable ?? 0, s.value), 0);
  const hasReclaimable = sized.some((s) => (s.reclaimable ?? 0) > 0);
  // A part thinner than this would draw as a notch, not a readable share: it joins its sibling,
  // and the row's text still gives its amount.
  const sliver = max * SLIVER;

  /** The bar of one row: used then reclaimable, scaled to the largest part. */
  const bar = (s: UsageSegment) => {
    if (loading) return <Skeleton />;
    if (s.value === null || s.value <= 0 || max === 0) return null;
    const exact = Math.min(s.reclaimable ?? 0, s.value);
    const free = exact < sliver ? 0 : s.value - exact < sliver ? s.value : exact;
    return (
      <>
        {free < s.value && (
          <span className="hs-usage__used" style={{ width: percent(s.value - free, max) }} />
        )}
        {free > 0 && <span className="hs-usage__free" style={{ width: percent(free, max) }} />}
      </>
    );
  };

  return (
    <section className="hs-usage" aria-label={label} aria-busy={loading || undefined}>
      <div className="hs-usage__head">
        {loading ? (
          <span className="hs-usage__total-skeleton">
            <Skeleton />
          </span>
        ) : (
          <p className="hs-usage__total">
            <span className="hs-usage__amount">{format(total)}</span> used
            {hasReclaimable && `, of which ${format(reclaimable)} reclaimable`}
          </p>
        )}
        {hasReclaimable && (
          <span className="hs-usage__key" aria-hidden>
            <span className="hs-usage__swatch" />
            In use
            <span className="hs-usage__swatch hs-usage__swatch--free" />
            Reclaimable
          </span>
        )}
      </div>
      <ul className="hs-usage__rows">
        {segments.map((s) => {
          const body = (
            <>
              <span className="hs-usage__name">{s.label}</span>
              <span className="hs-usage__track" aria-hidden>
                {bar(s)}
              </span>
              <span className="hs-usage__detail">
                {loading ? <Skeleton width={0.7} /> : detailOf(s, format)}
              </span>
            </>
          );
          return (
            <li key={s.id}>
              {onSelect ? (
                <button
                  type="button"
                  className="hs-usage__row hs-usage__row--button"
                  onClick={() => {
                    onSelect(s.id);
                  }}
                >
                  {body}
                </button>
              ) : (
                <span className="hs-usage__row">{body}</span>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
