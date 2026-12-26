import { describe, expect, it } from 'vitest';
import { EMPTY_NETWORK, ROUTING } from './configTypes';
import { ALLOW_RULES, MIRRORS, networkErrors, vlanInterfaces, withInterfaces } from './networkRows';

describe('network rule tables', () => {
  it('offer the node interfaces in interface columns', () => {
    const cols = withInterfaces(ALLOW_RULES, ['eth0', 'eth1']);
    expect(cols[0]?.options).toEqual([
      { value: 'eth0', label: 'eth0' },
      { value: 'eth1', label: 'eth1' },
    ]);
  });

  it('offer the directions of a mirror as the backend names them', () => {
    const direction = MIRRORS.find((c) => c.key === 'direction');
    expect(direction?.options).toMatchObject([{ value: 'both' }, { value: 'ingress' }, { value: 'egress' }]);
  });
});

describe('vlanInterfaces', () => {
  it('names the interface of each VLAN with an address', () => {
    const vlans = [
      { iface: 'eth1', mode: 'access', ids: '10', addresses: '' },
      { iface: 'eth3', mode: 'trunk', ids: '10,20,30', addresses: '10:10.0.10.1/24, 20:10.0.20.1/24' },
    ];
    expect(vlanInterfaces({ ...EMPTY_NETWORK, vlans })).toEqual(['eth3.10', 'eth3.20']);
    expect(vlanInterfaces(EMPTY_NETWORK)).toEqual([]);
  });
});

