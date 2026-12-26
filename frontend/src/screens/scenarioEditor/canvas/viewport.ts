import type { Box } from '../drawings/types';

/** Where the canvas world sits in the editor's view: its scale and the world point at the view's top left. */
export interface Viewport {
  /** 1 is 100 percent. */
  zoom: number;
  /** The world point shown at the view's top-left corner. */
  x: number;
  y: number;
}

/** The zoom range, 25 to 200 percent. */
export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 2;

/** The zoom steps the buttons and Ctrl+plus/minus go through. */
export const ZOOM_STEPS = [0.25, 0.5, 0.75, 1, 1.5, 2] as const;

/** How far, in screen pixels, a pressed pointer goes before a gesture starts: less is a click. */
export const DRAG_START = 3;

/** Under this zoom nodes draw as their symbol (piece 2). */
export const SYMBOL_BELOW = 0.6;

/** The margin Fit leaves around everything, in view px. */
export const FIT_MARGIN = 48;

/** A zoom kept inside the range. */
export function clampZoom(zoom: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom));
}

/** The next step up (1) or down (-1) from a zoom that may sit between steps. */
export function stepZoom(zoom: number, dir: 1 | -1): number {
  if (dir > 0) return ZOOM_STEPS.find((s) => s > zoom + 1e-6) ?? MAX_ZOOM;
  return [...ZOOM_STEPS].reverse().find((s) => s < zoom - 1e-6) ?? MIN_ZOOM;
}

/** The world point under a view point. */
export function toWorld(v: Viewport, px: number, py: number): [number, number] {
  return [v.x + px / v.zoom, v.y + py / v.zoom];
}

/** The view point of a world point. */
export function toView(v: Viewport, wx: number, wy: number): [number, number] {
  return [(wx - v.x) * v.zoom, (wy - v.y) * v.zoom];
}

/** The viewport zoomed to `zoom`, keeping the world point under the view point (px, py) in place. */
export function zoomAt(v: Viewport, zoom: number, px: number, py: number): Viewport {
  const z = clampZoom(zoom);
  const [wx, wy] = toWorld(v, px, py);
  return { zoom: z, x: wx - px / z, y: wy - py / z };
}

/** The viewport moved by a view-px delta (a drag moves the world with the pointer). */
export function panBy(v: Viewport, dx: number, dy: number): Viewport {
  return { ...v, x: v.x - dx / v.zoom, y: v.y - dy / v.zoom };
}

/** The world box the view shows. */
export function visibleBox(v: Viewport, width: number, height: number): Box {
  return { x: v.x, y: v.y, width: width / v.zoom, height: height / v.zoom };
}

/** The viewport centered on a world point at the same zoom (the minimap's jump). */
export function centerOn(v: Viewport, wx: number, wy: number, width: number, height: number): Viewport {
  return { ...v, x: wx - width / 2 / v.zoom, y: wy - height / 2 / v.zoom };
}

/**
 * The viewport that shows `bounds` whole inside a view of width x height with FIT_MARGIN around it,
 * at the largest zoom in range, never above 100 percent so a small topology is not blown up.
 */
export function fit(bounds: Box | undefined, width: number, height: number): Viewport {
  if (!bounds || bounds.width <= 0 || bounds.height <= 0) return { zoom: 1, x: 0, y: 0 };
  const zx = (width - FIT_MARGIN * 2) / bounds.width;
  const zy = (height - FIT_MARGIN * 2) / bounds.height;
  const zoom = clampZoom(Math.min(zx, zy, 1));
  return {
    zoom,
    x: bounds.x + bounds.width / 2 - width / 2 / zoom,
    y: bounds.y + bounds.height / 2 - height / 2 / zoom,
  };
}
