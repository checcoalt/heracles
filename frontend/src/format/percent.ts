/** `n` as a share of `max` for a CSS width, kept between 0% and 100%; 0% when `max` is not positive. */
export function percent(n: number, max: number): string {
  if (!(max > 0)) return '0%';
  return `${String(Math.min(100, Math.max(0, (n / max) * 100)))}%`;
}

/** A percentage in whole numbers: "42%". */
export function wholePercent(n: number): string {
  return `${String(Math.round(n))}%`;
}
