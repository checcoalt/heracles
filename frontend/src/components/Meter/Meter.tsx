import type { ReactNode } from 'react';
import { WarningIcon, type IconComponent } from '../../icons';
import { Skeleton } from '../EmptyState';
import './Meter.css';
import { percent } from '../../format/percent';

export interface MeterProps {
  /** What is measured: "Memory", "Disk, scenarios folder". Names the meter for screen readers. */
  label: string;
  icon?: IconComponent | undefined;
  /** The amount used; null when it is not known, which draws an empty track. */
  value: number | null;
  /** The capacity the bar is drawn against. */
  max: number;
  /** The headline figure: "11.2 GiB", "23%". */
  valueText: string;
  /** The line beside the figure: "used of 31.3 GiB (36%)". */
  detail?: string | undefined;
  /** From this amount the meter warns: a marker on the track, the bar and a word in warning-fg. */
  warnAt?: number | undefined;
  /**
   * Decides the warning in place of `value >= warnAt`, for a consumer that judges it otherwise,
   * such as a level held for several samples. The marker still sits at warnAt.
   */
  warning?: boolean | undefined;
  /** The word shown while warning; it carries the warning without color. */
  warningLabel?: string;
  /**
   * The figures are the last ones known, not current: they fade and the bar turns neutral. The
   * consumer says why and since when in `note`.
   */
  stale?: boolean;
  /** A short line under the bar: "Not updated since 10:42:03". */
  note?: ReactNode | undefined;
  /** No figure yet: placeholders in place of the amounts; the label stays. */
  loading?: boolean;
  /** Content under the bar, such as a breakdown. */
  children?: ReactNode;
  /**
   * `card` (default) is a framed card with a large figure; `compact` drops the frame, padding and
   * background and puts a label-sized figure on the label's line, for stacks in a small overlay.
   */
  variant?: 'card' | 'compact';
}

/**
 * One value against a capacity, such as memory or disk: the label, the figure in text, a bar and
 * an optional warning threshold. Not for a total split into parts (UsageBar) or for task progress
 * (Progress).
 */
export function Meter({
  label,
  icon: Icon,
  value,
  max,
  valueText,
  detail,
  warnAt,
  warning: forced,
  warningLabel = 'High',
  stale = false,
  note,
  loading = false,
  children,
  variant = 'card',
}: MeterProps) {
  const compact = variant === 'compact';
  const known = !loading && value !== null && max > 0;
  const warning = known && (forced ?? (warnAt !== undefined && value >= warnAt));
  const classes = [
    'hs-meter',
    compact && 'hs-meter--compact',
    warning && 'hs-meter--warning',
    stale && 'hs-meter--stale',
  ]
    .filter(Boolean)
    .join(' ');
  const figure = loading ? (
    <span className="hs-meter__figure-skeleton">
      <Skeleton width={compact ? 0.3 : 0.6} />
    </span>
  ) : (
    <span className="hs-meter__figure">
      <span className="hs-meter__value">{valueText}</span>
      {detail && <span className="hs-meter__detail">{detail}</span>}
    </span>
  );
  return (
    <section className={classes} aria-label={label} aria-busy={loading || undefined}>
      <div className="hs-meter__head">
        {Icon && <Icon className="hs-icon" aria-hidden />}
        <span className="hs-meter__label">{label}</span>
        {compact && figure}
        {warning && (
          <span className="hs-meter__warning">
            <WarningIcon className="hs-icon" aria-hidden />
            {warningLabel}
          </span>
        )}
      </div>
      {!compact && figure}
      {/* A meter needs a value: an unknown amount is an empty track, and its figure says why. */}
      <div
        className="hs-meter__track"
        {...(known
          ? {
              role: 'meter',
              'aria-label': label,
              'aria-valuemin': 0,
              'aria-valuemax': max,
              'aria-valuenow': value,
              'aria-valuetext': [valueText, detail].filter(Boolean).join(', '),
            }
          : { 'aria-hidden': true })}
      >
        {known && <span className="hs-meter__fill" style={{ width: percent(value, max) }} />}
        {!loading && warnAt !== undefined && max > 0 && (
          <span className="hs-meter__marker" style={{ left: percent(warnAt, max) }} aria-hidden />
        )}
      </div>
      {note && <p className="hs-meter__note">{note}</p>}
      {children}
    </section>
  );
}
