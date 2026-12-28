import { DRAG_START } from '../canvas/viewport';
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
  useContext,
} from 'react';
import { ViewportContext } from '../canvas/viewportStore';
import { NODE_SIZE, GRID, busBox, formOffset, snap } from '../topology/geometry';
import { TopologyScene, type TopologySceneProps } from '../topology/TopologyScene';
import { DrawingBar } from './DrawingBar';
import { DrawingItem, type DrawingPart } from './DrawingItem';
import {
  BAND,
  DEFAULT_SIZE,
  HANDLES,
  MIN_SIZE,
  anchorOf,
  boxOf,
  canReorder,
  carriedBy,
  fitAround,
  flowRoute,
  labelWidth,
  moveDrawings,
  nearestSide,
  nodeAt,
  overlaps,
  paintOrder,
  reorder,
  resizeBox,
  settle,
  stepResize,
  type Band,
  type Guide,
  type Handle,
  type Point,
} from './drawGeometry';
import {
  KIND_LABEL,
  TOOLS,
  toolFor,
  type AnnotationColor,
  type Box,
  type DrawTool,
  type Drawing,
  type FlowEnd,
  type NodeBox,
} from './types';
import './Drawings.css';
import { px } from '../px';
import { newId } from '../../../api/newId';
import { savedSingleKeyShortcuts } from '../../../hooks/useSingleKeyShortcuts';
import { typing } from '../typing';
import { GuideLines } from './GuideLines';

export interface AnnotatedSceneProps extends Omit<TopologySceneProps, 'layers'> {
  drawings: readonly Drawing[];
  /** Called with the drawings after every change. */
  onChange: (drawings: Drawing[]) => void;
  /** An area carried these nodes to these top-left corners. */
  onNodesMove: (positions: Record<string, Point>) => void;
  /** An edit finished (a gesture ended, a key, a bar change): one undo step, labeled like "move of note". */
  onCommit: (label: string) => void;
  selected: string | undefined;
  onSelectedChange: (id: string | undefined) => void;
  /** The tool drawing now (the editor's Draw menu). */
  tool: DrawTool | undefined;
  onToolChange: (tool: DrawTool | undefined) => void;
  /** The images of src/files the Image tool can place, by path. */
  images?: readonly string[];
  /** What the image drawings show, by path. */
  pictures?: Readonly<Record<string, string>>;
  /** The middle of what is in view, where Enter places a drawing; the scene's by default. */
  middle?: () => Point;
  /** The drawings can be selected and read, not changed, and no tool draws. */
  readOnly?: boolean;
  /**
   * The one item Tab stops on, as "drawing:id"; the other drawings are then reached with the
   * canvas keys. Without it every drawing is a stop.
   */
  tabStop?: string | undefined;
}

/** The color each tool starts with, until the user picks another for that kind. */
const START_COLOR: Record<DrawTool, AnnotationColor> = {
  area: 'blue',
  boundary: 'amber',
  flow: 'red',
  note: 'neutral',
  label: 'neutral',
  image: 'neutral',
};

/** A pointer gesture in progress; `moved` once the pointer went past DRAG_START. */
type Drag = { start: Point; moved?: boolean } & (
  | {
      kind: 'move';
      id: string;
      base: readonly Drawing[];
      corners: ReadonlyMap<string, Point>;
      carry: { drawings: string[]; nodes: string[] };
    }
  | { kind: 'resize'; id: string; handle: Handle; base: Box }
  | { kind: 'end'; id: string; which: 'from' | 'to' }
  | { kind: 'mid'; id: string }
  | { kind: 'create'; tool: DrawTool; current: Point }
);

/** The scene point under a pointer, from the scene the event happened in, under a view zoomed by `scale`. */
function scenePoint(
  e: { clientX: number; clientY: number; currentTarget: EventTarget },
  scale: number,
): Point {
  const root = (e.currentTarget as Element).closest('.sc-draw-root');
  const r = root?.getBoundingClientRect();
  return r ? [(e.clientX - r.left) / scale, (e.clientY - r.top) / scale] : [e.clientX, e.clientY];
}

/** What an edit of a drawing is called in the undo history: "move of note", "new area". */
function editLabel(verb: string, d: Drawing | undefined): string {
  return d ? `${verb} of ${KIND_LABEL[d.kind].toLowerCase()}` : verb;
}

