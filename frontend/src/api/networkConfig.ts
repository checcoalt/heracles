import { clone, create } from '@bufbuild/protobuf';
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
 * The Network tab edits a network device's rules as one line of text each ("eth3 trunk 10,20",
 * "10.20.0.0/24 via 10.10.0.2"); the backend holds them as structured rules, some with fields the
 * line does not show (a VLAN's addresses, a BGP neighbor's password). A line is matched back to the
 * rule it was made from by its identity (the interface, the destination, the neighbor), so a save
 * keeps those fields; a line for a new identity starts from nothing.
 */

/** "any" stands for an unset field in a forwarding rule; an empty field reads back as it. */
const ANY = 'any';

/** The words of a line, split on runs of spaces. */
function words(line: string): string[] {
  return line.trim().split(/\s+/).filter(Boolean);
}

/** A number of a line, or 0 when it is not one. */
function int(s: string | undefined): number {
  const n = Number(s);
  return Number.isInteger(n) && n > 0 ? n : 0;
}

/** A field of a forwarding rule as written: "any" for an unset one. */
function anyOf(v: string | number): string {
  return v === '' || v === 0 ? ANY : String(v);
}

/** A field of a forwarding rule as read: unset for "any". */
function fromAny(v: string | undefined): string {
  return v === undefined || v === ANY ? '' : v;
}

/** The rules of `lines`, each starting from the old rule of the same identity. */
function rebuild<T extends object>(
  lines: readonly string[],
  old: readonly T[],
  identity: (rule: T) => string,
  parse: (w: string[], base: T | undefined) => T | undefined,
): T[] {
  const byKey = new Map(old.map((r) => [identity(r), r]));
  return lines.flatMap((line) => {
    const w = words(line);
    if (w.length === 0) return [];
    // The identity is computed from what the line parses to, with no base first.
    const bare = parse(w, undefined);
    if (!bare) return [];
    const base = byKey.get(identity(bare));
    return parse(w, base) ?? [];
  });
}

/** An OSPF interface as a line: "eth1 area 0 cost 10 passive". */
function ospfLine(i: OspfInterface): string {
  return [
    i.iface,
    ...(i.area ? ['area', i.area] : []),
    ...(i.cost ? ['cost', String(i.cost)] : []),
    ...(i.passive ? ['passive'] : []),
  ].join(' ');
}

/** The value after `key` in a line, if the line has it. */
function after(w: readonly string[], key: string): string | undefined {
  const i = w.indexOf(key);
  return i >= 0 ? w[i + 1] : undefined;
}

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
  const redistribute = [
    ...new Set([
      ...(r?.ospf?.redistribute ?? []),
      ...(r?.ospf6?.redistribute ?? []),
      ...(r?.bgp?.redistribute ?? []),
      ...(r?.rip?.redistribute ?? []),
      ...(r?.ripng?.redistribute ?? []),
      ...(r?.isis?.redistribute ?? []),
    ]),
  ];
  const vpn = d.vpn;
  return {
    router: d.router,
    vlans: d.vlans.map((v) => `${v.iface} ${v.mode} ${v.vlanIds.join(',')}`.trim()),
    stp: d.stp,
    mirrors: d.mirrors.map((m) => `${m.from} ${m.to} ${m.direction}`.trim()),
    routerId: r?.routerId ?? '',
    protocols,
    routes: d.routes.map((x) => `${x.destination} via ${x.via}`),
    interfaces: {
      ...(r?.ospf && { ospf: r.ospf.interfaces.map(ospfLine) }),
      ...(r?.ospf6 && { ospf6: r.ospf6.interfaces.map(ospfLine) }),
      ...(r?.rip && { rip: r.rip.interfaces.map((i) => (i.passive ? `${i.iface} passive` : i.iface)) }),
      ...(r?.ripng && { ripng: r.ripng.interfaces.map((i) => i.iface) }),
      ...(r?.isis && { isis: r.isis.interfaces.map((i) => (i.passive ? `${i.iface} passive` : i.iface)) }),
    },
    redistribute,
    ospfKeySet: (r?.ospf?.auth?.key ?? '') !== '',
    bgpAsn: r?.bgp ? r.bgp.asn : null,
    bgpNeighbors: (r?.bgp?.neighbors ?? []).map((n) => `${n.address} remote-as ${String(n.remoteAsn)}`),
    isisNet: r?.isis?.net ?? '',
    vrrp: (r?.vrrp ?? []).map(
      (v) =>
        `${v.iface} vrid ${String(v.vrid)} ${v.virtualIps.join(',')}${v.priority ? ` priority ${String(v.priority)}` : ''}`,
    ),
    customLines: d.customLines,
    firewall: d.firewall,
    forwardAllow: d.forwardAllow.map((f) =>
      [f.inIface, f.outIface, f.protocol, f.srcIp, f.dstIp, f.dstPort].map(anyOf).join(' '),
    ),
    nat: d.nat,
    dnat: d.dnat.map((x) => `${String(x.port)} ${x.destIp} ${String(x.destPort)}`),
    rateLimits: d.rateLimit.map((x) => `${x.iface} ${x.rate}`),
    logDrops: d.logDrops,
    wireguard: vpn !== undefined,
    wgPort: vpn && vpn.listenPort > 0 ? vpn.listenPort : null,
    wgAddress: vpn?.address ?? '',
    wgKeySet: (vpn?.privateKey ?? '') !== '',
    wgPeers: (vpn?.peers ?? []).map((p) => [p.publicKey, p.allowedIps, p.endpoint].filter(Boolean).join(' ')),
  };
}

