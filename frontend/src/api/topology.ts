import { clone, create } from '@bufbuild/protobuf';
import { durationOf, msOf } from './duration';
import { nodeBox, type CanvasModel } from '../screens/scenarioEditor/canvas/useCanvas';
import {
  ANNOTATION_COLORS,
  type AnnotationColor,
  type Drawing,
  type FlowEnd,
  type Side,
} from '../screens/scenarioEditor/drawings/types';
import type { PlacedNode, SceneBus, SceneLink } from '../screens/scenarioEditor/topology/TopologyScene';
import { busTaps } from '../screens/scenarioEditor/topology/wiring';
import type {
  Conditioning,
  Edge,
  NodeInterface,
  TopologyNodeData,
  WifiRole,
} from '../screens/scenarioEditor/topology/types';
import type { LibraryType, NodeRuntime } from '../screens/scenarioEditor/types';
import type { IconComponent } from '../icons';
import { DEFAULT_ICON, loadIconCatalog } from '../icons/namedIcon';
import type { ScenarioDetails } from '../features/scenarios/types';
import { managementClient } from './client';
import { ApiError, call, toApiError } from './errors';
import { follow } from './follow';
import { configuredFields, typesOf } from './configured';
import { SignalDirection, type ProtocolType } from './generated/heracles/v1/management_pb';
import { type NodeType } from './generated/heracles/v1/topology_pb';
import { runApi, type ScenarioRun } from './run';
import { detailsFromWire } from './scenarios';
import { radioFields, radioToWire } from './radio';
import { SourceRevisions } from './sourceRevisions';
import { mergeTopology, nodeId } from './topologyMerge';
import { same } from './same';
import {
  AnnotationSchema,
  BusSchema,
  CanBusSchema,
  InterfaceSchema,
  LinkSchema,
  NodeSchema,
  ScenarioSchema,
  TopologySchema,
  type Annotation,
  type Interface,
  type LinkConditioning,
  type Topology,
} from './generated/heracles/v1/topology_pb';

/** Finds the component of a stored icon name; the caller loads the catalog first. */
export type IconFinder = (name: string) => IconComponent;

const PIN_EDGES: ReadonlySet<string> = new Set<Edge>(['top', 'right', 'bottom', 'left']);

/** A wire placement string as a canvas edge, defaulting unknown or unset values to top. */
function edgeFromWire(placement: string | undefined): Edge {
  return placement && PIN_EDGES.has(placement) ? (placement as Edge) : 'top';
}

/** Where a node runs, as the canvas draws it. */
function runtimeOf(r: string): Exclude<NodeRuntime, 'bus'> {
  return r === 'vm' || r === 'hardware' ? r : 'container';
}

/** A known annotation color; one this editor does not offer reads as neutral. */
function colorOf(c: string): AnnotationColor {
  return ANNOTATION_COLORS.find((k) => k === c) ?? 'neutral';
}

/** The library as the editor offers it: every type, built in or from My nodes. */
export function libraryFromWire(types: readonly NodeType[], icon: IconFinder): LibraryType[] {
  // A type that cannot be used places nothing: My nodes says why.
  const readable = types.filter((t) => t.loadError === '');
  return readable.map((t) => {
    const n = t.node ?? create(NodeSchema);
    const src = n.image?.source;
    return {
      id: t.id,
      // An unset label reads as the id, as an empty one does.
      // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing
      name: n.ui?.label || t.id,
      category: n.category,
      icon: icon(n.ui?.icon ?? ''),
      ...(n.ui?.description && { description: n.ui.description }),
      custom: t.custom,
      // A bus type places a shared medium, not a node.
      runtime: n.runtime === 'bus' ? 'bus' : runtimeOf(n.runtime),
      ...(src?.case === 'ref' && { source: { label: 'Image', value: src.value } }),
      ...(src?.case === 'build' && { source: { label: 'Build', value: 'Dockerfile' } }),
      ...(n.vm?.disk && { source: { label: 'Disk image', value: n.vm.disk } }),
      interfaces: n.interfaces.map((i) =>
        i.radio
          ? {
              name: i.name,
              medium: 'wifi' as const,
              role: i.radio.role as WifiRole,
              radio: radioFields(i.radio),
            }
          : { name: i.name, medium: 'ethernet' as const },
      ),
      descriptor: t,
    };
  });
}

