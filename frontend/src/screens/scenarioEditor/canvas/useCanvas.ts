import { count } from '../../../format/plural';
import { useCallback, useMemo, useRef, useState } from 'react';
import { newId } from '../../../api/newId';
import { boxOf, fitAround } from '../drawings/drawGeometry';
import { snap } from '../topology/geometry';
import type { Box, Drawing, DrawTool } from '../drawings/types';
import type { Conditioning } from '../../../api/conditioning';
import {
  addBus,
  findLink,
  removeBus,
  removeLink,
  removeNodes,
  renameBus,
  setBus,
  setConditioning,
} from './links';
import { busBox, formOffset, NODE_SIZE } from '../topology/geometry';
import type { PlacedNode, SceneBus, SceneLink } from '../topology/TopologyScene';
import type { NodeInterface, NodeZoom, TopologyNodeData } from '../topology/types';
import { align, distribute, type AlignHow, type Axis } from './align';
import { copy, paste, pasteMessage, type Clip } from './clipboard';
import type { CanvasModel } from './model';
import { saveNodeData } from './rename';
import {
  commit,
  live,
  replace,
  redo,
  redoLabel,
  settle,
  start,
  undo,
  undoLabel,
  type History,
} from './history';
import { linkTarget, type LinkStart } from './linking';
import { cornersOf, moveBy } from './moving';
import {
  EMPTY,
  combine,
  count as countOf,
  itemsWord,
  only,
  present,
  type Item,
  type Selection,
} from './selection';
import { SYMBOL_BELOW, clampZoom, fit, stepZoom, toWorld, zoomAt } from './viewport';
import { createViewport, useViewport } from './viewportStore';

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

/** What the undo history calls a clearing of the canvas. */
export const CLEARING = 'clear of the canvas';

/** How far a paste lands from the original, so the copy does not cover it. */
const PASTE_OFFSET = 40;

/** The first offset, both ways, at which nothing of the clip covers a like corner: a second paste is past the first. */
function freeOffset(m: CanvasModel, clip: Clip): number {
  const taken = new Set(cornersOf(m).map(String));
  const at = (d: number) => cornersOf(clip).some(([x, y]) => taken.has(String([x + d, y + d])));
  let offset = PASTE_OFFSET;
  while (at(offset)) offset += PASTE_OFFSET;
  return offset;
}

/** "plc-1", "3 nodes": what an edit of these nodes is called in the undo history. */
export function nodesWord(names: readonly string[]): string {
  return names.length === 1 ? (names[0] ?? '') : count(names.length, 'node');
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
export function contentBounds(m: CanvasModel, form: NodeZoom): Box | undefined {
  const boxes = [
    ...m.nodes.map((n) => nodeBox(n, form)),
    ...m.drawings.flatMap((d) => {
      const b = boxOf(
        d,
        m.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, form) })),
      );
      return b ? [b] : [];
    }),
    ...m.buses.map(busBox),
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

/**
 * The history without an addition: it is undone while it is the latest step; after other edits, an
 * edit takes out only what it added, whatever its name is by then. Unchanged when that is gone.
 */
function withoutAdded(h: History<CanvasModel>, added: PlacedNode | SceneBus): History<CanvasModel> {
  const nameIn = (m: CanvasModel) =>
    'node' in added
      ? m.nodes.find((n) => n.node.id === added.node.id)?.node.name
      : m.buses.find((b) => b.id === added.id)?.name;
  const name = nameIn(h.present);
  const before = h.past.at(-1)?.state;
  if (name === undefined) return h;
  if (before && nameIn(before) === undefined) return undo(h);
  const rest = 'node' in added ? removeNodes(h.present, new Set([name])) : removeBus(h.present, name);
  return commit(h, rest, `delete of ${name}`);
}

/** The model with the named nodes and buses, which share no name, moved to new top-left corners. */
function withPositions(m: CanvasModel, at: ReadonlyMap<string, readonly [number, number]>): CanvasModel {
  return {
    ...m,
    nodes: m.nodes.map((n) => {
      const p = at.get(n.node.name);
      return p ? { ...n, x: p[0], y: p[1] } : n;
    }),
    buses: m.buses.map((b) => {
      const p = at.get(b.name);
      return p ? { ...b, x: p[0], y: p[1] } : b;
    }),
  };
}

