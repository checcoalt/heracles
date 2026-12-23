import { create } from '@bufbuild/protobuf';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import type { Category } from '../../../components';
import { boxOf } from '../drawings/drawGeometry';
import type { AnnotationColor, Box } from '../drawings/types';
import { GRID } from '../topology/geometry';
import type { PlacedNode, SceneBus, SceneSignalWire } from '../topology/TopologyScene';
import type { Medium, TopologyNodeData } from '../topology/types';
import type { LibraryType } from '../types';
import { contentBounds, nodeBox, type CanvasModel } from './useCanvas';
import { visibleBox, type Viewport } from './viewport';

/** What the minimap draws: the content's bounds, the view, nodes by category and areas by color. */
export interface MinimapData {
  world: Box;
  view: Box;
  nodes: (Box & { category: Category })[];
  areas: (Box & { color: AnnotationColor })[];
}

/** The minimap's picture of the canvas, or undefined when it is empty. */
export function minimapData(
  model: CanvasModel,
  viewport: Viewport,
  view: readonly [number, number],
): MinimapData | undefined {
  const world = contentBounds(model, 'card');
  if (!world) return undefined;
  const boxes = model.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, 'card') }));
  return {
    world,
    view: visibleBox(viewport, view[0], view[1]),
    nodes: model.nodes.map((n) => ({ ...nodeBox(n, 'card'), category: n.node.category as Category })),
    areas: model.drawings.flatMap((d) => {
      if (d.kind !== 'area') return [];
      const b = boxOf(d, boxes);
      return b ? [{ ...b, color: d.color }] : [];
    }),
  };
}

/** The link media on the canvas, for the legend, and whether signal wires are drawn. */
export function legendData(model: CanvasModel): { media: Medium[]; signals: boolean } {
  const media = new Set<Medium>();
  for (const n of model.nodes) for (const i of n.node.interfaces) if (i.linkedTo) media.add(i.medium);
  if (model.buses.length > 0) media.add('can');
  return {
    media: [...media],
    signals: model.nodes.some(
      (n) => (n.node.inputs?.signals.length ?? 0) + (n.node.outputs?.signals.length ?? 0) > 0,
    ),
  };
}

/** One grouped wire per pair of nodes whose signals connect, from the writer to the reader. */
export function signalWires(model: CanvasModel): SceneSignalWire[] {
  const counts = new Map<string, SceneSignalWire>();
  for (const n of model.nodes)
    for (const s of n.node.outputs?.signals ?? []) {
      if (!s.peer) continue;
      const key = `${n.node.name}>${s.peer}`;
      const wire = counts.get(key) ?? { from: n.node.name, to: s.peer, count: 0 };
      counts.set(key, { ...wire, count: wire.count + 1 });
    }
  return [...counts.values()];
}

/** A new node of a library type, with the type's interfaces, free and on the top edge. */
export function nodeFromType(type: LibraryType, name: string, at: readonly [number, number]): PlacedNode {
  const node: TopologyNodeData = {
    name,
    type: type.name,
    typeId: type.id,
    runtime: type.config.runtime,
    config: type.config,
    id: crypto.randomUUID(),
    wire: create(NodeSchema, { ...type.wire, type: type.id }),
    category: type.category,
    icon: type.icon,
    interfaces: (type.interfaces ?? []).map((i) => ({
      name: i.name,
      medium: i.medium,
      edge: 'top' as const,
      // A radio starts as the type sets it, so saving the new node keeps its SSID and security.
      ...i.radio,
      ...(i.role ? { role: i.role } : {}),
    })),
  };
  return { node, x: at[0], y: at[1] };
}

/** Whether the canvas holds nothing: no node, bus or drawing. */
export function canvasEmpty(model: CanvasModel): boolean {
  return model.nodes.length + model.buses.length + model.drawings.length === 0;
}

/** The room a new bus takes: a bar wide enough for two taps, with its label under it. */
export const NEW_BUS_SIZE = { width: 240, height: 2 * GRID } as const;

/** Whether a library type places a shared bus rather than a node. */
export function isBusType(type: LibraryType): boolean {
  return type.runtime === 'bus';
}

/** A new CAN bus of a library type, with its top-left corner at `at` and no members yet. */
export function busFromType(name: string, at: readonly [number, number]): SceneBus {
  return { name, x: at[0], y: at[1], width: NEW_BUS_SIZE.width, taps: [] };
}

/**
 * The names of the nodes on the canvas per library type id, for the type card. A bus keeps no
 * type, and every bus is a CAN bus: buses count for every bus type.
 */
export function usageByType(model: CanvasModel, library: readonly LibraryType[]): Record<string, string[]> {
  const byName = new Map(library.map((t) => [t.name, t.id]));
  const usage: Record<string, string[]> = {};
  for (const n of model.nodes) {
    const id = byName.get(n.node.type);
    if (id) (usage[id] ??= []).push(n.node.name);
  }
  if (model.buses.length > 0)
    for (const t of library.filter(isBusType)) usage[t.id] = model.buses.map((b) => b.name);
  return usage;
}

/** The node boxes, as cards, and the buses with their labels, so a new item lands in a free place. */
export function occupiedRects(model: CanvasModel): Box[] {
  return [
    ...model.nodes.map((n) => nodeBox(n, 'card')),
    ...model.buses.map((b) => ({ x: b.x, y: b.y, width: b.width, height: NEW_BUS_SIZE.height })),
  ];
}