/** A direction of a wire link's conditioning; undefined when it does nothing. */
function conditioningFromWire(c: LinkConditioning | undefined): Conditioning | undefined {
  if (!c) return undefined;
  const out: Conditioning = {
    ...(c.delay && { delayMs: msOf(c.delay) }),
    ...(c.jitter && { jitterMs: msOf(c.jitter) }),
    ...(c.lossPercent > 0 && { lossPercent: c.lossPercent }),
    ...(c.corruptPercent > 0 && { corruptPercent: c.corruptPercent }),
    ...(c.rateBitsPerSec > 0n && { rateBitsPerSec: Number(c.rateBitsPerSec) }),
  };
  return Object.keys(out).length > 0 ? out : undefined;
}

/** A canvas direction of conditioning on the wire. */
function conditioningToWire(c: Conditioning | undefined): LinkConditioning | undefined {
  if (!c) return undefined;
  return create(LinkSchema, {
    aToB: {
      ...(c.delayMs !== undefined && { delay: durationOf(c.delayMs) }),
      ...(c.jitterMs !== undefined && { jitter: durationOf(c.jitterMs) }),
      lossPercent: c.lossPercent ?? 0,
      corruptPercent: c.corruptPercent ?? 0,
      rateBitsPerSec:
        c.rateBitsPerSec !== undefined && Number.isFinite(c.rateBitsPerSec) && c.rateBitsPerSec > 0
          ? BigInt(Math.round(c.rateBitsPerSec))
          : 0n,
    },
  }).aToB;
}

/** A wire annotation as a canvas drawing; undefined for a kind the canvas does not draw. */
function drawingFromWire(
  a: Annotation,
  horizontalOf: (from: FlowEnd, x: number, y: number) => boolean,
): Drawing | undefined {
  const s = a.shape;
  switch (s.case) {
    case 'zone':
      return {
        kind: 'area',
        id: s.value.id,
        color: colorOf(s.value.color),
        x: s.value.x,
        y: s.value.y,
        width: s.value.w,
        height: s.value.h,
        label: s.value.label,
        ...(s.value.dashed && { dashed: true }),
        ...(s.value.locked && { locked: true }),
      };
    case 'boundary':
      return {
        kind: 'boundary',
        id: s.value.id,
        color: colorOf(s.value.color),
        x1: s.value.x1,
        y1: s.value.y1,
        x2: s.value.x2,
        y2: s.value.y2,
        label: s.value.label,
        ...(s.value.locked && { locked: true }),
      };
    case 'arrow': {
      const v = s.value;
      const from: FlowEnd = v.startAnchor
        ? { node: v.startAnchor.node, side: v.startAnchor.side as Side }
        : { x: v.x1, y: v.y1 };
      const to: FlowEnd = v.endAnchor
        ? { node: v.endAnchor.node, side: v.endAnchor.side as Side }
        : { x: v.x2, y: v.y2 };
      const horizontal = horizontalOf(from, v.x2 - v.x1, v.y2 - v.y1);
      return {
        kind: 'flow',
        id: v.id,
        color: colorOf(v.color),
        from,
        to,
        label: v.protocol,
        ...(v.dashed && { dashed: true }),
        ...(v.doubleHeaded && { both: true }),
        ...(v.bend && { mid: horizontal ? v.bend.x : v.bend.y }),
        ...(v.locked && { locked: true }),
      };
    }
    case 'text':
      return {
        kind: 'note',
        id: s.value.id,
        color: colorOf(s.value.color),
        x: s.value.x,
        y: s.value.y,
        width: s.value.w,
        height: s.value.h,
        text: s.value.text,
        ...(s.value.locked && { locked: true }),
      };
    case 'subnetLabel':
      return {
        kind: 'label',
        id: s.value.id,
        color: colorOf(s.value.color),
        x: s.value.x,
        y: s.value.y,
        width: s.value.w,
        height: s.value.h,
        text: s.value.label,
        ...(s.value.sublabel && { detail: s.value.sublabel }),
        ...(s.value.locked && { locked: true }),
      };
    case 'image':
      return {
        kind: 'image',
        id: s.value.id,
        color: 'neutral',
        x: s.value.x,
        y: s.value.y,
        width: s.value.w,
        height: s.value.h,
        path: s.value.path,
        alt: s.value.alt,
        ...(s.value.locked && { locked: true }),
      };
    default:
      return undefined;
  }
}

