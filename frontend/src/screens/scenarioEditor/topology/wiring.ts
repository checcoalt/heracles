import type { TopologyNodeData } from './types';

/** One end of a link: a node's interface. */
interface End {
  node: string;
  iface: string;
}

/** The far end of every linked interface, "plc-1 eth1" to "sw-1 eth2" and back. */
export function farEnds(links: readonly { a: End; b: End }[]): ReadonlyMap<string, string> {
  return new Map(
    links.flatMap((l) => {
      const a = `${l.a.node} ${l.a.iface}`;
      const b = `${l.b.node} ${l.b.iface}`;
      return [[a, b] as const, [b, a] as const];
    }),
  );
}

/** The CAN interfaces that tap a bus, by node and interface name. */
export function busTaps(nodes: readonly { node: TopologyNodeData }[], bus: string): End[] {
  return nodes.flatMap((n) =>
    n.node.interfaces
      .filter((i) => i.medium === 'can' && i.bus === bus)
      .map((i) => ({ node: n.node.name, iface: i.name })),
  );
}

/** A bitrate as it is shown: "500 kbit/s", "1 Mbit/s". */
export function bitrateText(bitsPerSec: number): string {
  return bitsPerSec >= 1_000_000
    ? `${String(bitsPerSec / 1_000_000)} Mbit/s`
    : `${String(bitsPerSec / 1000)} kbit/s`;
}
