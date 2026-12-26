import type { EntryTableRow } from '../../../components';
import type { Draft } from '../../../features/nodeTypes/nodeTypeForm';

/** The framework runner a container node runs, which gives it its own tab. */
export type RunnerKind = 'openplc' | 'plant' | 'controller' | 'proxy' | 'dns' | 'network';

/** The routing protocols a network node can switch on. */
export const ROUTING = ['static', 'ospf', 'bgp', 'rip', 'isis', 'vrrp'] as const;
export type RoutingProtocol = (typeof ROUTING)[number];

/** The password a protocol shares on its interfaces; an empty key is no authentication. */
export interface RoutingPassword {
  /** "md5" or "text". */
  mode: string;
  key: string;
}

export interface BgpNeighborConfig {
  /** Tells it from the others while it is edited; not saved. */
  id: string;
  address: string;
  /** The numbers of the tab are text, as typed: `networkErrors` checks them. */
  asn: string;
  password: string;
  /** The only prefixes accepted from it, and announced to it; empty for any. */
  prefixesIn: readonly string[];
  prefixesOut: readonly string[];
  /** The accepted prefixes past which the session ends; empty for no limit. */
  maxPrefix: string;
}

export interface NetworkConfig {
  /** "switch", "router" or "firewall", as the node's type fixes it; empty for a node with no network device. */
  mode: string;
  /** The rules are table rows, a cell per column of networkRows.ts. */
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
  /** A secret, like every key and password here: never shown; empty for none. */
  ospfKey: string;
  ospfKeyId: string;
  ripAuth: RoutingPassword;
  bgpAsn: string;
  bgpNetworks: readonly string[];
  bgpNeighbors: readonly BgpNeighborConfig[];
  isisNet: string;
  /** "level-1", "level-2" or "level-1-2"; empty for the default, both. */
  isisLevel: string;
  isisAuth: RoutingPassword;
  vrrp: readonly EntryTableRow[];
  /** Shell commands of the user's own, run at the end of the node's script. */
  customLines: readonly string[];
  forwardAllow: readonly EntryTableRow[];
  /** The interface traffic is masqueraded out of; empty for none. */
  nat: string;
  dnat: readonly EntryTableRow[];
  rateLimits: readonly EntryTableRow[];
  logDrops: boolean;
  wireguard: boolean;
  wgPort: string;
  wgAddress: string;
  wgKey: string;
  wgPeers: readonly EntryTableRow[];
}

/** What a node with no network device reads as. */
export const EMPTY_NETWORK: NetworkConfig = {
  mode: '',
  vlans: [],
  stp: false,
  mirrors: [],
  routerId: '',
  protocols: [],
  routes: [],
  interfaces: {},
  redistribute: {},
  ospfKey: '',
  ospfKeyId: '1',
  ripAuth: { mode: 'md5', key: '' },
  bgpAsn: '',
  bgpNetworks: [],
  bgpNeighbors: [],
  isisNet: '',
  isisLevel: '',
  isisAuth: { mode: 'md5', key: '' },
  vrrp: [],
  customLines: [],
  forwardAllow: [],
  nat: '',
  dnat: [],
  rateLimits: [],
  logDrops: false,
  wireguard: false,
  wgPort: '',
  wgAddress: '',
  wgKey: '',
  wgPeers: [],
};

/** A signal a node's code declares, and which way it goes. */
export interface DeclaredSignal {
  name: string;
  output: boolean;
  /** The located address of a PLC's variable: "%ID0". */
  address?: string;
}

/** What a node's code says of its field-bus signals: them, or why it does not say. */
export interface DeclaredSignals {
  list: readonly DeclaredSignal[];
  /** The memory variables of a PLC, which its protocols reach and the field bus does not. */
  memory?: readonly Pick<DeclaredSignal, 'name' | 'address'>[];
  error?: string;
}

/** A signal a protocol carries, at its address in the protocol's own format. */
export interface ProtocolSignal {
  signal: string;
  address: string;
}

export interface ProtocolConfig {
  id: string;
  /** The library protocol's id: "modbus_tcp". */
  protocol: string;
  /** One of the roles the protocol's descriptor offers: "server", "publisher". */
  role: string;
  /** The settings by the descriptor's keys, as text: { port: "502" }. An unset one is absent. */
  settings: Readonly<Record<string, string>>;
  /** Each mapped signal and its address, in the protocol's format: "hr:0:input:auto:1". */
  signals: readonly ProtocolSignal[];
}

export interface ModelProviderConfig {
  /** Tells it from the others while they are edited and moved; not saved. */
  id: string;
  name: string;
  model: string;
  baseUrl: string;
  key: string;
  exportKey: boolean;
  allowHttp: boolean;
}

/** A DNS record: "historian.plant.lan" to "historian.eth1" or "10.10.0.21". */
export interface DnsRecord {
  name: string;
  target: string;
}

/** What drives a plant: a Python script, an FMU or a real device. */
export type PlantModel = 'script' | 'fmu' | 'device';

/** Everything the configuration dialog edits besides the name and the interfaces. */
export interface NodeConfig {
  runtime: 'container' | 'vm' | 'hardware';
  runner?: RunnerKind;
  url: string;
  gateway: string;
  resolver: string;
  /** The container and VM parts, edited by the My nodes panels. */
  draft: Draft;
  usernsMode: string;
  allowNewPrivileges: boolean;
  securityOpt: readonly string[];
  openplc: { program: string; stepMs: number | null };
  /**
   * The chosen model, and the file of each, a real device by its name in the settings: only the chosen one is
   * saved, and only a real device lists its signals.
   */
  plant: {
    model: PlantModel;
    files: Readonly<Record<PlantModel, string>>;
    stepMs: number | null;
    sensors: readonly string[];
    actuators: readonly string[];
  };
  controller: { script: string; stepMs: number | null };
  proxy: { upstream: string; ports: readonly string[] };
  /** The DNS server's records: a name and its target, a node interface or an IPv4. */
  dns: readonly DnsRecord[];
  network: NetworkConfig;
  hardware: { port: string; mode: 'macvlan' | 'passthrough' };
  protocols: readonly ProtocolConfig[];
  /** The model providers of an actor, in the order they are tried. */
  providers: readonly ModelProviderConfig[];
}