/** Whether a flow runs horizontally: from a side, or wider than tall when free. */
function flowIsHorizontal(from: FlowEnd, dx: number, dy: number): boolean {
  if (!('x' in from)) return from.side === 'left' || from.side === 'right';
  return Math.abs(dx) >= Math.abs(dy);
}

/** A canvas drawing on the wire; `at` gives the point an attached flow end is drawn at. */
function drawingToWire(d: Drawing, at: (end: FlowEnd) => readonly [number, number]): Annotation {
  const box = (b: { x: number; y: number; width: number; height: number }) => ({
    x: b.x,
    y: b.y,
    w: b.width,
    h: b.height,
  });
  const locked = d.locked ?? false;
  switch (d.kind) {
    case 'area':
      return create(AnnotationSchema, {
        shape: {
          case: 'zone',
          value: { id: d.id, color: d.color, ...box(d), label: d.label, dashed: d.dashed ?? false, locked },
        },
      });
    case 'boundary':
      return create(AnnotationSchema, {
        shape: {
          case: 'boundary',
          value: { id: d.id, color: d.color, x1: d.x1, y1: d.y1, x2: d.x2, y2: d.y2, label: d.label, locked },
        },
      });
    case 'flow': {
      const [x1, y1] = at(d.from);
      const [x2, y2] = at(d.to);
      // The middle segment is the bend: on a horizontal flow it sits at x = mid, halfway down.
      const horizontal = flowIsHorizontal(d.from, x2 - x1, y2 - y1);
      const bend =
        d.mid === undefined
          ? undefined
          : horizontal
            ? { x: d.mid, y: (y1 + y2) / 2 }
            : { x: (x1 + x2) / 2, y: d.mid };
      const anchor = (e: FlowEnd) => ('x' in e ? undefined : { node: e.node, side: e.side });
      const start = anchor(d.from);
      const end = anchor(d.to);
      return create(AnnotationSchema, {
        shape: {
          case: 'arrow',
          value: {
            id: d.id,
            color: d.color,
            x1,
            y1,
            x2,
            y2,
            dashed: d.dashed ?? false,
            doubleHeaded: d.both ?? false,
            protocol: d.label,
            locked,
            ...(bend && { bend }),
            ...(start && { startAnchor: start }),
            ...(end && { endAnchor: end }),
          },
        },
      });
    }
    case 'note':
      return create(AnnotationSchema, {
        shape: { case: 'text', value: { id: d.id, color: d.color, ...box(d), text: d.text, locked } },
      });
    case 'label':
      return create(AnnotationSchema, {
        shape: {
          case: 'subnetLabel',
          value: { id: d.id, color: d.color, ...box(d), label: d.text, sublabel: d.detail ?? '', locked },
        },
      });
    case 'image':
      return create(AnnotationSchema, {
        shape: {
          case: 'image',
          value: {
            id: d.id,
            ...box(d),
            path: d.path,
            alt: d.alt,
            locked,
          },
        },
      });
  }
}

/** The smallest a bus is drawn, so two taps have room. */
const MIN_BUS_WIDTH = 240;

/**
 * A wire topology as the canvas draws it. Each node keeps the backend node it was read from, so
 * a save keeps what the canvas does not edit.
 */
