import { MEDIUM } from '../topology/interfaceFacts';
import {
  linkKey,
  type LinkMark,
  type PlacedNode,
  type SceneBus,
  type SceneLink,
} from '../topology/TopologyScene';

export { linkKey };
import { namesOf, withReferences } from '../../../api/references';
import type { FlowEnd } from '../drawings/types';
import type { Medium, NodeInterface } from '../topology/types';
import { isConditioned, sameConditioning, type Conditioning, type LiveLink } from '../../../api/conditioning';
import type { CanvasModel } from './model';
import { NAME, NAME_ERROR } from './names';

/** "Ethernet, plc-1 eth1 to sw-1 eth2". */
export function linkLabel(l: SceneLink, medium: Medium): string {
  return `${MEDIUM[medium]}, ${l.a.node} ${l.a.iface} to ${l.b.node} ${l.b.iface}`;
}

/** The medium of a link, read from its first end's interface. */
export function linkMedium(model: CanvasModel, l: SceneLink): Medium {
  const node = model.nodes.find((n) => n.node.name === l.a.node);
  return node?.node.interfaces.find((i) => i.name === l.a.iface)?.medium ?? 'ethernet';
}

/** The link whose key is `key`, if any. */
export function findLink(model: CanvasModel, key: string): SceneLink | undefined {
  return model.links.find((l) => linkKey(l) === key);
}

/** The link that leaves this interface, if any. */
export function linkAt(links: readonly SceneLink[], node: string, iface: string): SceneLink | undefined {
  return links.find(
    (l) => (l.a.node === node && l.a.iface === iface) || (l.b.node === node && l.b.iface === iface),
  );
}

/** The model without that link. */
export function removeLink(model: CanvasModel, key: string): CanvasModel {
  return { ...model, links: model.links.filter((l) => linkKey(l) !== key) };
}

/** The model without those nodes, their links and ends on a bus, the settings that name them and the flows drawn from or to them. */
export function removeNodes(model: CanvasModel, names: ReadonlySet<string>): CanvasModel {
  const left = namesOf(model.nodes, new Map([...names].map((n) => [n, undefined])));
  const gone = (e: SceneLink['a'] | FlowEnd) => 'node' in e && names.has(e.node);
  return {
    ...model,
    nodes: model.nodes
      .filter((n) => !names.has(n.node.name))
      .map((n) => ({
        ...n,
        node: { ...n.node, wire: withReferences(n.node.wire, left) },
      })),
    links: model.links.filter((l) => !gone(l.a) && !gone(l.b)),
    buses: model.buses.map((b) => ({ ...b, members: b.members.filter((m) => !gone(m)) })),
    drawings: model.drawings.filter((d) => d.kind !== 'flow' || (!gone(d.from) && !gone(d.to))),
  };
}

/** The model with that link's two directions conditioned; empty fields are dropped. */
export function setConditioning(
  model: CanvasModel,
  key: string,
  aToB: Conditioning,
  bToA: Conditioning,
): CanvasModel {
  return {
    ...model,
    links: model.links.map((l) => (linkKey(l) === key ? { ...l, aToB: clean(aToB), bToA: clean(bToA) } : l)),
  };
}

/** A conditioning without its absent fields, so a clean direction is `{}`. */
function clean(c: Conditioning): Conditioning {
  return Object.fromEntries(Object.entries(c).filter(([, v]) => v !== undefined && v !== null));
}

/**
 * The mark of each link that has one, by `linkKey`: from the deployed scenario and what is in force
 * on it while it runs, whatever the canvas has become since, and from the canvas otherwise.
 */
export function linkMarks(
  links: readonly SceneLink[],
  live: readonly LiveLink[] | undefined,
): ReadonlyMap<string, LinkMark> {
  const states = live ?? links.map((l) => ({ deployed: l, current: l }));
  const marks = new Map<string, LinkMark>();
  for (const { deployed, current } of states) {
    if (!sameConditioning(deployed, current)) marks.set(linkKey(deployed), 'altered');
    else if (isConditioned(deployed)) marks.set(linkKey(deployed), 'conditioned');
  }
  return marks;
}

/** What is wrong with a direction, field by field; empty when it is valid. */
export function conditioningErrors(c: Conditioning): Partial<Record<keyof Conditioning, string>> {
  return c.jitterMs !== undefined && c.jitterMs > 0 && !c.delayMs
    ? { jitterMs: 'Jitter needs a delay.' }
    : {};
}

/** The CAN bitrates the bus dialog offers, in bit/s. */
export const CAN_BITRATES: readonly { value: number; label: string }[] = [
  { value: 125_000, label: '125k' },
  { value: 250_000, label: '250k' },
  { value: 500_000, label: '500k' },
  { value: 1_000_000, label: '1M' },
];

/** The bitrate of a bus that sets none, in bit/s. Mirrors schema.DefaultCANBitrate. */
export const DEFAULT_CAN_BITRATE = 500_000;

/**
 * The model with that bus at a new bitrate, in bit/s or undefined for the default, and with these
 * members: a node that lacks the CAN interface it is to join by gets it, on the side of the bus.
 */
export function setBus(
  model: CanvasModel,
  name: string,
  next: Pick<SceneBus, 'bitrate' | 'members'>,
): CanvasModel {
  const y = model.buses.find((b) => b.name === name)?.y ?? 0;
  return {
    ...model,
    buses: model.buses.map((b) => (b.name === name ? { ...b, ...next } : b)),
    nodes: model.nodes.map((n) => {
      const port = next.members.find((m) => m.node === n.node.name)?.iface;
      const { interfaces } = n.node;
      if (port === undefined || interfaces.some((i) => i.name === port)) return n;
      const made: NodeInterface = { name: port, medium: 'can', edge: y < n.y ? 'top' : 'bottom' };
      return { ...n, node: { ...n.node, interfaces: [...interfaces, made] } };
    }),
  };
}

/** Why a bus cannot take this name; undefined when it can. */
export function busNameError(model: CanvasModel, current: string, name: string): string | undefined {
  if (name === '') return 'Enter a name.';
  if (!NAME.test(name)) return NAME_ERROR;
  if (name !== current && model.buses.some((b) => b.name === name)) return `A bus is already named ${name}.`;
  if (model.nodes.some((n) => n.node.name === name)) return `A node is already named ${name}.`;
  return undefined;
}

/** The model with that bus renamed, the settings that name it following. */
export function renameBus(model: CanvasModel, from: string, to: string): CanvasModel {
  if (from === to) return model;
  return {
    ...model,
    buses: model.buses.map((b) => (b.name === from ? { ...b, name: to } : b)),
    nodes: followBus(model.nodes, from, to),
  };
}

/** The nodes with that bus renamed in their settings, or gone when `to` is undefined. */
function followBus(nodes: readonly PlacedNode[], from: string, to: string | undefined): PlacedNode[] {
  return nodes.map((n) => ({
    ...n,
    node: { ...n.node, wire: withReferences(n.node.wire, new Map(), new Map([[from, to]])) },
  }));
}

/** The model with a new bus, which must not share a name with a node or another bus. */
export function addBus(model: CanvasModel, bus: SceneBus): CanvasModel {
  return { ...model, buses: [...model.buses, bus] };
}

/** The model without that bus; its members keep their CAN interfaces, free. */
export function removeBus(model: CanvasModel, name: string): CanvasModel {
  return {
    ...model,
    buses: model.buses.filter((b) => b.name !== name),
    nodes: followBus(model.nodes, name, undefined),
  };
}
