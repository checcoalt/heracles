import { clone, create } from '@bufbuild/protobuf';
import { durationFromMs, durationMs } from '@bufbuild/protobuf/wkt';
import { nodeBox, type CanvasModel } from '../screens/scenarioEditor/canvas/useCanvas';
import {
  ANNOTATION_COLORS,
  type AnnotationColor,
  type Drawing,
  type FlowEnd,
  type Side,
} from '../screens/scenarioEditor/drawings/types';
import type { PlacedNode, SceneBus, SceneLink } from '../screens/scenarioEditor/topology/TopologyScene';
import type {
  Conditioning,
  Edge,
  NodeInterface,
  TopologyNodeData,
  WifiRole,
} from '../screens/scenarioEditor/topology/types';
import type { LibraryType, NodeRuntime } from '../screens/scenarioEditor/types';
import type { ProtocolInfo } from '../screens/scenarioEditor/config/configTypes';
import type { IconComponent } from '../icons';
import { DEFAULT_ICON, loadIconCatalog } from '../icons/namedIcon';
import type { ScenarioSummary } from '../features/scenarios/types';
import { managementClient } from './client';
import { collect } from './download';
import { call } from './errors';
import { ScenarioSourcePart, SignalDirection, type NodeType } from './generated/heracles/v1/management_pb';
import { scenariosApi } from './scenarios';
import { applyConfig, configFromWire, protocolsFromWire, type NodeSecrets } from './nodeConfig';
import { radioFields, radioToWire } from './radio';
import { SourceRevisions } from './sourceRevisions';
import { mergeTopology, nodeId, same } from './topologyMerge';
import {
  AnchorSide,
  AnnotationSchema,
  BusKind,
  BusSchema,
  CanBusSchema,
  InterfaceSchema,
  LinkSchema,
  NodeSchema,
  RadioRole,
  Runtime,
  TopologySchema,
  type Annotation,
  type Interface,
  type LinkConditioning,
  type Node,
  type Topology,
} from './generated/heracles/v1/topology_pb';

/** Finds the component of a stored icon name; the caller loads the catalog first. */
export type IconFinder = (name: string) => IconComponent;

const ROLES: Readonly<Record<WifiRole, RadioRole>> = {
  ap: RadioRole.AP,
  station: RadioRole.STATION,
  mesh: RadioRole.MESH,
  monitor: RadioRole.MONITOR,
};
const PIN_EDGES: ReadonlySet<string> = new Set<Edge>(['top', 'right', 'bottom', 'left']);

/** A wire placement string as a canvas edge, defaulting unknown or unset values to top. */
function edgeFromWire(placement: string | undefined): Edge {
  return placement && PIN_EDGES.has(placement) ? (placement as Edge) : 'top';
}

const SIDES: Readonly<Record<Side, AnchorSide>> = {
  top: AnchorSide.TOP,
  right: AnchorSide.RIGHT,
  bottom: AnchorSide.BOTTOM,
  left: AnchorSide.LEFT,
};

/** The key of a table whose value is `value`; `fallback` for an unset or unknown one. */
function keyOf<K extends string>(table: Readonly<Record<K, number>>, value: number, fallback: K): K {
  return (Object.keys(table) as K[]).find((k) => table[k] === value) ?? fallback;
}

/** Where a node runs, as the canvas draws it. */
function runtimeOf(r: Runtime): Exclude<NodeRuntime, 'bus'> {
  if (r === Runtime.VM) return 'vm';
  if (r === Runtime.HARDWARE) return 'hardware';
  return 'container';
}

/** A known annotation color; one this editor does not offer reads as neutral. */
function colorOf(c: string): AnnotationColor {
  return ANNOTATION_COLORS.find((k) => k === c) ?? 'neutral';
}