export function modelFromWire(t: Topology, icon: IconFinder): CanvasModel {
  const types = new Map(t.types.map((x) => [x.id, x]));
  // The buses each node is a member of, in the order the topology lists them.
  const busesOf = new Map<string, string[]>();
  for (const b of t.buses) for (const m of b.members) busesOf.set(m, [...(busesOf.get(m) ?? []), b.name]);

  const nodes: PlacedNode[] = t.nodes.map((n, index) => {
    const layout = Object.hasOwn(t.layout, n.name) ? t.layout[n.name] : undefined;
    const placed = new Map((layout?.interfaces ?? []).map((l) => [l.name, l]));
    const edge = (name: string): Edge => edgeFromWire(placed.get(name)?.placement);
    const declared = new Set(n.interfaces.map((i) => i.name));
    const wired: NodeInterface[] = n.interfaces.map((i) => ({
      name: i.name,
      medium: i.radio ? 'wifi' : 'ethernet',
      edge: edge(i.name),
      ...(i.radio && radioFields(i.radio)),
      ...(i.address && { address: i.address }),
      ...(i.mac && { mac: i.mac }),
    }));
    // CAN taps are canvas pins only: the layout names them, else one per bus the node is on.
    const memberOf = busesOf.get(n.name) ?? [];
    const memberSet = new Set(memberOf);
    const pins = [...placed.values()].filter(
      (l) => l.name !== '' && !declared.has(l.name) && (l.bus ? memberSet.has(l.bus) : memberOf.length > 0),
    );
    const unassigned = memberOf.filter((b) => !pins.some((p) => p.bus === b));
    const usedNames = new Set(declared);
    const can: NodeInterface[] = [];
    for (const p of pins) {
      // A pin without a bus taps the next bus not drawn from a pin of its own, by order.
      const bus = p.bus || unassigned.shift();
      if (!bus || usedNames.has(p.name)) continue;
      usedNames.add(p.name);
      can.push({ name: p.name, medium: 'can', edge: edge(p.name), bus });
    }
    let nextCan = 0;
    for (const bus of unassigned) {
      while (usedNames.has(`can${String(nextCan)}`)) nextCan += 1;
      const name = `can${String(nextCan)}`;
      nextCan += 1;
      usedNames.add(name);
      can.push({ name, medium: 'can', edge: 'bottom', bus });
    }
    const descriptor = types.get(n.type);
    const node: TopologyNodeData = {
      name: n.name,
      // An unset label reads as the id, as an empty one does.
      // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing
      type: n.ui?.label || n.type || n.name,
      ...(n.type && { typeId: n.type }),
      ...(descriptor && { descriptor }),
      category: n.category,
      icon: icon(n.ui?.icon ?? ''),
      interfaces: [...wired, ...can],
      id: nodeId(n),
      wire: n,
    };
    // A node saved without a position goes on a grid, in the order the topology lists it.
    return { node, x: layout?.x ?? 80 + (index % 6) * 240, y: layout?.y ?? 80 + Math.floor(index / 6) * 200 };
  });

  const byName = new Map(nodes.map((p) => [p.node.name, p]));
  const buses: SceneBus[] = t.buses.map((b) => {
    const members = b.members.flatMap((m) => byName.get(m) ?? []);
    const xs = members.map((p) => p.x);
    const right = members.length > 0 ? Math.max(...members.map((p) => p.x + nodeBox(p, 'card').width)) : 0;
    const left = members.length > 0 ? Math.min(...xs) : 0;
    const bottom = members.length > 0 ? Math.max(...members.map((p) => p.y + nodeBox(p, 'card').height)) : 0;
    const at = Object.hasOwn(t.busLayout, b.name) ? t.busLayout[b.name] : undefined;
    return {
      name: b.name,
      ...(b.can && b.can.bitrate > 0 && { bitrate: b.can.bitrate }),
      x: at?.x ?? left,
      y: at?.y ?? bottom + 80,
      width: Math.max(MIN_BUS_WIDTH, right - left),
    };
  });

  const links: SceneLink[] = t.links.flatMap((l) => {
    if (!l.a || !l.b) return [];
    const aToB = conditioningFromWire(l.aToB);
    const bToA = conditioningFromWire(l.bToA);
    return [
      {
        a: { node: l.a.node, iface: l.a.iface },
        b: { node: l.b.node, iface: l.b.iface },
        ...(aToB && { aToB }),
        ...(bToA && { bToA }),
      },
    ];
  });

  const drawings = t.annotations.flatMap((a) => drawingFromWire(a, flowIsHorizontal) ?? []);
  return { nodes, links, buses, drawings };
}

/**
 * The canvas as a wire topology to save. Each node starts from the body it was read from, so what
 * the canvas does not edit is kept; signals and drawings it cannot show come from what was last
 * saved (`base`).
 */
