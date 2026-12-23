import type { EntryTableRow } from '../../../components';
import type { Draft } from '../../../features/nodeTypes/nodeTypeForm';

/** The framework runner a container node runs, which gives it its own tab. */
export type RunnerKind = 'openplc' | 'plant' | 'controller' | 'proxy' | 'dns' | 'network';

/** The routing protocols a network node can switch on. */
export const ROUTING = ['static', 'ospf', 'ospf6', 'bgp', 'rip', 'ripng', 'isis', 'vrrp'] as const;
export type RoutingProtocol = (typeof ROUTING)[number];

export interface NetworkConfig {
  router: boolean;
  /** The rules are table rows: a cell per column of networkRows.ts, and the index of the rule each was read from. */
  vlans: readonly EntryTableRow[];
  stp: boolean;
  mirrors: readonly EntryTableRow[];
  routerId: string;
  protocols: readonly RoutingProtocol[];
  routes: readonly EntryTableRow[];
  /** Per protocol that runs on interfaces. */
  interfaces: Readonly<Partial<Record<RoutingProtocol, readonly EntryTableRow[]>>>;
  /** The routes each protocol takes from elsewhere: "connected", "static", another protocol. */
  redistribute: Readonly<Partial<Record<RoutingProtocol, readonly string[]>>>;
  /** A secret, like every key here: never shown; empty for none. */
  ospfKey: string;
  bgpAsn: number | null;
  bgpNeighbors: readonly EntryTableRow[];
  isisNet: string;
  vrrp: readonly EntryTableRow[];
  customLines: readonly string[];
  firewall: boolean;
  forwardAllow: readonly EntryTableRow[];
  /** The interface traffic is masqueraded out of; empty for none. */
  nat: string;
  dnat: readonly EntryTableRow[];
  rateLimits: readonly EntryTableRow[];
  logDrops: boolean;
  wireguard: boolean;
  wgPort: number | null;
  wgAddress: string;
  wgKey: string;
  wgPeers: readonly EntryTableRow[];
}

/** A signal a protocol carries, at its address in the protocol's own format. */
export interface ProtocolSignal {
  signal: string;
  address: string;
}

/** A signal of the node; OpenPLC also places it at a located variable such as %IW0. */
export interface NodeSignal {
  signal: string;
  at: string;
}

export interface ProtocolConfig {
  id: string;
  /** The library protocol's id: "modbus_tcp". */
  protocol: string;
  role: 'server' | 'client';
  port: number | null;
  intervalMs: number | null;
  /** Each mapped signal and its address, in the protocol's format: "hr:0:input:auto:1". */
  signals: readonly ProtocolSignal[];
}

export interface ModelProviderConfig {
  name: string;
  model: string;
  baseUrl: string;
  key: string;
  exportKey: boolean;
  allowHttp: boolean;
}

/** Everything the configuration dialog edits besides the name and the interfaces. */
/** A DNS record: "historian.plant.lan" to "historian.eth1" or "10.10.0.21". */
export interface DnsRecord {
  name: string;
  target: string;
}

export interface NodeConfig {
  runtime: 'container' | 'vm' | 'hardware';
  runner?: RunnerKind;
  url: string;
  gateway: string;
  resolver: string;
  /** The container and VM parts, edited by the My nodes panels. */
  draft: Draft;
  /** "historian/config.yaml /etc/historian.yaml": files copied in before start. */
  seedFiles: readonly string[];
  usernsMode: string;
  allowNewPrivileges: boolean;
  securityOpt: readonly string[];
  openplc: { program: string; stepMs: number | null };
  plant: { model: 'script' | 'fmu' | 'device'; file: string; stepMs: number | null };
  controller: { script: string; stepMs: number | null };
  proxy: { upstream: string; ports: readonly string[] };
  /** The DNS server's records: a name and its target, a node interface or an IPv4. */
  dns: readonly DnsRecord[];
  network: NetworkConfig;
  hardware: { port: string; mode: 'macvlan' | 'passthrough' };
  inputs: readonly NodeSignal[];
  outputs: readonly NodeSignal[];
  protocols: readonly ProtocolConfig[];
  providers: readonly ModelProviderConfig[];
}

/** A protocol of the library: its label and the format of a signal's address. */
export interface ProtocolInfo {
  /** The protocol's id in the library, as a node's binding names it: "modbus_tcp". */
  id: string;
  label: string;
  /** "{space}:{offset}:{direction}:{dtype}:{scale}". */
  address: string;
}
