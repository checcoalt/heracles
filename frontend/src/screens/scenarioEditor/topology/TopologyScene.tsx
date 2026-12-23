import { useState, type ReactNode } from 'react';
import type { Status } from '../../../components';
import {
  GRID,
  NODE_SIZE,
  assignLanes,
  canTapPoints,
  edgeCapacity,
  edgeSlots,
  formOffset,
  linkPath,
  roundedPath,
  signalPoints,
  visiblePins,
  type LinkEnd,
} from './geometry';
import type { PinTarget } from './NodePin';
import { TopologyNode, type TopologyNodeProps } from './TopologyNode';
import type { Conditioning, Medium, NodeZoom, TopologyNodeData } from './types';
import { bitrateText, busTaps, farEnds } from './wiring';
import './Topology.css';

/** A node placed on the canvas, its top-left corner on the grid. */
export interface PlacedNode {
  node: TopologyNodeData;
  x: number;
  y: number;
  status?: Status;
  selected?: boolean;
  /** The action bar goes under the node: there is no room above it in the view. */
  actionsBelow?: boolean;
  /** Whether Tab stops on this node; a stop when absent. */
  tabStop?: boolean;
}

/** A link between two interfaces, by node and interface name. */
export interface SceneLink {
  a: { node: string; iface: string };
  b: { node: string; iface: string };
  selected?: boolean;
  /** What each direction of a wired link does to its frames; absent is clean. */
  aToB?: Conditioning;
  bToA?: Conditioning;
}

/** A link's stable id: its two ends. */
export function linkKey(l: SceneLink): string {
  return `${l.a.node}.${l.a.iface}-${l.b.node}.${l.b.iface}`;
}

/** A CAN bus: a bar tapped by the CAN interfaces that name it. */
export interface SceneBus {
  name: string;
  /** In bit/s; absent is the host's default. */
  bitrate?: number;
  x: number;
  y: number;
  width: number;
  /** Whether Tab stops on the bus's name; a stop when absent. */
  tabStop?: boolean;
}

/** The signals one node's outputs feed into another node's inputs, drawn as one grouped wire. */
export interface SceneSignalWire {
  from: string;
  to: string;
  count: number;
}

export interface TopologySceneProps {
  nodes: readonly PlacedNode[];
  links?: readonly SceneLink[];
  buses?: readonly SceneBus[];
  wires?: readonly SceneSignalWire[];
  zoom: NodeZoom;
  /** The scene's size, in canvas px. */
  width: number;
  height: number;
  label: string;
  /**
   * Content painted between the topology's layers: `under` the links (images, areas,
   * boundaries), `flows` over the links and under the nodes, `over` the nodes (notes, labels),
   * and `top` over everything (selection handles, guides).
   */
  layers?: { under?: ReactNode; flows?: ReactNode; over?: ReactNode; top?: ReactNode };
  /** While a link is drawn: which interfaces of which nodes can take it. */
  linkTargets?: Readonly<Record<string, Readonly<Record<string, PinTarget>>>>;
  /** Double click, Enter or Configure on a node. */
  onNodeOpen?: (name: string) => void;
  /** Double click or Enter on a pin: open that interface's configuration. */
  onInterfaceOpen?: (node: string, iface: string) => void;
  /** A node card's run actions, by node name. */
  nodeActions?: {
    onLogs?: (node: string) => void;
    onShell?: (node: string) => void;
    onStop?: (node: string) => void;
    onStart?: (node: string) => void;
    onTranscript?: (node: string) => void;
    onSnapshot?: (node: string) => void;
    onRestore?: (node: string) => void;
  };
  /** Why a node's logs or shell cannot open, by node name. */
  unavailable?: Readonly<Record<string, { logs?: string; shell?: string }>>;
  /** Clicking a bus's label: open its dialog. When absent the label is plain text. */
  onBusOpen?: (name: string) => void;
}

/** Where an interface's pin is, and the edge it leaves; undefined when it is not drawn. */
export function pinEnd(
  placed: PlacedNode,
  iface: string,
  zoom: NodeZoom,
): (LinkEnd & { medium: Medium }) | undefined {
  const i = placed.node.interfaces.find((x) => x.name === iface);
  if (!i) return undefined;
  const onEdge = placed.node.interfaces.filter((x) => x.edge === i.edge);
  const signal =
    (i.edge === 'left' && placed.node.inputs !== undefined) ||
    (i.edge === 'right' && placed.node.outputs !== undefined);
  const { shown, more } = visiblePins(onEdge, zoom, edgeCapacity(i.edge, zoom, signal));
  const slots = edgeSlots(shown.length + (more > 0 ? 1 : 0), i.edge, zoom, signal);
  const at = shown.indexOf(i);
  const slot = at >= 0 ? slots[at] : slots.at(-1);
  const { dx, dy } = formOffset(zoom);
  return {
    x: placed.x + dx + (slot?.x ?? 0),
    y: placed.y + dy + (slot?.y ?? 0),
    edge: i.edge,
    medium: i.medium,
  };
}