export function modelToWire(model: CanvasModel, base: Topology): Topology {
  const nodes = model.nodes.map((p) => {
    const node = clone(NodeSchema, p.node.wire);
    node.name = p.node.name;
    // A copy has an id of its own; an unset one reads as the name on the backend.
    node.id = p.node.id ?? '';
    const before = new Map(node.interfaces.map((i) => [i.name, i]));
    node.interfaces = p.node.interfaces
      .filter((i) => i.medium !== 'can')
      .map((i): Interface => {
        const kept = before.get(i.name);
        const out = kept ? clone(InterfaceSchema, kept) : create(InterfaceSchema, { name: i.name });
        out.address = i.address ?? '';
        out.mac = i.mac ?? '';
        if (i.medium === 'wifi') out.radio = radioToWire(i);
        return out;
      });
    node.configured = configuredFields(p.node.wire, node);
    return node;
  });

  const layout = Object.fromEntries(
    model.nodes.map((p) => [
      p.node.name,
      {
        x: p.x,
        y: p.y,
        interfaces: p.node.interfaces.map((i) => ({
          name: i.name,
          placement: i.edge,
          bus: i.medium === 'can' ? (i.bus ?? '') : '',
        })),
      },
    ]),
  );

  const links = model.links.map((l) => {
    const aToB = conditioningToWire(l.aToB);
    const bToA = conditioningToWire(l.bToA);
    return create(LinkSchema, {
      a: { node: l.a.node, iface: l.a.iface },
      b: { node: l.b.node, iface: l.b.iface },
      ...(aToB && { aToB }),
      ...(bToA && { bToA }),
    });
  });

  const oldBuses = new Map(base.buses.map((b) => [b.name, b]));
  const buses = model.buses.map((b) => {
    const kept = oldBuses.get(b.name);
    const on = new Set(busTaps(model.nodes, b.name).map((t) => t.node));
    // Members keep the order they were saved in, so a merge sees only those that changed.
    const members = [...new Set([...(kept?.members.filter((m) => on.has(m)) ?? []), ...on])];
    const out = kept
      ? create(BusSchema, { ...clone(BusSchema, kept), members })
      : create(BusSchema, { name: b.name, kind: 'can', members });
    // The canvas's bitrate wins; without one the bus keeps what it had (the host default if unset).
    if (b.bitrate) out.can = create(CanBusSchema, { bitrate: b.bitrate });
    return out;
  });
  const busLayout = Object.fromEntries(model.buses.map((b) => [b.name, { x: b.x, y: b.y }]));

  // An attached flow end is saved at its node's corner; the anchor, not the point, places it.
  const placed = new Map(model.nodes.map((p) => [p.node.name, p]));
  const at = (e: FlowEnd): readonly [number, number] => {
    if ('x' in e) return [e.x, e.y];
    const p = placed.get(e.node);
    return p ? [p.x, p.y] : [0, 0];
  };
  const annotations = [
    ...model.drawings.map((d) => drawingToWire(d, at)),
    ...base.annotations.filter((a) => a.shape.case === 'basicShape'),
  ];

  return create(TopologySchema, {
    types: typesOf(model.nodes.map((p) => p.node)),
    nodes,
    links,
    signals: base.signals,
    layout,
    buses,
    busLayout,
    annotations,
  });
}

/** A signal a node's code declares, and which way it goes. */
interface DeclaredSignal {
  name: string;
  output: boolean;
}

/** What a node's code says of its field-bus signals: them, or why it does not say. */
export interface DeclaredSignals {
  list: readonly DeclaredSignal[];
  error?: string;
}

/**
 * The canvas with the signals of its nodes, by node id: each node's inputs and outputs, where every
 * one counts and those another node declares the other way are listed with that node as their peer,
 * or why its code does not say. A node nothing was read for stays as it is.
 */