/**
 * A topology with its drawings, and everything that edits them: the six tools (A, B, F, T, G, I
 * or the Draw menu), selection, moving with alignment guides (an area carries what lies wholly
 * inside it; Alt moves it alone), eight resize handles with a size readout, flow ends that attach
 * to node sides, in-place text, the floating bar, and the keyboard equivalents of each gesture.
 */
export function AnnotatedScene({
  drawings: given,
  onChange,
  onNodesMove,
  onCommit,
  selected,
  onSelectedChange,
  tool: chosenTool,
  onToolChange,
  images = [],
  pictures = {},
  readOnly = false,
  tabStop,
  nodes,
  buses = [],
  zoom,
  width,
  height,
  middle = () => [width / 2, height / 2],
  label,
  ...scene
}: AnnotatedSceneProps) {
  // Read only, every drawing is as if locked in place.
  const drawings = readOnly ? given.map((d): Drawing => ({ ...d, locked: true })) : given;
  const tool = readOnly ? undefined : chosenTool;
  const [editing, setEditing] = useState<string | undefined>();
  const [colors, setColors] = useState<Record<DrawTool, AnnotationColor>>(START_COLOR);
  const [drag, setDrag] = useState<Drag | undefined>();
  const [guides, setGuides] = useState<Guide[]>([]);
  const [hoverNode, setHoverNode] = useState<string | undefined>();
  const rootRef = useRef<HTMLDivElement>(null);
  const viewport = useContext(ViewportContext);
  // What to focus after the next render: a drawing by id, or the scene itself.
  const [focusTo, setFocusTo] = useState<{ id?: string } | undefined>();

  const { width: nw, height: nh } = NODE_SIZE[zoom];
  // Forms are centered on the card: the drawings see each node where it is drawn.
  const { dx: ox, dy: oy } = formOffset(zoom);
  const boxes: NodeBox[] = useMemo(
    () => nodes.map((p) => ({ name: p.node.name, x: p.x + ox, y: p.y + oy, width: nw, height: nh })),
    [nodes, nw, nh, ox, oy],
  );
  const current = drawings.find((d) => d.id === selected);

  // Focus moves after the render that shows its target.
  useEffect(() => {
    if (!focusTo) return;
    const root = rootRef.current;
    const el = focusTo.id ? root?.querySelector<HTMLElement>(`[data-draw-id="${focusTo.id}"]`) : root;
    el?.focus();
  }, [focusTo]);

  // A tool takes the focus, so Enter places it from wherever it was chosen.
  useEffect(() => {
    if (tool) rootRef.current?.focus({ preventScroll: true });
  }, [tool]);

  const update = (id: string, fn: (d: Drawing) => Drawing) => {
    onChange(drawings.map((d) => (d.id === id ? fn(d) : d)));
  };

  /** Moves drawings and nodes from where `base` and `corners` have them, as an area carries them. */
  const moveAll = (
    base: readonly Drawing[],
    corners: ReadonlyMap<string, Point>,
    ids: ReadonlySet<string>,
    dx: number,
    dy: number,
  ) => {
    const moved = moveDrawings(base, { nodes: [...corners.keys()], drawings: [...ids] }, dx, dy);
    // What did not move stays as it is now: another client may have changed it since `base`.
    const next = new Map(moved.filter((d, i) => d !== base[i]).map((d) => [d.id, d]));
    onChange(drawings.map((x) => next.get(x.id) ?? x));
    if (corners.size > 0)
      onNodesMove(Object.fromEntries([...corners].map(([n, [x, y]]) => [n, [x + dx, y + dy]])));
  };

  /** Where the named nodes and buses are now. */
  const cornersOf = (names: readonly string[]) =>
    new Map(
      [...nodes.map((p) => ({ name: p.node.name, x: p.x, y: p.y })), ...buses]
        .filter((p) => names.includes(p.name))
        .map((p) => [p.name, [p.x, p.y] as Point]),
    );

  /** What moving a drawing carries: for an area, what is inside it. */
  const carriedWith = (d: Drawing) =>
    d.kind === 'area'
      ? carriedBy(d, drawings, [...boxes, ...buses.map((b) => ({ name: b.name, ...busBox(b) }))])
      : { drawings: [], nodes: [] };

  const focusItem = (id: string) => {
    setFocusTo({ id });
  };
  const focusScene = () => {
    setFocusTo({});
  };

  const select = (id: string | undefined) => {
    onSelectedChange(id);
    setEditing(undefined);
  };

  const remove = (id: string) => {
    const d = drawings.find((x) => x.id === id);
    onChange(drawings.filter((x) => x.id !== id));
    onCommit(editLabel('delete', d));
    onSelectedChange(undefined);
    focusScene();
  };

  /** A new drawing of `t` from `a` to `b` (equal for a click), selected; text kinds start editing. */
  const create = (t: DrawTool, a: Point, b: Point) => {
    const click = Math.hypot(b[0] - a[0], b[1] - a[1]) < GRID;
    const size = DEFAULT_SIZE[t];
    const color = colors[t];
    const id = newId();
    const box: Box = click
      ? { x: snap(a[0]), y: snap(a[1]), width: size.width, height: size.height }
      : {
          x: snap(Math.min(a[0], b[0])),
          y: snap(Math.min(a[1], b[1])),
          width: Math.max(MIN_SIZE, snap(Math.abs(b[0] - a[0]))),
          height: Math.max(MIN_SIZE, snap(Math.abs(b[1] - a[1]))),
        };
    const end = click
      ? ([snap(a[0]) + size.width, snap(a[1])] as Point)
      : ([snap(b[0]), snap(b[1])] as Point);
    const attach = (p: Point): FlowEnd => {
      const n = nodeAt(boxes, p);
      return n ? { node: n.name, side: nearestSide(n, p) } : { x: snap(p[0]), y: snap(p[1]) };
    };
    let d: Drawing;
    switch (t) {
      case 'area':
        d = { id, kind: 'area', color, label: '', ...box };
        break;
      case 'note':
        d = { id, kind: 'note', color, text: '', ...box };
        break;
      case 'label':
        d = { id, kind: 'label', color, text: '', x: box.x, y: box.y, width: labelWidth(''), height: 40 };
        break;
      case 'image': {
        const path = images[0];
        if (path === undefined) return;
        d = { id, kind: 'image', color, path, alt: path, ...box };
        break;
      }
      case 'boundary':
        d = {
          id,
          kind: 'boundary',
          color,
          label: '',
          x1: snap(a[0]),
          y1: snap(a[1]),
          x2: end[0],
          y2: end[1],
        };
        break;
      case 'flow':
        d = { id, kind: 'flow', color, label: '', from: attach(a), to: attach(end) };
        break;
    }
    onChange([...drawings, d]);
    onCommit(`new ${KIND_LABEL[d.kind].toLowerCase()}`);
    onToolChange(undefined);
    onSelectedChange(id);
    setEditing(t === 'image' ? undefined : id);
    if (t === 'image') focusItem(id);
  };

  /** The other boxes a moving drawing aligns to: nodes and drawings that do not move with it. */
  const othersFor = (skip: ReadonlySet<string>, skipNodes: ReadonlySet<string>): Box[] => [
    ...boxes.filter((b) => !skipNodes.has(b.name)),
    ...drawings.flatMap((d) => {
      if (skip.has(d.id)) return [];
      const b = boxOf(d, boxes);
      return b ? [b] : [];
    }),
  ];

  const startDrag = (e: PointerEvent<HTMLElement>, d: Drawing, part: DrawingPart) => {
    if (e.button !== 0) return;
    e.stopPropagation();
    if (editing === d.id) return;
    select(d.id);
    if (d.locked) return;
    const start = scenePoint(e, viewport.get().zoom);
    // An attached flow's body reroutes its middle; a free flow moves whole.
    if (d.kind === 'flow' && part !== 'label' && (!('x' in d.from) || !('x' in d.to))) {
      setDrag({ kind: 'mid', id: d.id, start });
      return;
    }
    const carry = e.altKey ? { drawings: [], nodes: [] } : carriedWith(d);
    setDrag({
      kind: 'move',
      id: d.id,
      start,
      base: drawings,
      corners: cornersOf(carry.nodes),
      carry,
    });
  };

  const startHandle = (e: PointerEvent<HTMLElement>, d: Drawing, handle: Handle) => {
    e.stopPropagation();
    e.preventDefault();
    const b = boxOf(d, boxes);
    if (b) setDrag({ kind: 'resize', id: d.id, handle, start: scenePoint(e, viewport.get().zoom), base: b });
  };

  const startEnd = (e: PointerEvent<HTMLElement>, d: Drawing, which: 'from' | 'to' | 'mid') => {
    e.stopPropagation();
    e.preventDefault();
    const start = scenePoint(e, viewport.get().zoom);
    setDrag(which === 'mid' ? { kind: 'mid', id: d.id, start } : { kind: 'end', id: d.id, which, start });
  };

  // The gesture follows the pointer anywhere on the page until it is released.
  useEffect(() => {
    if (!drag) return undefined;
    const rect = rootRef.current?.getBoundingClientRect();
    const scale = viewport.get().zoom;
    const fromRoot = (ev: { clientX: number; clientY: number }): Point =>
      rect ? [(ev.clientX - rect.left) / scale, (ev.clientY - rect.top) / scale] : [ev.clientX, ev.clientY];
    const move = (ev: globalThis.PointerEvent) => {
      const p = fromRoot(ev);
      if (!drag.moved) {
        if (Math.hypot(p[0] - drag.start[0], p[1] - drag.start[1]) * scale <= DRAG_START) return;
        setDrag({ ...drag, moved: true });
      }
      switch (drag.kind) {
        case 'create':
          setDrag({ ...drag, moved: true, current: p });
          setHoverNode(drag.tool === 'flow' ? nodeAt(boxes, p)?.name : undefined);
          return;
        case 'move': {
          const self = drag.base.find((x) => x.id === drag.id);
          const b = self && boxOf(self, boxes);
          if (!self || !b) return;
          const raw = { ...b, x: b.x + p[0] - drag.start[0], y: b.y + p[1] - drag.start[1] };
          const skip = new Set([drag.id, ...drag.carry.drawings]);
          const settled = settle(raw, othersFor(skip, new Set(drag.carry.nodes)));
          const dx = settled.x - b.x;
          const dy = settled.y - b.y;
          setGuides(settled.guides);
          moveAll(drag.base, drag.corners, skip, dx, dy);
          return;
        }
        case 'resize': {
          const box = resizeBox(drag.base, drag.handle, p[0] - drag.start[0], p[1] - drag.start[1], {
            keepRatio: ev.shiftKey,
            fromCenter: ev.altKey,
          });
          update(drag.id, (x) => ('width' in x ? { ...x, ...box } : x));
          return;
        }
        case 'end': {
          const n = nodeAt(boxes, p);
          setHoverNode(n?.name);
          update(drag.id, (x) => {
            if (x.kind === 'flow') {
              const end: FlowEnd = n
                ? { node: n.name, side: nearestSide(n, p) }
                : { x: snap(p[0]), y: snap(p[1]) };
              const rest = { ...x };
              delete rest.mid;
              return { ...rest, [drag.which]: end };
            }
            if (x.kind === 'boundary') {
              let q: Point = [snap(p[0]), snap(p[1])];
              const other: Point = drag.which === 'from' ? [x.x2, x.y2] : [x.x1, x.y1];
              // Shift keeps the line level or upright.
              if (ev.shiftKey)
                q =
                  Math.abs(q[0] - other[0]) >= Math.abs(q[1] - other[1])
                    ? [q[0], other[1]]
                    : [other[0], q[1]];
              return drag.which === 'from' ? { ...x, x1: q[0], y1: q[1] } : { ...x, x2: q[0], y2: q[1] };
            }
            return x;
          });
          return;
        }
        case 'mid': {
          update(drag.id, (x) => {
            if (x.kind !== 'flow') return x;
            const r = flowRoute(x, boxes);
            if (!r) return x;
            return { ...x, mid: snap(r.axis === 'x' ? p[0] : p[1]) };
          });
          return;
        }
      }
    };
    const up = (ev: globalThis.PointerEvent) => {
      if (drag.kind === 'create') {
        if (ev.type === 'pointerup') create(drag.tool, drag.start, fromRoot(ev));
      } else {
        const verb = { move: 'move', resize: 'resize', end: 'reroute', mid: 'reroute' }[drag.kind];
        onCommit(
          editLabel(
            verb,
            drawings.find((x) => x.id === drag.id),
          ),
        );
        focusItem(drag.id);
      }
      setDrag(undefined);
      setGuides([]);
      setHoverNode(undefined);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', up);
    return () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', up);
    };
  });

  const onSceneKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.defaultPrevented || typing(e) || e.ctrlKey || e.metaKey || e.altKey) return;
    const t = !readOnly && savedSingleKeyShortcuts() ? toolFor(e.key, images) : undefined;
    if (t) {
      e.preventDefault();
      onToolChange(tool === t ? undefined : t);
      return;
    }
    if (e.key === 'Escape') {
      if (tool) onToolChange(undefined);
      else if (selected) {
        select(undefined);
        focusScene();
      }
    } else if (e.key === 'Enter' && tool && e.target === e.currentTarget) {
      // The keyboard way to place: the tool's default size in the middle.
      e.preventDefault();
      const [x, y] = middle();
      const c: Point = [snap(x - DEFAULT_SIZE[tool].width / 2), snap(y - DEFAULT_SIZE[tool].height / 2)];
      create(tool, c, c);
    }
  };

  const onItemKey = (e: KeyboardEvent<HTMLDivElement>, d: Drawing) => {
    if (typing(e)) return;
    const arrows: Record<string, Point> = {
      ArrowLeft: [-1, 0],
      ArrowRight: [1, 0],
      ArrowUp: [0, -1],
      ArrowDown: [0, 1],
    };
    const dir = arrows[e.key];
    if (dir) {
      e.preventDefault();
      select(d.id);
      if (d.locked) return;
      if (e.altKey && 'width' in d && d.kind !== 'label') {
        update(d.id, (x) => ('width' in x ? { ...x, ...stepResize(x, dir[0], dir[1]) } : x));
        onCommit(editLabel('resize', d));
        return;
      }
      const step = GRID * (e.shiftKey ? 5 : 1);
      const carry = carriedWith(d);
      const ids = new Set([d.id, ...carry.drawings]);
      moveAll(drawings, cornersOf(carry.nodes), ids, dir[0] * step, dir[1] * step);
      onCommit(editLabel('move', d));
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if ((e.key === 'Delete' || e.key === 'Backspace') && !d.locked) {
      e.preventDefault();
      remove(d.id);
    } else if ((e.key === 'Enter' || e.key === 'F2') && d.kind !== 'image' && !d.locked) {
      e.preventDefault();
      select(d.id);
      setEditing(d.id);
    } else if (!readOnly && (e.key === ']' || e.key === '[')) {
      e.preventDefault();
      onChange(reorder(drawings, d.id, e.key === ']' ? 1 : -1));
      onCommit(editLabel('reorder', d));
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      select(undefined);
      focusScene();
    }
  };

  const commitText = (d: Drawing, text: string | undefined) => {
    setEditing(undefined);
    focusItem(d.id);
    if (text === undefined) return;
    update(d.id, (x) => {
      switch (x.kind) {
        case 'note':
          return { ...x, text };
        case 'label': {
          const [first = '', second] = text.split('\n');
          const detail = second?.trim();
          const next = { ...x, text: first.trim(), width: labelWidth(first.trim(), detail) };
          if (detail) return { ...next, detail };
          delete next.detail;
          return next;
        }
        case 'image':
          return x;
        default:
          return { ...x, label: text.trim() };
      }
    });
    onCommit(editLabel('text', d));
  };

  const ordered = paintOrder(drawings);
  const band = (b: Band) => (
    <div className={`sc-draw-band sc-draw-band--${b}`}>
      {ordered
        .filter((d) => BAND[d.kind] === b)
        .map((d) => (
          <div key={d.id} className="sc-draw-slot">
            <DrawingItem
              drawing={d}
              {...(d.kind === 'image' && { picture: pictures[d.path] })}
              nodes={boxes}
              selected={d.id === selected}
              editing={d.id === editing}
              tabStop={tabStop === undefined || tabStop === `drawing:${d.id}`}
              onPointerDown={(e, part) => {
                startDrag(e, d, part);
              }}
              onKeyDown={(e) => {
                onItemKey(e, d);
              }}
              onFocus={() => {
                if (selected !== d.id) select(d.id);
              }}
              onEdit={() => {
                select(d.id);
                setEditing(d.id);
              }}
              onEditDone={(text) => {
                commitText(d, text);
              }}
            />
          </div>
        ))}
    </div>
  );

  // Handles, guides, the size readout and the floating bar of the selection.
  const sel = current && boxOf(current, boxes);
  const carried =
    drag?.kind === 'move' && drag.moved ? new Set([...drag.carry.drawings, ...drag.carry.nodes]) : undefined;
  const hover = hoverNode ? boxes.find((b) => b.name === hoverNode) : undefined;
  const preview =
    drag?.kind === 'create'
      ? {
          x: Math.min(drag.start[0], drag.current[0]),
          y: Math.min(drag.start[1], drag.current[1]),
          width: Math.abs(drag.current[0] - drag.start[0]),
          height: Math.abs(drag.current[1] - drag.start[1]),
        }
      : undefined;
  const ends: { which: 'from' | 'to' | 'mid'; at: Point }[] = [];
  if (current?.kind === 'boundary') {
    ends.push({ which: 'from', at: [current.x1, current.y1] }, { which: 'to', at: [current.x2, current.y2] });
  } else if (current?.kind === 'flow') {
    const r = flowRoute(current, boxes);
    const [a, m1, m2, b] = r?.points ?? [];
    if (a && b) ends.push({ which: 'from', at: a }, { which: 'to', at: b });
    if (m1 && m2) ends.push({ which: 'mid', at: [(m1[0] + m2[0]) / 2, (m1[1] + m2[1]) / 2] });
  }
  const toolInfo = TOOLS.find((x) => x.tool === tool);
  // A line's label may sit above its box: the bar keeps clear of it.
  const tagRoom =
    current && (current.kind === 'flow' || current.kind === 'boundary') && current.label ? 32 : 0;
  const above = sel !== undefined && sel.y - tagRoom >= 56;
  // The bar grows inward from the selection's edge nearer the scene's side, so it stays inside.
  const startSide = sel !== undefined && sel.x + sel.width / 2 <= width / 2;

  const top = (
    <div className="sc-draw-band sc-draw-band--top">
      {carried &&
        [...carried].map((key) => {
          const b =
            boxes.find((x) => x.name === key) ??
            (() => {
              const bus = buses.find((x) => x.name === key);
              if (bus) return busBox(bus);
              const d = drawings.find((x) => x.id === key);
              return d && boxOf(d, boxes);
            })();
          return b ? (
            <span
              key={key}
              className="sc-draw-carried"
              style={{ left: px(b.x), top: px(b.y), width: px(b.width), height: px(b.height) }}
            />
          ) : null;
        })}
      {guides.length > 0 && (
        <svg className="sc-draw-guides" width={width} height={height} aria-hidden>
          <GuideLines guides={guides} />
        </svg>
      )}
      {hover &&
        (['top', 'right', 'bottom', 'left'] as const).map((s) => {
          const [x, y] = anchorOf(hover, s);
          return <span key={s} className="sc-draw-anchor" style={{ left: px(x), top: px(y) }} />;
        })}
      {current && sel && !current.locked && editing !== current.id && (
        <>
          {'width' in current &&
            current.kind !== 'label' &&
            HANDLES.map((h) => (
              <span
                key={h}
                className={`sc-draw-handle sc-draw-handle--${h}`}
                style={{
                  left: px(sel.x + (h.includes('w') ? 0 : h.includes('e') ? sel.width : sel.width / 2)),
                  top: px(sel.y + (h.startsWith('n') ? 0 : h.startsWith('s') ? sel.height : sel.height / 2)),
                }}
                onPointerDown={(e) => {
                  startHandle(e, current, h);
                }}
                aria-hidden
              />
            ))}
          {ends.map((end) => (
            <span
              key={end.which}
              className={`sc-draw-handle sc-draw-handle--end${end.which === 'mid' ? ' is-mid' : ''}`}
              style={{ left: px(end.at[0]), top: px(end.at[1]) }}
              onPointerDown={(e) => {
                startEnd(e, current, end.which);
              }}
              aria-hidden
            />
          ))}
        </>
      )}
      {drag?.kind === 'resize' && sel && (
        <span
          className="sc-draw-readout"
          style={{ left: px(sel.x + sel.width), top: px(sel.y + sel.height) }}
        >
          {`${String(sel.width)} x ${String(sel.height)}`}
        </span>
      )}
      {current && sel && !readOnly && !drag && editing !== current.id && (
        <div
          className="sc-draw-bar-slot"
          style={{
            ...(startSide
              ? { left: px(Math.max(sel.x, 8)) }
              : { right: px(Math.max(width - sel.x - sel.width, 8)) }),
            top: px(above ? sel.y - 12 - tagRoom : sel.y + sel.height + 12),
          }}
          data-below={above ? undefined : ''}
        >
          <DrawingBar
            drawing={current}
            images={images}
            canFit={current.kind === 'area' && boxes.some((b) => overlaps(b, sel))}
            canForward={canReorder(drawings, current.id, 1)}
            canBack={canReorder(drawings, current.id, -1)}
            onChange={(patch) => {
              update(current.id, (x) => ({ ...x, ...patch }) as Drawing);
              onCommit(editLabel('change', current));
              if (patch.color) {
                const kind = current.kind;
                setColors((c) => ({ ...c, [kind]: patch.color }));
              }
            }}
            onFit={() => {
              const box = fitAround(boxes.filter((b) => overlaps(b, sel)));
              if (box) update(current.id, (x) => ({ ...x, ...box }));
              onCommit(editLabel('fit', current));
            }}
            onForward={() => {
              onChange(reorder(drawings, current.id, 1));
              onCommit(editLabel('reorder', current));
            }}
            onBack={() => {
              onChange(reorder(drawings, current.id, -1));
              onCommit(editLabel('reorder', current));
            }}
            onEdit={() => {
              setEditing(current.id);
            }}
            onDelete={() => {
              remove(current.id);
            }}
          />
        </div>
      )}
      {tool && (
        <div
          className="sc-draw-create"
          onPointerDown={(e) => {
            if (e.button !== 0) return;
            e.preventDefault();
            const p = scenePoint(e, viewport.get().zoom);
            setDrag({ kind: 'create', tool, start: p, current: p });
          }}
          aria-hidden
        >
          {preview &&
            (preview.width > 0 || preview.height > 0) &&
            (tool === 'boundary' || tool === 'flow' ? (
              <svg className="sc-draw-guides" width={width} height={height}>
                <line
                  className="is-preview"
                  x1={drag?.kind === 'create' ? drag.start[0] : 0}
                  y1={drag?.kind === 'create' ? drag.start[1] : 0}
                  x2={drag?.kind === 'create' ? drag.current[0] : 0}
                  y2={drag?.kind === 'create' ? drag.current[1] : 0}
                />
              </svg>
            ) : (
              <span
                className="sc-draw-preview"
                style={{
                  left: px(preview.x),
                  top: px(preview.y),
                  width: px(preview.width),
                  height: px(preview.height),
                }}
              />
            ))}
        </div>
      )}
    </div>
  );

  return (
    <div
      ref={rootRef}
      className="sc-draw-root"
      tabIndex={-1}
      style={{ width: px(width), height: px(height) }}
      onKeyDown={onSceneKey}
    >
      <TopologyScene
        {...scene}
        nodes={nodes}
        buses={buses}
        zoom={zoom}
        width={width}
        height={height}
        label={label}
        layers={{ under: band('under'), flows: band('flows'), over: band('over'), top }}
      />
      {toolInfo && (
        <p className="sc-draw-hint" role="status">
          {`${toolInfo.label}: ${
            toolInfo.tool === 'boundary' || toolInfo.tool === 'flow'
              ? 'drag from one end to the other'
              : 'drag to draw it'
          }, click for the default size, Enter to place it in the middle, Esc to leave.`}
        </p>
      )}
      {!toolInfo && current && !readOnly && (
        <p className="hs-visually-hidden" role="status">
          {`Selected. Arrows move it${
            'width' in current && current.kind !== 'label' ? ', Alt and arrows resize it' : ''
          }, Enter edits it, Delete removes it, Esc deselects it.`}
        </p>
      )}
    </div>
  );
}
