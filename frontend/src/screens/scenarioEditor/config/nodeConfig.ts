import { count } from '../../../format/plural';
import type { ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import { radioErrors, roleOf } from '../topology/radio';
import { networkErrors } from './networkRows';
import { rowErrors } from './rowErrors';
import { protocolErrors, protocolLabel } from './protocolSettings';
import type { NodeConfig, RunnerKind } from './configTypes';

export { ROUTING } from './configTypes';
export type {
  ModelProviderConfig,
  NetworkConfig,
  NodeConfig,
  ProtocolConfig,
  ProtocolSignal,
  RoutingProtocol,
  RunnerKind,
} from './configTypes';
import { isCidr, isIpv4 } from '../../../format/ip';
import { isPort, resolverError } from '../../../features/nodeTypes/nodeTypeForm';
import { holds } from '../canvas/ipv4';
import { NAME, NAME_ERROR } from '../canvas/names';
import type { NodeInterface } from '../topology/types';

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
  if (cfg.runner === 'openplc' || cfg.runner === 'plant' || cfg.runner === 'controller')
    tabs.push('signals', 'protocols');
  if (cfg.draft.image.actor) tabs.push('actor');
  return tabs;
}

/** The tab that holds a field key, for error marks: "image.cpu" is in Container. */
export function tabOfKey(key: string): TabId {
  if (key.startsWith('vm.')) return 'vm';
  if (/^image\.(readonlyRootfs|capAdd|user|pidsLimit|egress|allow|actor)/.test(key)) return 'security';
  if (key.startsWith('image.')) return 'container';
  if (key.startsWith('iface.') || key === 'gateway' || key === 'resolver') return 'interfaces';
  if (key.startsWith('network.')) return 'network';
  if (key.startsWith('plant.')) return 'plant';
  if (key.startsWith('controller.')) return 'controller';
  if (key.startsWith('hardware.')) return 'hardware';
  if (key.startsWith('proxy.')) return 'proxy';
  if (key.startsWith('dns.')) return 'dns';
  if (key.startsWith('provider')) return 'actor';
  if (key.startsWith('protocol')) return 'protocols';
  if (key.startsWith('signal')) return 'signals';
  return 'overview';
}

/** An interface name the kernel takes. */
const IFACE = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$/;
/** The names Heracles gives the interfaces it adds to a node. */
const RESERVED = /^(htx-|vrrp4-|(vmbr|vmtap)\d+$)/;
/** A unicast MAC: the first byte is even. */
const MAC = /^[0-9a-f][02468ace](:[0-9a-f]{2}){5}$/i;

/** What the model of a plant lacks when none is chosen. */
const NO_MODEL = {
  script: 'Choose the script.',
  fmu: 'Choose the FMU.',
  device: 'Enter the name of the device.',
};

/** What is wrong in a plant: its model, and the signals a real device lists. */
function plantErrors(plant: NodeConfig['plant']): Record<string, string> {
  const e: Record<string, string> = {};
  const file = plant.files[plant.model];
  if (!file) e['plant.file'] = NO_MODEL[plant.model];
  if (plant.model !== 'device') return e;
  if (file.startsWith('/')) e['plant.file'] = 'Enter its name in Settings, not its path.';
  for (const side of ['sensors', 'actuators'] as const)
    plant[side].forEach((name, n) => {
      if (!name) e[`signals.${side}.${String(n)}`] = 'Fill this in, or remove it.';
      else if (plant[side].indexOf(name) < n)
        e[`signals.${side}.${String(n)}`] = `Another ${side.slice(0, -1)} has this name.`;
    });
  return e;
}

