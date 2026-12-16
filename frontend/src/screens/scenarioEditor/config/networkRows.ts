import type { EntryTableColumn, EntryTableRow } from '../../../components';

/*
 * The Network tab's rules are one line of text each in the configuration ("eth3 trunk 10,20"); the
 * tab shows them as table rows with a column per part. Each table here says its columns and how a
 * line and a row turn into each other, in the formats networkConfig.ts reads.
 */

/** A table column; `iface` makes it a select of the node's interfaces, "any" adding an Any option. */
export type LineColumn = EntryTableColumn & { iface?: true | 'any' };

export interface LineTable {
  columns: readonly LineColumn[];
  toRow: (line: string) => EntryTableRow;
  toLine: (row: EntryTableRow) => string;
}

/** The words of a line. */
function words(line: string): string[] {
  return line.trim().split(/\s+/).filter(Boolean);
}

/** The word after `key`, or empty. */
function after(w: readonly string[], key: string): string {
  const i = w.indexOf(key);
  return i >= 0 ? (w[i + 1] ?? '') : '';
}

/** The parts of a row joined into a line, empty parts left out. */
function join(...parts: string[]): string {
  return parts
    .map((p) => p.trim())
    .filter(Boolean)
    .join(' ');
}

/** A cell's value, trimmed. */
function cell(r: EntryTableRow, k: string): string {
  return (r[k] ?? '').trim();
}

const YES_NO = [
  { value: '', label: 'No' },
  { value: 'passive', label: 'Yes' },
];

/** "eth3 trunk 10,20". */
export const VLANS: LineTable = {
  columns: [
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
  ],
  toRow: (l) => {
    const [iface = '', mode = '', ids = ''] = words(l);
    return { iface, mode, ids };
  },
  toLine: (r) => join(cell(r, 'iface'), cell(r, 'mode'), cell(r, 'ids').replace(/\s+/g, '')),
};

/** "eth1 eth4 both". */
export const MIRRORS: LineTable = {
  columns: [
    { key: 'from', label: 'From', iface: true, mono: true },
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
  ],
  toRow: (l) => {
    const [from = '', to = '', direction = 'both'] = words(l);
    return { from, to, direction };
  },
  toLine: (r) => join(cell(r, 'from'), cell(r, 'to'), cell(r, 'direction')),
};

/** "eth1 10mbit". */
export const RATE_LIMITS: LineTable = {
  columns: [
    { key: 'iface', label: 'Interface', iface: true, mono: true },
    { key: 'rate', label: 'Rate', placeholder: '10mbit', mono: true },
  ],
  toRow: (l) => {
    const [iface = '', rate = ''] = words(l);
    return { iface, rate };
  },
  toLine: (r) => join(cell(r, 'iface'), cell(r, 'rate')),
};

/** "10.20.0.0/24 via 10.10.0.2". */
export const ROUTES: LineTable = {
  columns: [
    { key: 'destination', label: 'Destination', placeholder: '10.20.0.0/24', mono: true },
    { key: 'via', label: 'Next hop', placeholder: '10.10.0.2', mono: true },
  ],
  toRow: (l) => {
    const w = words(l);
    return { destination: w[0] ?? '', via: after(w, 'via') };
  },
  toLine: (r) =>
    cell(r, 'via') ? join(cell(r, 'destination'), 'via', cell(r, 'via')) : cell(r, 'destination'),
};

/** "eth1 area 0 cost 10 passive", for OSPF and OSPFv3. */
export const OSPF_INTERFACES: LineTable = {
  columns: [
    { key: 'iface', label: 'Interface', iface: true, mono: true },
    { key: 'area', label: 'Area', placeholder: '0', mono: true },
    { key: 'cost', label: 'Cost', placeholder: 'auto', mono: true },
    { key: 'passive', label: 'Passive', options: YES_NO },
  ],
  toRow: (l) => {
    const w = words(l);
    return {
      iface: w[0] ?? '',
      area: after(w, 'area'),
      cost: after(w, 'cost'),
      passive: w.includes('passive') ? 'passive' : '',
    };
  },
  toLine: (r) =>
    join(
      cell(r, 'iface'),
      cell(r, 'area') && `area ${cell(r, 'area')}`,
      cell(r, 'cost') && `cost ${cell(r, 'cost')}`,
      cell(r, 'passive'),
    ),
};

