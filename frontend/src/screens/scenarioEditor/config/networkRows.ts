import type { EntryTableColumn, EntryTableRow } from '../../../components';
import type { NetworkConfig } from './configTypes';
import { numberError, isBlank, rowErrors, type CellRule } from './rowErrors';

/*
 * The Network tab's rules as tables: the columns of each, whose keys are the cells networkConfig.ts
 * reads and writes; and what the rules make of the device.
 */

/** A table column with what it asks of its cells; `iface` makes it a select of the node's interfaces. */
export type RuleColumn = EntryTableColumn & CellRule & { iface?: true };

/** A cell its rule cannot do without. */
const required = 'Enter a value.';

const YES_NO = [
  { value: '', label: 'No' },
  { value: 'passive', label: 'Yes' },
];

/** How a link-state protocol runs on an interface. */
const NETWORK_TYPE = [
  { value: '', label: 'Default' },
  { value: 'broadcast', label: 'Broadcast' },
  { value: 'point-to-point', label: 'Point to point' },
];

/** A switch port and the VLANs it carries. */
export const VLANS: readonly RuleColumn[] = [
  { key: 'iface', label: 'Port', iface: true, required, mono: true },
  {
    key: 'mode',
    label: 'Mode',
    options: [
      { value: 'access', label: 'Access' },
      { value: 'trunk', label: 'Trunk' },
    ],
  },
  { key: 'ids', number: 4094, list: true, required, label: 'VLAN IDs', placeholder: '10,20', mono: true },
];

/** A router's VLANS: a trunk's VLANs can have an address each. */
export const ROUTED_VLANS: readonly RuleColumn[] = [
  ...VLANS,
  {
    key: 'addresses',
    label: 'Addresses by VLAN',
    placeholder: '10:10.0.10.1/24',
    mono: true,
    width: '32%',
  },
];

/** Traffic copied from one port to another. */
export const MIRRORS: readonly RuleColumn[] = [
  { key: 'source', label: 'From', iface: true, required, mono: true },
  { key: 'to', label: 'To', iface: true, required, mono: true },
  {
    key: 'direction',
    label: 'Traffic',
    options: [
      { value: 'both', label: 'Both ways' },
      { value: 'ingress', label: 'In' },
      { value: 'egress', label: 'Out' },
    ],
  },
];

/** An interface's rate limit. */
export const RATE_LIMITS: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, required, mono: true },
  { key: 'rate', required, label: 'Rate', placeholder: '10mbit', mono: true },
];

/** A static route. */
export const ROUTES: readonly RuleColumn[] = [
  { key: 'destination', required, label: 'Destination', placeholder: '10.20.0.0/24', mono: true },
  { key: 'via', required, label: 'Next hop', placeholder: '10.10.0.2', mono: true },
];

/** An interface of OSPF. */
export const OSPF_INTERFACES: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, required, mono: true, width: '22%' },
  { key: 'area', required, label: 'Area', placeholder: '0', mono: true },
  { key: 'cost', number: 65535, label: 'Cost', placeholder: 'auto', mono: true },
  { key: 'network', label: 'Network', options: NETWORK_TYPE, width: '26%' },
  { key: 'passive', label: 'Passive', options: YES_NO },
];

/** An interface of IS-IS. */
export const ISIS_INTERFACES: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, required, mono: true },
  { key: 'metric', number: 16777215, label: 'Metric', placeholder: 'auto', mono: true },
  { key: 'network', label: 'Network', options: NETWORK_TYPE, width: '26%' },
  { key: 'passive', label: 'Passive', options: YES_NO },
];

/** An interface of RIP. */
export const RIP_INTERFACES: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, required, mono: true },
  { key: 'passive', label: 'Passive', options: YES_NO },
];

/** A VRRP instance. */
export const VRRP: readonly RuleColumn[] = [
  { key: 'iface', label: 'Interface', iface: true, required, mono: true, width: '19%' },
  { key: 'vrid', number: 255, required, label: 'ID', placeholder: '10', mono: true, width: '9%' },
  {
    key: 'ips',
    required,
    label: 'Virtual addresses',
    placeholder: '10.10.0.254/24',
    mono: true,
    width: '23%',
  },
  { key: 'priority', number: 254, label: 'Priority', placeholder: '100', mono: true, width: '11%' },
  {
    key: 'preempt',
    label: 'Preempt',
    width: '15%',
    options: [
      { value: '', label: 'Yes' },
      { value: 'no', label: 'No' },
    ],
  },
  {
    key: 'version',
    label: 'Version',
    width: '18%',
    options: [
      { value: '', label: 'Default' },
      { value: '3', label: '3' },
      { value: '2', label: '2' },
    ],
  },
];

/** A forwarded port. */
export const PORT_FORWARDS: readonly RuleColumn[] = [
  { key: 'port', number: 65535, required, label: 'Port', placeholder: '8080', mono: true },
  { key: 'destIp', required, label: 'To address', placeholder: '10.10.0.21', mono: true },
  { key: 'destPort', number: 65535, required, label: 'To port', placeholder: '80', mono: true },
];

