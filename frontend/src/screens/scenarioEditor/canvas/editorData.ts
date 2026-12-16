import type { Category } from '../../../components';
import { boxOf } from '../drawings/drawGeometry';
import type { AnnotationColor, Box } from '../drawings/types';
import type { PlacedNode } from '../topology/TopologyScene';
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

/** A new node of a library type, with the type's interfaces, free and on the top edge. */
export function nodeFromType(type: LibraryType, name: string, at: readonly [number, number]): PlacedNode {
  const id = crypto.randomUUID();
  const node: TopologyNodeData = {
    name,
    type: type.name,
    typeId: type.id,
    // A new node: an id of its own, and itself as the origin of its settings.
    id,
    origin: { scenario: '', id },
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

/** The names of the nodes on the canvas per library type id, for the type card. */
export function usageByType(model: CanvasModel, library: readonly LibraryType[]): Record<string, string[]> {
  const byName = new Map(library.map((t) => [t.name, t.id]));
  const usage: Record<string, string[]> = {};
  for (const n of model.nodes) {
    const id = byName.get(n.node.type);
    if (id) (usage[id] ??= []).push(n.node.name);
  }
  return usage;
}

/** The node boxes, as cards, so a new node lands in a free place. */
export function occupiedRects(model: CanvasModel): Box[] {
  return model.nodes.map((n) => nodeBox(n, 'card'));
}
