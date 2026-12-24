/** An IPv4 interface address in CIDR form, split into its integer address and prefix length. */
export interface Cidr {
  ip: number;
  prefix: number;
}

/** "10.10.0.11/24" as an integer address and a prefix; undefined when it is not a valid IPv4 CIDR. */
export function parseCidr(text: string): Cidr | undefined {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/.exec(text.trim());
  if (!m) return undefined;
  const parts = m.slice(1, 5).map(Number);
  const prefix = Number(m[5]);
  if (parts.some((p) => p > 255) || prefix > 32) return undefined;
  const [a = 0, b = 0, c = 0, d = 0] = parts;
  return { ip: ((a << 24) >>> 0) + (b << 16) + (c << 8) + d, prefix };
}

/** An integer address as dotted quads. */
export function formatIp(ip: number): string {
  return [ip >>> 24, (ip >>> 16) & 255, (ip >>> 8) & 255, ip & 255].join('.');
}

/** The network mask of a prefix length, as an unsigned integer. */
function mask(prefix: number): number {
  return prefix === 0 ? 0 : (0xffffffff << (32 - prefix)) >>> 0;
}

/**
 * The next address in the same subnet after `cidr`, skipping the network and broadcast addresses and
 * every address in `used`; undefined when the subnet has none left.
 */
export function nextFreeAddress(cidr: string, used: ReadonlySet<string>): string | undefined {
  const c = parseCidr(cidr);
  if (!c) return undefined;
  const m = mask(c.prefix);
  const network = (c.ip & m) >>> 0;
  const broadcast = (network | (~m >>> 0)) >>> 0;
  const size = broadcast - network;
  for (let step = 1; step < size; step++) {
    // Walk forward from the original address and wrap around inside the subnet.
    let candidate = c.ip + step;
    if (candidate >= broadcast) candidate = network + 1 + (candidate - broadcast);
    if (candidate <= network || candidate >= broadcast) continue;
    const ip = formatIp(candidate);
    if (!used.has(ip)) return `${ip}/${String(c.prefix)}`;
  }
  return undefined;
}

/** The bare address of a CIDR ("10.10.0.11"), or undefined. */
export function addressOf(cidr: string | undefined): string | undefined {
  const c = cidr === undefined ? undefined : parseCidr(cidr);
  return c && formatIp(c.ip);
}

/** Whether the subnet of the interface address `cidr` holds the bare address `ip`. */
export function holds(cidr: string, ip: string): boolean {
  const c = parseCidr(cidr);
  const other = parseCidr(`${ip}/32`);
  return !!c && !!other && ((c.ip ^ other.ip) & mask(c.prefix)) === 0;
}
