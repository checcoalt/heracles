/** Pixels one arrow key moves the handle; Shift moves four times as far. */
export const RESIZE_STEP = 16;

/** Keeps a size within its bounds, in whole units. */
export function clampSize(size: number, min: number, max: number): number {
  return Math.round(Math.min(max, Math.max(min, size)));
}

/**
 * The size after a key on a handle, or undefined for a key it ignores. Arrows along the handle's
 * axis grow or shrink the panel by `step` (four times with Shift), Home and End go to the
 * bounds, Enter returns to the default. `grow` is 1 when moving right or down enlarges the panel.
 */
export function sizeAfterKey(
  key: string,
  shift: boolean,
  axis: 'x' | 'y',
  grow: 1 | -1,
  size: number,
  bounds: { min: number; max: number; initial: number },
  step = RESIZE_STEP,
): number | undefined {
  const move = grow * step * (shift ? 4 : 1);
  const forward = axis === 'x' ? 'ArrowRight' : 'ArrowDown';
  const back = axis === 'x' ? 'ArrowLeft' : 'ArrowUp';
  if (key === forward) return clampSize(size + move, bounds.min, bounds.max);
  if (key === back) return clampSize(size - move, bounds.min, bounds.max);
  if (key === 'Home') return bounds.min;
  if (key === 'End') return bounds.max;
  if (key === 'Enter') return bounds.initial;
  return undefined;
}
