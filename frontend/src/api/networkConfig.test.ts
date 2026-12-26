import { create, type DescMessage, type Message, type MessageInitShape } from '@bufbuild/protobuf';
import { reflect } from '@bufbuild/protobuf/reflect';
import { describe, expect, it } from 'vitest';
import { NetworkDeviceConfigSchema } from './generated/heracles/v1/topology_pb';
import { networkFromWire, networkToWire, routes } from './networkConfig';

/** A device with every field the contract has, each at something else than its default. */
const DEVICE = create(NetworkDeviceConfigSchema, {
  router: true,
  firewall: true,
  stp: true,
  logDrops: true,
  nat: 'eth0',
  customLines: ['ip route add blackhole 10.99.0.0/16'],
  vlans: [
    {
      iface: 'eth3',
      mode: 'trunk',
      vlanIds: [10, 20, 30],
      addresses: [
        { vlanId: 20, address: '10.0.20.1/24' },
        { vlanId: 10, address: '10.0.10.1/24' },
      ],
    },
  ],
  mirrors: [{ from: 'eth1', to: 'eth4', direction: 'ingress' }],
  routes: [{ destination: '10.20.0.0/24', via: '10.10.0.2' }],
  dnat: [{ port: 8080, destIp: '10.10.0.21', destPort: 80 }],
  forwardAllow: [
    {
      inIface: 'eth1',
      outIface: 'eth2',
      protocol: 'tcp',
      srcIp: '10.10.0.0/24',
      dstIp: '10.20.0.5',
      dstPort: 502,
      srcMac: '02:00:00:00:00:01',
    },
    { inIface: 'eth1', outIface: 'eth2', srcMac: '02:00:00:00:00:02' },
  ],
  rateLimit: [{ iface: 'eth1', rate: '10mbit' }],
  vpn: {
    listenPort: 51820,
    address: '10.99.0.1/24',
    privateKey: '[REDACTED]',
    peers: [
      {
        publicKey: 'PUB',
        allowedIps: '10.99.0.2/32, 10.98.0.0/24',
        endpoint: '203.0.113.5:51820',
        persistentKeepalive: 25,
      },
    ],
  },
  routing: {
    routerId: '1.1.1.1',
    ospf: {
      interfaces: [{ iface: 'eth1', area: '0', cost: 10, passive: true, network: 'point-to-point' }],
      auth: { keyId: 7, key: '[REDACTED]' },
      redistribute: ['connected', 'bgp'],
    },
    rip: {
      interfaces: [{ iface: 'eth1', passive: true }],
      auth: { mode: 'text', key: 'rip-key' },
      redistribute: ['static'],
    },
    isis: {
      net: '49.0001.0000.0000.0001.00',
      level: 'level-2',
      interfaces: [{ iface: 'eth1', metric: 7, passive: true, network: 'broadcast' }],
      auth: { mode: 'md5', key: 'isis-key' },
      redistribute: ['rip'],
    },
    bgp: {
      asn: 65001,
      networks: ['10.0.1.0/24'],
      neighbors: [
        {
          address: '10.10.0.2',
          remoteAsn: 65002,
          password: '[REDACTED]',
          prefixesIn: ['10.0.9.0/24', '10.0.8.0/24'],
          prefixesOut: ['10.0.1.0/24'],
          maxPrefix: 100,
        },
      ],
      redistribute: ['ospf'],
    },
    vrrp: [
      { iface: 'eth1', vrid: 10, virtualIps: ['10.10.0.254/24'], priority: 100, preempt: true, version: 3 },
      { iface: 'eth3.10', vrid: 11, virtualIps: ['10.0.10.254/24'], preempt: false },
    ],
  },
});

/** The fields no message of this schema, among those given and under them, sets: "routing.ospf.auth". */
function unset(schema: DescMessage, messages: readonly Message[], at = ''): string[] {
  const all = messages.map((m) => reflect(schema, m));
  return schema.fields.flatMap((f) => {
    const path = at + f.localName;
    const set = all.filter((r) => r.isSet(f));
    if (set.length === 0) return [path];
    if (!f.message) return [];
    const values = messages.flatMap(
      (m) => (m as unknown as Record<string, Message | Message[]>)[f.localName] ?? [],
    );
    return unset(f.message, values, `${path}.`);
  });
}