/** The problems of a draft, keyed by field; `taken` holds the other nodes' names, `library` the protocols. */
export function checkNode(
  name: string,
  interfaces: readonly NodeInterface[],
  cfg: NodeConfig,
  taken: ReadonlySet<string>,
  library: readonly ProtocolType[],
): Record<string, string> {
  const e = protocolErrors(cfg.protocols, library);
  if (name === '') e.name = 'Enter a name.';
  else if (!NAME.test(name)) e.name = NAME_ERROR;
  else if (taken.has(name)) e.name = `A node is already named ${name}.`;
  if (cfg.url && !/^https?:\/\/\S+$/.test(cfg.url)) e.url = 'Use an http or https address.';
  const names = new Set<string>();
  interfaces.forEach((i, n) => {
    if (!IFACE.test(i.name))
      e[`iface.${String(n)}.name`] = 'Use at most 15 letters, digits, -, _ and dots, as in eth1.';
    else if (RESERVED.test(i.name)) e[`iface.${String(n)}.name`] = 'Heracles uses this name; choose another.';
    else if (names.has(i.name)) e[`iface.${String(n)}.name`] = `Another interface is named ${i.name}.`;
    names.add(i.name);
    if (i.address && !isCidr(i.address))
      e[`iface.${String(n)}.address`] = 'Use an IPv4 address with its prefix, as in 10.10.0.11/24.';
    if (i.mac && !MAC.test(i.mac))
      e[`iface.${String(n)}.mac`] = 'Use a unicast MAC address, as in 02:42:0a:0a:00:0b.';
    if (i.medium === 'wifi')
      for (const [field, message] of Object.entries(radioErrors(i)))
        e[`iface.${String(n)}.${field}`] = message;
    if (i.medium === 'wifi' && roleOf(i) === 'ap' && i.bridge) {
      if (!IFACE.test(i.bridge))
        e[`iface.${String(n)}.bridge`] = 'Use at most 15 letters, digits, -, _ and dots, as in br0.';
      else if (['eth0', 'lo', ...interfaces.map((x) => x.name)].includes(i.bridge))
        e[`iface.${String(n)}.bridge`] = 'This is an interface. Name a bridge, as br0.';
    }
  });
  if (cfg.gateway && !isIpv4(cfg.gateway)) e.gateway = 'Use an IPv4 address, as in 10.10.0.1.';
  else if (cfg.gateway && !interfaces.some((i) => holds(i.address ?? '', cfg.gateway)))
    e.gateway = 'Use an address in the subnet of one of its interfaces.';
  const resolver = resolverError(cfg.resolver);
  if (resolver) e.resolver = resolver;
  if (cfg.runner === 'proxy') {
    if (!cfg.proxy.upstream) e['proxy.upstream'] = 'Enter the host it reaches.';
    if (cfg.proxy.ports.length === 0) e['proxy.ports'] = 'Add at least one port.';
    cfg.proxy.ports.forEach((port, n) => {
      if (!isPort(port)) e[`proxy.ports.${String(n)}`] = 'Enter a port, from 1 to 65535.';
    });
  }
  if (cfg.runner === 'controller' && !cfg.controller.script) e['controller.script'] = NO_MODEL.script;
  if (cfg.runtime === 'hardware' && !cfg.hardware.port) e['hardware.port'] = 'Enter the name of the port.';
  if (cfg.runner === 'plant') Object.assign(e, plantErrors(cfg.plant));
  Object.assign(e, networkErrors(cfg.network));
  if (cfg.runner === 'dns')
    Object.assign(
      e,
      rowErrors(
        'dns',
        [
          { key: 'name', required: 'Enter the name.', unique: true },
          { key: 'target', required: 'Enter what the name resolves to.' },
        ],
        cfg.dns.map((r) => ({ ...r })),
      ),
    );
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
function ifaceText(i: NodeInterface, linkedTo: string | undefined): string {
  const where = linkedTo ? `to ${linkedTo}` : i.bus ? `on ${i.bus}` : 'free';
  return [i.name, i.address, where].filter(Boolean).join(' ');
}

/** Only what differs from the defaults, one row per tab; a row opens its tab. `signals` counts those of its code. */
export function summaryRows(
  interfaces: readonly NodeInterface[],
  cfg: NodeConfig,
  farEnd: (iface: string) => string | undefined,
  protocols: readonly ProtocolType[],
  signals: { inputs: number; outputs: number },
): SummaryRow[] {
  const rows: SummaryRow[] = [];
  const parts = interfaces.map((i) => ifaceText(i, farEnd(i.name)));
  if (cfg.gateway) parts.push(`gateway ${cfg.gateway}`);
  if (parts.length > 0) rows.push({ tab: 'interfaces', text: parts.join('; ') });
  if (cfg.runner === 'openplc' && cfg.openplc.program)
    rows.push({
      tab: 'openplc',
      text: [cfg.openplc.program, cfg.openplc.stepMs ? `step ${String(cfg.openplc.stepMs)} ms` : '']
        .filter(Boolean)
        .join(', '),
    });
  const model = cfg.plant.files[cfg.plant.model];
  if (cfg.runner === 'plant' && model) rows.push({ tab: 'plant', text: model });
  if (cfg.runner === 'controller' && cfg.controller.script)
    rows.push({ tab: 'controller', text: cfg.controller.script });
  if (cfg.runner === 'proxy' && cfg.proxy.upstream)
    rows.push({ tab: 'proxy', text: `${cfg.proxy.upstream} on ${cfg.proxy.ports.join(', ') || 'no port'}` });
  if (cfg.runner === 'dns' && cfg.dns.length > 0)
    rows.push({ tab: 'dns', text: `${String(cfg.dns.length)} records` });
  if (cfg.runner === 'network') {
    const n = cfg.network;
    const on = [n.mode, ...n.protocols, n.nat ? `NAT out of ${n.nat}` : '', n.wireguard ? 'WireGuard' : ''];
    rows.push({ tab: 'network', text: on.filter(Boolean).join(', ') });
  }
  if (signals.inputs + signals.outputs > 0)
    rows.push({
      tab: 'signals',
      text: `${count(signals.inputs, 'input')}, ${count(signals.outputs, 'output')}`,
    });
  if (cfg.protocols.length > 0)
    rows.push({
      tab: 'protocols',
      text: cfg.protocols
        .map(
          (p) =>
            `${protocolLabel(p.protocol, protocols)} ${p.role}${p.settings.port ? ` on ${p.settings.port}` : ''}`,
        )
        .join('; '),
    });
  const img = cfg.draft.image;
  if (cfg.runtime === 'container') {
    const c = [
      img.ref,
      img.memoryMib ? `memory ${String(img.memoryMib)} MiB` : '',
      img.cpu ? `${img.cpu} cores` : '',
      img.env.length ? count(img.env.length, 'environment variable') : '',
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