export function withSignals(model: CanvasModel, read: ReadonlyMap<string, DeclaredSignals>): CanvasModel {
  const of = (n: TopologyNodeData) => read.get(n.id ?? n.name);
  // The nodes that write each signal, and those that read it.
  const writers = new Map<string, string[]>();
  const readers = new Map<string, string[]>();
  for (const { node } of model.nodes)
    for (const sig of of(node)?.list ?? []) {
      const into = sig.output ? writers : readers;
      into.set(sig.name, [...(into.get(sig.name) ?? []), node.name]);
    }
  const group = (node: string, list: readonly DeclaredSignal[], output: boolean) => {
    const mine = list.filter((x) => x.output === output);
    const peers = output ? readers : writers;
    return {
      total: mine.length,
      signals: mine.flatMap((x) => {
        const peer = peers.get(x.name)?.find((p) => p !== node);
        return peer ? [{ name: x.name, peer }] : [];
      }),
    };
  };
  return {
    ...model,
    nodes: model.nodes.map((p) => {
      const declared = of(p.node);
      if (!declared) return p;
      const node = { ...p.node };
      delete node.inputs;
      delete node.outputs;
      delete node.signalsError;
      const inputs = group(node.name, declared.list, false);
      const outputs = group(node.name, declared.list, true);
      if (inputs.total > 0) node.inputs = inputs;
      if (outputs.total > 0) node.outputs = outputs;
      if (declared.error) node.signalsError = declared.error;
      return { ...p, node };
    }),
  };
}

/** Reads what the code of each node of `topology` says of its signals, by node id. */
async function declaredSignals(
  scenario: string,
  topology: Topology,
): Promise<ReadonlyMap<string, DeclaredSignals>> {
  // A node renamed while the call runs is still found: its id stays.
  const ids = new Map(topology.nodes.map((n) => [n.name, nodeId(n)]));
  const { nodes } = await managementClient.listNodeSignals({ scenarioId: scenario });
  return new Map(
    nodes.map((n) => [
      ids.get(n.node) ?? n.node,
      {
        list: n.signals.flatMap((x) =>
          x.direction === SignalDirection.INPUT || x.direction === SignalDirection.OUTPUT
            ? [{ name: x.name, output: x.direction === SignalDirection.OUTPUT }]
            : [],
        ),
        ...(n.error && { error: n.error }),
      },
    ]),
  );
}

/** A topology and the source revision it was read at. */
export interface TopologyAt {
  topology: Topology;
  revision: string;
}

/** Reads a scenario: what it is called, and its topology with the revision it belongs to. */
async function readScenario(id: string): Promise<TopologyAt & { scenario: ScenarioDetails }> {
  const { scenario = create(ScenarioSchema), revision } = await managementClient.getScenario({
    scenarioId: id,
  });
  return {
    scenario: detailsFromWire(id, scenario),
    topology: scenario.topology ?? create(TopologySchema),
    revision,
  };
}

/** A scenario open in the editor: what it shows, and how its canvas is kept in sync. */
export interface OpenScenario {
  scenario: ScenarioDetails;
  /** The scenario's phase, and why its last deploy failed, when it was opened. */
  run: Pick<ScenarioRun, 'phase' | 'failure'>;
  /** A new id each time the scenario is opened, so a reopened editor starts from what was read. */
  session: string;
  /** The scenario's source revisions, shared by the canvas and the files panel of this tab. */
  revisions: SourceRevisions;
  /** The revision the canvas was last read or saved at, once the writes in line have settled. */
  revision: () => Promise<string>;
  library: LibraryType[];
  /** Saves a type of this scenario as one of My nodes; resolves to it as the library offers it. */
  saveType: (type: NodeType) => Promise<LibraryType | undefined>;
  /** The protocols a node can speak, for the configuration dialog. */
  protocols: ProtocolType[];
  model: CanvasModel;
  /** Reads the nodes' signals from their code, which can compile a program: apart, so the canvas does not wait. */
  signals: () => Promise<ReadonlyMap<string, DeclaredSignals>>;
  /** Saves the canvas at the revision it last read or wrote; a newer copy rejects as a conflict. */
  save: (model: CanvasModel) => Promise<void>;
  /** The topology saved elsewhere since the canvas last read or wrote it; undefined when none. */
  latest: () => Promise<TopologyAt | undefined>;
  /**
   * The canvas with a newer topology merged in: what each side changed is kept, mine where both
   * changed the same field. The merge becomes the base of the next save. `pending` says whether
   * the merge still differs from what is saved, so it needs a save of its own; `changed`, whether
   * the newer topology differs from the one this tab started from.
   */
  rebase: (
    model: CanvasModel,
    theirs: TopologyAt,
  ) => { model: CanvasModel; pending: boolean; changed: boolean };
  /**
   * Follows the scenario while the page is visible: `changed` hears that its sources are not as
   * this tab left them, `deleted` that it is gone. Returns the way to stop.
   */
  watch: (changed: () => void, deleted: () => void) => () => void;
}

