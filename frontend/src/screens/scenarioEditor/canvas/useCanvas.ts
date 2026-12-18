import { useState } from 'react';
import { boxOf, fitAround, snap } from '../drawings/drawGeometry';
import type { Box, Drawing, DrawTool } from '../drawings/types';
import type { Conditioning } from '../topology/types';
import { addBus, findLink, removeBus, removeLink, renameBus, setBusBitrate, setConditioning } from './links';
import { formOffset, NODE_SIZE } from '../topology/geometry';
import type { PlacedNode, SceneBus, SceneLink } from '../topology/TopologyScene';
import type { Medium, NodeZoom, TopologyNodeData } from '../topology/types';
import { align, distribute, type AlignHow, type Axis } from './align';
import { copy, paste, pasteMessage, type CanvasContent, type Clip } from './clipboard';
import type { CanvasModel } from './model';
import { saveNodeData } from './rename';
import {
  commit,
  live,
  rebaseHistory,
  redo,
  redoLabel,
  settle,
  start,
  undo,
  undoLabel,
  type History,
} from './history';
import { linkTarget } from './linking';
import { EMPTY, combine, type Item, type Selection } from './selection';
import { SYMBOL_BELOW, clampZoom, fit, stepZoom, toWorld, zoomAt, type Viewport } from './viewport';

export type { CanvasModel } from './model';

/** The clip shared by every editor in this browser tab, so a paste can come from another scenario. */
let clipboard: Clip | undefined;

/** Empties the clipboard: for tests, which share this module. */
export function clearClipboard(): void {
  clipboard = undefined;
}

/** Whether there is something to paste. */
export function hasClip(): boolean {
  return clipboard !== undefined && clipboard.nodes.length + clipboard.drawings.length > 0;
}

/** The top-left corner of what a clip holds, to paste it at a point. */
function clipOrigin(clip: Clip): [number, number] {
  const xs = [
    ...clip.nodes.map((n) => n.x),
    ...clip.drawings.flatMap((d) => ('x' in d ? [d.x] : 'x1' in d ? [Math.min(d.x1, d.x2)] : [])),
  ];
  const ys = [
    ...clip.nodes.map((n) => n.y),
    ...clip.drawings.flatMap((d) => ('y' in d ? [d.y] : 'y1' in d ? [Math.min(d.y1, d.y2)] : [])),
  ];
  return [xs.length > 0 ? Math.min(...xs) : 0, ys.length > 0 ? Math.min(...ys) : 0];
}

/** How far a paste lands from the original, so the copy does not cover it. */
const PASTE_OFFSET = 40;

/** "plc-1", "3 nodes": what an edit of these nodes is called in the undo history. */
export function nodesWord(names: readonly string[]): string {
  return names.length === 1 ? (names[0] ?? '') : `${String(names.length)} nodes`;
}

/** The node form at a zoom: symbols under 60 percent. */
export function nodeZoomAt(zoom: number): NodeZoom {
  return zoom < SYMBOL_BELOW ? 'symbol' : 'card';
}

/** A node's box at a node form. */
export function nodeBox(p: PlacedNode, form: NodeZoom): Box {
  // Every form is centered on the card, whose corner is the stored position.
  const { dx, dy } = formOffset(form);
  return { x: p.x + dx, y: p.y + dy, ...NODE_SIZE[form] };
}

/** The box around everything on the canvas, for Fit and the minimap; undefined when it is empty. */
export function contentBounds(m: CanvasContent, form: NodeZoom): Box | undefined {
  const boxes = [
    ...m.nodes.map((n) => nodeBox(n, form)),
    ...m.drawings.flatMap((d) => {
      const b = boxOf(
        d,
        m.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, form) })),
      );
      return b ? [b] : [];
    }),
  ];
  if (boxes.length === 0) return undefined;
  const x = Math.min(...boxes.map((b) => b.x));
  const y = Math.min(...boxes.map((b) => b.y));
  return {
    x,
    y,
    width: Math.max(...boxes.map((b) => b.x + b.width)) - x,
    height: Math.max(...boxes.map((b) => b.y + b.height)) - y,
  };
}

/** The model with the named nodes moved to new top-left corners. */
function withPositions(m: CanvasModel, at: ReadonlyMap<string, readonly [number, number]>): CanvasModel {
  return {
    ...m,
    nodes: m.nodes.map((n) => {
      const p = at.get(n.node.name);
      return p ? { ...n, x: p[0], y: p[1] } : n;
    }),
  };
}

