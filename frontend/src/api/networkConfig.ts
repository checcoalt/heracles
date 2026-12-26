import { create, type DescMessage, type MessageShape } from '@bufbuild/protobuf';
import type { EntryTableRow } from '../components';
import {
  EMPTY_NETWORK,
  type NetworkConfig,
  type RoutingPassword,
  type RoutingProtocol,
} from '../screens/scenarioEditor/config/configTypes';
import { isBlank } from '../screens/scenarioEditor/config/rowErrors';
import {
  BgpConfigSchema,
  BgpNeighborSchema,
  DnatRuleSchema,
  ForwardAllowRuleSchema,
  IsisConfigSchema,
  IsisInterfaceSchema,
  MirrorRuleSchema,
  NetworkDeviceConfigSchema,
  OspfAuthSchema,
  OspfConfigSchema,
  OspfInterfaceSchema,
  PasswordAuthSchema,
  RateLimitRuleSchema,
  RipConfigSchema,
  RipInterfaceSchema,
  RouteRuleSchema,
  RoutingConfigSchema,
  VlanAddressSchema,
  VlanRuleSchema,
  VpnConfigSchema,
  VrrpInstanceSchema,
  WireguardPeerSchema,
  type NetworkDeviceConfig,
  type PasswordAuth,
  type RipConfig,
} from './generated/heracles/v1/topology_pb';

/*
 * The Network tab edits each rule of a network device as a table row, one cell per field. A field the
 * table does not show (a firewall rule's source MAC) is a cell of its row all the same.
 */

/** The rows as rules, but the blank ones; `fields` reads a row's trimmed cells. */
function toRules<S extends DescMessage>(
  schema: S,
  rows: readonly EntryTableRow[] | undefined,
  fields: (cell: (key: string) => string) => Partial<MessageShape<S>>,
): MessageShape<S>[] {
  return (rows ?? [])
    .filter((row) => !isBlank(row))
    .map((row) =>
      Object.assign(
        create(schema),
        fields((key) => (row[key] ?? '').trim()),
      ),
    );
}

/** The number of a cell, 0 for an empty one; the dialog does not save one with other text (`networkErrors`). */
function int(s: string): number {
  const n = Number(s);
  return Number.isInteger(n) && n > 0 ? n : 0;
}

/** A number as a cell: empty for an unset one. */
function numberCell(n: number): string {
  return n ? String(n) : '';
}

/** The parts of a cell that holds a list: "10, 20". */
function list(s: string): string[] {
  return s.split(/[\s,]+/).filter(Boolean);
}

const passiveCell = (passive: boolean) => (passive ? 'passive' : '');

/** A protocol's password as the tab edits it; MD5 for one not set yet. */
function passwordFromWire(auth: PasswordAuth | undefined): RoutingPassword {
  return { mode: auth?.mode ?? 'md5', key: auth?.key ?? '' };
}

/** A protocol's password on the wire; an empty key is no authentication. */
function passwordToWire({ mode, key }: RoutingPassword): Pick<RipConfig, 'auth'> {
  return key ? { auth: create(PasswordAuthSchema, { mode, key }) } : {};
}

