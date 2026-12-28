import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent, useId } from 'react';
import { isContextMenuKey, useContextMenu } from '../../../components';
import { SettingsIcon, TrashIcon } from '../../../icons';
import { AnnotatedScene } from '../drawings/AnnotatedScene';
import { settle as settleBox, type Guide } from '../drawings/drawGeometry';
import { toolFor, type Box } from '../drawings/types';
import type { PinTarget } from '../topology/NodePin';
import { GRID, busBox } from '../topology/geometry';
import { pinEnd } from '../topology/TopologyScene';
import type { Medium } from '../topology/types';
import { signalWires } from './editorData';
import { LinkPicker } from './LinkPicker';
import { linkTarget, type LinkStart } from './linking';
import { findLink, linkAt, linkKey, linkLabel, linkMedium } from './links';
import {
  boxSelect,
  combine,
  count,
  EMPTY,
  isSelected,
  itemsWord,
  nearestInDirection,
  only,
  readingOrder,
  rectBetween,
  type Item,
  type Selection,
} from './selection';
import { movedWith } from './moving';
import { contentBounds, nodeBox } from './useCanvas';
import { CanvasWorld } from './CanvasWorld';
import { SelectionBar } from './SelectionBar';
import { DRAG_START, panBy, zoomAt } from './viewport';
import { ViewportContext, useViewport } from './viewportStore';
import './Canvas.css';
import { px } from '../px';
import { typing } from '../typing';
import { savedSingleKeyShortcuts } from '../../../hooks/useSingleKeyShortcuts';
import { canvasMenus } from './menus';
import type { TopologyCanvasProps } from './canvasProps';
import { GuideLines } from '../drawings/GuideLines';

export type { TopologyCanvasProps } from './canvasProps';

/** A pointer gesture in progress, in view px unless noted. */
type Gesture =
  | { kind: 'pan'; last: [number, number] }
  | { kind: 'box'; start: [number, number]; current: [number, number]; mode: 'replace' | 'add' | 'toggle' }
  | {
      kind: 'move';
      start: [number, number];
      /** What moves, how far it has gone, and the item under the pointer where the move began. */
      what: Selection;
      by: [number, number];
      item: Item;
      moved: boolean;
    }
  | {
      kind: 'link';
      from: LinkStart;
      current: [number, number];
      over?: string | undefined;
    };

/** The extra world room around the content, so there is canvas to drop on past the last node. */
const WORLD_MARGIN = 1200;

/** The keys that move focus between the items of the canvas. */
const ITEM_KEYS: ReadonlySet<string> = new Set(['PageDown', 'PageUp', 'Home', 'End']);

/** The room in view px the action bar needs above a node, under the banner at the canvas top. */
const ACTIONS_ROOM = 128;

/** Arrow keys as grid directions. */
const ARROWS: Record<string, [number, number]> = {
  ArrowLeft: [-1, 0],
  ArrowRight: [1, 0],
  ArrowUp: [0, -1],
  ArrowDown: [0, 1],
};

/**
 * The editing canvas: a viewport over the topology and its drawings, with zoom (Ctrl and wheel, 25
 * to 200 percent, symbols under 60) and pan (Space and drag, the middle button, the wheel), a
 * selection box, moving with guides, links drawn from a pin, the multi-selection bar, and keyboard
 * paths for each: the canvas is one Tab stop, Page Down and Page Up go through its items, Alt and
 * arrows to the nearest node, arrows to move, L to link.
 */
