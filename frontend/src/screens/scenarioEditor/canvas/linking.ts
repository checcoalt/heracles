import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import type { Medium, NodeInterface } from '../topology/types';
import { linkAt } from './links';

/** Where a link being drawn can end on a node: a free port of the medium, a new one, or nowhere and why. */
export type LinkTarget =
  { node: string; ok: true; iface: string; isNew: boolean } | { node: string; ok: false; reason: string };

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
 * Where a link of `medium` from `from` can end on `to`: its first free port of that medium, or a new
 * interface when the node can grow one, else the reason. A node cannot link to itself; hardware
 * nodes take no new interfaces; vm nodes have no radio; monitor radios never link. `links` are those
 * already on the canvas.
 */
export function linkTarget(
  from: string,
  medium: Medium,
  to: PlacedNode & { runtime?: string },
  links: readonly SceneLink[],
): LinkTarget {
  const name = to.node.name;
  if (name === from) return { node: name, ok: false, reason: 'the same node' };
  const port = to.node.interfaces.find(
    (i) => i.medium === medium && i.role !== 'monitor' && !linkAt(links, name, i.name),
  );
  if (port) return { node: name, ok: true, iface: port.name, isNew: false };
  if (to.runtime === 'hardware') return { node: name, ok: false, reason: 'no free port' };
  if (medium === 'wifi' && to.runtime === 'vm') return { node: name, ok: false, reason: `no ${WORD.wifi}` };
  return { node: name, ok: true, iface: nextIfaceName(to.node.interfaces, medium), isNew: true };
}

/** "eth1 free", "new eth5", "no Ethernet": what the keyboard link list says about a target. */
export function targetNote(t: LinkTarget): string {
  if (!t.ok) return t.reason;
  return t.isNew ? `new ${t.iface}` : `${t.iface} free`;
}
