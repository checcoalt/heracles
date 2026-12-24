import type { ReactNode } from 'react';
import { px } from '../px';
import type { Viewport } from './viewport';
import { useViewport, type ViewportStore } from './viewportStore';

const whole = (v: Viewport) => v;

/** The grid and the content that move and scale with the view; the content itself does not render. */
export function CanvasWorld({ viewport, children }: { viewport: ViewportStore; children: ReactNode }) {
  const { x, y, zoom } = useViewport(viewport, whole);
  const [left, top, step] = [px(-x * zoom), px(-y * zoom), px(20 * zoom)];
  return (
    <>
      <div
        className="sc-canvas__grid"
        style={{ backgroundSize: `${step} ${step}`, backgroundPosition: `${left} ${top}` }}
        aria-hidden
      />
      <div
        className="sc-canvas__world"
        style={{ transform: `translate(${left}, ${top}) scale(${String(zoom)})` }}
      >
        {children}
      </div>
    </>
  );
}