/** Adds a type a scenario carries to My nodes. */
type Adopt = (type: NodeType) => Promise<unknown>;

/**
 * Opens a scenario: its canvas and the node library. The result keeps what it needs to save: the
 * topology last read or written, its revision, and each node's backend body. `adopt` adds a type to
 * My nodes.
 */
export async function openScenario(id: string, adopt: Adopt): Promise<OpenScenario> {
  return call(async () => {
    const [catalog, { types }, read, run, protocolTypes] = await Promise.all([
      loadIconCatalog(),
      managementClient.listNodeTypes({}),
      readScenario(id),
      runApi.state(id),
      managementClient.listProtocolTypes({}),
    ]);
    const icon: IconFinder = (name) => catalog.findIcon(name) ?? DEFAULT_ICON;
    const library = libraryFromWire(types, icon);
    const revisions = new SourceRevisions();
    let base = read.topology;
    let revision = read.revision;
    const save = (model: CanvasModel) =>
      call(async () => {
        const sent = modelToWire(model, base);
        // A file saved from this tab moved the revision on: the canvas writes after it.
        revision = await revisions.write(
          revision,
          async (expectedRevision) =>
            (await managementClient.putTopology({ scenarioId: id, topology: sent, expectedRevision }))
              .revision,
        );
        base = sent;
      });
    const latest = () =>
      call(async () => {
        const theirs = await readScenario(id);
        const mine = await revisions.settled(revision);
        // A copy this tab has saved over since it was read is old, not new.
        return revisions.latest(theirs.revision) === mine ? undefined : theirs;
      });
    const rebase = (model: CanvasModel, { topology: theirs, revision: at }: TopologyAt) => {
      const merged = mergeTopology(base, modelToWire(model, base), theirs);
      const changed = !same(base, theirs);
      base = theirs;
      revision = at;
      return {
        model: modelFromWire(merged, icon),
        pending: !same(merged, theirs),
        changed,
      };
    };
    const watch = (changed: () => void, deleted: () => void) => {
      const stop = new AbortController();
      // Whether the last revision heard was made elsewhere: one of this tab's after it undoes that change.
      let foreign = false;
      follow(async (signal) => {
        try {
          for await (const e of managementClient.watchScenario({ scenarioId: id }, { signal })) {
            // The event of this tab's own save can arrive before the save's answer: wait for it.
            const own = e.revision === (await revisions.settled(revision));
            if (!own || foreign) changed();
            foreign = !own;
          }
        } catch (e) {
          // Any other end is a stream cut, which is opened again.
          if (toApiError(e).failure !== 'not-found') return;
          stop.abort();
          deleted();
        }
      }, stop.signal);
      return () => {
        stop.abort();
      };
    };
    return {
      scenario: read.scenario,
      run,
      session: crypto.randomUUID(),
      revisions,
      revision: () => revisions.settled(revision),
      library,
      saveType: async (type) => {
        await adopt(type);
        return libraryFromWire([{ ...type, custom: true }], icon)[0];
      },
      protocols: protocolTypes.types,
      model: modelFromWire(read.topology, icon),
      signals: () => call(() => declaredSignals(id, base)),
      save,
      latest,
      rebase,
      watch,
    };
  });
}

/** The calls of the scenario editor page. */
export const editorApi = {
  /** Opens a scenario; undefined when no scenario has that id, or none can. */
  load: (id: string, adopt: Adopt): Promise<OpenScenario | undefined> =>
    openScenario(id, adopt).catch((e: unknown) => {
      if (e instanceof ApiError && (e.failure === 'not-found' || e.failure === 'invalid')) return undefined;
      throw e;
    }),
};
