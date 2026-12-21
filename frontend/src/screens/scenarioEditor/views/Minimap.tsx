import { useEffect, useRef, useState, type PointerEvent } from 'react';
import type { Category } from '../../../components';
import type { AnnotationColor, Box } from '../drawings/types';
import { ViewCard } from './ViewCard';

export interface MinimapProps {
  /** Everything on the canvas, in canvas px. */
  world: Box;
  /** The part the editor shows now. */
  view: Box;
  nodes: readonly (Box & { category: Category })[];
  areas?: readonly (Box & { color: AnnotationColor })[];
  /** Click: center the view on a canvas point. */
  onJump: (x: number, y: number) => void;
  /** Dragging the view box: move the view by a canvas delta. */
  onPan: (dx: number, dy: number) => void;
  /** Wheel: zoom in (1) or out (-1). */
  onZoom: (step: 1 | -1) => void;
  onClose: () => void;
}

/** The map's drawing size, in px. */
const MAP_W = 224;
const MAP_H = 140;

/**
 * The whole canvas in small, in the bottom-right corner: areas as tints, nodes as blocks of their
 * category color, the view as an accent box. Click jumps, dragging the box pans, the wheel zooms.
 * The map is a pointer aid, hidden from screen readers; the canvas has its own keyboard moves.
 */
export function Minimap({ world, view, nodes, areas = [], onJump, onPan, onZoom, onClose }: MinimapProps) {
  const svgRef = useRef<SVGSVGElement>(null);
  const [dragFrom, setDragFrom] = useState<[number, number] | undefined>();
  const pendingJump = useRef<{ id: number; start: [number, number] } | undefined>(undefined);
  // One canvas px in map px: the world fits the map, keeping its proportions.
  const scale = Math.min(MAP_W / Math.max(world.width, 1), MAP_H / Math.max(world.height, 1));

  /** The canvas point under a pointer on the map. */
  const toWorld = (e: { clientX: number; clientY: number; currentTarget: Element }): [number, number] => {
    const r = e.currentTarget.getBoundingClientRect();
    return [world.x + (e.clientX - r.left) / scale, world.y + (e.clientY - r.top) / scale];
  };

  // The wheel must not scroll the page while it zooms, so it needs a non-passive listener.
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return undefined;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      onZoom(e.deltaY < 0 ? 1 : -1);
    };
    el.addEventListener('wheel', wheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', wheel);
    };
  }, [onZoom]);

  const inView = ([x, y]: [number, number]) =>
    x >= view.x && x <= view.x + view.width && y >= view.y && y <= view.y + view.height;

  const down = (e: PointerEvent<SVGSVGElement>) => {
    const p = toWorld(e);
    if (inView(p)) {
      pendingJump.current = undefined;
      e.currentTarget.setPointerCapture(e.pointerId);
      setDragFrom(p);
    } else {
      // Jump completes on pointerup inside the minimap so the pointer can leave to cancel (WCAG 2.5.2).
      pendingJump.current = { id: e.pointerId, start: [e.clientX, e.clientY] };
    }
  };
  const move = (e: PointerEvent<SVGSVGElement>) => {
    if (!dragFrom) return;
    const p = toWorld(e);
    onPan(p[0] - dragFrom[0], p[1] - dragFrom[1]);
    setDragFrom(p);
  };
  const up = (e: PointerEvent<SVGSVGElement>) => {
    if (dragFrom) {
      setDragFrom(undefined);
      return;
    }
    const pending = pendingJump.current;
    pendingJump.current = undefined;
    if (pending?.id === e.pointerId) {
      const p = toWorld(e);
      onJump(p[0], p[1]);
    }
  };
  const cancel = () => {
    pendingJump.current = undefined;
    setDragFrom(undefined);
  };

  return (
    <ViewCard title="Minimap" corner="bottom-end" onClose={onClose}>
      <svg
        ref={svgRef}
        className={`sc-minimap${dragFrom ? ' is-dragging' : ''}`}
        width={MAP_W}
        height={MAP_H}
        viewBox={`${String(world.x)} ${String(world.y)} ${String(MAP_W / scale)} ${String(MAP_H / scale)}`}
        aria-hidden
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerLeave={() => {
          pendingJump.current = undefined;
        }}
        onPointerCancel={cancel}
      >
        {areas.map((a, i) => (
          <rect
            key={`a${String(i)}`}
            className="sc-minimap__area"
            x={a.x}
            y={a.y}
            width={a.width}
            height={a.height}
            style={{ fill: `var(--annotation-${a.color}-tint)`, stroke: `var(--annotation-${a.color}-fg)` }}
          />
        ))}
        {nodes.map((n, i) => (
          <rect
            key={`n${String(i)}`}
            x={n.x}
            y={n.y}
            width={n.width}
            height={n.height}
            rx={8}
            style={{ fill: `var(--category-${n.category}-fg)` }}
          />
        ))}
        <rect
          className="sc-minimap__view"
          x={view.x}
          y={view.y}
          width={view.width}
          height={view.height}
          style={{ strokeWidth: 2 / scale }}
        />
      </svg>
    </ViewCard>
  );
}

/** Whether everything fits in the view, so the minimap has nothing to add. */
export function fitsInView(world: Box, view: Box): boolean {
  return (
    world.x >= view.x &&
    world.y >= view.y &&
    world.x + world.width <= view.x + view.width &&
    world.y + world.height <= view.y + view.height
  );
}
