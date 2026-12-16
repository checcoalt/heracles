import { newDraft } from '../../../features/nodeTypes/nodeTypeForm';
import type { NetworkConfig, NodeConfig, RunnerKind } from './configTypes';

export { ROUTING } from './configTypes';
export type {
  ModelProviderConfig,
  NetworkConfig,
  NodeConfig,
  NodeSignal,
  ProtocolConfig,
  ProtocolSignal,
  RoutingProtocol,
  RunnerKind,
} from './configTypes';
import { parseCidr } from '../canvas/ipv4';
import type { NodeInterface, TopologyNodeData } from '../topology/types';

export const EMPTY_NETWORK: NetworkConfig = {
  router: false,
  vlans: [],
  stp: false,
  mirrors: [],
  routerId: '',
  protocols: [],
  routes: [],
  interfaces: {},
  redistribute: [],
  ospfKeySet: false,
  bgpAsn: null,
  bgpNeighbors: [],
  isisNet: '',
  vrrp: [],
  customLines: [],
  firewall: false,
  forwardAllow: [],
  nat: '',
  dnat: [],
  rateLimits: [],
  logDrops: false,
  wireguard: false,
  wgPort: null,
  wgAddress: '',
  wgKeySet: false,
  wgPeers: [],
};

/** The runner of a library type, read from its name. */
export function runnerOf(type: string): RunnerKind | undefined {
  const t = type.toLowerCase();
  if (t.includes('openplc')) return 'openplc';
  if (t.includes('plant')) return 'plant';
  if (t.includes('controller')) return 'controller';
  if (t.includes('proxy')) return 'proxy';
  if (t === 'dns' || t.includes('dns server')) return 'dns';
  if (t.includes('router') || t.includes('switch') || t.includes('firewall') || t.includes('gateway'))
    return 'network';
  return undefined;
}

/** The configuration a node starts with when it has none yet. */
export function defaultConfig(node: TopologyNodeData): NodeConfig {
  const runtime = node.runtime ?? 'container';
  const runner = runtime === 'container' ? runnerOf(node.type) : undefined;
  return {
    runtime,
    ...(runner ? { runner } : {}),
    url: '',
    gateway: '',
    resolver: '',
    draft: newDraft(runtime === 'vm' ? 'vm' : 'image'),
    seedFiles: [],
    usernsMode: '',
    allowNewPrivileges: false,
    securityOpt: [],
    openplc: { program: '', stepMs: null },
    plant: { model: 'script', file: '', stepMs: null },
    controller: { script: '', stepMs: null },
    proxy: { upstream: '', ports: [] },
    dns: [],
    network: {
      ...EMPTY_NETWORK,
      // The library type fixes what the device is: a switch bridges, a router routes, a firewall
      // also filters what it forwards.
      router: !node.type.toLowerCase().includes('switch'),
      firewall: node.type.toLowerCase().includes('firewall'),
    },
    hardware: { port: '', mode: 'macvlan' },
    inputs: [],
    outputs: [],
    protocols: [],
    providers: [],
  };
}

/** The tabs of the dialog, by id. */
export type TabId =
  | 'overview'
  | 'interfaces'
  | RunnerKind
  | 'vm'
  | 'hardware'
  | 'signals'
  | 'protocols'
  | 'container'
  | 'security'
  | 'actor';

const RUNNER_LABEL: Record<RunnerKind, string> = {
  openplc: 'OpenPLC',
  plant: 'Plant',
  controller: 'Controller',
  proxy: 'Proxy',
  dns: 'DNS',
  network: 'Network',
};

/** The tab's label, which is also the section name the backend's problems use. */
export function tabLabel(id: TabId): string {
  const fixed: Record<string, string> = {
    overview: 'Overview',
    interfaces: 'Interfaces',
    vm: 'VM',
    hardware: 'Hardware',
    signals: 'Signals',
    protocols: 'Protocols',
    container: 'Container',
    security: 'Security',
    actor: 'AI actor',
  };
  return fixed[id] ?? RUNNER_LABEL[id as RunnerKind];
}

