import type { Draft } from '../../../features/nodeTypes/nodeTypeForm';

/** The framework runner a container node runs, which gives it its own tab. */
export type RunnerKind = 'openplc' | 'plant' | 'controller' | 'proxy' | 'dns' | 'network';

/** The routing protocols a network node can switch on. */
export const ROUTING = ['static', 'ospf', 'ospf6', 'bgp', 'rip', 'ripng', 'isis', 'vrrp'] as const;
export type RoutingProtocol = (typeof ROUTING)[number];

export interface NetworkConfig {
  router: boolean;
  /** "eth3 trunk 10,20" per rule. */
  vlans: readonly string[];
  stp: boolean;
  /** "eth1 eth4 both". */
  mirrors: readonly string[];
  routerId: string;
  protocols: readonly RoutingProtocol[];
  /** "10.20.0.0/24 via 10.10.0.2". */
  routes: readonly string[];
  /** Interfaces per protocol that runs on interfaces: "eth1 area 0 cost 10". */
  interfaces: Readonly<Partial<Record<RoutingProtocol, readonly string[]>>>;
  redistribute: readonly string[];
  /** A secret, like every key here: the placeholder of a stored one, a new value, or "" for none. */
  ospfKey: string;
  bgpAsn: number | null;
  /** "10.10.0.2 remote-as 65002". */
  bgpNeighbors: readonly string[];
  isisNet: string;
  /** "eth1 vrid 10 10.10.0.254 priority 100". */
  vrrp: readonly string[];
  customLines: readonly string[];
  firewall: boolean;
  /** "eth1 eth2 tcp 10.10.0.0/24 any 502". */
  forwardAllow: readonly string[];
  /** The interface traffic is masqueraded out of; empty for none. */
  nat: string;
  /** "8080 10.10.0.21 80". */
  dnat: readonly string[];
  /** "eth1 10mbit". */
  rateLimits: readonly string[];
  logDrops: boolean;
  wireguard: boolean;
  wgPort: number | null;
  wgAddress: string;
  wgKey: string;
  /** "<public key> 10.99.0.2/32 203.0.113.5:51820". */
  wgPeers: readonly string[];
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
  /** The library protocol's name: "Modbus TCP". */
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
