import { Runtime } from '../../../api/generated/heracles/v1/topology_pb';
import { isEnterprise, joined, radioErrors, roleOf, sameNetwork, securityOf } from '../topology/radio';
import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import type { Medium, NodeInterface } from '../topology/types';
import { linkAt } from './links';
import type { CanvasModel } from './model';

/** The port a link is drawn from. */
export interface LinkStart {
  node: string;
  iface: string;
  medium: Medium;
}

/**
 * Where a link being drawn can end on a node, or why it cannot. `start` and `end` are the two
 * interfaces as the link leaves them: a new one, or a station that takes its access point's network.
 */
export type LinkTarget =
  | { node: string; ok: true; start: NodeInterface; end: NodeInterface; isNew: boolean }
  | { node: string; ok: false; reason: string };

/** Interface name prefixes per medium, as new interfaces get them ("eth3", "wlan1", "can0"). */
const PREFIX: Record<Medium, string> = { ethernet: 'eth', wifi: 'wlan', can: 'can' };

/** The medium words for a refusal: "no Ethernet". */
const WORD: Record<Medium, string> = { ethernet: 'Ethernet', wifi: 'Wi-Fi', can: 'CAN' };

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

/** Whether two radios can share a link: an access point and a station, or two mesh radios. */
function radiosPair(a: NodeInterface, b: NodeInterface): boolean {
  const roles = [roleOf(a), roleOf(b)].sort().join(' ');
  return roles === 'ap station' || roles === 'mesh mesh';
}

/**
 * Where a link from `from` can end on `to`: its first port of that medium that takes one, or a new
 * interface when the node can grow one, else the reason. A node cannot link to itself; hardware
 * nodes take no new interfaces; a vm has no radio. The backend must take both radios of a Wi-Fi
 * link, so one that still misses something is refused.
 */
export function linkTarget(
  { nodes, links }: Pick<CanvasModel, 'nodes' | 'links'>,
  from: LinkStart,
  to: PlacedNode,
): LinkTarget {
  const name = to.node.name;
  const no = (reason: string): LinkTarget => ({ node: name, ok: false, reason });
  if (name === from.node) return no('the same node');
  const start = nodes
    .find((n) => n.node.name === from.node)
    ?.node.interfaces.find((i) => i.name === from.iface);
  if (!start) return no('no such port');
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
  const runtime = to.node.wire.runtime;
  if (!port && runtime === Runtime.HARDWARE) return no('no free port');
  if (!port && wifi && runtime === Runtime.VM) return no(`no ${WORD.wifi}`);
  if (!port && wifi && isEnterprise(securityOf(start)))
    return no('a new radio needs its own credentials: add it in the node, then link it');
  const end: NodeInterface = port ?? {
    name: nextIfaceName(to.node.interfaces, from.medium),
    medium: from.medium,
    edge: 'top',
    ...(wifi && { role: mesh ? 'mesh' : roleOf(start) === 'ap' ? 'station' : 'ap' }),
  };
  if (!wifi) return { node: name, ok: true, start, end, isNew: !port };

  // The station takes the access point's network; a new radio, the network it is linked from.
  const follows = port && roleOf(start) === 'station';
  const ends = follows ? { start: joined(start, end), end } : { start, end: joined(end, start) };
  for (const [node, i] of [
    [from.node, ends.start],
    [name, ends.end],
  ] as const)
    if (Object.keys(radioErrors(i)).length > 0) return no(`configure ${node} ${i.name} first`);
  return { node: name, ok: true, ...ends, isNew: !port };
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

/** "eth1 free", "new eth5", "no Ethernet": what the keyboard link list says about a target. */
export function targetNote(t: LinkTarget): string {
  if (!t.ok) return t.reason;
  return t.isNew ? `new ${t.end.name}` : `${t.end.name} free`;
}
