import { useRef, type KeyboardEvent, type PointerEvent } from 'react';
import { clampSize, RESIZE_STEP, sizeAfterKey } from './resize';
import './ResizeHandle.css';

export interface ResizeHandleProps {
  /** What it resizes: "Resize the node library". */
  label: string;
  /** The id of the panel it resizes. */
  controls: string;
  /** x: the handle is a vertical line that sets a width; y: a horizontal line that sets a height. */
  axis: 'x' | 'y';
  /** 1 when moving right (or down) enlarges the panel, -1 when it shrinks it. */
  grow: 1 | -1;
  /** The panel's size, in pixels. */
  size: number;
  min: number;
  max: number;
  /** The size Enter and a double click return to. */
  initial: number;
  /** Counts every size in percent of the parent, for a line between two parts that share it. */
  percent?: boolean;
  onChange: (size: number) => void;
}

/**
 * The edge of a panel the user drags, or moves with the arrow keys, to make it wider or taller.
 * A focusable separator: Home and End go to the bounds, Enter and a double click to the default.
 */
export function ResizeHandle({
  label,
  controls,
  axis,
  grow,
  size,
  min,
  max,
  initial,
  percent = false,
  onChange,
}: ResizeHandleProps) {
  const start = useRef<{ at: number; size: number } | undefined>(undefined);
  const point = (e: PointerEvent) => (axis === 'x' ? e.clientX : e.clientY);
  /** What one pixel is worth in the unit of the sizes. */
  const perPixel = (handle: HTMLElement) => {
    const parent = handle.parentElement;
    if (!percent || !parent) return 1;
    return 100 / (axis === 'x' ? parent.clientWidth : parent.clientHeight);
  };
  return (
    <div
      // The panel comes before the handle when moving right or down enlarges it.
      className={`hs-resize hs-resize--${axis} hs-resize--${grow === 1 ? 'before' : 'after'}`}
      role="separator"
      aria-orientation={axis === 'x' ? 'vertical' : 'horizontal'}
      aria-label={label}
      aria-controls={controls}
      aria-valuenow={size}
      aria-valuemin={min}
      aria-valuemax={max}
      tabIndex={0}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        start.current = { at: point(e), size };
      }}
      onPointerMove={(e) => {
        const s = start.current;
        if (!s || !e.currentTarget.hasPointerCapture(e.pointerId)) return;
        onChange(clampSize(s.size + grow * (point(e) - s.at) * perPixel(e.currentTarget), min, max));
      }}
      onPointerUp={() => {
        start.current = undefined;
      }}
      onPointerCancel={() => {
        start.current = undefined;
      }}
      onDoubleClick={() => {
        onChange(initial);
      }}
      onKeyDown={(e: KeyboardEvent<HTMLElement>) => {
        // On a very wide parent the step is under one percent: a key always moves the line.
        const step = Math.max(1, RESIZE_STEP * perPixel(e.currentTarget));
        const next = sizeAfterKey(e.key, e.shiftKey, axis, grow, size, { min, max, initial }, step);
        if (next === undefined) return;
        e.preventDefault();
        onChange(next);
      }}
    />
  );
}