/**
 * The tabs a node shows, in order: the common ones first (Overview, Interfaces, then how it runs),
 * then the node's own (its job, Signals, Protocols), AI actor last.
 */
export function tabsFor(cfg: NodeConfig): TabId[] {
  const tabs: TabId[] = ['overview', 'interfaces'];
  if (cfg.runtime === 'vm') return [...tabs, 'vm'];
  if (cfg.runtime === 'hardware') return [...tabs, 'hardware'];
  tabs.push('container', 'security');
  if (cfg.runner) tabs.push(cfg.runner);
  if (cfg.runner === 'openplc' || cfg.runner === 'plant' || cfg.runner === 'controller') tabs.push('signals');
  if (cfg.runner !== 'network' && cfg.runner !== 'dns' && cfg.runner !== 'proxy') tabs.push('protocols');
  if (cfg.draft.image.actor) tabs.push('actor');
  return tabs;
}

/** The tab that holds a field key, for error marks: "image.cpu" is in Container. */
export function tabOfKey(key: string): TabId {
  if (key.startsWith('vm.')) return 'vm';
  if (/^image\.(readonlyRootfs|capAdd|user|pidsLimit|egress|allow|actor)/.test(key)) return 'security';
  if (key.startsWith('image.') || key.startsWith('seed')) return 'container';
  if (key.startsWith('iface.') || key === 'gateway' || key === 'resolver') return 'interfaces';
  if (key.startsWith('provider')) return 'actor';
  if (key.startsWith('protocol')) return 'protocols';
  if (key.startsWith('signal')) return 'signals';
  return 'overview';
}

const NAME = /^[a-z0-9][a-z0-9-]*$/;

/** The problems of a draft, keyed by field; `taken` holds the other nodes' names. */
export function checkNode(
  name: string,
  interfaces: readonly NodeInterface[],
  cfg: NodeConfig,
  taken: ReadonlySet<string>,
): Record<string, string> {
  const e: Record<string, string> = {};
  if (name === '') e.name = 'Enter a name.';
  else if (!NAME.test(name)) e.name = 'Use lowercase letters, digits and dashes, as in plc-1.';
  else if (taken.has(name)) e.name = `A node is already named ${name}.`;
  if (cfg.url && !/^https?:\/\/\S+$/.test(cfg.url)) e.url = 'Use an http or https address.';
  const names = new Set<string>();
  interfaces.forEach((i, n) => {
    if (!/^[a-z][a-z0-9]*$/.test(i.name))
      e[`iface.${String(n)}.name`] = 'Use letters and digits, as in eth1.';
    else if (names.has(i.name)) e[`iface.${String(n)}.name`] = `Another interface is named ${i.name}.`;
    names.add(i.name);
    if (i.address && !parseCidr(i.address))
      e[`iface.${String(n)}.address`] = 'Use an IPv4 address with its prefix, as in 10.10.0.11/24.';
  });
  if (cfg.gateway && !/^(\d{1,3}\.){3}\d{1,3}$/.test(cfg.gateway))
    e.gateway = 'Use an IPv4 address, as in 10.10.0.1.';
  cfg.providers.forEach((p, n) => {
    if (p.baseUrl && !p.baseUrl.startsWith('https://') && !(p.allowHttp && p.baseUrl.startsWith('http://')))
      e[`provider.${String(n)}.baseUrl`] = 'Use https, or allow plain http for this provider.';
  });
  return e;
}

/** One line of "What is set": the tab it opens and what differs from the defaults. */
export interface SummaryRow {
  tab: TabId;
  text: string;
}

/** "eth1 10.10.0.11/24 to sw-1 eth2; eth2 free". */
function ifaceText(i: NodeInterface): string {
  const where = i.linkedTo ? `to ${i.linkedTo}` : i.bus ? `on ${i.bus}` : 'free';
  return [i.name, i.address, where].filter(Boolean).join(' ');
}

