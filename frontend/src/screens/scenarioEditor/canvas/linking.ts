import {
  DEFAULT_FREQUENCY_MHZ,
  isEnterprise,
  joined,
  radioErrors,
  roleOf,
  sameNetwork,
  securityOf,
} from '../topology/radio';
import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import { NODE_SIZE } from '../topology/geometry';
import type { Edge, Medium, NodeInterface } from '../topology/types';
import { endKey, type End } from '../topology/wiring';
import { linkAt } from './links';
import type { CanvasModel } from './model';

/** The port a link is drawn from; one the node lacks is created with the link. */
export interface LinkStart {
  node: string;
  iface: string;
  medium: Medium;
}

/**
 * Where a link being drawn can end on a node, or why it cannot. `start` and `end` are the two
 * interfaces as the link leaves them: a new one (`isNewStart`, `isNew` for the end), or a station that
 * takes its access point's network.
 */
export type LinkTarget =
  | { node: string; ok: true; start: NodeInterface; end: NodeInterface; isNew: boolean; isNewStart: boolean }
  | { node: string; ok: false; reason: string };

/** Interface name prefixes per medium, as new interfaces get them ("eth3", "wlan1", "can0"). */
const PREFIX: Record<Medium, string> = { ethernet: 'eth', wifi: 'wlan', can: 'can' };

/** The next interface name of a medium on a node: the lowest free number after the prefix. */
export function nextIfaceName(interfaces: readonly NodeInterface[], medium: Medium): string {
  const names = new Set(interfaces.map((i) => i.name));
  const prefix = PREFIX[medium];
  // Ethernet counts from 1, as eth0 is the management network inside a node.
  for (let n = medium === 'ethernet' ? 1 : 0; ; n++) {
    const name = `${prefix}${String(n)}`;
    if (!names.has(name)) return name;
  }
}

/**
 * Why an interface takes no more links; undefined when it can take one. A wired port has one cable
 * and a station one network, while an access point and a mesh radio serve many.
 */
export function linkRefusal(links: readonly SceneLink[], node: string, i: NodeInterface): string | undefined {
  if (i.role === 'monitor') return `${i.name} only captures`;
  if (i.hostRadio) return `${i.name} is a real radio, reached over the air`;
  const shared = i.medium === 'wifi' && roleOf(i) !== 'station';
  return !shared && linkAt(links, node, i.name) ? `${i.name} is linked already` : undefined;
}

/** The edge of `node` that faces `other`: across the wider of the gaps between the two cards. */
function edgeFacing(node: PlacedNode, other: PlacedNode): Edge {
  const [dx, dy] = [other.x - node.x, other.y - node.y];
  if (Math.abs(dx) - NODE_SIZE.card.width > Math.abs(dy) - NODE_SIZE.card.height)
    return dx > 0 ? 'right' : 'left';
  return dy > 0 ? 'bottom' : 'top';
}

/** Whether two radios can share a link: an access point and a station, or two mesh radios. */
function radiosPair(a: NodeInterface, b: NodeInterface): boolean {
  const roles = [roleOf(a), roleOf(b)].sort().join(' ');
  return roles === 'ap station' || roles === 'mesh mesh';
}

/**
 * Where a link from `from` can end on `to`: its first port of that medium that takes one, else a new
 * one, or the reason it cannot. A port that either end lacks is on the edge that faces the other
 * node. A node cannot link to itself; a vm and a real device get no radio. The backend must take both
 * radios of a Wi-Fi link, so one that still misses something is refused.
 */
export function linkTarget(
  { nodes, links }: Pick<CanvasModel, 'nodes' | 'links'>,
  from: LinkStart,
  to: PlacedNode,
): LinkTarget {
  const name = to.node.name;
  const no = (reason: string): LinkTarget => ({ node: name, ok: false, reason });
  if (name === from.node) return no('the same node');
  const near = nodes.find((n) => n.node.name === from.node);
  if (!near) return no('no such node');
  const own = near.node.interfaces.find((i) => i.name === from.iface);
  const start = own ?? {
    name: from.iface,
    medium: from.medium,
    edge: edgeFacing(near, to),
  };
  const refusal = linkRefusal(links, from.node, start);
  if (refusal) return no(refusal);
  const wifi = from.medium === 'wifi';
  const mesh = wifi && roleOf(start) === 'mesh';
  if (mesh && links.some((l) => joins(l, from, name))) return no('linked already');

  const port = to.node.interfaces.find(
    (i) =>
      i.medium === from.medium &&
      !linkRefusal(links, name, i) &&
      (!wifi || radiosPair(start, i)) &&
      // A mesh radio with peers keeps their network.
      (!mesh || !linkAt(links, name, i.name) || sameNetwork(start, i)),
  );
  if (!port && wifi && isGuest(to.node.wire.runtime)) return no('no Wi-Fi');
  if (!port && wifi && isEnterprise(securityOf(start)))
    return no('a new radio needs its own credentials: add it in the node, then link it');
  const end: NodeInterface = port ?? {
    name: nextIfaceName(to.node.interfaces, from.medium),
    medium: from.medium,
    edge: edgeFacing(to, near),
    ...(wifi &&
      (roleOf(start) === 'station'
        ? { role: 'ap', frequencyMhz: DEFAULT_FREQUENCY_MHZ }
        : { role: mesh ? 'mesh' : 'station' })),
  };
  if (!wifi) return { node: name, ok: true, start, end, isNew: !port, isNewStart: !own };

  // The station takes the access point's network; a new radio, the network it is linked from.
  const follows = port && roleOf(start) === 'station';
  const ends = follows ? { start: joined(start, end), end } : { start, end: joined(end, start) };
  for (const [node, i] of [
    [from.node, ends.start],
    [name, ends.end],
  ] as const)
    if (Object.keys(radioErrors(i)).length > 0) return no(`configure ${node} ${i.name} first`);
  return { node: name, ok: true, ...ends, isNew: !port, isNewStart: !own };
}

