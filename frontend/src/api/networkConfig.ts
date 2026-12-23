import { clone, create, type DescMessage, type MessageShape } from '@bufbuild/protobuf';
import type { EntryTableRow } from '../components';
import { EMPTY_NETWORK } from '../screens/scenarioEditor/config/nodeConfig';
import type { NetworkConfig, RoutingProtocol } from '../screens/scenarioEditor/config/configTypes';
import {
  BgpConfigSchema,
  BgpNeighborSchema,
  DnatRuleSchema,
  ForwardAllowRuleSchema,
  IsisConfigSchema,
  IsisInterfaceSchema,
  MirrorRuleSchema,
  NetworkDeviceConfigSchema,
  Ospf6ConfigSchema,
  OspfAuthSchema,
  OspfConfigSchema,
  OspfInterfaceSchema,
  RateLimitRuleSchema,
  RipConfigSchema,
  RipInterfaceSchema,
  RipngConfigSchema,
  RipngInterfaceSchema,
  RouteRuleSchema,
  RoutingConfigSchema,
  VlanRuleSchema,
  VpnConfigSchema,
  VrrpInstanceSchema,
  WireguardPeerSchema,
  type NetworkDeviceConfig,
  type OspfInterface,
} from './generated/heracles/v1/topology_pb';

/*
 * The Network tab edits each rule of a network device as a table row, one cell per field. A rule can
 * have fields the table does not show (a VLAN's addresses, a BGP neighbor's password): its row keeps
 * the rule's index in a cell of its own, `from`, so a save starts from that rule.
 */

/** The rules as rows, each with the index of its rule. */
function toRows<T>(rules: readonly T[] | undefined, cells: (rule: T) => EntryTableRow): EntryTableRow[] {
  return (rules ?? []).map((r, i) => ({ ...cells(r), from: String(i) }));
}

/** `old`, or a new message, with these fields set. */
function withFields<S extends DescMessage>(
  schema: S,
  old: MessageShape<S> | undefined,
  fields: Partial<MessageShape<S>>,
): MessageShape<S> {
  return Object.assign(old ?? create(schema), fields);
}

/**
 * The rows as rules, each starting from the rule it was read from. `fields` reads a row's trimmed
 * cells; a row it returns nothing for is incomplete, and left out.
 */
function toRules<S extends DescMessage>(
  schema: S,
  rows: readonly EntryTableRow[] | undefined,
  old: readonly MessageShape<S>[] | undefined,
  fields: (cell: (key: string) => string) => Partial<MessageShape<S>> | undefined,
): MessageShape<S>[] {
  return (rows ?? []).flatMap((row) => {
    const set = fields((key) => (row[key] ?? '').trim());
    return set ? [withFields(schema, row.from ? old?.[Number(row.from)] : undefined, set)] : [];
  });
}

/** A number of a cell, or 0 when it is not one. */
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

const ospfCells = (i: OspfInterface) => ({
  iface: i.iface,
  area: i.area,
  cost: numberCell(i.cost),
  passive: passiveCell(i.passive),
});