/** A card's run actions bound to its node, leaving out those the canvas does not offer. */
function actionsFor(
  name: string,
  a: NonNullable<TopologySceneProps['nodeActions']>,
): Pick<
  TopologyNodeProps,
  'onLogs' | 'onShell' | 'onStop' | 'onStart' | 'onTranscript' | 'onSnapshot' | 'onRestore'
> {
  const bound: Pick<
    TopologyNodeProps,
    'onLogs' | 'onShell' | 'onStop' | 'onStart' | 'onTranscript' | 'onSnapshot' | 'onRestore'
  > = {};
  if (a.onLogs) bound.onLogs = () => a.onLogs?.(name);
  if (a.onShell) bound.onShell = () => a.onShell?.(name);
  if (a.onStop) bound.onStop = () => a.onStop?.(name);
  if (a.onStart) bound.onStart = () => a.onStart?.(name);
  if (a.onTranscript) bound.onTranscript = () => a.onTranscript?.(name);
  if (a.onSnapshot) bound.onSnapshot = () => a.onSnapshot?.(name);
  if (a.onRestore) bound.onRestore = () => a.onRestore?.(name);
  return bound;
}

/**
 * A topology drawn without the editing canvas: placed nodes, their links routed orthogonally,
 * CAN buses with their taps, and grouped signal wires. It is what the canvas renders, and what
 * stories and read-only views show.
 */