/**
 * The canvas engine's state and operations, apart from any view: the content with its undo history
 * (live changes while a gesture runs settle into one step), the selection, the viewport, and copy,
 * paste, delete, align, distribute, wrap and link.
 */
export function useCanvas(initial: CanvasModel, scenario: string, initialZoom = 1) {
  const [history, setHistory] = useState<History<CanvasModel>>(() => start(initial));
  const [selection, setSelectionState] = useState<Selection>(EMPTY);
  // A selected link, apart from nodes and drawings: selecting one clears the other.
  const [selectedLink, setSelectedLink] = useState<string>();
  const setSelection: typeof setSelectionState = (next) => {
    setSelectedLink(undefined);
    setSelectionState(next);
  };
  const [viewport, setViewport] = useState<Viewport>({ zoom: clampZoom(initialZoom), x: 0, y: 0 });
  // The view's size in px, reported by the canvas; zoom and Fit work on it.
  const [viewSize, setViewSize] = useState<readonly [number, number]>([960, 640]);
  // The drawing tool the Draw menu or a key turned on.
  const [tool, setTool] = useState<DrawTool | undefined>();
  const model = history.present;
  const form = nodeZoomAt(viewport.zoom);

  /** Every selectable thing with its world box. */
  const items: Item[] = [
    ...model.nodes.map((n): Item => ({ id: n.node.name, kind: 'node', box: nodeBox(n, form) })),
    ...model.drawings.flatMap((d): Item[] => {
      const b = boxOf(
        d,
        model.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, form) })),
      );
      return b ? [{ id: d.id, kind: 'drawing', box: b }] : [];
    }),
  ];

  const change = (fn: (m: CanvasModel) => CanvasModel, label?: string) => {
    setHistory((h) => (label ? commit(h, fn(h.present), label) : live(h, fn(h.present))));
  };

  return {
    model,
    form,
    items,
    selection,
    viewport,
    undoLabel: undoLabel(history),
    redoLabel: redoLabel(history),

    /** A live change while a gesture runs; `settle` makes it one undo step. */
    live: (fn: (m: CanvasModel) => CanvasModel) => {
      change(fn);
    },
    settle: (label: string) => {
      setHistory((h) => settle(h, label));
    },
    setDrawings: (drawings: Drawing[]) => {
      change((m) => ({ ...m, drawings }));
    },
    setPositions: (at: ReadonlyMap<string, readonly [number, number]>) => {
      change((m) => withPositions(m, at));
    },
    /**
     * Takes a state saved elsewhere and merged with this tab's. `carry` brings the other client's
     * work into each undo and redo step too, so undoing a step of this tab never undoes theirs.
     */
    adopt: (next: CanvasModel, carry: (state: CanvasModel) => CanvasModel) => {
      setHistory((h) => rebaseHistory(h, next, carry));
    },
    /** A gesture is running: a state saved elsewhere waits until it ends. */
    gesturing: history.base !== undefined,
    undo: () => {
      setHistory(undo);
    },
    redo: () => {
      setHistory(redo);
    },

    select: (next: Selection, mode: 'replace' | 'add' | 'toggle' = 'replace') => {
      setSelection((cur) => combine(cur, next, mode));
    },
    /** Drops the drawings from the selection, keeping the nodes (a press beside every drawing). */
    clearDrawings: () => {
      setSelection((cur) => (cur.drawings.length === 0 ? cur : { ...cur, drawings: [] }));
    },
    selectedLink,
    /** Selects one link (by `linkKey`), clearing nodes and drawings; undefined clears it. */
    selectLink: (key: string | undefined) => {
      setSelectionState(EMPTY);
      setSelectedLink(key);
    },
    /** Deletes a link, freeing its two interfaces. */
    deleteLink: (key: string) => {
      const l = findLink(model, key);
      if (!l) return;
      change(
        (m) => removeLink(m, key),
        `delete of link ${l.a.node} ${l.a.iface} to ${l.b.node} ${l.b.iface}`,
      );
      setSelectedLink(undefined);
    },
    /** Saves a link's conditioning, both directions, as one undo step. */
    setLinkConditioning: (key: string, aToB: Conditioning, bToA: Conditioning) => {
      const l = findLink(model, key);
      if (!l) return;
      change((m) => setConditioning(m, key, aToB, bToA), `conditioning of ${l.a.node} to ${l.b.node}`);
    },
    /** Saves a CAN bus's name and bitrate as one undo step. */
    saveBus: (name: string, next: { name: string; bitrate: string }) => {
      change((m) => renameBus(setBusBitrate(m, name, next.bitrate), name, next.name), `changes to ${name}`);
    },
    selectAll: () => {
      setSelection({ nodes: model.nodes.map((n) => n.node.name), drawings: model.drawings.map((d) => d.id) });
    },

    viewSize,
    setViewport,
    setViewSize,
    tool,
    setTool,
    /** Adds a node (from the library) as one undo step and selects it. */
    addNode: (node: PlacedNode) => {
      change((m) => ({ ...m, nodes: [...m.nodes, node] }), `add of ${node.node.name}`);
      setSelection({ nodes: [node.node.name], drawings: [] });
    },
    /** Removes a node added by mistake (the toast's Undo after Add to canvas). */
    removeNode: (name: string) => {
      change((m) => ({ ...m, nodes: m.nodes.filter((n) => n.node.name !== name) }), `delete of ${name}`);
      setSelection(EMPTY);
    },
    /** Adds a CAN bus (from a library type whose runtime is a bus) as one undo step. */
    addBus: (bus: SceneBus) => {
      change((m) => addBus(m, bus), `add of ${bus.name}`);
      setSelection(EMPTY);
    },
    /** Deletes a bus as one undo step; its members' CAN interfaces stay, tapping nothing. */
    removeBus: (name: string) => {
      change((m) => removeBus(m, name), `delete of ${name}`);
    },
    /** Zooms to `zoom`, keeping the view point `at` still (the view's center by default). */
    zoomTo: (zoom: number, at?: readonly [number, number]) => {
      setViewport((v) => {
        const [px, py] = at ?? [viewSize[0] / 2, viewSize[1] / 2];
        return zoomAt(v, clampZoom(zoom), px, py);
      });
    },
    zoomStep: (dir: 1 | -1) => {
      setViewport((v) => zoomAt(v, stepZoom(v.zoom, dir), viewSize[0] / 2, viewSize[1] / 2));
    },
    fit: () => {
      setViewport(fit(contentBounds(model, 'card'), viewSize[0], viewSize[1]));
    },
    /** The world point under a view point. */
    toWorld: (px: number, py: number) => toWorld(viewport, px, py),

    /** Saves a node's configuration (renaming it everywhere when its name changed) as one undo step. */
    saveNode: (name: string, next: TopologyNodeData) => {
      change((m) => saveNodeData(m, name, next), `changes to ${name}`);
      if (next.name !== name && selection.nodes.includes(name))
        setSelection({ ...selection, nodes: selection.nodes.map((n) => (n === name ? next.name : n)) });
    },
    /** Removes every node, link, bus and drawing as one undo step. */
    clearAll: () => {
      change(() => ({ nodes: [], links: [], buses: [], drawings: [] }), 'clear of the canvas');
      setSelection(EMPTY);
    },
    /** Deletes the selected nodes with their links and the selected drawings, or those of `target`. */
    deleteSelection: (target: Selection = selection) => {
      const nodes = new Set(target.nodes);
      const drawings = new Set(target.drawings);
      if (nodes.size + drawings.size === 0) return;
      const what =
        nodes.size > 0
          ? nodesWord(target.nodes)
          : `${String(drawings.size)} drawing${drawings.size === 1 ? '' : 's'}`;
      change(
        (m) => ({
          ...m,
          nodes: m.nodes
            .filter((n) => !nodes.has(n.node.name))
            .map((n) => ({
              ...n,
              node: {
                ...n.node,
                // A surviving interface linked to a deleted node is free again.
                interfaces: n.node.interfaces.map((i) => {
                  if (!i.linkedTo || !nodes.has(i.linkedTo.split(' ')[0] ?? '')) return i;
                  const rest = { ...i };
                  delete rest.linkedTo;
                  return rest;
                }),
              },
            })),
          links: m.links.filter((l) => !nodes.has(l.a.node) && !nodes.has(l.b.node)),
          drawings: m.drawings.filter((d) => !drawings.has(d.id)),
        }),
        `delete of ${what}`,
      );
      setSelection(EMPTY);
    },

    copy: (target: Selection = selection) => {
      clipboard = copy(model, scenario, target.nodes, target.drawings);
      return clipboard;
    },
    /**
     * Pastes the clipboard offset from where it was copied, or with its top-left corner at a world
     * point ("Paste here"); returns the toast text, or undefined with nothing to paste.
     */
    paste: (at?: readonly [number, number]): string | undefined => {
      const clip = clipboard;
      if (!clip || clip.nodes.length + clip.drawings.length === 0) return undefined;
      const [ox, oy] = clipOrigin(clip);
      const dx = at ? snap(at[0]) - ox : PASTE_OFFSET;
      const dy = at ? snap(at[1]) - oy : PASTE_OFFSET;
      const result = paste(model, clip, dx, dy);
      const n = clip.nodes.length;
      change(
        (m) => ({ ...m, ...result.content }),
        `paste of ${n > 0 ? nodesWord(result.pasted.nodes) : 'drawings'}`,
      );
      setSelection(result.pasted);
      return pasteMessage(clip, result.report, scenario);
    },
    duplicate: (target: Selection = selection): string | undefined => {
      const clip = copy(model, scenario, target.nodes, target.drawings);
      if (clip.nodes.length + clip.drawings.length === 0) return undefined;
      const result = paste(model, clip, PASTE_OFFSET, PASTE_OFFSET);
      change((m) => ({ ...m, ...result.content }), `duplicate of ${nodesWord(target.nodes)}`);
      setSelection(result.pasted);
      return pasteMessage(clip, result.report, scenario);
    },

    align: (how: AlignHow) => {
      const placed = selection.nodes.flatMap((name) => {
        const n = model.nodes.find((x) => x.node.name === name);
        return n ? [{ id: name, box: nodeBox(n, form) }] : [];
      });
      change((m) => withPositions(m, align(placed, how)), `align of ${nodesWord(selection.nodes)}`);
    },
    distribute: (axis: Axis) => {
      const placed = selection.nodes.flatMap((name) => {
        const n = model.nodes.find((x) => x.node.name === name);
        return n ? [{ id: name, box: nodeBox(n, form) }] : [];
      });
      change(
        (m) => withPositions(m, distribute(placed, axis)),
        `distribute of ${nodesWord(selection.nodes)}`,
      );
    },
    /** Wraps the selected nodes in a new area, which becomes the selection. */
    wrapInArea: () => {
      const boxes = selection.nodes.flatMap((name) => {
        const n = model.nodes.find((x) => x.node.name === name);
        return n ? [nodeBox(n, 'card')] : [];
      });
      const box = fitAround(boxes);
      if (!box) return;
      const id = `area-wrap-${String(Date.now())}`;
      change(
        (m) => ({ ...m, drawings: [...m.drawings, { id, kind: 'area', color: 'blue', label: '', ...box }] }),
        'wrap in area',
      );
      setSelection({ nodes: [], drawings: [id] });
    },

    /**
     * Links `from`'s interface to `to`: its free port of the medium, or a new interface; returns the
     * label of the step, or the reason it cannot.
     */
    link: (
      from: { node: string; iface: string; medium: Medium },
      to: string,
      toIface?: string,
    ): { ok: boolean; text: string } => {
      const target = model.nodes.find((n) => n.node.name === to);
      if (!target) return { ok: false, text: 'no such node' };
      const chosen = toIface
        ? {
            ok: true as const,
            iface: toIface,
            isNew: !target.node.interfaces.some((i) => i.name === toIface),
          }
        : linkTarget(from.node, from.medium, target);
      if (!chosen.ok) return { ok: false, text: chosen.reason };
      const link: SceneLink = {
        a: { node: from.node, iface: from.iface },
        b: { node: to, iface: chosen.iface },
      };
      const label = `link of ${from.node} ${from.iface} to ${to} ${chosen.iface}`;
      change(
        (m) => ({
          ...m,
          links: [...m.links, link],
          nodes: m.nodes.map((n) => {
            if (n.node.name === from.node)
              return {
                ...n,
                node: {
                  ...n.node,
                  interfaces: n.node.interfaces.map((i) =>
                    i.name === from.iface ? { ...i, linkedTo: `${to} ${chosen.iface}` } : i,
                  ),
                },
              };
            if (n.node.name !== to) return n;
            const interfaces = chosen.isNew
              ? [
                  ...n.node.interfaces,
                  {
                    name: chosen.iface,
                    medium: from.medium,
                    edge: 'top' as const,
                    linkedTo: `${from.node} ${from.iface}`,
                  },
                ]
              : n.node.interfaces.map((i) =>
                  i.name === chosen.iface ? { ...i, linkedTo: `${from.node} ${from.iface}` } : i,
                );
            return { ...n, node: { ...n.node, interfaces } };
          }),
        }),
        label,
      );
      return { ok: true, text: label };
    },
  };
}

export type CanvasApi = ReturnType<typeof useCanvas>;
