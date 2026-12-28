import { type ReactNode } from 'react';
import type { Status } from '../../../components';
import {
  GRID,
  NODE_SIZE,
  assignLanes,
  canTapPoints,
  edgeCapacity,
  edgeSlots,
  formOffset,
  middleOf,
  orthogonalPoints,
  roundedPath,
  signalPoints,
  visiblePins,
  type LinkEnd,
} from './geometry';
import type { PinTarget } from './NodePin';
import type { NodeActions } from './nodeActions';
import { TopologyNode } from './TopologyNode';
import type { Medium, NodeZoom, TopologyNodeData } from './types';
import { bitrateText, farEnds, type End } from './wiring';
import { useHover } from './useHover';
import type { ConditionedLink } from '../../../api/conditioning';
import { AlteredIcon, ConditionedIcon } from '../../../icons';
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
export interface SceneLink extends ConditionedLink {
  selected?: boolean;
}

/** A link's stable id: its two ends. */
export function linkKey(l: SceneLink): string {
  return `${l.a.node}.${l.a.iface}-${l.b.node}.${l.b.iface}`;
}

/** A CAN bus: a bar tapped by the CAN interface each member names. */
export interface SceneBus {
  /** Its identity on this canvas: it stays when the bus is renamed. */
  id: string;
  name: string;
  /** In bit/s; absent is the default, 500 kbit/s. */
  bitrate?: number | undefined;
  members: readonly End[];
  x: number;
  y: number;
  width: number;
  /** Drawn selected. */
  selected?: boolean;
  /** Whether Tab stops on the bus's name; a stop when absent. */
  tabStop?: boolean;
}

/** The mark of a link: the scenario conditions it, or the running link was changed since. */
export type LinkMark = 'conditioned' | 'altered';

/** What each mark shows and says. */
const LINK_MARKS = {
  conditioned: { icon: ConditionedIcon, words: 'Conditioned link' },
  altered: { icon: AlteredIcon, words: "Running link with other values than the scenario's" },
} as const satisfies Record<LinkMark, unknown>;

/** The signals one node's outputs feed into another node's inputs, drawn as one grouped wire. */
export interface SceneSignalWire {
  from: string;
  to: string;
  count: number;
}

export interface TopologySceneProps {
  nodes: readonly PlacedNode[];
  links?: readonly SceneLink[];
  /** The marks of the links, by `linkKey`. */
  linkMarks?: ReadonlyMap<string, LinkMark>;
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
  /** A node card's run actions. */
  nodeActions?: NodeActions;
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

/**
 * The dotted wire from a node's outputs to another's inputs, from the middle of one side to the
 * middle of the other; undefined when either end is missing.
 */
export function signalWire(a: PlacedNode | undefined, b: PlacedNode | undefined, zoom: NodeZoom) {
  if (!a?.node.outputs || !b?.node.inputs) return undefined;
  const { width, height } = NODE_SIZE[zoom];
  const { dx, dy } = formOffset(zoom);
  const from = { x: a.x + dx + width, y: a.y + dy + height / 2, edge: 'right' } as const;
  const to = { x: b.x + dx, y: b.y + dy + height / 2, edge: 'left' } as const;
  return { from, to, d: roundedPath(signalPoints(from, to)) };
}

/**
 * A topology drawn without the editing canvas: placed nodes, their links routed orthogonally,
 * CAN buses with their taps, and grouped signal wires. It is what the canvas renders, and what
 * stories and read-only views show.
 */
export function TopologyScene({
  nodes,
  links = [],
  linkMarks,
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
  nodeActions,
}: TopologySceneProps) {
  const byName = new Map(nodes.map((n) => [n.node.name, n]));
  // The link under the pointer, drawn last and thicker so it can be followed among its neighbors.
  const linkHover = useHover<string>({
    owns: (el, key) => el.closest<SVGElement>('[data-link]')?.dataset.link === key,
  });
  const hovered = linkHover.value;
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
  const drawn = ended.map(({ l, a, b }, i) => {
    const key = linkKey(l);
    const points = orthogonalPoints(a, b, lanes[i]);
    const mark = linkMarks?.get(key);
    return {
      key,
      d: roundedPath(points),
      medium: a.medium,
      selected: l.selected === true,
      ...(mark && {
        mark: {
          kind: mark,
          at: middleOf(points),
          ends: `${l.a.node} ${l.a.iface} to ${l.b.node} ${l.b.iface}`,
        },
      }),
    };
  });
  const taps = buses.flatMap((bus) =>
    bus.members.flatMap((t) => {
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
  const far = farEnds(links, buses);
  const signalWires = wires.flatMap((w) => {
    const a = byName.get(w.from);
    const b = byName.get(w.to);
    const wire = signalWire(a, b, zoom);
    if (!wire) return [];
    const { from, to, d } = wire;
    // A diamond that carries only this wire already shows its count beside it.
    const counted = a?.node.outputs?.total === w.count || b?.node.inputs?.total === w.count;
    return [
      {
        key: `${w.from}-${w.to}`,
        d,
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
          className={bus.selected ? 'sc-topo-bus is-selected' : 'sc-topo-bus'}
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
          <path key={l.key} d={l.d} className="sc-topo-hit" data-link={l.key} {...linkHover.on(l.key)} />
        ))}
      </svg>
      {/* Conditioned links: the pointer goes through the mark to the link under it */}
      {drawn.map(({ key, mark }) => {
        if (!mark) return null;
        const { icon: Icon, words } = LINK_MARKS[mark.kind];
        return (
          <span
            key={`${key}-mark`}
            className={`sc-topo-scene__mark sc-topo-scene__mark--${mark.kind}`}
            role="img"
            aria-label={`${words}, ${mark.ends}`}
            style={{ left: `${String(mark.at[0])}px`, top: `${String(mark.at[1])}px` }}
          >
            <Icon className="hs-icon" aria-hidden />
          </span>
        );
      })}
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
            {...(nodeActions && { actions: nodeActions })}
          />
        </div>
      ))}
      {layers.over}
      {layers.top}
    </div>
  );
}