/** A network device's rules as the Network tab edits them. */
export function networkFromWire(d: NetworkDeviceConfig | undefined, routerByDefault: boolean): NetworkConfig {
  if (!d) return { ...EMPTY_NETWORK, router: routerByDefault };
  const r = d.routing;
  const protocols: RoutingProtocol[] = [];
  if (d.routes.length > 0) protocols.push('static');
  if (r?.ospf) protocols.push('ospf');
  if (r?.ospf6) protocols.push('ospf6');
  if (r?.bgp) protocols.push('bgp');
  if (r?.rip) protocols.push('rip');
  if (r?.ripng) protocols.push('ripng');
  if (r?.isis) protocols.push('isis');
  if ((r?.vrrp.length ?? 0) > 0) protocols.push('vrrp');
  const vpn = d.vpn;
  return {
    router: d.router,
    vlans: toRows(d.vlans, (v) => ({ iface: v.iface, mode: v.mode, ids: v.vlanIds.join(',') })),
    stp: d.stp,
    mirrors: toRows(d.mirrors, (m) => ({ source: m.from, to: m.to, direction: m.direction || 'both' })),
    routerId: r?.routerId ?? '',
    protocols,
    routes: toRows(d.routes, (x) => ({ destination: x.destination, via: x.via })),
    interfaces: {
      ospf: toRows(r?.ospf?.interfaces, ospfCells),
      ospf6: toRows(r?.ospf6?.interfaces, ospfCells),
      rip: toRows(r?.rip?.interfaces, (i) => ({ iface: i.iface, passive: passiveCell(i.passive) })),
      ripng: toRows(r?.ripng?.interfaces, (i) => ({ iface: i.iface })),
      isis: toRows(r?.isis?.interfaces, (i) => ({ iface: i.iface, passive: passiveCell(i.passive) })),
    },
    redistribute: {
      ospf: r?.ospf?.redistribute ?? [],
      ospf6: r?.ospf6?.redistribute ?? [],
      bgp: r?.bgp?.redistribute ?? [],
      rip: r?.rip?.redistribute ?? [],
      ripng: r?.ripng?.redistribute ?? [],
      isis: r?.isis?.redistribute ?? [],
    },
    ospfKey: r?.ospf?.auth?.key ?? '',
    bgpAsn: r?.bgp ? r.bgp.asn : null,
    bgpNeighbors: toRows(r?.bgp?.neighbors, (n) => ({ address: n.address, asn: numberCell(n.remoteAsn) })),
    isisNet: r?.isis?.net ?? '',
    vrrp: toRows(r?.vrrp, (v) => ({
      iface: v.iface,
      vrid: numberCell(v.vrid),
      ips: v.virtualIps.join(','),
      priority: numberCell(v.priority),
    })),
    customLines: d.customLines,
    firewall: d.firewall,
    forwardAllow: toRows(d.forwardAllow, (f) => ({
      in: f.inIface,
      out: f.outIface,
      protocol: f.protocol,
      src: f.srcIp,
      dst: f.dstIp,
      port: numberCell(f.dstPort),
    })),
    nat: d.nat,
    dnat: toRows(d.dnat, (x) => ({
      port: numberCell(x.port),
      destIp: x.destIp,
      destPort: numberCell(x.destPort),
    })),
    rateLimits: toRows(d.rateLimit, (x) => ({ iface: x.iface, rate: x.rate })),
    logDrops: d.logDrops,
    wireguard: vpn !== undefined,
    wgPort: vpn && vpn.listenPort > 0 ? vpn.listenPort : null,
    wgAddress: vpn?.address ?? '',
    wgKey: vpn?.privateKey ?? '',
    wgPeers: toRows(vpn?.peers, (p) => ({ key: p.publicKey, allowed: p.allowedIps, endpoint: p.endpoint })),
  };
}

/**
 * The Network tab's rules as a network device, starting from the device they were read from
 * (`base`): what the tab does not show is kept.
 */