/** The library as the editor offers it: every type, built in or from My nodes. */
export function libraryFromWire(types: readonly NodeType[], icon: IconFinder): LibraryType[] {
  return types.map((t) => {
    const n = t.node ?? create(NodeSchema);
    const src = n.image?.source;
    return {
      id: t.id,
      // An unset label reads as the id, as an empty one does.
      // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing
      name: n.ui?.label || t.id,
      category: t.category || n.category,
      icon: icon(n.ui?.icon ?? ''),
      ...(n.ui?.description && { description: n.ui.description }),
      origin: t.category === 'custom' ? 'custom' : 'builtin',
      // A bus type places a shared medium, not a node.
      runtime: n.runtime === Runtime.BUS ? 'bus' : runtimeOf(n.runtime),
      ...(src?.case === 'ref' && { source: { label: 'Image', value: src.value } }),
      ...(src?.case === 'build' && { source: { label: 'Build', value: 'Dockerfile' } }),
      ...(n.vm?.disk && { source: { label: 'Disk image', value: n.vm.disk } }),
      interfaces: n.interfaces.map((i) =>
        i.radio
          ? {
              name: i.name,
              medium: 'wifi' as const,
              role: keyOf(ROLES, i.radio.role, 'station'),
              radio: radioFields(i.radio),
            }
          : { name: i.name, medium: 'ethernet' as const },
      ),
    };
  });
}

/** A direction of a wire link's conditioning; undefined when it does nothing. */
function conditioningFromWire(c: LinkConditioning | undefined): Conditioning | undefined {
  if (!c) return undefined;
  const out: Conditioning = {
    ...(c.delay && { delayMs: durationMs(c.delay) }),
    ...(c.jitter && { jitterMs: durationMs(c.jitter) }),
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
      ...(c.delayMs !== undefined && { delay: durationFromMs(c.delayMs) }),
      ...(c.jitterMs !== undefined && { jitter: durationFromMs(c.jitterMs) }),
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
        ? { node: v.startAnchor.node, side: keyOf(SIDES, v.startAnchor.side, 'right') }
        : { x: v.x1, y: v.y1 };
      const to: FlowEnd = v.endAnchor
        ? { node: v.endAnchor.node, side: keyOf(SIDES, v.endAnchor.side, 'left') }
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
        // The picture is read from the scenario's files after the topology.
        src: '',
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
      const anchor = (e: FlowEnd) => ('x' in e ? undefined : { node: e.node, side: SIDES[e.side] });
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
            aspectRatio: d.height > 0 ? d.width / d.height : 0,
            locked,
          },
        },
      });
  }
}

/** A bus's bitrate in bit/s, from the text the canvas shows ("500 kbit/s", "1 Mbit/s"). */
function bitrateOf(text: string | undefined): number | undefined {
  const m = /^(\d+(?:\.\d+)?) ?([kM]?)bit\/s$/.exec(text ?? '');
  if (!m) return undefined;
  const scale = m[2] === 'M' ? 1_000_000 : m[2] === 'k' ? 1000 : 1;
  return Math.round(Number(m[1]) * scale);
}

/** The smallest a bus is drawn, so two taps have room. */
const MIN_BUS_WIDTH = 240;

/**
 * A wire topology as the canvas draws it. Each node remembers the backend node it was loaded as,
 * so a save keeps what the canvas does not edit.
 */