describe('networkFromWire', () => {
  it('shows each rule as the row the Network tab edits', () => {
    const n = networkFromWire(DEVICE, true);
    expect(n.vlans).toEqual([
      { iface: 'eth3', mode: 'trunk', ids: '10,20,30', addresses: '20:10.0.20.1/24, 10:10.0.10.1/24' },
    ]);
    expect(n.dnat).toEqual([{ port: '8080', destIp: '10.10.0.21', destPort: '80' }]);
    expect(n.forwardAllow[0]).toMatchObject({
      in: 'eth1',
      out: 'eth2',
      protocol: 'tcp',
      src: '10.10.0.0/24',
      dst: '10.20.0.5',
      port: '502',
    });
    expect(n.protocols).toEqual(['static', 'ospf', 'bgp', 'rip', 'isis', 'vrrp']);
    expect(n.interfaces.ospf).toEqual([
      { iface: 'eth1', area: '0', cost: '10', network: 'point-to-point', passive: 'passive' },
    ]);
    expect(n.interfaces.rip).toEqual([{ iface: 'eth1', passive: 'passive' }]);
    expect(n.interfaces.isis).toEqual([
      { iface: 'eth1', metric: '7', network: 'broadcast', passive: 'passive' },
    ]);
    expect(n.vrrp).toEqual([
      { iface: 'eth1', vrid: '10', ips: '10.10.0.254/24', priority: '100', preempt: '', version: '3' },
      { iface: 'eth3.10', vrid: '11', ips: '10.0.10.254/24', priority: '', preempt: 'no', version: '' },
    ]);
    expect(n.wgPeers).toEqual([
      {
        key: 'PUB',
        allowed: '10.99.0.2/32, 10.98.0.0/24',
        endpoint: '203.0.113.5:51820',
        keepalive: '25',
      },
    ]);
    expect(n.redistribute).toMatchObject({ ospf: ['connected', 'bgp'], bgp: ['ospf'], rip: ['static'] });
    expect(n).toMatchObject({
      ospfKeyId: '7',
      ospfKey: '[REDACTED]',
      ripAuth: { mode: 'text', key: 'rip-key' },
      isisLevel: 'level-2',
      isisAuth: { mode: 'md5', key: 'isis-key' },
      bgpNetworks: ['10.0.1.0/24'],
      wgKey: '[REDACTED]',
      wgPort: '51820',
    });
  });

  it('gives a node without a device its runtime default', () => {
    expect(networkFromWire(undefined, false).router).toBe(false);
  });
});

describe('networkToWire', () => {
  it('gives back a device with every setting unchanged', () => {
    expect(unset(NetworkDeviceConfigSchema, [DEVICE])).toEqual([]);
    expect(networkToWire(networkFromWire(DEVICE, true))).toEqual(DEVICE);
  });

  it('keeps what the table does not show of a rule edited, or left after a removal', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire({
      ...n,
      forwardAllow: n.forwardAllow.slice(1).map((f) => ({ ...f, in: 'eth9' })),
    });
    expect(out.forwardAllow).toMatchObject([{ inIface: 'eth9', srcMac: '02:00:00:00:00:02' }]);
  });

  it('reads the address of each VLAN of a trunk, and lets the backend judge one that is not complete', () => {
    const n = networkFromWire(DEVICE, true);
    const addresses = (cell: string) =>
      networkToWire({ ...n, vlans: [{ iface: 'eth3', mode: 'trunk', ids: '10, 20', addresses: cell }] })
        .vlans[0]?.addresses;
    expect(addresses('10:10.0.10.1/24 20:10.0.20.1/24')).toMatchObject([
      { vlanId: 10, address: '10.0.10.1/24' },
      { vlanId: 20, address: '10.0.20.1/24' },
    ]);
    expect(addresses('10')).toMatchObject([{ vlanId: 10, address: '' }]);
    expect(addresses('')).toEqual([]);
  });

  it('keeps every cell in its place when one is empty, and leaves out a row with nothing in it', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire({
      ...n,
      dnat: [
        { port: '8080', destIp: '', destPort: '80' },
        { port: '', destIp: '10.0.0.1', destPort: '1' },
        { port: '', destIp: '', destPort: '' },
      ],
    });
    expect(out.dnat).toHaveLength(2);
    expect(out.dnat[0]).toMatchObject({ port: 8080, destIp: '', destPort: 80 });
  });

  it('drops a protocol switched off and its rules', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire({ ...n, protocols: ['ospf'] });
    expect(out.routes).toEqual([]);
    expect(out.routing?.bgp).toBeUndefined();
    expect(out.routing?.vrrp).toEqual([]);
    expect(out.routing?.ospf).toEqual(DEVICE.routing?.ospf);
  });

  it('stores a key typed in, and clears the authentication of an empty one', () => {
    const n = networkFromWire(DEVICE, true);
    expect(networkToWire({ ...n, ospfKey: 'k2' }).routing?.ospf?.auth).toMatchObject({ keyId: 7, key: 'k2' });
    const cleared = networkToWire({
      ...n,
      ospfKey: '',
      ripAuth: { mode: 'md5', key: '' },
      isisAuth: { mode: 'md5', key: '' },
    }).routing;
    expect([cleared?.ospf?.auth, cleared?.rip?.auth, cleared?.isis?.auth]).toEqual([
      undefined,
      undefined,
      undefined,
    ]);
  });

  it('sends a router id only beside a protocol that takes it', () => {
    const n = networkFromWire(DEVICE, true);
    expect(networkToWire({ ...n, protocols: ['static'] }).routing).toBeUndefined();
  });
});

describe('routes', () => {
  it('follows the backend: a flag, a route, routing, NAT or a forwarded port makes a router', () => {
    const device = (d: MessageInitShape<typeof NetworkDeviceConfigSchema>) =>
      routes(create(NetworkDeviceConfigSchema, d));
    expect(device({ stp: true, vpn: {} })).toBe(false);
    for (const d of [
      { router: true },
      { firewall: true },
      { routes: [{ via: '10.0.0.1' }] },
      { routing: {} },
      { nat: 'eth0' },
      { dnat: [{ port: 80 }] },
    ])
      expect(device(d)).toBe(true);
  });
});