export function TopologyCanvas({
  canvas,
  label,
  images,
  pictures,
  locked,
  onOpenNode,
  onNotice,
  onSaveToMyNodes,
  foreign,
  onAddNodeAt,
  linkMarks,
  onOpenLink,
  onOpenBus,
  onDeleteBus,
  onOpenInterface,
  nodeStates,
  nodeActions,
}: TopologyCanvasProps) {
  const readOnly = locked !== undefined;
  const ctx = useContextMenu();
  const rootRef = useRef<HTMLDivElement>(null);
  const pointerSelecting = useRef(false);
  // The last press dragged a bus: the click that ends it does not open its dialog.
  const draggedBus = useRef(false);
  const [gesture, setGesture] = useState<Gesture | undefined>();
  const [guides, setGuides] = useState<Guide[]>([]);
  const [space, setSpace] = useState(false);
  // The node the link list is open for.
  const [picker, setPicker] = useState<string>();
  // The item that had focus last, as "node:name" or "drawing:id": where Tab comes back to.
  const [lastFocused, setLastFocused] = useState<string>();
  const descriptionId = useId();
  const { model, selection, viewport, form, setViewSize } = canvas;

  // The view's size follows the editor's layout.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return undefined;
    const ro = new ResizeObserver(([entry]) => {
      if (entry) setViewSize([entry.contentRect.width, entry.contentRect.height]);
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
    };
  }, [setViewSize]);

  // The wheel pans, Ctrl and the wheel zooms at the pointer; neither scrolls the page.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return undefined;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      if (e.ctrlKey || e.metaKey)
        viewport.set((cur) =>
          zoomAt(cur, cur.zoom * Math.exp(-e.deltaY / 400), e.clientX - r.left, e.clientY - r.top),
        );
      else viewport.set((cur) => panBy(cur, -e.deltaX, -e.deltaY));
    };
    el.addEventListener('wheel', wheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', wheel);
    };
  }, [viewport]);

  // Space pans while it is held, wherever it is released.
  useEffect(() => {
    if (!space) return undefined;
    const release = (e: Event) => {
      if (e.type === 'blur' || (e as globalThis.KeyboardEvent).key === ' ') setSpace(false);
    };
    window.addEventListener('keyup', release);
    window.addEventListener('blur', release);
    return () => {
      window.removeEventListener('keyup', release);
      window.removeEventListener('blur', release);
    };
  }, [space]);

  const boxes = model.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, form) }));
  // What focus can sit on inside the canvas: the nodes and drawings, and the buses with a dialog.
  const stops = canvas.items.filter((i) => i.kind !== 'bus' || onOpenBus);
  const bounds = contentBounds(model, form);
  const worldW = Math.max(2400, (bounds ? bounds.x + bounds.width : 0) + WORLD_MARGIN);
  const worldH = Math.max(1600, (bounds ? bounds.y + bounds.height : 0) + WORLD_MARGIN);

  /** The view point of a pointer event. */
  const viewPoint = (e: { clientX: number; clientY: number }): [number, number] => {
    const r = rootRef.current?.getBoundingClientRect();
    return r ? [e.clientX - r.left, e.clientY - r.top] : [e.clientX, e.clientY];
  };

  const focusItem = (kind: Item['kind'], id: string) => {
    const sel =
      kind === 'node'
        ? `[data-node="${id}"] .sc-topo-node__body`
        : kind === 'bus'
          ? `[data-bus="${id}"]`
          : `[data-draw-id="${id}"]`;
    rootRef.current?.querySelector<HTMLElement>(sel)?.focus();
  };

  /** What moves with a selection, as its areas carry what is inside them. */
  const moving = (sel: Selection) =>
    movedWith(model, sel, [...boxes, ...model.buses.map((b) => ({ name: b.name, ...busBox(b) }))]);

  /** A press on an item: it is selected, as the keys held say, and a drag moves the selection. */
  const grab = (item: Item, e: PointerEvent, p: readonly [number, number]) => {
    pointerSelecting.current = true;
    const mode = e.shiftKey ? 'add' : e.ctrlKey || e.metaKey ? 'toggle' : 'replace';
    const already = isSelected(selection, item);
    if (mode !== 'replace' || !already) canvas.select(only(item), mode);
    if (readOnly) {
      window.addEventListener('pointerup', () => (pointerSelecting.current = false), { once: true });
      return;
    }
    const what = already || mode !== 'replace' ? combine(selection, only(item), 'add') : only(item);
    begin({ kind: 'move', start: canvas.toWorld(...p), what: moving(what), by: [0, 0], item, moved: false });
  };

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    const t = e.target as HTMLElement;
    const p = viewPoint(e);
    if (e.button === 1 || (e.button === 0 && space)) {
      e.preventDefault();
      begin({ kind: 'pan', last: p });
      return;
    }
    if (e.button !== 0) return;
    // Drawings, their handles and bar, and the drawing tools handle their own pointer.
    if (
      t.closest(
        '[data-draw-id], .sc-draw-handle, .sc-draw-bar, .sc-draw-create, .sc-canvas__bar, .sc-canvas__picker, .sc-topo-node__actions',
      )
    )
      return;
    const linkHit = t.closest<SVGElement>('[data-link]');
    if (linkHit) {
      canvas.selectLink(linkHit.dataset.link);
      rootRef.current?.focus();
      return;
    }
    const pin = t.closest<HTMLElement>('[data-pin]');
    const nodeEl = t.closest<HTMLElement>('[data-node]');
    const name = nodeEl?.dataset.node;
    if (pin && name && !readOnly) {
      const medium = pin.dataset.medium as Medium | 'signal' | undefined;
      if (medium === 'ethernet' || medium === 'wifi') {
        e.preventDefault();
        begin({
          kind: 'link',
          from: { node: name, iface: pin.dataset.pin ?? '', medium },
          current: canvas.toWorld(...p),
        });
        return;
      }
    }
    const bus = t.closest('.sc-topo-bus')?.querySelector<HTMLElement>('[data-bus]')?.dataset.bus;
    const item = canvas.items.find((i) =>
      name ? i.kind === 'node' && i.id === name : i.kind === 'bus' && i.id === bus,
    );
    if (item) {
      draggedBus.current = false;
      grab(item, e, p);
      return;
    }
    // The empty canvas: a selection box.
    rootRef.current?.focus();
    const mode = e.shiftKey ? 'add' : e.ctrlKey || e.metaKey ? 'toggle' : 'replace';
    begin({ kind: 'box', start: p, current: p, mode });
  };

  // The newest render's data, for the page-wide pointer listeners a gesture adds when it begins.
  const latest = useRef({ canvas, boxes, onNotice });
  useEffect(() => {
    latest.current = { canvas, boxes, onNotice };
  });
  const gestureRef = useRef<Gesture | undefined>(undefined);

  const track = (g: Gesture | undefined) => {
    gestureRef.current = g;
    setGesture(g);
  };

  /** One pointer move of the gesture in progress. */
  const step = (ev: globalThis.PointerEvent) => {
    const g = gestureRef.current;
    const { canvas: c, boxes: all } = latest.current;
    if (!g) return;
    const p = viewPoint(ev);
    if (g.kind === 'pan') {
      viewport.set((cur) => panBy(cur, p[0] - g.last[0], p[1] - g.last[1]));
      // Nothing drawn depends on where a pan is, so it renders nothing here.
      gestureRef.current = { ...g, last: p };
    } else if (g.kind === 'box') {
      track({ ...g, current: p });
    } else if (g.kind === 'link') {
      const over = (
        document.elementFromPoint(ev.clientX, ev.clientY) as HTMLElement | null
      )?.closest<HTMLElement>('[data-node]')?.dataset.node;
      track({ ...g, current: c.toWorld(...p), over });
    } else {
      const w = c.toWorld(...p);
      const [tx, ty] = [w[0] - g.start[0], w[1] - g.start[1]];
      if (!g.moved && Math.hypot(tx, ty) * c.viewport.get().zoom <= DRAG_START) return;
      const { box } = g.item;
      const raw: Box = { ...box, x: box.x + tx, y: box.y + ty };
      const others = all.filter((b) => !g.what.nodes.includes(b.name));
      // Alt moves freely; otherwise the item snaps to the grid, other nodes' edges and equal gaps.
      const settled = ev.altKey ? { x: raw.x, y: raw.y, guides: [] } : settleBox(raw, others);
      setGuides(settled.guides);
      const by: [number, number] = [settled.x - box.x, settled.y - box.y];
      // The step alone, on what is there now: another client's change may have come in since the press.
      c.move(g.what, by[0] - g.by[0], by[1] - g.by[1]);
      if (g.moved) gestureRef.current = { ...g, by };
      else track({ ...g, by, moved: true });
      draggedBus.current = g.item.kind === 'bus';
    }
  };

  /** The gesture's end: select what the box took, settle a move into one undo step, or draw the link. */
  const finish = () => {
    const g = gestureRef.current;
    const { canvas: c, onNotice: notice } = latest.current;
    if (g?.kind === 'box') {
      const moved = Math.hypot(g.current[0] - g.start[0], g.current[1] - g.start[1]) > DRAG_START;
      const rect = rectBetween(c.toWorld(...g.start), c.toWorld(...g.current));
      c.select(moved ? boxSelect(c.items, rect) : EMPTY, moved ? g.mode : 'replace');
    } else if (g?.kind === 'move' && g.moved) {
      c.settle(`move of ${itemsWord(g.what)}`);
    } else if (g?.kind === 'link' && g.over && g.over !== g.from.node) {
      const result = c.link(g.from, g.over);
      if (!result.ok) notice?.(`Cannot link to ${g.over}: ${result.text}.`);
    }
    pointerSelecting.current = false;
    track(undefined);
    setGuides([]);
  };

  /** Starts a gesture and follows the pointer anywhere on the page until it is released. */
  const begin = (g: Gesture) => {
    track(g);
    const up = () => {
      finish();
      window.removeEventListener('pointermove', step);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', up);
    };
    window.addEventListener('pointermove', step);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', up);
  };

  /** Moves the selection by whole grid steps from the keyboard. */
  const nudge = (dx: number, dy: number) => {
    const what = moving(selection);
    canvas.move(what, dx, dy);
    canvas.settle(`move of ${itemsWord(what)}`);
  };

  const { nodeMenu, canvasMenu, linkMenu } = canvasMenus({
    canvas,
    locked,
    nodeStates,
    nodeActions,
    onLink: setPicker,
    onNotice,
    onOpenNode,
    onOpenLink,
    onSaveToMyNodes,
    foreign,
    onAddNodeAt,
  });

  /** Opens a bus's menu: Configure and Delete. */
  const openBusMenu = (bus: string, page: { x: number; y: number }, origin: HTMLElement | null) => {
    ctx.openAt(
      {
        label: 'Bus actions',
        title: bus,
        entries: [
          ...(onOpenBus
            ? [
                {
                  kind: 'item' as const,
                  label: 'Configure bus',
                  icon: SettingsIcon,
                  onSelect: () => {
                    onOpenBus(bus);
                  },
                },
              ]
            : []),
          ...(onDeleteBus
            ? [
                {
                  kind: 'item' as const,
                  label: 'Delete bus',
                  icon: TrashIcon,
                  danger: true,
                  onSelect: () => {
                    onDeleteBus(bus);
                  },
                  ...(locked && { disabledReason: locked }),
                },
              ]
            : []),
        ],
      },
      page,
      origin,
    );
  };

  /** Opens a link's menu, selecting it first. */
  const openLinkMenu = (key: string, page: { x: number; y: number }, origin: HTMLElement | null) => {
    const link = findLink(model, key);
    if (!link) return;
    canvas.selectLink(key);
    ctx.openAt(
      { label: 'Link actions', title: linkLabel(link, linkMedium(model, link)), entries: linkMenu(key) },
      page,
      origin,
    );
  };

  /** Opens the node's menu or the canvas's, at a page point, from the element focus returns to. */
  const openMenu = (name: string | undefined, page: { x: number; y: number }, origin: HTMLElement | null) => {
    if (name) {
      // The menu acts on the selection: a node outside it becomes the selection first.
      const target: Selection = isSelected(selection, { id: name, kind: 'node' })
        ? selection
        : only({ kind: 'node', id: name });
      if (target !== selection) canvas.select(target);
      ctx.openAt(
        { label: `Actions for ${name}`, title: name, entries: nodeMenu(name, target) },
        page,
        origin,
      );
    } else {
      const r = rootRef.current?.getBoundingClientRect();
      const at = canvas.toWorld(page.x - (r?.left ?? 0), page.y - (r?.top ?? 0));
      ctx.openAt({ label: 'Canvas actions', entries: canvasMenu(at) }, page, origin);
    }
  };

  /** The keys that edit the selection: the arrows move it, Delete removes it. Whether `e` was one. */
  const editSelection = (e: KeyboardEvent): boolean => {
    const dir = e.altKey ? undefined : ARROWS[e.key];
    if (!(dir || e.key === 'Delete' || e.key === 'Backspace') || count(selection) === 0) return false;
    e.preventDefault();
    if (readOnly) return true;
    const step = GRID * (e.shiftKey ? 5 : 1);
    if (dir) nudge(dir[0] * step, dir[1] * step);
    else {
      canvas.deleteSelection();
      rootRef.current?.focus();
    }
    return true;
  };

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    // Keys pressed in a field or in an open menu are theirs, not the canvas's.
    if (typing(e) || (e.target as HTMLElement).closest('[role="menu"]')) return;
    if (isContextMenuKey(e)) {
      e.preventDefault();
      const t = e.target as HTMLElement;
      const r = t.getBoundingClientRect();
      const node = t.closest<HTMLElement>('[data-node]')?.dataset.node;
      const pinLink = node && t.dataset.pin ? linkAt(model.links, node, t.dataset.pin) : undefined;
      if (pinLink) openLinkMenu(linkKey(pinLink), { x: r.left, y: r.bottom }, t);
      else if (t.dataset.bus && onOpenBus) openBusMenu(t.dataset.bus, { x: r.left, y: r.bottom }, t);
      else openMenu(node, { x: r.left, y: r.bottom }, t);
      return;
    }
    const mod = e.ctrlKey || e.metaKey;
    const t = e.target as HTMLElement;
    const focusedNode = t.closest<HTMLElement>('[data-node]')?.dataset.node;
    const focusedDrawing = t.closest<HTMLElement>('[data-draw-id]')?.dataset.drawId;

    // The canvas is one Tab stop, so Tab always leaves it. Inside, Page Down and Page Up go
    // through nodes and drawings in reading order, Home and End to the first and the last.
    const focusedBus = t.closest<HTMLElement>('[data-bus]')?.dataset.bus;
    if (ITEM_KEYS.has(e.key) && (focusedNode || focusedDrawing || focusedBus) && !mod && !e.altKey) {
      const order = readingOrder(stops);
      const at = order.findIndex((i) => i.id === (focusedNode ?? focusedDrawing ?? focusedBus));
      const next =
        e.key === 'Home'
          ? order[0]
          : e.key === 'End'
            ? order.at(-1)
            : order[at + (e.key === 'PageUp' ? -1 : 1)];
      e.preventDefault();
      if (next) focusItem(next.kind, next.id);
      return;
    }
    if (mod && e.key.toLowerCase() === 'z') {
      e.preventDefault();
      if (readOnly) return;
      if (e.shiftKey) canvas.redo();
      else canvas.undo();
      return;
    }
    if (mod && e.key.toLowerCase() === 'a') {
      e.preventDefault();
      canvas.selectAll();
      return;
    }
    // Canvas zoom uses unmodified keys (gated by the single-key preference) so browser Ctrl/Cmd+0/+/-
    // page zoom stays untouched for WCAG 1.4.4 Resize Text.
    if (
      !mod &&
      !e.altKey &&
      savedSingleKeyShortcuts() &&
      (e.key === '0' || e.key === '1' || e.key === '=' || e.key === '+' || e.key === '-')
    ) {
      e.preventDefault();
      if (e.key === '0') canvas.zoomTo(1);
      else if (e.key === '1') canvas.fit();
      else canvas.zoomStep(e.key === '-' ? -1 : 1);
      return;
    }
    if (mod && e.key.toLowerCase() === 'c' && count(selection) > 0) {
      e.preventDefault();
      canvas.copy();
      return;
    }
    if (!readOnly && mod && (e.key.toLowerCase() === 'v' || e.key.toLowerCase() === 'd')) {
      e.preventDefault();
      const text = e.key.toLowerCase() === 'v' ? canvas.paste() : canvas.duplicate();
      if (text) onNotice?.(text);
      return;
    }
    if (e.altKey && focusedNode && ARROWS[e.key]) {
      e.preventDefault();
      const from = canvas.items.find((i) => i.kind === 'node' && i.id === focusedNode);
      const names = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down' } as const;
      const target =
        from &&
        nearestInDirection(
          from.box,
          canvas.items.filter((i) => i.kind === 'node' && i.id !== focusedNode),
          names[e.key as keyof typeof names],
        );
      if (target) focusItem('node', target.id);
      return;
    }
    if (canvas.selectedLink && !focusedNode && !focusedDrawing) {
      const key = canvas.selectedLink;
      if (!readOnly && (e.key === 'Delete' || e.key === 'Backspace')) {
        e.preventDefault();
        canvas.deleteLink(key);
        return;
      }
      const link = findLink(model, key);
      if (e.key === 'Enter' && onOpenLink && link && linkMedium(model, link) === 'ethernet') {
        e.preventDefault();
        onOpenLink(key);
        return;
      }
    }
    // A drawing alone moves and deletes itself.
    if (!focusedDrawing && editSelection(e)) return;
    const startNode = focusedNode ?? (selection.nodes.length === 1 ? selection.nodes[0] : undefined);
    if (
      !readOnly &&
      savedSingleKeyShortcuts() &&
      e.key.toLowerCase() === 'l' &&
      !mod &&
      !e.altKey &&
      startNode
    ) {
      e.preventDefault();
      setPicker(startNode);
      return;
    }
    // The keys pressed on an item reach the drawings themselves.
    if (!readOnly && e.target === e.currentTarget && !mod && !e.altKey && savedSingleKeyShortcuts()) {
      const tool = toolFor(e.key, images);
      if (tool) {
        e.preventDefault();
        canvas.setTool(canvas.tool === tool ? undefined : tool);
        return;
      }
    }
    if (e.key === ' ' && !space && !focusedNode && !focusedDrawing) {
      e.preventDefault();
      setSpace(true);
      return;
    }
    if (e.key === 'Escape') {
      if (gesture?.kind === 'link') track(undefined);
      else if (canvas.selectedLink) canvas.selectLink(undefined);
      else canvas.select(EMPTY);
    }
  };

  // Which pins and nodes can take the link being drawn.
  const linkTargets: Record<string, Record<string, PinTarget>> = {};
  if (gesture?.kind === 'link') {
    for (const n of model.nodes) {
      const t = linkTarget(model, gesture.from, n);
      if (t.ok && !t.isNew) linkTargets[n.node.name] = { [t.end.name]: 'valid' };
    }
  }

  // One item is the canvas's Tab stop: the one that had focus last, else the first in reading order.
  const firstItem = readingOrder(stops)[0];
  const tabStop =
    lastFocused && stops.some((i) => `${i.kind}:${i.id}` === lastFocused)
      ? lastFocused
      : firstItem && `${firstItem.kind}:${firstItem.id}`;
  // The nodes with no room above them, this near the top of the view, where the banner and the bars sit.
  const cramped = useViewport(viewport, (v) =>
    model.nodes
      .filter((n) => (n.y - v.y) * v.zoom < ACTIONS_ROOM)
      .map((n) => n.node.name)
      .join('\n'),
  ).split('\n');
  const placed = model.nodes.map((n) => {
    const status = nodeStates?.[n.node.name];
    return {
      ...n,
      selected: selection.nodes.includes(n.node.name),
      ...(status && { status }),
      ...(cramped.includes(n.node.name) && { actionsBelow: true }),
      tabStop: tabStop === `node:${n.node.name}`,
    };
  });
  const singleDrawing =
    selection.drawings.length === 1 && count(selection) === 1 ? selection.drawings[0] : undefined;

  const pickerNode = model.nodes.find((n) => n.node.name === picker);
  const linkFrom =
    gesture?.kind === 'link' ? model.nodes.find((n) => n.node.name === gesture.from.node) : undefined;

  return (
    <ViewportContext value={viewport}>
      <div
        ref={rootRef}
        className={`sc-canvas${space || gesture?.kind === 'pan' ? ' is-panning' : ''}`}
        tabIndex={-1}
        role="region"
        aria-label={label}
        aria-describedby={descriptionId}
        onPointerDown={onPointerDown}
        onKeyDownCapture={(e) => {
          // The drawing in focus handles its keys only when it is the whole selection.
          const id = (e.target as Element).closest<HTMLElement>('[data-draw-id]')?.dataset.drawId;
          if (id !== undefined && id !== singleDrawing && !typing(e) && editSelection(e)) e.stopPropagation();
        }}
        onKeyDown={onKeyDown}
        onClickCapture={(e) => {
          // The click that ends a drag, or that selects with Shift or Ctrl, opens no dialog; a key press
          // clicks too, with no detail.
          const selects =
            (e.shiftKey || e.ctrlKey || e.metaKey) && (e.target as Element).closest('[data-bus]');
          if ((draggedBus.current && e.detail > 0) || selects) e.stopPropagation();
          draggedBus.current = false;
        }}
        onDoubleClick={(e) => {
          const key = (e.target as Element).closest<SVGElement>('[data-link]')?.dataset.link;
          const link = key ? findLink(model, key) : undefined;
          if (key && link && onOpenLink && linkMedium(model, link) === 'ethernet') onOpenLink(key);
        }}
        onContextMenu={(e) => {
          const t = e.target as HTMLElement;
          if (t.closest('.sc-canvas__bar, .sc-canvas__picker, .sc-draw-bar')) return;
          e.preventDefault();
          const linkHit = t.closest<SVGElement>('[data-link]');
          if (linkHit?.dataset.link) {
            openLinkMenu(linkHit.dataset.link, { x: e.clientX, y: e.clientY }, rootRef.current);
            return;
          }
          const busEl = t.closest<HTMLElement>('[data-bus]');
          if (busEl?.dataset.bus && onOpenBus) {
            openBusMenu(busEl.dataset.bus, { x: e.clientX, y: e.clientY }, busEl);
            return;
          }
          const nodeEl = t.closest<HTMLElement>('[data-node]');
          openMenu(
            nodeEl?.dataset.node,
            { x: e.clientX, y: e.clientY },
            nodeEl?.querySelector<HTMLElement>('.sc-topo-node__body') ?? rootRef.current,
          );
        }}
        onPointerDownCapture={(e) => {
          // A drawing among other selected items moves with them, and Shift or Ctrl adds or takes one
          // away; else it handles its own press.
          const id = (e.target as Element).closest<HTMLElement>('[data-draw-id]')?.dataset.drawId;
          const item = canvas.items.find((i) => i.kind === 'drawing' && i.id === id);
          if (!item || e.button !== 0 || space || typing(e)) return;
          const grouped = count(selection) > 1 && isSelected(selection, item);
          if (!grouped && !e.shiftKey && !e.ctrlKey && !e.metaKey) return;
          e.stopPropagation();
          grab(item, e, viewPoint(e));
        }}
        onFocus={(e) => {
          // Focus selects: Tab onto a node selects it, unless a pointer press is already selecting.
          const name = (e.target as HTMLElement).closest<HTMLElement>('[data-node]')?.dataset.node;
          const drawing = (e.target as HTMLElement).closest<HTMLElement>('[data-draw-id]')?.dataset.drawId;
          const bus = (e.target as HTMLElement).closest<HTMLElement>('[data-bus]')?.dataset.bus;
          if (name) setLastFocused(`node:${name}`);
          else if (drawing) setLastFocused(`drawing:${drawing}`);
          else if (bus) setLastFocused(`bus:${bus}`);
          const item: Pick<Item, 'id' | 'kind'> | undefined = name
            ? { kind: 'node', id: name }
            : bus
              ? { kind: 'bus', id: bus }
              : undefined;
          if (item && !pointerSelecting.current && !isSelected(selection, item)) canvas.select(only(item));
        }}
      >
        <p id={descriptionId} className="hs-visually-hidden">
          Page Down and Page Up go through the nodes and drawings, Home and End to the first and the last. Alt
          and an arrow goes to the nearest node. The Menu key opens the actions of the item in focus.
        </p>
        <CanvasWorld viewport={viewport}>
          <AnnotatedScene
            nodes={placed}
            links={
              canvas.selectedLink
                ? model.links.map((l) => (linkKey(l) === canvas.selectedLink ? { ...l, selected: true } : l))
                : model.links
            }
            {...(linkMarks && { linkMarks })}
            buses={model.buses.map((b) => ({
              ...b,
              selected: selection.buses.includes(b.name),
              tabStop: tabStop === `bus:${b.name}`,
            }))}
            wires={signalWires(model)}
            zoom={form}
            width={worldW}
            height={worldH}
            label={label}
            readOnly={readOnly}
            {...(images && { images })}
            {...(pictures && { pictures })}
            drawings={model.drawings}
            onChange={canvas.setDrawings}
            onNodesMove={(pos) => {
              canvas.setPositions(new Map(Object.entries(pos).map(([k, p]) => [k, [p[0], p[1]]])));
            }}
            onCommit={canvas.settle}
            selected={singleDrawing}
            tabStop={tabStop}
            onSelectedChange={(id) => {
              // The focus a press on the whole selection brings to a drawing leaves the rest selected.
              if (pointerSelecting.current) return;
              canvas.select(id ? only({ kind: 'drawing', id }) : EMPTY);
            }}
            tool={canvas.tool}
            onToolChange={canvas.setTool}
            middle={() => canvas.toWorld(canvas.viewSize[0] / 2, canvas.viewSize[1] / 2)}
            linkTargets={linkTargets}
            {...(onOpenNode ? { onNodeOpen: onOpenNode } : {})}
            {...(onOpenBus ? { onBusOpen: onOpenBus } : {})}
            {...(onOpenInterface ? { onInterfaceOpen: onOpenInterface } : {})}
            {...(nodeActions && { nodeActions })}
          />
          {(guides.length > 0 || gesture?.kind === 'link') && (
            <svg className="sc-canvas__overlay" width={worldW} height={worldH} aria-hidden>
              <GuideLines guides={guides} />
              {gesture?.kind === 'link' &&
                linkFrom &&
                (() => {
                  const start = pinEnd(linkFrom, gesture.from.iface, form);
                  return (
                    <line
                      className="is-link"
                      x1={start?.x ?? linkFrom.x + nodeBox(linkFrom, form).width / 2}
                      y1={start?.y ?? linkFrom.y}
                      x2={gesture.current[0]}
                      y2={gesture.current[1]}
                    />
                  );
                })()}
            </svg>
          )}
        </CanvasWorld>

        {gesture?.kind === 'box' && (
          <span
            className="sc-canvas__box"
            style={(() => {
              const r = rectBetween(gesture.start, gesture.current);
              return { left: px(r.x), top: px(r.y), width: px(r.width), height: px(r.height) };
            })()}
          />
        )}

        {!gesture && !readOnly && <SelectionBar canvas={canvas} onNotice={onNotice} />}

        {picker && pickerNode && (
          <LinkPicker
            from={pickerNode}
            nodes={model.nodes}
            links={model.links}
            onChoose={(start, to) => {
              const result = canvas.link(start, to);
              if (!result.ok) onNotice?.(`Cannot link to ${to}: ${result.text}.`);
              setPicker(undefined);
              focusItem('node', picker);
            }}
            onCancel={() => {
              setPicker(undefined);
              focusItem('node', picker);
            }}
          />
        )}
        {ctx.menu}
      </div>
    </ViewportContext>
  );
}