/**
 * Where a link from the node `from` can end on `to` when no port is named: from its first port that
 * reaches it, a radio only one already there, else from a new Ethernet port.
 */
export function linkBetween(
  model: Pick<CanvasModel, 'nodes' | 'links'>,
  from: PlacedNode,
  to: PlacedNode,
): LinkTarget {
  const { name: node, interfaces } = from.node;
  const start = (iface: string, medium: Medium) => linkTarget(model, { node, iface, medium }, to);
  return (
    interfaces
      .filter((i) => i.medium !== 'can')
      .map((i) => start(i.name, i.medium))
      .find((t) => t.ok && (t.start.medium === 'ethernet' || !t.isNew)) ??
    start(nextIfaceName(interfaces, 'ethernet'), 'ethernet')
  );
}

/**
 * The nodes the bus `name` can take beside `members`, each with the CAN interface it joins by: its
 * first that no bus has, else a new one. A vm and a real device cannot have one.
 */
export function busCandidates(
  { nodes, buses }: Pick<CanvasModel, 'nodes' | 'buses'>,
  name: string,
  members: readonly End[],
): (End & { isNew: boolean })[] {
  const others = buses.filter((b) => b.name !== name).flatMap((b) => b.members);
  const taken = new Set([...others, ...members].map(endKey));
  return nodes
    .filter(({ node }) => !members.some((m) => m.node === node.name) && !isGuest(node.wire.runtime))
    .map(({ node }) => {
      const free = node.interfaces.find(
        (i) => i.medium === 'can' && !taken.has(endKey({ node: node.name, iface: i.name })),
      );
      return { node: node.name, iface: free?.name ?? nextIfaceName(node.interfaces, 'can'), isNew: !free };
    });
}

/** Whether a node runs outside a container: a vm or a real device, which has only wired interfaces. */
function isGuest(runtime: string): boolean {
  return runtime === 'vm' || runtime === 'hardware';
}

/** Whether a link joins `from`'s port to the node `to`. */
function joins(l: SceneLink, from: LinkStart, to: string): boolean {
  const at = (e: SceneLink['a']) => e.node === from.node && e.iface === from.iface;
  return (at(l.a) && l.b.node === to) || (at(l.b) && l.a.node === to);
}

/**
 * The model with the radios linked to `node`'s on its networks: the stations of an access point, and
 * a mesh as far as it reaches.
 */
export function alignRadios(model: CanvasModel, node: string): CanvasModel {
  const radios = new Map<string, NodeInterface>(
    model.nodes.flatMap((n) =>
      n.node.interfaces
        .filter((i) => i.medium === 'wifi')
        .map((i) => [`${n.node.name} ${i.name}`, i] as const),
    ),
  );
  const queue = [...radios.keys()].filter((k) => k.startsWith(`${node} `));
  const done = new Set(queue);
  for (const key of queue)
    for (const l of model.links) {
      const ends = [`${l.a.node} ${l.a.iface}`, `${l.b.node} ${l.b.iface}`];
      const far = ends[0] === key ? ends[1] : ends[1] === key ? ends[0] : undefined;
      const [here, there] = [radios.get(key), far === undefined ? undefined : radios.get(far)];
      if (far === undefined || !here || !there || done.has(far) || roleOf(there) === 'ap') continue;
      radios.set(far, joined(there, here));
      done.add(far);
      queue.push(far);
    }
  return {
    ...model,
    nodes: model.nodes.map((n) => ({
      ...n,
      node: {
        ...n.node,
        interfaces: n.node.interfaces.map((i) => radios.get(`${n.node.name} ${i.name}`) ?? i),
      },
    })),
  };
}

/** "eth2 to new eth1": the two ports of a link, as the list of nodes says them. */
export function linkEnds({ start, end, isNew, isNewStart }: Extract<LinkTarget, { ok: true }>): string {
  return `${isNewStart ? 'new ' : ''}${start.name} to ${isNew ? 'new ' : ''}${end.name}`;
}
