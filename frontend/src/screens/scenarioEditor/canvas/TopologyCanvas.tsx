import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent, useId } from 'react';
import { Button, Menu, isContextMenuKey, useContextMenu } from '../../../components';
import { AlignIcon, AreaIcon, DuplicateIcon, SettingsIcon, TrashIcon } from '../../../icons';
import { AnnotatedScene } from '../drawings/AnnotatedScene';
import { settle as settleBox, type Guide } from '../drawings/drawGeometry';
import type { Box } from '../drawings/types';
import type { PinTarget } from '../topology/NodePin';
import { NODE_SIZE, formOffset } from '../topology/geometry';
import { pinEnd } from '../topology/TopologyScene';
import type { Medium } from '../topology/types';
import { signalWires } from './editorData';
import { LinkPicker } from './LinkPicker';
import { linkTarget } from './linking';
import { findLink, linkAt, linkKey, linkLabel, linkMedium } from './links';
import {
  boxSelect,
  count,
  isSelected,
  nearestInDirection,
  readingOrder,
  rectBetween,
  selectionLabel,
  type Selection,
} from './selection';
import { contentBounds, nodeBox, nodesWord } from './useCanvas';
import { panBy, toView, zoomAt } from './viewport';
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
      base: Map<string, [number, number]>;
      primary: string;
      moved: boolean;
    }
  | {
      kind: 'link';
      from: { node: string; iface: string; medium: Medium };
      current: [number, number];
      over?: string;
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
  images = [],
  readOnly = false,
  onOpenNode,
  onNotice,
  onLogs,
  onShell,
  onSaveToMyNodes,
  onAddNodeAt,
  onOpenLink,
  onOpenBus,
  onDeleteBus,
  onOpenInterface,
  nodeStates,
  onStopNode,
  onStartNode,
  onSnapshot,
  onRestore,
  onDownloadLogs,
}: TopologyCanvasProps) {
  const ctx = useContextMenu();
  const rootRef = useRef<HTMLDivElement>(null);
  const pointerSelecting = useRef(false);
  const [gesture, setGesture] = useState<Gesture | undefined>();
  const [guides, setGuides] = useState<Guide[]>([]);
  const [space, setSpace] = useState(false);
  const [picker, setPicker] = useState<{ node: string; iface: string; medium: Medium } | undefined>();
  // The item that had focus last, as "node:name" or "drawing:id": where Tab comes back to.
  const [lastFocused, setLastFocused] = useState<string>();
  const descriptionId = useId();
  const { model, selection, viewport: v, form, setViewSize } = canvas;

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
        canvas.setViewport((cur) =>
          zoomAt(cur, cur.zoom * Math.exp(-e.deltaY / 400), e.clientX - r.left, e.clientY - r.top),
        );
      else canvas.setViewport((cur) => panBy(cur, -e.deltaX, -e.deltaY));
    };
    el.addEventListener('wheel', wheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', wheel);
    };
  });

  const boxes = model.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, form) }));
  // What focus can sit on inside the canvas: the nodes and drawings, and the buses with a dialog.
  const stops: readonly { kind: 'node' | 'drawing' | 'bus'; id: string; box: Box }[] = [
    ...canvas.items,
    ...(onOpenBus
      ? model.buses.map((b) => ({
          kind: 'bus' as const,
          id: b.name,
          box: { x: b.x, y: b.y, width: b.width, height: 0 },
        }))
      : []),
  ];
  const bounds = contentBounds(model, form);
  const worldW = Math.max(2400, (bounds ? bounds.x + bounds.width : 0) + WORLD_MARGIN);
  const worldH = Math.max(1600, (bounds ? bounds.y + bounds.height : 0) + WORLD_MARGIN);

  /** The view point of a pointer event. */
  const viewPoint = (e: { clientX: number; clientY: number }): [number, number] => {
    const r = rootRef.current?.getBoundingClientRect();
    return r ? [e.clientX - r.left, e.clientY - r.top] : [e.clientX, e.clientY];
  };

  const focusItem = (kind: 'node' | 'drawing' | 'bus', id: string) => {
    const sel =
      kind === 'node'
        ? `[data-node="${id}"] .sc-topo-node__body`
        : kind === 'bus'
          ? `[data-bus="${id}"]`
          : `[data-draw-id="${id}"]`;
    rootRef.current?.querySelector<HTMLElement>(sel)?.focus();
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
    if (name) {
      pointerSelecting.current = true;
      const mode = e.shiftKey ? 'add' : e.ctrlKey || e.metaKey ? 'toggle' : 'replace';
      const already = isSelected(selection, { id: name, kind: 'node' });
      if (mode !== 'replace' || !already) canvas.select({ nodes: [name], drawings: [] }, mode);
      if (readOnly) return;
      const moving =
        already && mode === 'replace'
          ? selection.nodes
          : mode === 'replace'
            ? [name]
            : [...new Set([...selection.nodes, name])];
      const base = new Map<string, [number, number]>();
      for (const n of model.nodes) if (moving.includes(n.node.name)) base.set(n.node.name, [n.x, n.y]);
      begin({ kind: 'move', start: canvas.toWorld(...p), base, primary: name, moved: false });
      return;
    }
    // The empty canvas: a selection box.
    rootRef.current?.focus();
    const mode = e.shiftKey ? 'add' : e.ctrlKey || e.metaKey ? 'toggle' : 'replace';
    begin({ kind: 'box', start: p, current: p, mode });
  };

  // The newest render's data, for the page-wide pointer listeners a gesture adds when it begins.
  const latest = useRef({ canvas, boxes, form, onNotice });
  useEffect(() => {
    latest.current = { canvas, boxes, form, onNotice };
  });
  const gestureRef = useRef<Gesture | undefined>(undefined);

  const track = (g: Gesture | undefined) => {
    gestureRef.current = g;
    setGesture(g);
  };

  /** One pointer move of the gesture in progress. */
  const step = (ev: globalThis.PointerEvent) => {
    const g = gestureRef.current;
    const { canvas: c, boxes: all, form: f } = latest.current;
    if (!g) return;
    const p = viewPoint(ev);
    if (g.kind === 'pan') {
      c.setViewport((cur) => panBy(cur, p[0] - g.last[0], p[1] - g.last[1]));
      track({ ...g, last: p });
    } else if (g.kind === 'box') {
      track({ ...g, current: p });
    } else if (g.kind === 'link') {
      const over = (
        document.elementFromPoint(ev.clientX, ev.clientY) as HTMLElement | null
      )?.closest<HTMLElement>('[data-node]')?.dataset.node;
      track({ ...g, current: c.toWorld(...p), ...(over ? { over } : {}) });
    } else {
      const w = c.toWorld(...p);
      const start = g.base.get(g.primary);
      if (!start) return;
      // Snap the box as drawn (forms are centered on the card), then store the card's corner.
      const { dx: ox, dy: oy } = formOffset(f);
      const raw: Box = {
        x: start[0] + ox + w[0] - g.start[0],
        y: start[1] + oy + w[1] - g.start[1],
        ...NODE_SIZE[f],
      };
      const others = all.filter((b) => !g.base.has(b.name));
      // Alt moves freely; otherwise the node snaps to the grid, other nodes' edges and equal gaps.
      const settled = ev.altKey ? { x: raw.x, y: raw.y, guides: [] } : settleBox(raw, others);
      const dx = settled.x - ox - start[0];
      const dy = settled.y - oy - start[1];
      setGuides(settled.guides);
      const at = new Map<string, [number, number]>();
      for (const [n, b] of g.base) at.set(n, [b[0] + dx, b[1] + dy]);
      c.setPositions(at);
      if (!g.moved && (dx !== 0 || dy !== 0)) track({ ...g, moved: true });
    }
  };

  /** The gesture's end: select what the box took, settle a move into one undo step, or draw the link. */
  const finish = () => {
    const g = gestureRef.current;
    const { canvas: c, onNotice: notice } = latest.current;
    if (g?.kind === 'box') {
      const moved = Math.hypot(g.current[0] - g.start[0], g.current[1] - g.start[1]) > 3;
      const rect = rectBetween(c.toWorld(...g.start), c.toWorld(...g.current));
      c.select(moved ? boxSelect(c.items, rect) : { nodes: [], drawings: [] }, moved ? g.mode : 'replace');
    } else if (g?.kind === 'move' && g.moved) {
      const names = [...g.base.keys()];
      c.settle(`move of ${nodesWord(names)}`);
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

  /** Moves the selected nodes by whole grid steps from the keyboard. */
  const nudge = (dx: number, dy: number) => {
    const at = new Map<string, [number, number]>();
    for (const n of model.nodes)
      if (selection.nodes.includes(n.node.name)) at.set(n.node.name, [n.x + dx, n.y + dy]);
    canvas.setPositions(at);
    const names = selection.nodes;
    canvas.settle(`move of ${nodesWord(names)}`);
  };

  const { nodeMenu, canvasMenu, linkMenu } = canvasMenus({
    canvas,
    readOnly,
    onNotice,
    onOpenNode,
    onOpenLink,
    onLogs,
    onDownloadLogs,
    onSnapshot,
    onRestore,
    onShell,
    onSaveToMyNodes,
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
                  ...(readOnly ? { disabledReason: 'Stop the scenario to change the topology.' } : {}),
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
        : { nodes: [name], drawings: [] };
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
    const dir = ARROWS[e.key];
    if (dir && focusedNode) {
      e.preventDefault();
      if (e.altKey) {
        const from = canvas.items.find((i) => i.id === focusedNode);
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
      if (!readOnly) nudge(dir[0] * 20 * (e.shiftKey ? 5 : 1), dir[1] * 20 * (e.shiftKey ? 5 : 1));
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
    if (!readOnly && (e.key === 'Delete' || e.key === 'Backspace') && focusedNode) {
      e.preventDefault();
      canvas.deleteSelection();
      rootRef.current?.focus();
      return;
    }
    if (
      !readOnly &&
      savedSingleKeyShortcuts() &&
      e.key.toLowerCase() === 'l' &&
      !mod &&
      !e.altKey &&
      focusedNode
    ) {
      const node = model.nodes.find((n) => n.node.name === focusedNode);
      const port = node?.node.interfaces.find(
        (i) =>
          !linkAt(model.links, focusedNode, i.name) &&
          i.role !== 'monitor' &&
          (i.medium === 'ethernet' || i.medium === 'wifi'),
      );
      if (port && (port.medium === 'ethernet' || port.medium === 'wifi')) {
        e.preventDefault();
        setPicker({ node: focusedNode, iface: port.name, medium: port.medium });
      } else if (node) onNotice?.(`${node.node.name} has no free Ethernet or Wi-Fi port to link from.`);
      return;
    }
    if (e.key === ' ' && !space && !focusedNode && !focusedDrawing) {
      e.preventDefault();
      setSpace(true);
      return;
    }
    if (e.key === 'Escape') {
      if (gesture?.kind === 'link') track(undefined);
      else if (canvas.selectedLink) canvas.selectLink(undefined);
      else canvas.select({ nodes: [], drawings: [] });
    }
  };

  // Which pins and nodes can take the link being drawn.
  const linkTargets: Record<string, Record<string, PinTarget>> = {};
  if (gesture?.kind === 'link') {
    for (const n of model.nodes) {
      const t = linkTarget(gesture.from.node, gesture.from.medium, n, model.links);
      if (t.ok && !t.isNew) linkTargets[n.node.name] = { [t.iface]: 'valid' };
    }
  }

  // One item is the canvas's Tab stop: the one that had focus last, else the first in reading order.
  const firstItem = readingOrder(stops)[0];
  const tabStop =
    lastFocused && stops.some((i) => `${i.kind}:${i.id}` === lastFocused)
      ? lastFocused
      : firstItem && `${firstItem.kind}:${firstItem.id}`;
  const placed = model.nodes.map((n) => {
    const state = nodeStates?.[n.node.name];
    return {
      ...n,
      selected: selection.nodes.includes(n.node.name),
      ...(state && { status: state.status }),
      // No room above a node this near the top of the view, where the banner and the bars sit.
      ...((n.y - v.y) * v.zoom < ACTIONS_ROOM && { actionsBelow: true }),
      tabStop: tabStop === `node:${n.node.name}`,
    };
  });
  // Why a node's logs or shell cannot open, for its card's buttons.
  const unavailable = Object.fromEntries(
    Object.entries(nodeStates ?? {}).map(([name, st]) => [
      name,
      { ...(st.logs && { logs: st.logs }), ...(st.shell && { shell: st.shell }) },
    ]),
  );
  const singleDrawing =
    selection.drawings.length === 1 && selection.nodes.length === 0 ? selection.drawings[0] : undefined;

  // The selection bar sits over the selected nodes, in view px.
  const selBoxes = boxes.filter((b) => selection.nodes.includes(b.name));
  const barAt =
    selBoxes.length >= 2 && !gesture
      ? toView(v, Math.min(...selBoxes.map((b) => b.x)), Math.min(...selBoxes.map((b) => b.y)))
      : undefined;
  const linkFrom =
    gesture?.kind === 'link' ? model.nodes.find((n) => n.node.name === gesture.from.node) : undefined;

  return (
    <div
      ref={rootRef}
      className={`sc-canvas${space || gesture?.kind === 'pan' ? ' is-panning' : ''}`}
      tabIndex={-1}
      role="region"
      aria-label={label}
      aria-describedby={descriptionId}
      onPointerDown={onPointerDown}
      onKeyDown={onKeyDown}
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
      onKeyUp={(e) => {
        if (e.key === ' ') setSpace(false);
      }}
      onFocus={(e) => {
        // Focus selects: Tab onto a node selects it, unless a pointer press is already selecting.
        const name = (e.target as HTMLElement).closest<HTMLElement>('[data-node]')?.dataset.node;
        const drawing = (e.target as HTMLElement).closest<HTMLElement>('[data-draw-id]')?.dataset.drawId;
        const bus = (e.target as HTMLElement).closest<HTMLElement>('[data-bus]')?.dataset.bus;
        if (name) setLastFocused(`node:${name}`);
        else if (drawing) setLastFocused(`drawing:${drawing}`);
        else if (bus) setLastFocused(`bus:${bus}`);
        if (name && !pointerSelecting.current && !isSelected(selection, { id: name, kind: 'node' }))
          canvas.select({ nodes: [name], drawings: [] });
      }}
      style={{
        backgroundSize: `${px(20 * v.zoom)} ${px(20 * v.zoom)}`,
        backgroundPosition: `${px(-v.x * v.zoom)} ${px(-v.y * v.zoom)}`,
      }}
    >
      <p id={descriptionId} className="hs-visually-hidden">
        Page Down and Page Up go through the nodes and drawings, Home and End to the first and the last. Alt
        and an arrow goes to the nearest node. The Menu key opens the actions of the item in focus.
      </p>
      <div
        className="sc-canvas__world"
        style={{
          transform: `translate(${px(-v.x * v.zoom)}, ${px(-v.y * v.zoom)}) scale(${String(v.zoom)})`,
        }}
      >
        <AnnotatedScene
          nodes={placed}
          links={
            canvas.selectedLink
              ? model.links.map((l) => (linkKey(l) === canvas.selectedLink ? { ...l, selected: true } : l))
              : model.links
          }
          buses={model.buses.map((b) => ({ ...b, tabStop: tabStop === `bus:${b.name}` }))}
          wires={signalWires(model)}
          zoom={form}
          width={worldW}
          height={worldH}
          label={label}
          images={images}
          drawings={model.drawings}
          onChange={canvas.setDrawings}
          onNodesMove={(pos) => {
            canvas.setPositions(new Map(Object.entries(pos).map(([k, p]) => [k, [p[0], p[1]]])));
          }}
          onCommit={canvas.settle}
          selected={singleDrawing}
          tabStop={tabStop}
          onSelectedChange={(id) => {
            // A drawing chosen replaces the selection; a press beside every drawing only drops them.
            if (id) canvas.select({ nodes: [], drawings: [id] });
            else canvas.clearDrawings();
          }}
          scale={v.zoom}
          tool={canvas.tool}
          onToolChange={canvas.setTool}
          linkTargets={linkTargets}
          {...(onOpenNode ? { onNodeOpen: onOpenNode } : {})}
          {...(onOpenBus ? { onBusOpen: onOpenBus } : {})}
          {...(onOpenInterface ? { onInterfaceOpen: onOpenInterface } : {})}
          nodeActions={{
            ...(onLogs && { onLogs }),
            ...(onShell && { onShell }),
            ...(onStopNode && { onStop: onStopNode }),
            ...(onStartNode && { onStart: onStartNode }),
            ...(onSnapshot && { onSnapshot }),
            ...(onRestore && { onRestore }),
          }}
          unavailable={unavailable}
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
      </div>

      {gesture?.kind === 'box' && (
        <span
          className="sc-canvas__box"
          style={(() => {
            const r = rectBetween(gesture.start, gesture.current);
            return { left: px(r.x), top: px(r.y), width: px(r.width), height: px(r.height) };
          })()}
        />
      )}

      {barAt && !readOnly && (
        <div
          className="sc-canvas__bar"
          role="toolbar"
          aria-label="Selection"
          style={{ left: px(Math.max(barAt[0], 8)), top: px(Math.max(barAt[1] - 52, 8)) }}
        >
          <span className="sc-canvas__count">{selectionLabel(selection)}</span>
          <span className="sc-canvas__sep" aria-hidden />
          <Menu
            label="Align"
            icon={AlignIcon}
            variant="ghost"
            size="sm"
            entries={[
              {
                kind: 'item',
                label: 'Align left',
                onSelect: () => {
                  canvas.align('left');
                },
              },
              {
                kind: 'item',
                label: 'Align center',
                onSelect: () => {
                  canvas.align('center');
                },
              },
              {
                kind: 'item',
                label: 'Align right',
                onSelect: () => {
                  canvas.align('right');
                },
              },
              { kind: 'separator' },
              {
                kind: 'item',
                label: 'Align top',
                onSelect: () => {
                  canvas.align('top');
                },
              },
              {
                kind: 'item',
                label: 'Align middle',
                onSelect: () => {
                  canvas.align('middle');
                },
              },
              {
                kind: 'item',
                label: 'Align bottom',
                onSelect: () => {
                  canvas.align('bottom');
                },
              },
              { kind: 'separator' },
              {
                kind: 'item',
                label: 'Distribute horizontally',
                onSelect: () => {
                  canvas.distribute('horizontal');
                },
                ...(selection.nodes.length < 3 ? { disabledReason: 'Needs three nodes or more.' } : {}),
              },
              {
                kind: 'item',
                label: 'Distribute vertically',
                onSelect: () => {
                  canvas.distribute('vertical');
                },
                ...(selection.nodes.length < 3 ? { disabledReason: 'Needs three nodes or more.' } : {}),
              },
            ]}
          />
          <Button
            label="Wrap in area"
            icon={AreaIcon}
            variant="ghost"
            size="sm"
            onClick={canvas.wrapInArea}
          />
          <Button
            label="Duplicate"
            icon={DuplicateIcon}
            iconOnly
            variant="ghost"
            size="sm"
            onClick={() => {
              const text = canvas.duplicate();
              if (text) onNotice?.(text);
            }}
          />
          <Button
            label="Delete"
            icon={TrashIcon}
            iconOnly
            variant="ghost"
            size="sm"
            onClick={() => {
              canvas.deleteSelection();
            }}
          />
        </div>
      )}

      {picker && (
        <LinkPicker
          from={picker}
          nodes={model.nodes}
          links={model.links}
          onChoose={(to) => {
            const result = canvas.link(picker, to);
            if (!result.ok) onNotice?.(`Cannot link to ${to}: ${result.text}.`);
            setPicker(undefined);
            focusItem('node', picker.node);
          }}
          onCancel={() => {
            setPicker(undefined);
            focusItem('node', picker.node);
          }}
        />
      )}
      {ctx.menu}
    </div>
  );
}