describe('networkErrors', () => {
  it('checks every table: what a row lacks, and its numbers', () => {
    const n = {
      ...EMPTY_NETWORK,
      protocols: [...ROUTING],
      isisNet: '',
      bgpAsn: '1',
      vlans: [{ iface: 'eth1', ids: '10, 20' }, { ids: '10,x' }],
      mirrors: [{ source: 'eth1' }],
      rateLimits: [{ iface: 'eth1' }],
      routes: [{ via: '10.0.0.1' }, { destination: '', via: '' }],
      interfaces: {
        ospf: [{ iface: 'eth1', area: '0.0.0.1', cost: 'x' }],
        isis: [{ iface: 'eth1', metric: 'x' }],
        rip: [{ passive: 'passive' }],
      },
      vrrp: [{ iface: 'eth1', vrid: '10', priority: 'x' }],
      dnat: [{ destPort: '80,443' }],
      forwardAllow: [{ in: 'eth1', out: 'eth2', port: '80,443' }],
      wireguard: true,
      wgPeers: [{ endpoint: 'h:1', keepalive: 'x' }],
    };
    expect(Object.keys(networkErrors(n)).sort()).toEqual([
      'network.bgp.neighbors',
      'network.dnat.0.destIp',
      'network.dnat.0.destPort',
      'network.dnat.0.port',
      'network.forwardAllow.0.port',
      'network.isis.0.metric',
      'network.isis.net',
      'network.mirrors.0.to',
      'network.ospf.0.cost',
      'network.rateLimits.0.rate',
      'network.rip.0.iface',
      'network.static.0.destination',
      'network.vlans.1.ids',
      'network.vlans.1.iface',
      'network.vrrp.0.ips',
      'network.vrrp.0.priority',
      'network.wireguard.0.allowed',
      'network.wireguard.0.keepalive',
      'network.wireguard.0.key',
      'network.wireguard.address',
      'network.wireguard.key',
      'network.wireguard.port',
    ]);
  });

  it('checks the numbers outside the tables, asking for those that cannot be empty', () => {
    const neighbor = { address: '10.0.0.2', password: '', prefixesIn: [], prefixesOut: [] };
    const n = {
      ...EMPTY_NETWORK,
      protocols: ['ospf' as const, 'bgp' as const],
      interfaces: { ospf: [{ iface: 'eth1', area: '0' }] },
      ospfKey: 'k',
      ospfKeyId: '256',
      bgpNeighbors: [
        { ...neighbor, id: 'a', asn: '4294967296', maxPrefix: 'x' },
        { ...neighbor, id: 'b', asn: '4294967295', maxPrefix: '' },
      ],
    };
    expect(Object.keys(networkErrors(n)).sort()).toEqual([
      'network.bgp.a.asn',
      'network.bgp.a.maxPrefix',
      'network.bgp.asn',
      'network.ospf.keyId',
    ]);
    expect(networkErrors({ ...n, protocols: ['ospf'], ospfKey: '' })).toEqual({});
  });

  it('asks for a row of every protocol that is on, a blank one not counting, and for a neighbor address', () => {
    const n = { ...EMPTY_NETWORK, protocols: [...ROUTING], routes: [{ destination: '', via: '' }] };
    const errors = networkErrors({ ...n, bgpAsn: '1', isisNet: 'x' });
    expect(errors).toEqual({
      'network.static.rows': 'Add at least one route.',
      'network.ospf.rows': 'Add at least one interface.',
      'network.rip.rows': 'Add at least one interface.',
      'network.isis.rows': 'Add at least one interface.',
      'network.vrrp.rows': 'Add at least one instance.',
      'network.bgp.neighbors': 'Add at least one neighbor.',
    });
    const neighbor = {
      id: 'a',
      address: '',
      asn: '1',
      password: '',
      prefixesIn: [],
      prefixesOut: [],
      maxPrefix: '',
    };
    expect(
      networkErrors({ ...EMPTY_NETWORK, protocols: ['bgp'], bgpAsn: '1', bgpNeighbors: [neighbor] }),
    ).toEqual({ 'network.bgp.a.address': 'Enter a value.' });
  });

  it.each([
    ['vlans.0.ids', 4094],
    ['dnat.0.port', 65535],
    ['dnat.0.destPort', 65535],
    ['forwardAllow.0.port', 65535],
    ['ospf.0.cost', 65535],
    ['ospf.keyId', 255],
    ['isis.0.metric', 16777215],
    ['vrrp.0.vrid', 255],
    ['vrrp.0.priority', 254],
    ['bgp.asn', 4294967295],
    ['bgp.a.asn', 4294967295],
    ['bgp.a.maxPrefix', 4294967295],
    ['wireguard.port', 65535],
    ['wireguard.0.keepalive', 65535],
  ])('takes %s up to %i', (key, max) => {
    const of = (x: string) =>
      networkErrors({
        ...EMPTY_NETWORK,
        protocols: [...ROUTING],
        vlans: [{ iface: 'eth1', ids: x }],
        dnat: [{ port: x, destIp: '10.0.0.1', destPort: x }],
        forwardAllow: [{ in: 'eth1', out: 'eth2', port: x }],
        interfaces: { ospf: [{ iface: 'eth1', cost: x }], isis: [{ iface: 'eth1', metric: x }] },
        ospfKey: 'k',
        ospfKeyId: x,
        vrrp: [{ iface: 'eth1', vrid: x, priority: x }],
        bgpAsn: x,
        bgpNeighbors: [
          {
            id: 'a',
            address: '10.0.0.2',
            asn: x,
            password: '',
            prefixesIn: [],
            prefixesOut: [],
            maxPrefix: x,
          },
        ],
        wireguard: true,
        wgPort: x,
        wgPeers: [{ key: 'k', keepalive: x }],
      })[`network.${key}`];
    expect(of(String(max))).toBeUndefined();
    expect(of(String(max + 1))).toBe(`Enter a whole number from 1 to ${String(max)}.`);
  });

  it('leaves alone the rules of what is off, which are not saved', () => {
    const off = {
      interfaces: { ospf: [{ cost: 'x' }] },
      routes: [{ via: 'x' }],
      wgPeers: [{ keepalive: 'x' }],
    };
    expect(networkErrors({ ...EMPTY_NETWORK, ...off })).toEqual({});
  });
});