export function networkToWire(n: NetworkConfig, base: NetworkDeviceConfig | undefined): NetworkDeviceConfig {
  const b = base ? clone(NetworkDeviceConfigSchema, base) : create(NetworkDeviceConfigSchema);
  const on = (p: RoutingProtocol) => n.protocols.includes(p);
  const out = create(NetworkDeviceConfigSchema, {
    router: n.router,
    stp: n.stp,
    firewall: n.firewall,
    logDrops: n.logDrops,
    nat: n.nat,
    customLines: [...n.customLines],
  });

  out.vlans = toRules(VlanRuleSchema, n.vlans, b.vlans, (c) =>
    c('iface')
      ? { iface: c('iface'), mode: c('mode'), vlanIds: list(c('ids')).map(int).filter(Boolean) }
      : undefined,
  );
  out.mirrors = toRules(MirrorRuleSchema, n.mirrors, b.mirrors, (c) =>
    c('source') && c('to') ? { from: c('source'), to: c('to'), direction: c('direction') } : undefined,
  );
  if (on('static'))
    out.routes = toRules(RouteRuleSchema, n.routes, b.routes, (c) =>
      c('destination') ? { destination: c('destination'), via: c('via') } : undefined,
    );
  out.dnat = toRules(DnatRuleSchema, n.dnat, b.dnat, (c) =>
    int(c('port')) ? { port: int(c('port')), destIp: c('destIp'), destPort: int(c('destPort')) } : undefined,
  );
  out.forwardAllow = toRules(ForwardAllowRuleSchema, n.forwardAllow, b.forwardAllow, (c) => ({
    inIface: c('in'),
    outIface: c('out'),
    protocol: c('protocol'),
    srcIp: c('src'),
    dstIp: c('dst'),
    dstPort: int(c('port')),
  }));
  out.rateLimit = toRules(RateLimitRuleSchema, n.rateLimits, b.rateLimit, (c) =>
    c('iface') ? { iface: c('iface'), rate: c('rate') } : undefined,
  );
  if (n.wireguard)
    out.vpn = withFields(VpnConfigSchema, b.vpn, {
      listenPort: n.wgPort ?? 0,
      address: n.wgAddress,
      privateKey: n.wgKey,
      peers: toRules(WireguardPeerSchema, n.wgPeers, b.vpn?.peers, (c) =>
        c('key') ? { publicKey: c('key'), allowedIps: c('allowed'), endpoint: c('endpoint') } : undefined,
      ),
    });

  // Routing: each protocol switched on keeps what it had, with its rows and its own settings.
  const r = b.routing ?? create(RoutingConfigSchema);
  const routing = create(RoutingConfigSchema, { routerId: n.routerId });
  const redistribute = (p: RoutingProtocol) => [...(n.redistribute[p] ?? [])];
  const ospfInterfaces = (p: 'ospf' | 'ospf6') =>
    toRules(OspfInterfaceSchema, n.interfaces[p], r[p]?.interfaces, (c) =>
      c('iface')
        ? {
            iface: c('iface'),
            area: c('area'),
            cost: int(c('cost')),
            passive: c('passive') !== '',
          }
        : undefined,
    );
  if (on('ospf'))
    routing.ospf = Object.assign(
      withFields(OspfConfigSchema, r.ospf, {
        interfaces: ospfInterfaces('ospf'),
        redistribute: redistribute('ospf'),
      }),
      // An empty key clears the authentication.
      {
        auth: n.ospfKey
          ? create(OspfAuthSchema, { keyId: r.ospf?.auth?.keyId ?? 1, key: n.ospfKey })
          : undefined,
      },
    );
  if (on('ospf6'))
    routing.ospf6 = withFields(Ospf6ConfigSchema, r.ospf6, {
      interfaces: ospfInterfaces('ospf6'),
      redistribute: redistribute('ospf6'),
    });
  if (on('rip'))
    routing.rip = withFields(RipConfigSchema, r.rip, {
      interfaces: toRules(RipInterfaceSchema, n.interfaces.rip, r.rip?.interfaces, (c) =>
        c('iface') ? { iface: c('iface'), passive: c('passive') !== '' } : undefined,
      ),
      redistribute: redistribute('rip'),
    });
  if (on('ripng'))
    routing.ripng = withFields(RipngConfigSchema, r.ripng, {
      interfaces: toRules(RipngInterfaceSchema, n.interfaces.ripng, r.ripng?.interfaces, (c) =>
        c('iface') ? { iface: c('iface') } : undefined,
      ),
      redistribute: redistribute('ripng'),
    });
  if (on('isis'))
    routing.isis = withFields(IsisConfigSchema, r.isis, {
      net: n.isisNet,
      interfaces: toRules(IsisInterfaceSchema, n.interfaces.isis, r.isis?.interfaces, (c) =>
        c('iface') ? { iface: c('iface'), passive: c('passive') !== '' } : undefined,
      ),
      redistribute: redistribute('isis'),
    });
  if (on('bgp'))
    routing.bgp = withFields(BgpConfigSchema, r.bgp, {
      asn: n.bgpAsn ?? 0,
      neighbors: toRules(BgpNeighborSchema, n.bgpNeighbors, r.bgp?.neighbors, (c) =>
        c('address') ? { address: c('address'), remoteAsn: int(c('asn')) } : undefined,
      ),
      redistribute: redistribute('bgp'),
    });
  if (on('vrrp'))
    routing.vrrp = toRules(VrrpInstanceSchema, n.vrrp, r.vrrp, (c) =>
      c('iface') && int(c('vrid'))
        ? {
            iface: c('iface'),
            vrid: int(c('vrid')),
            virtualIps: list(c('ips')),
            priority: int(c('priority')),
          }
        : undefined,
    );

  const routed = routing.ospf ?? routing.ospf6 ?? routing.rip ?? routing.ripng ?? routing.isis ?? routing.bgp;
  if (routed || routing.vrrp.length > 0 || routing.routerId !== '') out.routing = routing;
  return out;
}