/** The secrets the Network tab collects, by the keys it uses. */
export interface NetworkSecrets {
  'ospf.key'?: string;
  'wg.key'?: string;
}

/**
 * The Network tab's rules as a network device, starting from the device the node had (`base`): a
 * rule keeps the fields its line does not show, and a key typed in replaces the one stored.
 */
export function networkToWire(
  n: NetworkConfig,
  base: NetworkDeviceConfig | undefined,
  secrets: NetworkSecrets = {},
): NetworkDeviceConfig {
  const b = base ? clone(NetworkDeviceConfigSchema, base) : create(NetworkDeviceConfigSchema);
  const on = (p: RoutingProtocol) => n.protocols.includes(p);
  const lines = (p: RoutingProtocol) => n.interfaces[p] ?? [];
  const out = create(NetworkDeviceConfigSchema, {
    router: n.router,
    stp: n.stp,
    firewall: n.firewall,
    logDrops: n.logDrops,
    nat: n.nat,
    customLines: [...n.customLines],
  });

  out.vlans = rebuild(
    n.vlans,
    b.vlans,
    (v) => v.iface,
    (w, old) => {
      const [iface = '', mode = '', ids = ''] = w;
      if (!iface) return undefined;
      const vlanIds = ids
        .split(',')
        .map(int)
        .filter((x) => x > 0);
      return create(VlanRuleSchema, { addresses: old?.addresses ?? [], iface, mode, vlanIds });
    },
  );
  out.mirrors = rebuild(
    n.mirrors,
    b.mirrors,
    (m) => `${m.from}>${m.to}`,
    (w) => {
      const [from = '', to = '', direction = 'both'] = w;
      return from && to ? create(MirrorRuleSchema, { from, to, direction }) : undefined;
    },
  );
  out.routes = on('static')
    ? rebuild(
        n.routes,
        b.routes,
        (x) => x.destination,
        (w) => {
          const [destination = ''] = w;
          return destination
            ? create(RouteRuleSchema, { destination, via: after(w, 'via') ?? '' })
            : undefined;
        },
      )
    : [];
  out.dnat = rebuild(
    n.dnat,
    b.dnat,
    (x) => String(x.port),
    (w) => {
      const [port, destIp = '', destPort] = w;
      return int(port)
        ? create(DnatRuleSchema, { port: int(port), destIp, destPort: int(destPort) })
        : undefined;
    },
  );
  out.forwardAllow = rebuild(
    n.forwardAllow,
    b.forwardAllow,
    (f) => [f.inIface, f.outIface, f.protocol, f.srcIp, f.dstIp, f.dstPort].join('|'),
    (w, old) => {
      const [inIface, outIface, protocol, srcIp, dstIp, dstPort] = w;
      return create(ForwardAllowRuleSchema, {
        inIface: fromAny(inIface),
        outIface: fromAny(outIface),
        protocol: fromAny(protocol),
        srcIp: fromAny(srcIp),
        dstIp: fromAny(dstIp),
        dstPort: int(fromAny(dstPort)),
        srcMac: old?.srcMac ?? '',
      });
    },
  );
  out.rateLimit = rebuild(
    n.rateLimits,
    b.rateLimit,
    (x) => x.iface,
    (w) => {
      const [iface = '', rate = ''] = w;
      return iface ? create(RateLimitRuleSchema, { iface, rate }) : undefined;
    },
  );

  if (n.wireguard) {
    const vpn = b.vpn ?? create(VpnConfigSchema);
    vpn.listenPort = n.wgPort ?? 0;
    vpn.address = n.wgAddress;
    if (secrets['wg.key'] !== undefined) vpn.privateKey = secrets['wg.key'];
    vpn.peers = rebuild(
      n.wgPeers,
      vpn.peers,
      (p) => p.publicKey,
      (w, old) => {
        const [publicKey = '', allowedIps = '', endpoint = ''] = w;
        return publicKey
          ? create(WireguardPeerSchema, {
              publicKey,
              allowedIps,
              endpoint,
              persistentKeepalive: old?.persistentKeepalive ?? 0,
            })
          : undefined;
      },
    );
    out.vpn = vpn;
  }

  // Routing: each protocol switched on keeps what it had, with the lines and the shared settings.
  const routing = b.routing ?? create(RoutingConfigSchema);
  routing.routerId = n.routerId;
  const redistribute = [...n.redistribute];
  const ospfInterfaces = (p: 'ospf' | 'ospf6', old: readonly OspfInterface[]) =>
    rebuild(
      lines(p),
      old,
      (i) => i.iface,
      (w, prev) => {
        const [iface = ''] = w;
        if (!iface) return undefined;
        return create(OspfInterfaceSchema, {
          iface,
          area: after(w, 'area') ?? '',
          cost: int(after(w, 'cost')),
          passive: w.includes('passive'),
          network: prev?.network ?? '',
        });
      },
    );

  if (on('ospf')) {
    const o = routing.ospf ?? create(OspfConfigSchema);
    o.interfaces = ospfInterfaces('ospf', o.interfaces);
    o.redistribute = redistribute;
    const key = secrets['ospf.key'];
    // An empty key clears the authentication; none typed keeps it.
    if (key === '') o.auth = undefined;
    else if (key !== undefined) o.auth = create(OspfAuthSchema, { keyId: o.auth?.keyId ?? 1, key });
    routing.ospf = o;
  } else routing.ospf = undefined;

  if (on('ospf6')) {
    const o = routing.ospf6 ?? create(Ospf6ConfigSchema);
    o.interfaces = ospfInterfaces('ospf6', o.interfaces);
    o.redistribute = redistribute;
    routing.ospf6 = o;
  } else routing.ospf6 = undefined;

  if (on('rip')) {
    const o = routing.rip ?? create(RipConfigSchema);
    o.interfaces = rebuild(
      lines('rip'),
      o.interfaces,
      (i) => i.iface,
      (w) => (w[0] ? create(RipInterfaceSchema, { iface: w[0], passive: w.includes('passive') }) : undefined),
    );
    o.redistribute = redistribute;
    routing.rip = o;
  } else routing.rip = undefined;

  if (on('ripng')) {
    const o = routing.ripng ?? create(RipngConfigSchema);
    o.interfaces = rebuild(
      lines('ripng'),
      o.interfaces,
      (i) => i.iface,
      (w) => (w[0] ? create(RipngInterfaceSchema, { iface: w[0] }) : undefined),
    );
    o.redistribute = redistribute;
    routing.ripng = o;
  } else routing.ripng = undefined;

  if (on('isis')) {
    const o = routing.isis ?? create(IsisConfigSchema);
    o.net = n.isisNet;
    o.interfaces = rebuild(
      lines('isis'),
      o.interfaces,
      (i) => i.iface,
      (w, prev) =>
        w[0]
          ? create(IsisInterfaceSchema, {
              iface: w[0],
              passive: w.includes('passive'),
              metric: prev?.metric ?? 0,
              network: prev?.network ?? '',
            })
          : undefined,
    );
    o.redistribute = redistribute;
    routing.isis = o;
  } else routing.isis = undefined;

  if (on('bgp')) {
    const o = routing.bgp ?? create(BgpConfigSchema);
    o.asn = n.bgpAsn ?? 0;
    o.neighbors = rebuild(
      n.bgpNeighbors,
      o.neighbors,
      (x) => x.address,
      (w, prev) => {
        const [address = ''] = w;
        if (!address) return undefined;
        const kept = prev ? clone(BgpNeighborSchema, prev) : create(BgpNeighborSchema);
        kept.address = address;
        kept.remoteAsn = int(after(w, 'remote-as'));
        return kept;
      },
    );
    o.redistribute = redistribute;
    routing.bgp = o;
  } else routing.bgp = undefined;

  routing.vrrp = on('vrrp')
    ? rebuild(
        n.vrrp,
        routing.vrrp,
        (v) => `${v.iface}/${String(v.vrid)}`,
        (w, prev) => {
          const [iface = ''] = w;
          const vrid = int(after(w, 'vrid'));
          if (!iface || !vrid) return undefined;
          // The addresses follow the router id: "eth1 vrid 10 10.10.0.254,10.10.0.253 priority 100".
          const ips = w[w.indexOf('vrid') + 2] ?? '';
          return create(VrrpInstanceSchema, {
            iface,
            vrid,
            virtualIps: ips.split(',').filter(Boolean),
            priority: int(after(w, 'priority')),
            preempt: prev?.preempt ?? false,
            version: prev?.version ?? 0,
          });
        },
      )
    : [];

  const routed = routing.ospf ?? routing.ospf6 ?? routing.rip ?? routing.ripng ?? routing.isis ?? routing.bgp;
  if (routed || routing.vrrp.length > 0 || routing.routerId !== '') out.routing = routing;
  return out;
}
