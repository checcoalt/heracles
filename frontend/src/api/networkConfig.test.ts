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
  ],
  rateLimit: [{ iface: 'eth1', rate: '10mbit' }],
  vpn: {
    listenPort: 51820,
    address: '10.99.0.1/24',
    privateKey: '[REDACTED]',
    peers: [{ publicKey: 'PUB', allowedIps: '10.99.0.2/32', persistentKeepalive: 25 }],
  },
  routing: {
    routerId: '1.1.1.1',
    ospf: {
      interfaces: [{ iface: 'eth1', area: '0', cost: 10, network: '10.10.0.0/24' }],
      auth: { keyId: 1, key: '[REDACTED]' },
      redistribute: ['connected'],
    },
    bgp: {
      asn: 65001,
      neighbors: [{ address: '10.10.0.2', remoteAsn: 65002, password: '[REDACTED]', maxPrefix: 100 }],
      redistribute: ['connected'],
    },
    vrrp: [
      { iface: 'eth1', vrid: 10, virtualIps: ['10.10.0.254'], priority: 100, preempt: true, version: 3 },
    ],
  },
});

describe('networkFromWire', () => {
  it('writes each rule as the line the Network tab edits', () => {
    const n = networkFromWire(DEVICE, true);
    expect(n.vlans).toEqual(['eth3 trunk 10,20']);
    expect(n.routes).toEqual(['10.20.0.0/24 via 10.10.0.2']);
    expect(n.forwardAllow).toEqual(['eth1 eth2 tcp 10.10.0.0/24 any 502']);
    expect(n.protocols).toEqual(['static', 'ospf', 'bgp', 'vrrp']);
    expect(n.interfaces.ospf).toEqual(['eth1 area 0 cost 10']);
    expect(n.bgpNeighbors).toEqual(['10.10.0.2 remote-as 65002']);
    expect(n.vrrp).toEqual(['eth1 vrid 10 10.10.0.254 priority 100']);
    expect(n.wgPeers).toEqual(['PUB 10.99.0.2/32']);
    expect(n).toMatchObject({
      ospfKey: '[REDACTED]',
      wgKey: '[REDACTED]',
      wgPort: 51820,
      redistribute: ['connected'],
    });
  });

  it('gives a node without a device its runtime default', () => {
    expect(networkFromWire(undefined, false).router).toBe(false);
  });
});

describe('networkToWire', () => {
  it('gives back the device unchanged, fields no line shows included', () => {
    expect(networkToWire(networkFromWire(DEVICE, true), DEVICE)).toEqual(DEVICE);
  });

  it('keeps an edited rule hidden fields and starts a new rule from nothing', () => {
    const n = networkFromWire(DEVICE, true);
    const out = networkToWire({ ...n, vlans: ['eth3 trunk 10,30', 'eth5 access 40'] }, DEVICE);
    expect(out.vlans[0]).toMatchObject({
      iface: 'eth3',
      vlanIds: [10, 30],
      addresses: [{ vlanId: 10, address: '10.0.10.1/24' }],
    });
    expect(out.vlans[1]).toMatchObject({ iface: 'eth5', mode: 'access', vlanIds: [40], addresses: [] });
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