/** Forwarded traffic the firewall allows; an empty source, destination or port matches anything. */
export const ALLOW_RULES: readonly RuleColumn[] = [
  { key: 'in', label: 'In', iface: true, required, mono: true },
  { key: 'out', label: 'Out', iface: true, required, mono: true },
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
  { key: 'port', number: 65535, label: 'Port', placeholder: 'any', mono: true },
];

/** A WireGuard peer. */
export const PEERS: readonly RuleColumn[] = [
  { key: 'key', required, label: 'Public key', mono: true },
  { key: 'allowed', required, label: 'Allowed addresses', placeholder: '10.99.0.2/32', mono: true },
  { key: 'endpoint', label: 'Endpoint', placeholder: 'optional', mono: true, width: '30%' },
  { key: 'keepalive', number: 65535, label: 'Keepalive (s)', placeholder: 'off', mono: true, width: '16%' },
];

/** The interfaces a router gets for the VLANs with an address: "eth3.10". */
export function vlanInterfaces(n: NetworkConfig): string[] {
  return n.vlans.flatMap((v) =>
    Array.from((v.addresses ?? '').matchAll(/(\d+):/g), ([, id = '']) => `${v.iface ?? ''}.${id}`),
  );
}

/** A table's columns with the node's interfaces as the options of its interface columns. */
export function withInterfaces(
  columns: readonly RuleColumn[],
  ifaces: readonly string[],
): EntryTableColumn[] {
  return columns.map(({ iface, ...c }) =>
    iface
      ? {
          ...c,
          options: ifaces.map((n) => ({ value: n, label: n })),
        }
      : c,
  );
}

/** The largest AS number, and count of prefixes: 32 bits. */
const UINT32 = 4294967295;

/**
 * What is wrong in the Network tab, by "network.<card>.<field>" or, in a table,
 * "network.<table>.<row>.<column>": the one check behind the marks, Save and the script. What is off is
 * not saved, so not checked.
 */
export function networkErrors(n: NetworkConfig): Record<string, string> {
  const errors: Record<string, string> = {};
  const check = (key: string, text: string, max: number) => {
    const message = numberError(text, max);
    if (message) errors[`network.${key}`] = message;
  };
  const checkText = (key: string, text: string) => {
    if (text === '') errors[`network.${key}`] = required;
  };
  const checkTable = (id: string, columns: readonly RuleColumn[], rows: readonly EntryTableRow[] = []) =>
    Object.assign(errors, rowErrors(`network.${id}`, columns, rows));
  // A protocol that is on runs on something.
  const checkRows = (
    id: string,
    columns: readonly RuleColumn[],
    noun: string,
    rows?: readonly EntryTableRow[],
  ) => {
    checkTable(id, columns, rows);
    if ((rows ?? []).every(isBlank)) errors[`network.${id}.rows`] = `Add at least one ${noun}.`;
  };

  checkTable('vlans', VLANS, n.vlans);
  checkTable('mirrors', MIRRORS, n.mirrors);
  checkTable('rateLimits', RATE_LIMITS, n.rateLimits);
  checkTable('dnat', PORT_FORWARDS, n.dnat);
  checkTable('forwardAllow', ALLOW_RULES, n.forwardAllow);
  if (n.protocols.includes('static')) checkRows('static', ROUTES, 'route', n.routes);
  if (n.protocols.includes('ospf')) {
    checkRows('ospf', OSPF_INTERFACES, 'interface', n.interfaces.ospf);
    if (n.ospfKey) check('ospf.keyId', n.ospfKeyId, 255);
  }
  if (n.protocols.includes('rip')) checkRows('rip', RIP_INTERFACES, 'interface', n.interfaces.rip);
  if (n.protocols.includes('isis')) {
    checkText('isis.net', n.isisNet);
    checkRows('isis', ISIS_INTERFACES, 'interface', n.interfaces.isis);
  }
  if (n.protocols.includes('vrrp')) checkRows('vrrp', VRRP, 'instance', n.vrrp);
  if (n.protocols.includes('bgp')) {
    check('bgp.asn', n.bgpAsn, UINT32);
    if (n.bgpNeighbors.length === 0) errors['network.bgp.neighbors'] = 'Add at least one neighbor.';
    for (const x of n.bgpNeighbors) {
      checkText(`bgp.${x.id}.address`, x.address);
      check(`bgp.${x.id}.asn`, x.asn, UINT32);
      if (x.maxPrefix) check(`bgp.${x.id}.maxPrefix`, x.maxPrefix, UINT32);
    }
  }
  if (n.wireguard) {
    check('wireguard.port', n.wgPort, 65535);
    checkText('wireguard.address', n.wgAddress);
    checkText('wireguard.key', n.wgKey);
    checkTable('wireguard', PEERS, n.wgPeers);
  }
  return errors;
}
