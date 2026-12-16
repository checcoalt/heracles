import { useLayoutEffect, useRef, useState } from 'react';
import { categoryLabel, categoryToken, colorCategory, compareCategories } from './categories';
import './CategoryMix.css';

export interface CategoryCount {
  category: string;
  count: number;
}

export interface CategoryMixProps {
  /** Nodes per library category; zero counts are left out. */
  counts: readonly CategoryCount[];
  /** Only the counts, without the bar: for narrow rows and cells. */
  compact?: boolean;
  /** Lines the counts may take; the ones that do not fit fold into "+N more". */
  maxLines?: number;
}

/** "Field: 3 nodes". */
function describe(c: CategoryCount): string {
  return `${categoryLabel(c.category)}: ${String(c.count)} ${c.count === 1 ? 'node' : 'nodes'}`;
}

/**
 * How many of the items fit in `maxLines` lines of `width`, the "+N more" item included when some
 * do not. Items wrap like the flex row they are drawn in.
 */
export function countFitting(
  widths: readonly number[],
  moreWidth: number,
  width: number,
  gap: number,
  maxLines: number,
): number {
  const lines = (sizes: readonly number[]) => {
    let n = sizes.length > 0 ? 1 : 0;
    let used = 0;
    for (const w of sizes) {
      const next = used === 0 ? w : used + gap + w;
      if (next > width && used > 0) {
        n += 1;
        used = w;
      } else used = next;
    }
    return n;
  };
  if (lines(widths) <= maxLines) return widths.length;
  for (let k = widths.length - 1; k >= 0; k -= 1) {
    if (lines([...widths.slice(0, k), moreWidth]) <= maxLines) return k;
  }
  return 0;
}

/**
 * The nodes of something (a scenario, a selection) by library category: a bar with one segment per
 * category, each naming itself on hover, and the counts with their category names. Counts that do
 * not fit their lines fold into "+N more", whose tooltip lists them; assistive technology still
 * reads every count. Each category has its own color; an unknown one is drawn as custom, and the
 * name always says which it is.
 */
export function CategoryMix({ counts, compact = false, maxLines = 2 }: CategoryMixProps) {
  const shown = counts.filter((c) => c.count > 0).sort((a, b) => compareCategories(a.category, b.category));
  const ghost = useRef<HTMLUListElement>(null);
  const [fit, setFit] = useState(shown.length);
  const key = shown.map(describe).join('|');

  useLayoutEffect(() => {
    const g = ghost.current;
    if (!g || typeof ResizeObserver === 'undefined') return;
    const measure = () => {
      const items = [...g.children] as HTMLElement[];
      const more = items.pop();
      if (!more || g.clientWidth === 0) return;
      const gap = parseFloat(getComputedStyle(g).columnGap) || 0;
      setFit(
        countFitting(
          items.map((i) => i.getBoundingClientRect().width),
          more.getBoundingClientRect().width,
          g.clientWidth,
          gap,
          maxLines,
        ),
      );
    };
    // The items too: their widths change when the web font arrives, the list's does not.
    const observer = new ResizeObserver(measure);
    observer.observe(g);
    for (const item of g.children) observer.observe(item);
    measure();
    return () => {
      observer.disconnect();
    };
  }, [key, maxLines]);

  if (shown.length === 0) return <span className="hs-mix hs-mix--empty">No nodes</span>;
  const hidden = shown.slice(fit);
  const count = (c: CategoryCount, extra = '') => (
    <>
      <span className={`hs-mix__swatch hs-mix__segment--${colorCategory(c.category)}${extra}`} aria-hidden />
      <span className="hs-mix__name">{categoryLabel(c.category)}</span>
      <span className="hs-mix__number">{c.count}</span>
    </>
  );
  return (
    <div className={compact ? 'hs-mix hs-mix--compact' : 'hs-mix'}>
      {!compact && (
        <span className="hs-mix__bar" aria-hidden>
          {shown.map((c) => (
            <span
              key={c.category}
              className={`hs-mix__segment hs-mix__segment--${colorCategory(c.category)}`}
              style={{ flexGrow: c.count }}
              data-tip={describe(c)}
              data-tip-dots={categoryToken(c.category)}
            />
          ))}
        </span>
      )}
      <ul className="hs-mix__counts" aria-label="Nodes by category">
        {shown.map((c, i) => (
          <li key={c.category} className={i < fit ? 'hs-mix__count' : 'hs-visually-hidden'}>
            {count(c)}
          </li>
        ))}
        {hidden.length > 0 && (
          <li
            className="hs-mix__more"
            aria-hidden
            data-tip={hidden.map(describe).join('\n')}
            data-tip-dots={hidden.map((c) => categoryToken(c.category)).join(' ')}
          >
            +{hidden.length} more
          </li>
        )}
      </ul>
      {/* Every count at full size, out of sight: what the fitting is measured on. */}
      <ul className="hs-mix__counts hs-mix__ghost" ref={ghost} aria-hidden>
        {shown.map((c) => (
          <li key={c.category} className="hs-mix__count">
            {count(c)}
          </li>
        ))}
        <li className="hs-mix__more">+{shown.length} more</li>
      </ul>
    </div>
  );
}