export function TopologyScene({
  nodes,
  links = [],
  buses = [],
  wires = [],
  zoom,
  width,
  height,
  label,
  layers = {},
  linkTargets,
  onNodeOpen,
  onBusOpen,
  onInterfaceOpen,
  nodeActions = {},
  unavailable = {},
}: TopologySceneProps) {
  const byName = new Map(nodes.map((n) => [n.node.name, n]));
  // The link under the pointer, drawn last and thicker so it can be followed among its neighbors.
  const [hovered, setHovered] = useState<string>();
  const { width: nw, height: nh } = NODE_SIZE[zoom];
  const { dx: ox, dy: oy } = formOffset(zoom);

  const ended = links.flatMap((l) => {
    const pa = byName.get(l.a.node);
    const pb = byName.get(l.b.node);
    const a = pa && pinEnd(pa, l.a.iface, zoom);
    const b = pb && pinEnd(pb, l.b.iface, zoom);
    return a && b ? [{ l, a, b }] : [];
  });
  // Links that would share a lane get one each, so none is drawn over another.
  const lanes = assignLanes(ended.map(({ a, b }) => [a, b] as const));
  const drawn = ended.map(({ l, a, b }, i) => ({
    key: linkKey(l),
    d: linkPath(a, b, lanes[i]),
    medium: a.medium,
    selected: l.selected === true,
  }));
  const taps = buses.flatMap((bus) =>
    busTaps(nodes, bus.name).flatMap((t) => {
      const p = byName.get(t.node);
      const end = p && pinEnd(p, t.iface, zoom);
      if (!end) return [];
      const y = end.y < bus.y ? bus.y : bus.y + GRID / 2.5;
      return [
        {
          key: `${bus.name}.${t.node}`,
          d: roundedPath(canTapPoints(end, bus, y)),
        },
      ];
    }),
  );
  const far = farEnds(links);
  const signalWires = wires.flatMap((w) => {
    const a = byName.get(w.from);
    const b = byName.get(w.to);
    if (!a || !b || !a.node.outputs || !b.node.inputs) return [];
    const from = { x: a.x + ox + nw, y: a.y + oy + nh / 2, edge: 'right' } as const;
    const to = { x: b.x + ox, y: b.y + oy + nh / 2, edge: 'left' } as const;
    // A diamond that carries only this wire already shows its count beside it.
    const counted = a.node.outputs.total === w.count || b.node.inputs.total === w.count;
    return [
      {
        key: `${w.from}-${w.to}`,
        d: roundedPath(signalPoints(from, to)),
        chip: counted
          ? undefined
          : { x: Math.round((from.x + to.x) / 2), y: Math.round((from.y + to.y) / 2), count: w.count },
      },
    ];
  });

  return (
    <div
      className="sc-topo-scene"
      role="group"
      aria-label={label}
      style={{ width: `${String(width)}px`, height: `${String(height)}px` }}
    >
      {layers.under}
      {buses.map((bus) => (
        <div
          key={bus.name}
          className="sc-topo-bus"
          style={{ left: `${String(bus.x)}px`, top: `${String(bus.y)}px`, width: `${String(bus.width)}px` }}
        >
          {onBusOpen ? (
            <button
              type="button"
              className="sc-topo-bus__label sc-topo-bus__label--button"
              data-bus={bus.name}
              tabIndex={bus.tabStop === false ? -1 : 0}
              onClick={() => {
                onBusOpen(bus.name);
              }}
            >
              {/* Named by what it shows, with what it is and does for a screen reader. */}
              {bus.name}
              <span className="hs-visually-hidden">, CAN bus, </span>
              {bus.bitrate && <span className="sc-topo-bus__rate">{bitrateText(bus.bitrate)}</span>}
              <span className="hs-visually-hidden">, configure</span>
            </button>
          ) : (
            <span className="sc-topo-bus__label">
              {bus.name}
              {bus.bitrate && <span className="sc-topo-bus__rate">{bitrateText(bus.bitrate)}</span>}
            </span>
          )}
        </div>
      ))}
      <svg
        className="sc-topo-scene__links"
        width={width}
        height={height}
        viewBox={`0 0 ${String(width)} ${String(height)}`}
        aria-hidden
      >
        {taps.map((t) => (
          <g key={t.key} className="sc-topo-link sc-topo-link--can">
            <path d={t.d} />
            <path d={t.d} className="sc-topo-link__core" />
          </g>
        ))}
        {signalWires.map((w) => (
          <path key={w.key} d={w.d} className="sc-topo-link sc-topo-link--signal" />
        ))}
        {/* The link under the pointer paints last, over the links it runs beside. */}
        {[...drawn.filter((l) => l.key !== hovered), ...drawn.filter((l) => l.key === hovered)].map((l) => (
          <g
            key={l.key}
            className={`sc-topo-link sc-topo-link--${l.medium}${l.selected ? ' is-selected' : ''}${l.key === hovered ? ' is-hover' : ''}`}
          >
            <path d={l.d} />
            {l.medium === 'can' && <path d={l.d} className="sc-topo-link__core" />}
          </g>
        ))}
      </svg>
      {/* Wide invisible strokes over the links, so the pointer can select and open them */}
      <svg
        className="sc-topo-scene__hits"
        width={width}
        height={height}
        viewBox={`0 0 ${String(width)} ${String(height)}`}
        aria-hidden
      >
        {drawn.map((l) => (
          <path
            key={l.key}
            d={l.d}
            className="sc-topo-hit"
            data-link={l.key}
            onPointerEnter={() => {
              setHovered(l.key);
            }}
            onPointerLeave={() => {
              setHovered((h) => (h === l.key ? undefined : h));
            }}
          />
        ))}
      </svg>
      {layers.flows}
      {signalWires.map(
        ({ key, chip }) =>
          chip && (
            <span
              key={`${key}-chip`}
              className="sc-topo-scene__chip"
              style={{ left: `${String(chip.x)}px`, top: `${String(chip.y)}px` }}
            >
              {chip.count}
            </span>
          ),
      )}
      {nodes.map((p) => (
        <div
          key={p.node.name}
          className="sc-topo-scene__node"
          data-node={p.node.name}
          style={{ left: `${String(p.x + ox)}px`, top: `${String(p.y + oy)}px` }}
        >
          <TopologyNode
            node={p.node}
            farEnds={far}
            zoom={zoom}
            {...(p.status ? { status: p.status } : {})}
            {...(p.selected ? { selected: true } : {})}
            {...(p.actionsBelow ? { actionsBelow: true } : {})}
            {...(p.tabStop === false ? { tabStop: false } : {})}
            {...(linkTargets?.[p.node.name] ? { targets: linkTargets[p.node.name] } : {})}
            onOpen={() => onNodeOpen?.(p.node.name)}
            onOpenInterface={(iface) => onInterfaceOpen?.(p.node.name, iface)}
            {...actionsFor(p.node.name, nodeActions)}
            {...(unavailable[p.node.name]?.logs ? { logsUnavailable: unavailable[p.node.name]?.logs } : {})}
            {...(unavailable[p.node.name]?.shell
              ? { shellUnavailable: unavailable[p.node.name]?.shell }
              : {})}
          />
        </div>
      ))}
      {layers.over}
      {layers.top}
    </div>
  );
}
