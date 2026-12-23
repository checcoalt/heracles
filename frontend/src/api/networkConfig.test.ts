import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { NetworkDeviceConfigSchema } from './generated/heracles/v1/topology_pb';
import { networkFromWire, networkToWire } from './networkConfig';

const DEVICE = create(NetworkDeviceConfigSchema, {
  router: true,
  firewall: true,
  nat: 'eth0',
  vlans: [
    { iface: 'eth3', mode: 'trunk', vlanIds: [10, 20], addresses: [{ vlanId: 10, address: '10.0.10.1/24' }] },
  ],
  mirrors: [{ from: 'eth1', to: 'eth4', direction: 'both' }],
  routes: [{ destination: '10.20.0.0/24', via: '10.10.0.2' }],
  dnat: [{ port: 8080, destIp: '10.10.0.21', destPort: 80 }],
  forwardAllow: [
    {
      inIface: 'eth1',
      outIface: 'eth2',
      protocol: 'tcp',
      srcIp: '10.10.0.0/24',
      dstPort: 502,
      srcMac: '02:00:00:00:00:01',
    },
    {
      inIface: 'eth1',
      outIface: 'eth2',
      protocol: 'tcp',
      srcIp: '10.10.0.0/24',
      dstPort: 502,
      srcMac: '02:00:00:00:00:02',
    },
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
      interfaces: [{ iface: 'eth1', area: '0', cost: 10, network: '10.10.0.0/24' }],
      auth: { keyId: 1, key: '[REDACTED]' },
      redistribute: ['connected', 'bgp'],
    },
    ospf6: { interfaces: [{ iface: 'eth1', area: '0', passive: true, network: 'fd00::/64' }] },
    rip: { interfaces: [{ iface: 'eth1', passive: true }], redistribute: ['static'] },
    ripng: { interfaces: [{ iface: 'eth2' }] },
    isis: { net: '49.0001', interfaces: [{ iface: 'eth1', metric: 7, network: 'broadcast' }] },
    bgp: {
      asn: 65001,
      neighbors: [{ address: '10.10.0.2', remoteAsn: 65002, password: '[REDACTED]', maxPrefix: 100 }],
      redistribute: ['ospf'],
    },
    vrrp: [
      { iface: 'eth1', vrid: 10, virtualIps: ['10.10.0.254'], priority: 100, preempt: true, version: 3 },
    ],
  },
});

describe('networkFromWire', () => {
  it('shows each rule as the row the Network tab edits', () => {
    const n = networkFromWire(DEVICE, true);
    expect(n.vlans).toEqual([{ iface: 'eth3', mode: 'trunk', ids: '10,20', from: '0' }]);
    expect(n.dnat).toEqual([{ port: '8080', destIp: '10.10.0.21', destPort: '80', from: '0' }]);
    expect(n.forwardAllow[1]).toEqual({
      in: 'eth1',
      out: 'eth2',
      protocol: 'tcp',
      src: '10.10.0.0/24',
      dst: '',
      port: '502',
      from: '1',
    });
    expect(n.protocols).toEqual(['static', 'ospf', 'ospf6', 'bgp', 'rip', 'ripng', 'isis', 'vrrp']);
    expect(n.interfaces.ospf6).toEqual([
      { iface: 'eth1', area: '0', cost: '', passive: 'passive', from: '0' },
    ]);
    expect(n.vrrp).toEqual([{ iface: 'eth1', vrid: '10', ips: '10.10.0.254', priority: '100', from: '0' }]);
    expect(n.wgPeers[0]).toMatchObject({
      allowed: '10.99.0.2/32, 10.98.0.0/24',
      endpoint: '203.0.113.5:51820',
    });
    expect(n.redistribute).toMatchObject({ ospf: ['connected', 'bgp'], bgp: ['ospf'], rip: ['static'] });
    expect(n).toMatchObject({ ospfKey: '[REDACTED]', wgKey: '[REDACTED]', wgPort: 51820 });
  });

  it('gives a node without a device its runtime default', () => {
    expect(networkFromWire(undefined, false).router).toBe(false);
  });
});

describe('networkToWire', () => {
  it('gives back the device unchanged, hidden fields included', () => {
    expect(networkToWire(networkFromWire(DEVICE, true), DEVICE)).toEqual(DEVICE);
  });

  it('keeps an edited rule hidden fields and starts a new rule from nothing', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire(
      {
        ...n,
        vlans: [
          { ...n.vlans[0], ids: '10, 30' },
          { iface: 'eth5', mode: 'access', ids: '40' },
        ],
      },
      DEVICE,
    );
    expect(out.vlans[0]).toMatchObject({
      iface: 'eth3',
      vlanIds: [10, 30],
      addresses: [{ vlanId: 10, address: '10.0.10.1/24' }],
    });
    expect(out.vlans[1]).toMatchObject({ iface: 'eth5', mode: 'access', vlanIds: [40], addresses: [] });
  });

  it('follows a rule through a new identity and the removal of the one before it', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire(
      {
        ...n,
        vlans: n.vlans.map((v) => ({ ...v, iface: 'eth9' })),
        forwardAllow: n.forwardAllow.slice(1),
      },
      DEVICE,
    );
    expect(out.vlans[0]).toMatchObject({ iface: 'eth9', addresses: [{ address: '10.0.10.1/24' }] });
    expect(out.forwardAllow.map((f) => f.srcMac)).toEqual(['02:00:00:00:00:02']);
  });

  it('keeps every cell in its place when one is empty, and leaves out a row without its key', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire(
      {
        ...n,
        dnat: [
          { port: '8080', destIp: '', destPort: '80' },
          { port: '', destIp: '10.0.0.1', destPort: '1' },
        ],
      },
      DEVICE,
    );
    expect(out.dnat).toHaveLength(1);
    expect(out.dnat[0]).toMatchObject({ port: 8080, destIp: '', destPort: 80 });
  });

  it('drops a protocol switched off and its rules', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire({ ...n, protocols: ['ospf'] }, DEVICE);
    expect(out.routes).toEqual([]);
    expect(out.routing?.bgp).toBeUndefined();
    expect(out.routing?.vrrp).toEqual([]);
    expect(out.routing?.ospf?.interfaces[0]?.network).toBe('10.10.0.0/24');
  });

  it('stores a key typed in, and keeps the stored one otherwise', () => {
    const n = networkFromWire(DEVICE, true);
    expect(networkToWire({ ...n, ospfKey: 'k2' }, DEVICE).routing?.ospf?.auth?.key).toBe('k2');
    // An empty key clears the authentication.
    expect(networkToWire({ ...n, ospfKey: '' }, DEVICE).routing?.ospf?.auth).toBeUndefined();
    expect(networkToWire(n, DEVICE).routing?.ospf?.auth?.key).toBe('[REDACTED]');
  });
});