/**
 * The canvas engine's state and operations, apart from any view: the content with its undo history
 * (live changes while a gesture runs settle into one step), the selection, the viewport, and copy,
 * paste, delete, align, distribute, wrap and link. The view opens on the whole content, or at
 * `startZoom` from the origin.
 */
export function useCanvas(initial: CanvasModel, scenario: string, startZoom?: number) {
  const [history, setHistory] = useState<History<CanvasModel>>(() => start(initial));
  const model = history.present;
  // What was chosen last; an undo or another client may have taken some of it away since.
  const [chosen, setChosen] = useState<Selection>(EMPTY);
  const selection = useMemo(() => present(chosen, model), [chosen, model]);
  // A selected link, apart from the rest: selecting one clears the other.
  const [chosenLink, setChosenLink] = useState<string>();
  const selectedLink = chosenLink && findLink(model, chosenLink) ? chosenLink : undefined;
  const setSelection: typeof setChosen = (next) => {
    setChosenLink(undefined);
    setChosen(next);
  };
  const [viewport] = useState(() => createViewport({ zoom: clampZoom(startZoom ?? 1), x: 0, y: 0 }));
  // The view's size in px, reported by the canvas; zoom and Fit work on it.
  const [viewSize, setViewSizeState] = useState<readonly [number, number]>([960, 640]);
  // What the first size of the view is fitted around, once.
  const [opening] = useState(() => contentBounds(initial, 'card'));
  const fitted = useRef(startZoom !== undefined);
  const setViewSize = useCallback(
    (size: readonly [number, number]) => {
      if (!fitted.current) viewport.set(() => fit(opening, ...size));
      fitted.current = true;
      setViewSizeState(size);
    },
    [viewport, opening],
  );
  // The drawing tool the Draw menu or a key turned on.
  const [tool, setTool] = useState<DrawTool | undefined>();
  const form = useViewport(viewport, (v) => nodeZoomAt(v.zoom));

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
    ...model.buses.map((b): Item => ({ id: b.name, kind: 'bus', box: busBox(b) })),
  ];

  /** The selected nodes with their boxes as cards, whose corner is the stored position at any zoom. */
  const selectedCards = () =>
    selection.nodes.flatMap((name) => {
      const n = model.nodes.find((x) => x.node.name === name);
      return n ? [{ id: name, box: nodeBox(n, 'card') }] : [];
    });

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
    /** Moves these by (dx, dy) from where they are now; `settle` ends the move. */
    move: (what: Selection, dx: number, dy: number) => {
      change((m) => moveBy(m, what, dx, dy));
    },
    /**
     * Takes a state saved elsewhere and merged with this tab's. When they changed the canvas
     * (`changed`) the undo steps go, so undoing a step of this tab never undoes their work.
     */
    adopt: (next: CanvasModel, changed: boolean) => {
      setHistory((h) => (changed ? start(next) : replace(h, next)));
    },
    /** A gesture is running: a state saved elsewhere waits until it ends. */
    gesturing: history.base !== undefined,
    undo: () => {
      setHistory(undo);
    },
    redo: () => {
      setHistory(redo);
    },

    select: (next: Partial<Selection>, mode: 'replace' | 'add' | 'toggle' = 'replace') => {
      setSelection((cur) => combine(cur, { ...EMPTY, ...next }, mode));
    },
    selectedLink,
    /** Selects one link (by `linkKey`), clearing the rest; undefined clears it. */
    selectLink: (key: string | undefined) => {
      setChosen(EMPTY);
      setChosenLink(key);
    },
    /** Deletes a link; its two interfaces are free again. */
    deleteLink: (key: string) => {
      const l = findLink(model, key);
      if (!l) return;
      change(
        (m) => removeLink(m, key),
        `delete of link ${l.a.node} ${l.a.iface} to ${l.b.node} ${l.b.iface}`,
      );
      setChosenLink(undefined);
    },
    /** Saves a link's conditioning, both directions, as one undo step. */
    setLinkConditioning: (key: string, aToB: Conditioning, bToA: Conditioning) => {
      const l = findLink(model, key);
      if (!l) return;
      change((m) => setConditioning(m, key, aToB, bToA), `conditioning of ${l.a.node} to ${l.b.node}`);
    },
    /** Saves a CAN bus's name, bitrate and members, with the interfaces they lack, as one undo step. */
    saveBus: (name: string, { name: to, ...next }: Pick<SceneBus, 'name' | 'bitrate' | 'members'>) => {
      change((m) => renameBus(setBus(m, name, next), name, to), `changes to ${name}`);
      if (selection.buses.includes(name))
        setSelection({ ...selection, buses: selection.buses.map((b) => (b === name ? to : b)) });
    },
    selectAll: () => {
      setSelection({
        nodes: model.nodes.map((n) => n.node.name),
        buses: model.buses.map((b) => b.name),
        drawings: model.drawings.map((d) => d.id),
      });
    },

    viewSize,
    setViewSize,
    tool,
    setTool,
    /** Adds a node (from the library) as one undo step and selects it. */
    addNode: (node: PlacedNode) => {
      change((m) => ({ ...m, nodes: [...m.nodes, node] }), `add of ${node.node.name}`);
      setSelection(only({ kind: 'node', id: node.node.name }));
    },
    /** Takes back the addition of a node or a bus, and nothing else (the toast's Undo). */
    undoAdd: (added: PlacedNode | SceneBus) => {
      setHistory((h) => withoutAdded(h, added));
      setSelection(EMPTY);
    },
    /** Adds a CAN bus (from a library type whose runtime is a bus) as one undo step. */
    addBus: (bus: SceneBus) => {
      change((m) => addBus(m, bus), `add of ${bus.name}`);
      setSelection(only({ kind: 'bus', id: bus.name }));
    },
    /** Deletes a bus as one undo step; its members' CAN interfaces stay, free. */
    removeBus: (name: string) => {
      change((m) => removeBus(m, name), `delete of ${name}`);
    },
    /** Zooms to `zoom`, keeping the view point `at` still (the view's center by default). */
    zoomTo: (zoom: number, at?: readonly [number, number]) => {
      viewport.set((v) => {
        const [px, py] = at ?? [viewSize[0] / 2, viewSize[1] / 2];
        return zoomAt(v, clampZoom(zoom), px, py);
      });
    },
    zoomStep: (dir: 1 | -1) => {
      viewport.set((v) => zoomAt(v, stepZoom(v.zoom, dir), viewSize[0] / 2, viewSize[1] / 2));
    },
    fit: () => {
      viewport.set(() => fit(contentBounds(model, 'card'), viewSize[0], viewSize[1]));
    },
    /** The world point under a view point, wherever the view is now. */
    toWorld: (px: number, py: number) => toWorld(viewport.get(), px, py),

    /**
     * Saves a node's configuration (renaming it everywhere when its name changed) with the
     * conditioning of its `links`, as one undo step.
     */
    saveNode: (
      name: string,
      next: TopologyNodeData,
      links: readonly { key: string; aToB: Conditioning; bToA: Conditioning }[] = [],
    ) => {
      change((m) => {
        // The links first: their keys name the node as it was, before a rename.
        const conditioned = links.reduce((c, l) => setConditioning(c, l.key, l.aToB, l.bToA), m);
        return saveNodeData(conditioned, name, next);
      }, `changes to ${name}`);
      if (next.name !== name && selection.nodes.includes(name))
        setSelection({ ...selection, nodes: selection.nodes.map((n) => (n === name ? next.name : n)) });
    },
    /** Removes every node, link, bus and drawing as one undo step. */
    clearAll: () => {
      change(() => ({ nodes: [], links: [], buses: [], drawings: [] }), CLEARING);
      setSelection(EMPTY);
    },
    /** Deletes what is selected, or `target`: nodes with their links, buses, and drawings not locked. */
    deleteSelection: (target: Selection = selection) => {
      const here = present(target, model);
      const locked = new Set(model.drawings.filter((d) => d.locked).map((d) => d.id));
      const gone = { ...here, drawings: here.drawings.filter((id) => !locked.has(id)) };
      if (countOf(gone) === 0) return;
      change(
        (m) => {
          const rest = gone.buses.reduce(removeBus, removeNodes(m, new Set(gone.nodes)));
          return { ...rest, drawings: rest.drawings.filter((d) => !gone.drawings.includes(d.id)) };
        },
        `delete of ${itemsWord(gone)}`,
      );
      setSelection(EMPTY);
    },

    copy: (target: Selection = selection) => {
      const clip = copy(model, scenario, target.nodes, target.drawings);
      // A bus alone is no copy: what was copied before stays.
      if (clip.nodes.length + clip.drawings.length > 0) clipboard = clip;
      return clipboard;
    },
    /**
     * Pastes the clipboard offset from where it was copied, or with its top-left corner at a world
     * point ("Paste here"); returns the toast text, or undefined with nothing to paste.
     */
    paste: (at?: readonly [number, number]): string | undefined => {
      const clip = clipboard;
      if (!clip || clip.nodes.length + clip.drawings.length === 0) return undefined;
      const corners = cornersOf(clip);
      const offset = freeOffset(model, clip);
      const dx = at ? snap(at[0]) - Math.min(...corners.map(([x]) => x)) : offset;
      const dy = at ? snap(at[1]) - Math.min(...corners.map(([, y]) => y)) : offset;
      const result = paste(model, clip, dx, dy);
      change(
        (m) => ({ ...m, ...result.content }), // A bus comes with its members: it is not counted, as in the toast.
        `paste of ${itemsWord({ ...result.pasted, buses: [] })}`,
      );
      setSelection(result.pasted);
      return pasteMessage(clip, result.report, scenario);
    },
    duplicate: (target: Selection = selection): string | undefined => {
      const clip = copy(model, scenario, target.nodes, target.drawings);
      if (clip.nodes.length + clip.drawings.length === 0) return undefined;
      const offset = freeOffset(model, clip);
      const result = paste(model, clip, offset, offset);
      change((m) => ({ ...m, ...result.content }), `duplicate of ${itemsWord({ ...target, buses: [] })}`);
      setSelection(result.pasted);
      return pasteMessage(clip, result.report, scenario);
    },

    align: (how: AlignHow) => {
      const placed = selectedCards();
      change((m) => withPositions(m, align(placed, how)), `align of ${nodesWord(selection.nodes)}`);
    },
    distribute: (axis: Axis) => {
      const placed = selectedCards();
      change(
        (m) => withPositions(m, distribute(placed, axis)),
        `distribute of ${nodesWord(selection.nodes)}`,
      );
    },
    /** Wraps the selected nodes in a new area, which becomes the selection. */
    wrapInArea: () => {
      const box = fitAround(selectedCards().map((p) => p.box));
      if (!box) return;
      const id = newId();
      change(
        (m) => ({ ...m, drawings: [...m.drawings, { id, kind: 'area', color: 'blue', label: '', ...box }] }),
        'wrap in area',
      );
      setSelection(only({ kind: 'drawing', id }));
    },

    /**
     * Links `from`'s interface to `to`, creating the port either end lacks, as one undo step; returns
     * the label of the step, or the reason it cannot.
     */
    link: (from: LinkStart, to: string): { ok: boolean; text: string } => {
      const node = model.nodes.find((n) => n.node.name === to);
      if (!node) return { ok: false, text: 'no such node' };
      const target = linkTarget(model, from, node);
      if (!target.ok) return { ok: false, text: target.reason };
      const { start: near, end: far } = target;
      const link: SceneLink = {
        a: { node: from.node, iface: from.iface },
        b: { node: to, iface: far.name },
      };
      const label = `link of ${from.node} ${from.iface} to ${to} ${far.name}`;
      /** The node with `i` in place of its interface of that name, or added when it has none. */
      const put = (n: PlacedNode, i: NodeInterface): PlacedNode => {
        const all = n.node.interfaces;
        const interfaces = all.some((x) => x.name === i.name)
          ? all.map((x) => (x.name === i.name ? i : x))
          : [...all, i];
        return { ...n, node: { ...n.node, interfaces } };
      };
      change(
        (m) => ({
          ...m,
          links: [...m.links, link],
          nodes: m.nodes.map((n) =>
            n.node.name === from.node ? put(n, near) : n.node.name === to ? put(n, far) : n,
          ),
        }),
        label,
      );
      return { ok: true, text: label };
    },
  };
}

export type CanvasApi = ReturnType<typeof useCanvas>;
