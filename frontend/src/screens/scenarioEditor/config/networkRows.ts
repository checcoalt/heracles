import type { EntryTableColumn } from '../../../components';

/*
 * The Network tab's rules as tables: the columns of each, whose keys are the cells networkConfig.ts
 * reads and writes.
 */

/** A table column; `iface` makes it a select of the node's interfaces, "any" adding an Any option. */
export type RuleColumn = EntryTableColumn & { iface?: true | 'any' };

const YES_NO = [
  { value: '', label: 'No' },
  { value: 'passive', label: 'Yes' },
];

/** A switch port and the VLANs it carries. */
export const VLANS: readonly RuleColumn[] = [
  { key: 'iface', label: 'Port', iface: true, mono: true },
  {
    key: 'mode',
    label: 'Mode',
    options: [
      { value: 'access', label: 'Access' },
      { value: 'trunk', label: 'Trunk' },
    ],
  },
  { key: 'ids', label: 'VLAN IDs', placeholder: '10,20', mono: true },
];

/** Traffic copied from one port to another. */
export const MIRRORS: readonly RuleColumn[] = [
  { key: 'source', label: 'From', iface: true, mono: true },
  { key: 'to', label: 'To', iface: true, mono: true },
  {
    key: 'direction',
    label: 'Traffic',
    options: [
      { value: 'both', label: 'Both ways' },
      { value: 'in', label: 'In' },
      { value: 'out', label: 'Out' },
    ],
  },
];

/** An interface's rate limit. */
export const RATE_LIMITS: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, mono: true },
  { key: 'rate', label: 'Rate', placeholder: '10mbit', mono: true },
];

/** A static route. */
export const ROUTES: readonly RuleColumn[] = [
  { key: 'destination', label: 'Destination', placeholder: '10.20.0.0/24', mono: true },
  { key: 'via', label: 'Next hop', placeholder: '10.10.0.2', mono: true },
];

/** An interface of OSPF and OSPFv3. */
export const OSPF_INTERFACES: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, mono: true },
  { key: 'area', label: 'Area', placeholder: '0', mono: true },
  { key: 'cost', label: 'Cost', placeholder: 'auto', mono: true },
  { key: 'passive', label: 'Passive', options: YES_NO },
];

/** An interface of RIP and IS-IS. */
export const PASSIVE_INTERFACES: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, mono: true },
  { key: 'passive', label: 'Passive', options: YES_NO },
];

/** An interface of RIPng. */
export const PLAIN_INTERFACES: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, mono: true },
];

/** A BGP neighbor. */
export const BGP_NEIGHBORS: readonly RuleColumn[] = [
  { key: 'address', label: 'Neighbor', placeholder: '10.10.0.2', mono: true },
  { key: 'asn', label: 'Remote AS', placeholder: '65002', mono: true },
];

/** A VRRP instance. */
export const VRRP: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, mono: true },
  { key: 'vrid', label: 'Router id', placeholder: '10', mono: true },
  { key: 'ips', label: 'Virtual addresses', placeholder: '10.10.0.254', mono: true },
  { key: 'priority', label: 'Priority', placeholder: '100', mono: true },
];

/** A forwarded port. */
export const PORT_FORWARDS: readonly RuleColumn[] = [
  { key: 'port', label: 'Port', placeholder: '8080', mono: true },
  { key: 'destIp', label: 'To address', placeholder: '10.10.0.21', mono: true },
  { key: 'destPort', label: 'To port', placeholder: '80', mono: true },
];

/** Forwarded traffic the firewall allows; an empty cell matches anything. */
export const ALLOW_RULES: readonly RuleColumn[] = [
  { key: 'in', label: 'In', iface: 'any', mono: true },
  { key: 'out', label: 'Out', iface: 'any', mono: true },
  {
    key: 'protocol',
    label: 'Protocol',
    options: [
      { value: '', label: 'Any' },
      { value: 'tcp', label: 'TCP' },
      { value: 'udp', label: 'UDP' },
      { value: 'icmp', label: 'ICMP' },
    ],
  },
  { key: 'src', label: 'Source', placeholder: 'any', mono: true },
  { key: 'dst', label: 'Destination', placeholder: 'any', mono: true },
  { key: 'port', label: 'Port', placeholder: 'any', mono: true },
];

/** A WireGuard peer. */
export const PEERS: readonly RuleColumn[] = [
  { key: 'key', label: 'Public key', mono: true, width: '40%' },
  { key: 'allowed', label: 'Allowed addresses', placeholder: '10.99.0.2/32', mono: true },
  { key: 'endpoint', label: 'Endpoint', placeholder: 'optional', mono: true },
];

/** A table's columns with the node's interfaces as the options of its interface columns. */
export function withInterfaces(
  columns: readonly RuleColumn[],
  ifaces: readonly string[],
): EntryTableColumn[] {
  return columns.map(({ iface, ...c }) =>
    iface
      ? {
          ...c,
          options: [
            ...(iface === 'any' ? [{ value: '', label: 'Any' }] : []),
            ...ifaces.map((n) => ({ value: n, label: n })),
          ],
        }
      : c,
  );
}