/** A network device's rules as the Network tab edits them. */
export function networkFromWire(d: NetworkDeviceConfig | undefined, routerByDefault: boolean): NetworkConfig {
  if (!d) return { ...EMPTY_NETWORK, router: routerByDefault };
  const r = d.routing;
  const protocols: RoutingProtocol[] = [];
  if (d.routes.length > 0) protocols.push('static');
  if (r?.ospf) protocols.push('ospf');
  if (r?.bgp) protocols.push('bgp');
  if (r?.rip) protocols.push('rip');
  if (r?.isis) protocols.push('isis');
  if ((r?.vrrp.length ?? 0) > 0) protocols.push('vrrp');
  const vpn = d.vpn;
  return {
    router: d.router,
    vlans: d.vlans.map((v) => ({
      iface: v.iface,
      mode: v.mode,
      ids: v.vlanIds.join(','),
      addresses: v.addresses.map((a) => `${String(a.vlanId)}:${a.address}`).join(', '),
    })),
    stp: d.stp,
    mirrors: d.mirrors.map((m) => ({ source: m.from, to: m.to, direction: m.direction || 'both' })),
    routerId: r?.routerId ?? '',
    protocols,
    routes: d.routes.map((x) => ({ destination: x.destination, via: x.via })),
    interfaces: {
      ospf: (r?.ospf?.interfaces ?? []).map((i) => ({
        iface: i.iface,
        area: i.area,
        cost: numberCell(i.cost),
        network: i.network,
        passive: passiveCell(i.passive),
      })),
      rip: (r?.rip?.interfaces ?? []).map((i) => ({ iface: i.iface, passive: passiveCell(i.passive) })),
      isis: (r?.isis?.interfaces ?? []).map((i) => ({
        iface: i.iface,
        metric: numberCell(i.metric),
        network: i.network,
        passive: passiveCell(i.passive),
      })),
    },
    redistribute: {
      ospf: r?.ospf?.redistribute ?? [],
      bgp: r?.bgp?.redistribute ?? [],
      rip: r?.rip?.redistribute ?? [],
      isis: r?.isis?.redistribute ?? [],
    },
    ospfKey: r?.ospf?.auth?.key ?? '',
    ospfKeyId: String(r?.ospf?.auth?.keyId ?? 1),
    ripAuth: passwordFromWire(r?.rip?.auth),
    bgpAsn: numberCell(r?.bgp?.asn ?? 0),
    bgpNetworks: r?.bgp?.networks ?? [],
    bgpNeighbors: (r?.bgp?.neighbors ?? []).map((n, i) => ({
      id: String(i),
      address: n.address,
      asn: numberCell(n.remoteAsn),
      password: n.password,
      prefixesIn: n.prefixesIn,
      prefixesOut: n.prefixesOut,
      maxPrefix: numberCell(n.maxPrefix),
    })),
    isisNet: r?.isis?.net ?? '',
    isisLevel: r?.isis?.level ?? '',
    isisAuth: passwordFromWire(r?.isis?.auth),
    vrrp: (r?.vrrp ?? []).map((v) => ({
      iface: v.iface,
      vrid: numberCell(v.vrid),
      ips: v.virtualIps.join(','),
      priority: numberCell(v.priority),
      // On unless it is said off.
      preempt: v.preempt === false ? 'no' : '',
      version: numberCell(v.version),
    })),
    customLines: d.customLines,
    firewall: d.firewall,
    forwardAllow: d.forwardAllow.map((f) => ({
      in: f.inIface,
      out: f.outIface,
      protocol: f.protocol,
      src: f.srcIp,
      dst: f.dstIp,
      port: numberCell(f.dstPort),
      mac: f.srcMac,
    })),
    nat: d.nat,
    dnat: d.dnat.map((x) => ({
      port: numberCell(x.port),
      destIp: x.destIp,
      destPort: numberCell(x.destPort),
    })),
    rateLimits: d.rateLimit.map((x) => ({ iface: x.iface, rate: x.rate })),
    logDrops: d.logDrops,
    wireguard: vpn !== undefined,
    wgPort: numberCell(vpn?.listenPort ?? 0),
    wgAddress: vpn?.address ?? '',
    wgKey: vpn?.privateKey ?? '',
    wgPeers: (vpn?.peers ?? []).map((p) => ({
      key: p.publicKey,
      allowed: p.allowedIps,
      endpoint: p.endpoint,
      keepalive: numberCell(p.persistentKeepalive),
    })),
  };
}

/** Whether a device routes between its interfaces instead of bridging them, as the backend decides it. */
export function routes(d: NetworkDeviceConfig): boolean {
  return (
    d.router ||
    d.firewall ||
    d.routes.length > 0 ||
    d.routing !== undefined ||
    d.nat !== '' ||
    d.dnat.length > 0
  );
}