/** Only what differs from the defaults, one row per tab; a row opens its tab. */
export function summaryRows(interfaces: readonly NodeInterface[], cfg: NodeConfig): SummaryRow[] {
  const rows: SummaryRow[] = [];
  const parts = interfaces.map(ifaceText);
  if (cfg.gateway) parts.push(`gateway ${cfg.gateway}`);
  if (parts.length > 0) rows.push({ tab: 'interfaces', text: parts.join('; ') });
  if (cfg.runner === 'openplc' && cfg.openplc.program)
    rows.push({
      tab: 'openplc',
      text: [cfg.openplc.program, cfg.openplc.stepMs ? `step ${String(cfg.openplc.stepMs)} ms` : '']
        .filter(Boolean)
        .join(', '),
    });
  if (cfg.runner === 'plant' && cfg.plant.file) rows.push({ tab: 'plant', text: cfg.plant.file });
  if (cfg.runner === 'controller' && cfg.controller.script)
    rows.push({ tab: 'controller', text: cfg.controller.script });
  if (cfg.runner === 'proxy' && cfg.proxy.upstream)
    rows.push({ tab: 'proxy', text: `${cfg.proxy.upstream} on ${cfg.proxy.ports.join(', ') || 'no port'}` });
  if (cfg.runner === 'dns' && cfg.dns.length > 0)
    rows.push({ tab: 'dns', text: `${String(cfg.dns.length)} records` });
  if (cfg.runner === 'network') {
    const n = cfg.network;
    const on = [
      n.router ? 'router' : 'switch',
      ...n.protocols,
      n.firewall ? 'firewall' : '',
      n.nat ? `NAT out of ${n.nat}` : '',
      n.wireguard ? 'WireGuard' : '',
    ];
    rows.push({ tab: 'network', text: on.filter(Boolean).join(', ') });
  }
  if (cfg.inputs.length + cfg.outputs.length > 0)
    rows.push({
      tab: 'signals',
      text: `${String(cfg.inputs.length)} inputs, ${String(cfg.outputs.length)} outputs`,
    });
  if (cfg.protocols.length > 0)
    rows.push({
      tab: 'protocols',
      text: cfg.protocols
        .map((p) => `${p.protocol} ${p.role}${p.port ? ` on ${String(p.port)}` : ''}`)
        .join('; '),
    });
  const img = cfg.draft.image;
  if (cfg.runtime === 'container') {
    const c = [
      img.ref,
      img.memoryMib ? `memory ${String(img.memoryMib)} MiB` : '',
      img.cpu ? `${img.cpu} cores` : '',
      img.env.length
        ? `${String(img.env.length)} environment variable${img.env.length === 1 ? '' : 's'}`
        : '',
    ];
    if (c.some(Boolean)) rows.push({ tab: 'container', text: c.filter(Boolean).join('; ') });
    const s = [
      img.readonlyRootfs ? 'read-only root' : '',
      img.capAdd.length ? img.capAdd.join(', ') : '',
      img.egress !== 'none' ? `egress ${img.egress}` : '',
    ];
    if (s.some(Boolean)) rows.push({ tab: 'security', text: s.filter(Boolean).join('; ') });
  }
  if (cfg.runtime === 'vm' && cfg.draft.vm.disk)
    rows.push({
      tab: 'vm',
      text: `${cfg.draft.vm.disk}, ${String(cfg.draft.vm.cpu)} cores, ${String(cfg.draft.vm.memoryMib)} MiB`,
    });
  if (cfg.runtime === 'hardware' && cfg.hardware.port)
    rows.push({ tab: 'hardware', text: `${cfg.hardware.port}, ${cfg.hardware.mode}` });
  if (img.actor && cfg.providers.length > 0)
    rows.push({ tab: 'actor', text: cfg.providers.map((p) => `${p.name} ${p.model}`).join(', ') });
  return rows;
}
