/** One end of a link or of a bus: a node's interface. */
export interface End {
  node: string;
  iface: string;
}

/** An interface as the scenario tells it from every other: "plc-1 eth1". */
export const endKey = (e: End): string => `${e.node} ${e.iface}`;

/** What each linked interface ends on: "plc-1 eth1" to "sw-1 eth2" and back, "plc-1 can0" to its bus. */
export function farEnds(
  links: readonly { a: End; b: End }[],
  buses: readonly { name: string; members: readonly End[] }[] = [],
): ReadonlyMap<string, string> {
  return new Map([
    ...links.flatMap(({ a, b }) => [[endKey(a), endKey(b)] as const, [endKey(b), endKey(a)] as const]),
    ...buses.flatMap((b) => b.members.map((m) => [endKey(m), b.name] as const)),
  ]);
}

/** A bitrate as it is shown: "500 kbit/s", "1 Mbit/s". */
export function bitrateText(bitsPerSec: number): string {
  return bitsPerSec >= 1_000_000
    ? `${String(bitsPerSec / 1_000_000)} Mbit/s`
    : `${String(bitsPerSec / 1000)} kbit/s`;
}