/** The Network tab's rules as a network device; what is off is left out. */
export function networkToWire(n: NetworkConfig): NetworkDeviceConfig {
  const on = (p: RoutingProtocol) => n.protocols.includes(p);
  const out = create(NetworkDeviceConfigSchema, {
    router: n.router,
    stp: n.stp,
    firewall: n.firewall,
    logDrops: n.logDrops,
    nat: n.nat,
    customLines: [...n.customLines],
  });

  out.vlans = toRules(VlanRuleSchema, n.vlans, (c) => ({
    iface: c('iface'),
    mode: c('mode'),
    vlanIds: list(c('ids')).map(int).filter(Boolean),
    addresses: list(c('addresses')).map((entry) => {
      const [id = '', address = ''] = entry.split(':');
      return create(VlanAddressSchema, { vlanId: int(id), address });
    }),
  }));
  out.mirrors = toRules(MirrorRuleSchema, n.mirrors, (c) => ({
    from: c('source'),
    to: c('to'),
    direction: c('direction'),
  }));
  if (on('static'))
    out.routes = toRules(RouteRuleSchema, n.routes, (c) => ({
      destination: c('destination'),
      via: c('via'),
    }));
  out.dnat = toRules(DnatRuleSchema, n.dnat, (c) => ({
    port: int(c('port')),
    destIp: c('destIp'),
    destPort: int(c('destPort')),
  }));
  out.forwardAllow = toRules(ForwardAllowRuleSchema, n.forwardAllow, (c) => ({
    inIface: c('in'),
    outIface: c('out'),
    protocol: c('protocol'),
    srcIp: c('src'),
    dstIp: c('dst'),
    dstPort: int(c('port')),
    srcMac: c('mac'),
  }));
  out.rateLimit = toRules(RateLimitRuleSchema, n.rateLimits, (c) => ({ iface: c('iface'), rate: c('rate') }));
  if (n.wireguard)
    out.vpn = create(VpnConfigSchema, {
      listenPort: int(n.wgPort),
      address: n.wgAddress,
      privateKey: n.wgKey,
      peers: toRules(WireguardPeerSchema, n.wgPeers, (c) => ({
        publicKey: c('key'),
        allowedIps: c('allowed'),
        endpoint: c('endpoint'),
        persistentKeepalive: int(c('keepalive')),
      })),
    });

  const routing = create(RoutingConfigSchema, { routerId: n.routerId });
  const redistribute = (p: RoutingProtocol) => [...(n.redistribute[p] ?? [])];
  if (on('ospf'))
    routing.ospf = create(OspfConfigSchema, {
      interfaces: toRules(OspfInterfaceSchema, n.interfaces.ospf, (c) => ({
        iface: c('iface'),
        area: c('area'),
        cost: int(c('cost')),
        network: c('network'),
        passive: c('passive') !== '',
      })),
      // An empty key is no authentication.
      ...(n.ospfKey && { auth: create(OspfAuthSchema, { keyId: int(n.ospfKeyId), key: n.ospfKey }) }),
      redistribute: redistribute('ospf'),
    });
  if (on('rip'))
    routing.rip = create(RipConfigSchema, {
      interfaces: toRules(RipInterfaceSchema, n.interfaces.rip, (c) => ({
        iface: c('iface'),
        passive: c('passive') !== '',
      })),
      ...passwordToWire(n.ripAuth),
      redistribute: redistribute('rip'),
    });
  if (on('isis'))
    routing.isis = create(IsisConfigSchema, {
      net: n.isisNet,
      level: n.isisLevel,
      interfaces: toRules(IsisInterfaceSchema, n.interfaces.isis, (c) => ({
        iface: c('iface'),
        metric: int(c('metric')),
        network: c('network'),
        passive: c('passive') !== '',
      })),
      ...passwordToWire(n.isisAuth),
      redistribute: redistribute('isis'),
    });
  if (on('bgp'))
    routing.bgp = create(BgpConfigSchema, {
      asn: int(n.bgpAsn),
      networks: [...n.bgpNetworks],
      neighbors: n.bgpNeighbors.map((x) =>
        create(BgpNeighborSchema, {
          address: x.address,
          remoteAsn: int(x.asn),
          password: x.password,
          prefixesIn: [...x.prefixesIn],
          prefixesOut: [...x.prefixesOut],
          maxPrefix: int(x.maxPrefix),
        }),
      ),
      redistribute: redistribute('bgp'),
    });
  if (on('vrrp'))
    routing.vrrp = toRules(VrrpInstanceSchema, n.vrrp, (c) => ({
      iface: c('iface'),
      vrid: int(c('vrid')),
      virtualIps: list(c('ips')),
      priority: int(c('priority')),
      preempt: c('preempt') !== 'no',
      version: int(c('version')),
    }));

  const routed = routing.ospf ?? routing.rip ?? routing.isis ?? routing.bgp;
  // A router id alone runs nothing: the backend refuses it.
  if (routed || routing.vrrp.length > 0) out.routing = routing;
  return out;
}
