import { describe, expect, it } from 'vitest';
import {
  ALLOW_RULES,
  BGP_NEIGHBORS,
  MIRRORS,
  OSPF_INTERFACES,
  PASSIVE_INTERFACES,
  PEERS,
  PLAIN_INTERFACES,
  PORT_FORWARDS,
  RATE_LIMITS,
  ROUTES,
  VLANS,
  VRRP,
  withInterfaces,
  type LineTable,
} from './networkRows';

const CASES: [string, LineTable, string][] = [
  ['VLAN', VLANS, 'eth3 trunk 10,20'],
  ['mirror', MIRRORS, 'eth1 eth4 both'],
  ['rate limit', RATE_LIMITS, 'eth1 10mbit'],
  ['route', ROUTES, '10.20.0.0/24 via 10.10.0.2'],
  ['OSPF interface', OSPF_INTERFACES, 'eth1 area 0 cost 10 passive'],
  ['OSPF interface, area only', OSPF_INTERFACES, 'eth1 area 0'],
  ['RIP interface', PASSIVE_INTERFACES, 'eth1 passive'],
  ['RIPng interface', PLAIN_INTERFACES, 'eth1'],
  ['BGP neighbor', BGP_NEIGHBORS, '10.10.0.2 remote-as 65002'],
  ['VRRP instance', VRRP, 'eth1 vrid 10 10.10.0.254,10.10.0.253 priority 100'],
  ['port forward', PORT_FORWARDS, '8080 10.10.0.21 80'],
  ['allow rule', ALLOW_RULES, 'eth1 eth2 tcp 10.10.0.0/24 any 502'],
  ['WireGuard peer', PEERS, 'PUB 10.99.0.2/32 203.0.113.5:51820'],
];

describe('network rule tables', () => {
  for (const [name, table, line] of CASES)
    it(`give back a ${name} line unchanged through its row`, () => {
      expect(table.toLine(table.toRow(line))).toBe(line);
    });

  it('read "any" as an empty cell and write an empty cell as "any"', () => {
    const row = ALLOW_RULES.toRow('any eth2 any any any any');
    expect(row).toMatchObject({ in: '', out: 'eth2', protocol: '' });
    expect(ALLOW_RULES.toLine({ ...row, port: '443' })).toBe('any eth2 any any any 443');
  });

  it('offer the node interfaces in interface columns, with Any where a rule allows it', () => {
    const cols = withInterfaces(ALLOW_RULES, ['eth0', 'eth1']);
    expect(cols[0]?.options).toEqual([
      { value: '', label: 'Any' },
      { value: 'eth0', label: 'eth0' },
      { value: 'eth1', label: 'eth1' },
    ]);
    expect(withInterfaces(VLANS, ['eth0'])[0]?.options).toEqual([{ value: 'eth0', label: 'eth0' }]);
  });
});
