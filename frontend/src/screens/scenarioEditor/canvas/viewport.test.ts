import { describe, expect, it } from 'vitest';
import {
  MAX_ZOOM,
  MIN_ZOOM,
  centerOn,
  clampZoom,
  fit,
  panBy,
  stepZoom,
  toView,
  toWorld,
  visibleBox,
  zoomAt,
  zoomLabel,
} from './viewport';

const V = { zoom: 1, x: 0, y: 0 };

describe('viewport', () => {
  it('keeps the zoom between 25 and 200 percent', () => {
    expect(clampZoom(0.1)).toBe(MIN_ZOOM);
    expect(clampZoom(3)).toBe(MAX_ZOOM);
    expect(clampZoom(0.8)).toBe(0.8);
  });

  it('steps to the next zoom step, also from a zoom between steps', () => {
    expect(stepZoom(1, 1)).toBe(1.5);
    expect(stepZoom(1, -1)).toBe(0.75);
    expect(stepZoom(0.6, 1)).toBe(0.75);
    expect(stepZoom(0.6, -1)).toBe(0.5);
    expect(stepZoom(2, 1)).toBe(MAX_ZOOM);
    expect(stepZoom(0.25, -1)).toBe(MIN_ZOOM);
  });

  it('converts between view and world points both ways', () => {
    const v = { zoom: 0.5, x: 100, y: 40 };
    expect(toWorld(v, 50, 20)).toEqual([200, 80]);
    expect(toView(v, 200, 80)).toEqual([50, 20]);
  });

  it('zooms around the pointer, keeping the world point under it still', () => {
    const v = zoomAt(V, 2, 200, 100);
    expect(v.zoom).toBe(2);
    expect(toView(v, 200, 100)).toEqual([200, 100]);
  });

  it('pans with the pointer, in view px at any zoom', () => {
    expect(panBy({ zoom: 2, x: 0, y: 0 }, 40, -20)).toEqual({ zoom: 2, x: -20, y: 10 });
  });

  it('reports the world box in view, and centers on a point', () => {
    expect(visibleBox({ zoom: 0.5, x: 10, y: 20 }, 800, 600)).toEqual({
      x: 10,
      y: 20,
      width: 1600,
      height: 1200,
    });
    expect(centerOn(V, 500, 300, 800, 600)).toEqual({ zoom: 1, x: 100, y: 0 });
  });

  it('fits a topology with a margin, never above 100 percent, and resets without one', () => {
    const big = fit({ x: 0, y: 0, width: 1808, height: 400 }, 1000, 600);
    expect(big.zoom).toBeCloseTo(0.5);
    expect(toView(big, 904, 200)).toEqual([500, 300]);
    expect(fit({ x: 0, y: 0, width: 100, height: 100 }, 1000, 600).zoom).toBe(1);
    expect(fit(undefined, 1000, 600)).toEqual({ zoom: 1, x: 0, y: 0 });
  });

  it('labels a zoom as a whole percent', () => {
    expect(zoomLabel(0.746)).toBe('75%');
  });
});
