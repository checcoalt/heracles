/** Binary units, so the label matches the 1024 the value is divided by. */
const UNITS = ['KiB', 'MiB', 'GiB', 'TiB'] as const;

/** Below this a value keeps one decimal ("18.6 GiB"); above, none ("438 MiB"). */
const DECIMALS_BELOW = 100;

/** A byte count with its binary unit and a regular space: "512 B", "3.0 MiB", "438 MiB". */
export function formatBytes(n: number): string {
  if (n < 1024) return `${String(Math.max(0, Math.round(n)))} B`;
  let v = n / 1024;
  let u = 0;
  while (v >= 1024 && u < UNITS.length - 1) {
    v /= 1024;
    u += 1;
  }
  // Rounding can reach 1024 (1023.96 KiB): show the next unit instead.
  if (Number(v.toFixed(v < DECIMALS_BELOW ? 1 : 0)) >= 1024 && u < UNITS.length - 1) {
    v /= 1024;
    u += 1;
  }
  return `${v.toFixed(v < DECIMALS_BELOW ? 1 : 0)} ${UNITS[u]}`;
}