/** "eth1 passive", for RIP and IS-IS. */
export const PASSIVE_INTERFACES: LineTable = {
  columns: [
    { key: 'iface', label: 'Interface', iface: true, mono: true },
    { key: 'passive', label: 'Passive', options: YES_NO },
  ],
  toRow: (l) => {
    const w = words(l);
    return { iface: w[0] ?? '', passive: w.includes('passive') ? 'passive' : '' };
  },
  toLine: (r) => join(cell(r, 'iface'), cell(r, 'passive')),
};

/** "eth1", for RIPng. */
export const PLAIN_INTERFACES: LineTable = {
  columns: [{ key: 'iface', label: 'Interface', iface: true, mono: true }],
  toRow: (l) => ({ iface: words(l)[0] ?? '' }),
  toLine: (r) => cell(r, 'iface'),
};

/** "10.10.0.2 remote-as 65002". */
export const BGP_NEIGHBORS: LineTable = {
  columns: [
    { key: 'address', label: 'Neighbor', placeholder: '10.10.0.2', mono: true },
    { key: 'asn', label: 'Remote AS', placeholder: '65002', mono: true },
  ],
  toRow: (l) => {
    const w = words(l);
    return { address: w[0] ?? '', asn: after(w, 'remote-as') };
  },
  toLine: (r) => join(cell(r, 'address'), cell(r, 'asn') && `remote-as ${cell(r, 'asn')}`),
};

/** "eth1 vrid 10 10.10.0.254 priority 100". */
export const VRRP: LineTable = {
  columns: [
    { key: 'iface', label: 'Interface', iface: true, mono: true },
    { key: 'vrid', label: 'Router id', placeholder: '10', mono: true },
    { key: 'ips', label: 'Virtual addresses', placeholder: '10.10.0.254', mono: true },
    { key: 'priority', label: 'Priority', placeholder: '100', mono: true },
  ],
  toRow: (l) => {
    const w = words(l);
    const at = w.indexOf('vrid');
    return {
      iface: w[0] ?? '',
      vrid: after(w, 'vrid'),
      ips: at >= 0 ? (w[at + 2] ?? '') : '',
      priority: after(w, 'priority'),
    };
  },
  toLine: (r) =>
    join(
      cell(r, 'iface'),
      cell(r, 'vrid') && `vrid ${cell(r, 'vrid')}`,
      cell(r, 'ips').replace(/\s+/g, ''),
      cell(r, 'priority') && `priority ${cell(r, 'priority')}`,
    ),
};

/** "8080 10.10.0.21 80". */
export const PORT_FORWARDS: LineTable = {
  columns: [
    { key: 'port', label: 'Port', placeholder: '8080', mono: true },
    { key: 'destIp', label: 'To address', placeholder: '10.10.0.21', mono: true },
    { key: 'destPort', label: 'To port', placeholder: '80', mono: true },
  ],
  toRow: (l) => {
    const [port = '', destIp = '', destPort = ''] = words(l);
    return { port, destIp, destPort };
  },
  toLine: (r) => join(cell(r, 'port'), cell(r, 'destIp'), cell(r, 'destPort')),
};

/** The "any" a forwarding rule writes for an unset part. */
const ANY = 'any';

/** "eth1 eth2 tcp 10.10.0.0/24 any 502": every part is written, "any" for none. */
export const ALLOW_RULES: LineTable = {
  columns: [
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
  ],
  toRow: (l) => {
    const keys = ['in', 'out', 'protocol', 'src', 'dst', 'port'] as const;
    const w = words(l);
    return Object.fromEntries(keys.map((k, i) => [k, w[i] === ANY ? '' : (w[i] ?? '')]));
  },
  toLine: (r) => ['in', 'out', 'protocol', 'src', 'dst', 'port'].map((k) => cell(r, k) || ANY).join(' '),
};

/** "<public key> 10.99.0.2/32 203.0.113.5:51820". */
export const PEERS: LineTable = {
  columns: [
    { key: 'key', label: 'Public key', mono: true, width: '40%' },
    { key: 'allowed', label: 'Allowed addresses', placeholder: '10.99.0.2/32', mono: true },
    { key: 'endpoint', label: 'Endpoint', placeholder: 'optional', mono: true },
  ],
  toRow: (l) => {
    const [key = '', allowed = '', endpoint = ''] = words(l);
    return { key, allowed, endpoint };
  },
  toLine: (r) => join(cell(r, 'key'), cell(r, 'allowed'), cell(r, 'endpoint')),
};

/** A table's columns with the node's interfaces as the options of its interface columns. */
export function withInterfaces(t: LineTable, ifaces: readonly string[]): EntryTableColumn[] {
  return t.columns.map(({ iface, ...c }) =>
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