export function modelFromWire(
  t: Topology,
  scenario: string,
  library: readonly LibraryType[],
  icon: IconFinder,
  protocols: readonly ProtocolInfo[] = [],
): CanvasModel {
  const types = new Map(library.map((l) => [l.id, l]));
  const linked = new Map<string, string>();
  for (const l of t.links)
    if (l.a && l.b) {
      linked.set(`${l.a.node} ${l.a.iface}`, `${l.b.node} ${l.b.iface}`);
      linked.set(`${l.b.node} ${l.b.iface}`, `${l.a.node} ${l.a.iface}`);
    }
  // The buses each node is a member of, in the order the topology lists them.
  const busesOf = new Map<string, string[]>();
  for (const b of t.buses) for (const m of b.members) busesOf.set(m, [...(busesOf.get(m) ?? []), b.name]);

  const nodes: PlacedNode[] = t.nodes.map((n, index) => {
    const layout = Object.hasOwn(t.layout, n.name) ? t.layout[n.name] : undefined;
    const placed = new Map((layout?.interfaces ?? []).map((l) => [l.name, l]));
    const edge = (name: string): Edge => edgeFromWire(placed.get(name)?.placement);
    const declared = new Set(n.interfaces.map((i) => i.name));
    const wired: NodeInterface[] = n.interfaces.map((i) => {
      const far = linked.get(`${n.name} ${i.name}`);
      return {
        name: i.name,
        medium: i.radio ? 'wifi' : 'ethernet',
        edge: edge(i.name),
        ...(i.radio && radioFields(i.radio)),
        ...(i.address && { address: i.address }),
        ...(i.mac && { mac: i.mac }),
        ...(far && { linkedTo: far }),
      };
    });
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
    const type = types.get(n.type);
    const node: TopologyNodeData = {
      name: n.name,
      runtime: runtimeOf(n.runtime),
      type: type?.name ?? (n.type || n.name),
      ...(n.type && { typeId: n.type }),
      // An empty category on the node reads as its type's, as an unset one does.
      // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing
      category: n.category || type?.category || 'custom',
      icon: n.ui?.icon ? icon(n.ui.icon) : (type?.icon ?? icon('')),
      interfaces: [...wired, ...can],
      ...(n.actor && { actor: true }),
      id: nodeId(n),
      origin: { scenario, id: nodeId(n) },
      config: configFromWire(n, protocols),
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
      ...(b.can && b.can.bitrate > 0 && { bitrate: `${String(b.can.bitrate / 1000)} kbit/s` }),
      x: at?.x ?? left,
      y: at?.y ?? bottom + 80,
      width: Math.max(MIN_BUS_WIDTH, right - left),
      taps: members.flatMap((p) => {
        const pin = p.node.interfaces.find((i) => i.medium === 'can' && i.bus === b.name);
        return pin ? [{ node: p.node.name, iface: pin.name }] : [];
      }),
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

/** The key a node's backend body is kept under: the scenario and id it was loaded or made with. */
export function originKey(o: { scenario: string; id: string }): string {
  return `${o.scenario}/${o.id}`;
}

/** The backend body of each node of a topology, by origin key. */
export function knownNodes(t: Topology, scenario: string): Map<string, Node> {
  return new Map(t.nodes.map((n) => [originKey({ scenario, id: nodeId(n) }), n]));
}

/** What a save needs besides the canvas: the protocol library, and secrets typed per node id. */
export interface SaveExtras {
  protocols?: readonly ProtocolInfo[];
  secrets?: ReadonlyMap<string, NodeSecrets>;
}

/** The backend body a node starts from: the last one saved for it, else its library type, else bare. */
function baseNode(
  n: TopologyNodeData,
  known: ReadonlyMap<string, Node>,
  bodies: ReadonlyMap<string, Node>,
): Node {
  const own = n.origin ? known.get(originKey(n.origin)) : undefined;
  if (own) return clone(NodeSchema, own);
  const body = n.typeId ? bodies.get(n.typeId) : undefined;
  if (body) return create(NodeSchema, { ...clone(NodeSchema, body), type: n.typeId ?? '' });
  // Nothing to start from: what the canvas knows of it is all there is.
  return create(NodeSchema, {
    runtime: n.runtime === 'vm' ? Runtime.VM : n.runtime === 'hardware' ? Runtime.HARDWARE : Runtime.IMAGE,
    category: n.category,
    type: n.typeId ?? '',
  });
}

/**
 * The canvas as a wire topology to save. It starts from what was last saved (`base`): nodes keep
 * the settings the canvas does not edit (`known`, by origin key), signals stay, and drawings the
 * canvas cannot show are kept. `bodies` holds the library types' nodes, for a node added from it.
 */
export function modelToWire(
  model: CanvasModel,
  base: Topology,
  known: ReadonlyMap<string, Node>,
  bodies: ReadonlyMap<string, Node>,
  extra: SaveExtras = {},
): Topology {
  const nodes = model.nodes.map((p) => {
    const node = baseNode(p.node, known, bodies);
    const secrets = extra.secrets?.get(p.node.id ?? p.node.name) ?? {};
    // The dialog's settings first: the interfaces below are the canvas's own.
    if (p.node.config) applyConfig(node, p.node.config, extra.protocols ?? [], secrets);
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
        if (i.medium === 'wifi') out.radio = radioToWire(i, out.radio, secrets);
        return out;
      });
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

  const oldLinks = new Map(
    base.links.map((l) => [
      `${l.a?.node ?? ''}.${l.a?.iface ?? ''}-${l.b?.node ?? ''}.${l.b?.iface ?? ''}`,
      l,
    ]),
  );
  const links = model.links.map((l) => {
    const kept = oldLinks.get(`${l.a.node}.${l.a.iface}-${l.b.node}.${l.b.iface}`);
    const aToB = conditioningToWire(l.aToB);
    const bToA = conditioningToWire(l.bToA);
    return create(LinkSchema, {
      a: { node: l.a.node, iface: l.a.iface },
      b: { node: l.b.node, iface: l.b.iface },
      routeOffset: kept?.routeOffset ?? 0,
      ...(aToB && { aToB }),
      ...(bToA && { bToA }),
    });
  });

  const oldBuses = new Map(base.buses.map((b) => [b.name, b]));
  const buses = model.buses.map((b) => {
    const kept = oldBuses.get(b.name);
    const members = [...new Set(b.taps.map((t) => t.node))];
    const out = kept
      ? create(BusSchema, { ...clone(BusSchema, kept), members })
      : create(BusSchema, { name: b.name, kind: BusKind.CAN, members });
    // The canvas's bitrate wins; without one the bus keeps what it had (the host default if unset).
    const bitrate = bitrateOf(b.bitrate);
    if (bitrate) out.can = create(CanBusSchema, { bitrate });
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
export interface DeclaredSignal {
  name: string;
  output: boolean;
}

/**
 * The canvas with each node's inputs and outputs: every one counts, and those another node
 * declares the other way are listed with that node as their peer.
 */
export function withSignals(
  model: CanvasModel,
  declared: ReadonlyMap<string, readonly DeclaredSignal[]>,
): CanvasModel {
  // The nodes that write each signal, and those that read it.
  const writers = new Map<string, string[]>();
  const readers = new Map<string, string[]>();
  for (const [node, list] of declared)
    for (const sig of list) {
      const into = sig.output ? writers : readers;
      into.set(sig.name, [...(into.get(sig.name) ?? []), node]);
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
      const list = declared.get(p.node.name);
      if (!list || list.length === 0) return p;
      const inputs = group(p.node.name, list, false);
      const outputs = group(p.node.name, list, true);
      return {
        ...p,
        node: { ...p.node, ...(inputs.total > 0 && { inputs }), ...(outputs.total > 0 && { outputs }) },
      };
    }),
  };
}

/** Whether a node carries a configured code or legacy source that can declare field-bus signals. */
function hasSignalSource(n: Node): boolean {
  if (n.plant) {
    const src = n.plant.source;
    return (
      ((src.case === 'script' || src.case === 'fmu') && src.value.length > 0) ||
      n.plant.sensors.length > 0 ||
      n.plant.actuators.length > 0
    );
  }
  if (n.controller) return n.controller.script.length > 0;
  if (n.openplc) return n.openplc.program.length > 0 || Object.keys(n.openplc.io).length > 0;
  return false;
}

/** Each node's declared signals, read from its code; a node whose code cannot say has none. */
async function declaredSignals(scenario: string, t: Topology): Promise<Map<string, DeclaredSignal[]>> {
  const withCode = t.nodes.filter(hasSignalSource);
  const lists = await Promise.all(
    withCode.map(async (n) => {
      try {
        const { signals } = await managementClient.listNodeSignals({ scenarioId: scenario, node: n.name });
        return signals.flatMap((x) =>
          x.direction === SignalDirection.UNSPECIFIED
            ? []
            : [{ name: x.name, output: x.direction === SignalDirection.OUTPUT }],
        );
      } catch {
        return [];
      }
    }),
  );
  return new Map(withCode.map((n, i) => [n.name, lists[i] ?? []]));
}

/** A scenario open in the editor: what it shows, and how its canvas is kept in sync. */
export interface OpenScenario {
  /** A new id each time the scenario is opened, so a reopened editor starts from what was read. */
  session: string;
  /** The scenario's source revisions, shared by the canvas and the files panel of this tab. */
  revisions: SourceRevisions;
  /** The revision the canvas was last read or saved at, once the writes in line have settled. */
  revision: () => Promise<string>;
  library: LibraryType[];
  /** The protocols a node can speak, for the configuration dialog. */
  protocols: ProtocolInfo[];
  model: CanvasModel;
  /** Keeps secrets typed for a node (by id) until the next save sends them. */
  setSecrets: (node: string, secrets: Readonly<Record<string, string>>) => void;
  /** Saves the canvas at the revision it last read or wrote; a newer copy rejects as a conflict. */
  save: (model: CanvasModel) => Promise<void>;
  /** The topology saved elsewhere since the canvas last read or wrote it; undefined when none. */
  latest: () => Promise<Topology | undefined>;
  /**
   * The canvas with a newer topology merged in: what each side changed is kept, mine where both
   * changed the same field. The merge becomes the base of the next save. `pending` says whether
   * the merge still differs from what is saved, so it needs a save of its own. `carry` brings the
   * same newer topology into another state of the canvas, such as an undo step.
   */
  rebase: (
    model: CanvasModel,
    theirs: Topology,
  ) => { model: CanvasModel; pending: boolean; carry: (state: CanvasModel) => CanvasModel };
  /**
   * Follows the scenario's saves: `changed` hears each revision this tab did not make, with the
   * parts that changed. Returns the way to stop.
   */
  watch: (changed: (revision: string, parts: readonly ScenarioSourcePart[]) => void) => () => void;
}

/**
 * The merged topology as the canvas draws it, keeping what the canvas read apart from the
 * topology: the pictures of image drawings and the signals of the nodes it already had.
 */
function adopted(
  t: Topology,
  scenario: string,
  current: CanvasModel,
  library: readonly LibraryType[],
  icon: IconFinder,
  protocols: readonly ProtocolInfo[],
): CanvasModel {
  const fresh = modelFromWire(t, scenario, library, icon, protocols);
  const nodes = new Map(current.nodes.map((p) => [p.node.id ?? p.node.name, p.node]));
  const pictures = new Map(
    current.drawings.flatMap((d) => (d.kind === 'image' ? [[d.id, d.src] as const] : [])),
  );
  return {
    ...fresh,
    nodes: fresh.nodes.map((p) => {
      const was = nodes.get(p.node.id ?? p.node.name);
      return was
        ? {
            ...p,
            node: {
              ...p.node,
              ...(was.inputs && { inputs: was.inputs }),
              ...(was.outputs && { outputs: was.outputs }),
            },
          }
        : p;
    }),
    drawings: fresh.drawings.map((d) =>
      d.kind === 'image' ? { ...d, src: pictures.get(d.id) ?? d.src } : d,
    ),
  };
}

/** Reads a scenario file as a URL an image element can show; undefined when it cannot be read. */
async function fileUrl(scenario: string, path: string): Promise<string | undefined> {
  try {
    return URL.createObjectURL(
      await collect(managementClient.downloadScenarioFile({ scenarioId: scenario, path })),
    );
  } catch {
    return undefined;
  }
}

/** The canvas with each image drawing's picture read from the scenario's files. */
async function withImages(scenario: string, model: CanvasModel): Promise<CanvasModel> {
  const drawings = await Promise.all(
    model.drawings.map(async (d) =>
      d.kind === 'image' ? { ...d, src: (await fileUrl(scenario, d.path)) ?? '' } : d,
    ),
  );
  return { ...model, drawings };
}

/**
 * Opens a scenario's canvas: its topology and the node library. The result keeps what it needs to
 * save: the topology last read or written, its revision, and each node's backend body.
 */
export async function openScenario(scenario: string): Promise<OpenScenario> {
  return call(async () => {
    const [catalog, { types }, topology, protocolTypes] = await Promise.all([
      loadIconCatalog(),
      managementClient.listNodeTypes({}),
      managementClient.getTopology({ scenarioId: scenario }),
      // Without the library the dialog still shows the protocols a node has, by id.
      managementClient.listProtocolTypes({}).catch(() => ({ types: [] })),
    ]);
    const protocols = protocolsFromWire(protocolTypes.types);
    // Secrets typed in the configuration dialog, by node id, until a save sends them.
    const secrets = new Map<string, Record<string, string>>();
    const extras = { protocols, secrets };
    const icon: IconFinder = (name) => catalog.findIcon(name) ?? DEFAULT_ICON;
    const bodies = new Map(types.flatMap((t) => (t.node ? [[t.id, t.node] as const] : [])));
    const library = libraryFromWire(types, icon);
    const revisions = new SourceRevisions();
    let base = topology;
    let revision = topology.revision;
    const known = knownNodes(topology, scenario);
    /** Remembers each node of a topology the backend holds, under its id. */
    const learn = (t: Topology) => {
      for (const n of t.nodes) known.set(originKey({ scenario, id: nodeId(n) }), n);
    };
    const save = (model: CanvasModel) =>
      call(async () => {
        const sent = modelToWire(model, base, known, bodies, extras);
        // What was sent with this save is no longer pending.
        const sentSecrets = new Map(secrets);
        // A file saved from this tab moved the revision on: the canvas writes after it.
        revision = await revisions.write(
          revision,
          async (expectedRevision) =>
            (await managementClient.putTopology({ scenarioId: scenario, topology: sent, expectedRevision }))
              .revision,
        );
        base = sent;
        learn(sent);
        for (const [id, typed] of sentSecrets) if (secrets.get(id) === typed) secrets.delete(id);
      });
    const latest = () =>
      call(async () => {
        const theirs = await managementClient.getTopology({ scenarioId: scenario });
        return theirs.revision === (await revisions.settled(revision)) ? undefined : theirs;
      });
    const rebase = (model: CanvasModel, theirs: Topology) => {
      const was = base;
      /** A state of this tab with their changes since `was` merged in. */
      const onto = (state: CanvasModel) =>
        mergeTopology(was, modelToWire(state, was, known, bodies, extras), theirs);
      const merged = onto(model);
      base = theirs;
      revision = theirs.revision;
      learn(theirs);
      return {
        model: adopted(merged, scenario, model, library, icon, protocols),
        pending: !same(merged, theirs),
        carry: (state: CanvasModel) => adopted(onto(state), scenario, state, library, icon, protocols),
      };
    };
    const watch = (changed: (revision: string, parts: readonly ScenarioSourcePart[]) => void) => {
      const stop = new AbortController();
      void (async () => {
        try {
          for await (const e of managementClient.watchScenario(
            { scenarioId: scenario },
            { signal: stop.signal },
          ))
            // The event of this tab's own save can arrive before the save's answer: wait for it.
            if (e.revision !== (await revisions.settled(revision))) changed(e.revision, e.parts);
        } catch {
          // A watch that ends (the backend restarted, the scenario went) is read again on the next save.
        }
      })();
      return () => {
        stop.abort();
      };
    };
    return {
      session: crypto.randomUUID(),
      revisions,
      revision: () => revisions.settled(revision),
      library,
      protocols,
      setSecrets: (node: string, typed: Readonly<Record<string, string>>) => {
        secrets.set(node, { ...secrets.get(node), ...typed });
      },
      model: withSignals(
        await withImages(scenario, modelFromWire(topology, scenario, library, icon, protocols)),
        await declaredSignals(scenario, topology),
      ),
      save,
      latest,
      rebase,
      watch,
    };
  });
}

/** What the editor opens with: the scenario as the list shows it, and its canvas. */
export type EditorLoad = OpenScenario & { scenario: ScenarioSummary };

/** The calls of the scenario editor page. */
export const editorApi = {
  /** Opens a scenario; undefined when no scenario has that id. */
  load: async (id: string): Promise<EditorLoad | undefined> => {
    const scenario = (await scenariosApi.load()).find((s) => s.id === id);
    return scenario && { scenario, ...(await openScenario(id)) };
  },
};
