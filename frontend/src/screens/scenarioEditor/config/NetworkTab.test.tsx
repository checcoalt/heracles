import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { NodeSchema, type NetworkDeviceConfigSchema } from '../../../api/generated/heracles/v1/topology_pb';
import type { Node } from '../../../api/generated/heracles/v1/topology_pb';
import { NetworkIcon } from '../../../icons';
import type { TopologyNodeData } from '../topology/types';
import { NodeConfigDialog } from './NodeConfigDialog';

/** Opens the dialog of a network node with this device on its Network tab. */
function open(device: MessageInitShape<typeof NetworkDeviceConfigSchema>, deployed = false) {
  const onSave = vi.fn<(next: TopologyNodeData) => void>();
  const networkScript = vi.fn<(node: Node) => Promise<string>>(() => Promise.resolve('set -e\n'));
  render(
    <NodeConfigDialog
      node={{
        name: 'r1',
        type: 'Router',
        category: 'network',
        icon: NetworkIcon,
        interfaces: [
          { name: 'eth1', medium: 'ethernet', edge: 'top', address: '10.10.0.1/24' },
          { name: 'eth3', medium: 'ethernet', edge: 'top' },
        ],
        wire: create(NodeSchema, { name: 'r1', runtime: 'network', networkDevice: device }),
      }}
      taken={new Set()}
      ctx={{ aps: [], buses: [], files: [], dnsNodes: ['dns-1'], protocols: [], networkScript }}
      initialTab="Network"
      deployed={deployed}
      onSave={onSave}
      onClose={() => undefined}
    />,
  );
  const user = userEvent.setup();
  return {
    user,
    networkScript,
    /** Saves, and gives the node as saved. */
    save: async () => {
      await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
      return onSave.mock.calls[0]?.[0].wire;
    },
  };
}
const box = (name: string | RegExp) => screen.getByRole('textbox', { name, hidden: true });
const choice = (name: string | RegExp) =>
  screen.getByRole<HTMLSelectElement>('combobox', { name, hidden: true });
/** The settings of a protocol: its card's content. */
const card = (name: string) => within(screen.getByRole('group', { name, hidden: true }));
const isOpen = (name: string) =>
  screen.getByRole('group', { name, hidden: true }).matches('details[open] > .hs-accordion__body > *');
const addProtocol = async (user: UserEvent, name: string) => {
  await user.click(button('Add protocol'));
  await user.click(screen.getByRole('menuitem', { name, hidden: true }));
};
const title = (name: string) => screen.getByText(name, { selector: '.hs-accordion__title' });
const button = (name: string) => screen.getByRole('button', { name, hidden: true });
const table = (name: RegExp) => within(screen.getByRole('group', { name, hidden: true }));
const optionsOf = (select: HTMLSelectElement) => Array.from(select.options, (o) => o.value);

// It mounts the whole dialog: slow under a loaded test run.
describe('NetworkTab', { timeout: 15_000 }, () => {
  it.each([
    ['a switch', {}, ['Switching', 'Tunnels', 'Advanced']],
    ['a router', { router: true }, ['Switching', 'Routing', 'Tunnels', 'Advanced']],
    ['a firewall', { firewall: true }, ['Switching', 'Routing', 'Tunnels', 'Filtering', 'Advanced']],
    // What the device carries of another role is shown, never dropped in silence.
    [
      'a switch that forwards a port',
      { dnat: [{ port: 80 }] },
      ['Switching', 'Routing', 'Tunnels', 'Advanced'],
    ],
    [
      'a router that logs drops',
      { router: true, logDrops: true },
      ['Switching', 'Routing', 'Tunnels', 'Filtering', 'Advanced'],
    ],
  ])('shows %s the sections its role takes, and no control of the role', (_, device, sections) => {
    open(device);
    expect(screen.getAllByText(/./, { selector: '.hs-accordion__title' }).map((x) => x.textContent)).toEqual(
      sections,
    );
    expect(screen.queryAllByRole('button', { name: 'Add protocol', hidden: true })).toHaveLength(
      sections.includes('Routing') ? 1 : 0,
    );
    expect(screen.queryByRole('combobox', { name: 'Works as', hidden: true })).toBeNull();
  });

  it('shows the VLAN addresses a switch carries', () => {
    open({
      vlans: [
        { iface: 'eth3', mode: 'trunk', vlanIds: [10], addresses: [{ vlanId: 10, address: '10.0.10.1/24' }] },
      ],
    });
    expect(box('Addresses by VLAN, row 1')).toBeTruthy();
  });

  it('shows the routing of a device that NAT alone makes a router', () => {
    open({ nat: 'eth0' });
    expect(choice(/^NAT out of/).value).toBe('eth0');
  });

  it('gives a trunk of a router an address per VLAN, and offers the interface each makes', async () => {
    const { user, save } = open({
      router: true,
      vlans: [{ iface: 'eth3', mode: 'trunk', vlanIds: [10] }],
      routing: { ospf: { interfaces: [{ iface: 'eth1', area: '0' }] } },
    });
    await user.type(box('Addresses by VLAN, row 1'), '10:10.0.10.1/24');
    await user.selectOptions(
      card('OSPF').getByRole('combobox', { name: 'Interface, row 1', hidden: true }),
      'eth3.10',
    );
    const device = (await save())?.networkDevice;
    expect(device?.vlans[0]?.addresses).toMatchObject([{ vlanId: 10, address: '10.0.10.1/24' }]);
    expect(device?.routing?.ospf?.interfaces[0]?.iface).toBe('eth3.10');
  });

  it('offers a switch no VLAN address', () => {
    open({ vlans: [{ iface: 'eth3', mode: 'trunk', vlanIds: [10] }] });
    expect(screen.queryByRole('textbox', { name: 'Addresses by VLAN, row 1', hidden: true })).toBeNull();
  });

  it('sets a BGP neighbor with its password, filters and limit, never showing the password', async () => {
    const { user, save } = open({ router: true });
    await addProtocol(user, 'BGP');
    await user.type(box('AS number'), '65001');
    await user.click(button('Add neighbor'));
    await user.type(box('Neighbor address'), '10.10.0.2');
    await user.type(box('Remote AS'), '65002');
    await user.type(screen.getByLabelText(/^Session password/), 's3cret');
    await user.click(table(/^Accept only/).getByRole('button', { name: 'Add prefix', hidden: true }));
    await user.type(table(/^Accept only/).getByRole('textbox', { hidden: true }), '10.20.0.0/24');
    await user.type(box(/^Prefix limit/), '100');
    await user.click(button('Add network'));
    await user.type(table(/^Networks/).getByRole('textbox', { hidden: true }), '10.10.0.0/24');
    expect(screen.queryByText('s3cret')).toBeNull();
    expect((await save())?.networkDevice?.routing?.bgp).toMatchObject({
      asn: 65001,
      networks: ['10.10.0.0/24'],
      neighbors: [
        {
          address: '10.10.0.2',
          remoteAsn: 65002,
          password: 's3cret',
          prefixesIn: ['10.20.0.0/24'],
          prefixesOut: [],
          maxPrefix: 100,
        },
      ],
    });
  });

  it('authenticates RIP and IS-IS, asking how the password travels once there is one', async () => {
    const { user, save } = open({
      router: true,
      routing: {
        rip: { interfaces: [{ iface: 'eth1' }] },
        isis: { net: '49.0001.0000.0000.0001.00', interfaces: [{ iface: 'eth1' }] },
      },
    });
    expect(screen.queryByRole('combobox', { name: 'RIP password sent as', hidden: true })).toBeNull();
    await user.click(button('Generate RIP password'));
    await user.selectOptions(choice('RIP password sent as'), 'text');
    await user.click(button('Generate IS-IS password'));
    await user.selectOptions(choice('Level'), 'level-2');
    await user.type(box('Metric, row 1'), '20');
    await user.selectOptions(choice('Network, row 1'), 'point-to-point');
    const routing = (await save())?.networkDevice?.routing;
    expect(routing?.rip?.auth?.mode).toBe('text');
    expect(routing?.rip?.auth?.key).toHaveLength(16);
    expect(routing?.isis).toMatchObject({
      level: 'level-2',
      auth: { mode: 'md5' },
      interfaces: [{ iface: 'eth1', metric: 20, network: 'point-to-point' }],
    });
  });

  it('sets the OSPF key ID, the VRRP preemption and version, and a peer keepalive', async () => {
    const { user, save } = open({
      router: true,
      routing: {
        ospf: { interfaces: [{ iface: 'eth1', area: '0' }], auth: { keyId: 1, key: 'stored' } },
        vrrp: [{ iface: 'eth1', vrid: 10, virtualIps: ['10.10.0.254/24'], preempt: true }],
      },
      vpn: {
        listenPort: 51820,
        address: '10.99.0.1/24',
        privateKey: 'stored',
        peers: [{ publicKey: 'PUB', allowedIps: '10.99.0.2/32' }],
      },
    });
    await user.clear(box('Key ID'));
    await user.type(box('Key ID'), '7');
    await user.selectOptions(choice('Preempt, row 1'), 'no');
    await user.selectOptions(choice('Version, row 1'), '2');
    await user.type(box('Keepalive (s), row 1'), '25');
    const device = (await save())?.networkDevice;
    expect(device?.routing?.ospf?.auth).toMatchObject({ keyId: 7, key: 'stored' });
    expect(device?.routing?.vrrp[0]).toMatchObject({ preempt: false, version: 2 });
    expect(device?.vpn?.peers[0]?.persistentKeepalive).toBe(25);
  });

  it('offers forwarded traffic the tunnel and the way out of the scenario', () => {
    open({
      firewall: true,
      vpn: { listenPort: 51820 },
      forwardAllow: [{ inIface: 'wg0', outIface: 'eth1' }],
    });
    expect(choice('In, row 1').value).toBe('wg0');
    expect(optionsOf(choice('In, row 1'))).toEqual(['eth1', 'eth3', 'wg0', 'eth0']);
    expect(optionsOf(choice(/^NAT out of/))).toEqual(['', 'eth1', 'eth3', 'wg0', 'eth0']);
  });

  it('shows the script of the node as it is being edited', async () => {
    const { user, networkScript } = open({ router: true });
    await user.selectOptions(choice(/^NAT out of/), 'eth0');
    await user.click(button('View script'));
    expect((await screen.findByRole('group', { name: 'Shell', hidden: true })).textContent).toBe('set -e\n');
    expect(networkScript).toHaveBeenCalledTimes(1);
    expect(networkScript.mock.calls[0]?.[0].networkDevice).toMatchObject({ router: true, nat: 'eth0' });
  });

  it('is read only while deployed, but for the script', async () => {
    const { user } = open({ router: true }, true);
    expect(box(/^Router ID/).matches(':disabled')).toBe(true);
    await user.click(button('View script'));
    expect((await screen.findByRole('group', { name: 'Shell', hidden: true })).textContent).toBe('set -e\n');
  });

  it('takes the address of an outside DNS server, or a dns node of the scenario', async () => {
    const { user, save } = open({ router: true, nat: 'eth0' });
    await user.click(screen.getByRole('tab', { name: /^Interfaces/, hidden: true }));
    const resolver = screen.getByRole('combobox', { name: /^DNS resolver/, hidden: true });
    await user.type(resolver, '999.1');
    await user.tab();
    expect(resolver.getAttribute('aria-invalid')).toBe('true');
    await user.clear(resolver);
    await user.type(resolver, '1.1.1.1');
    expect((await save())?.resolver).toBe('1.1.1.1');
  });

  it('gives each protocol a card with its summary, open once added', async () => {
    const { user, save } = open({
      router: true,
      routing: {
        ospf: {
          interfaces: [{ iface: 'eth1', area: '0' }],
          auth: { keyId: 1, key: 'stored' },
          redistribute: ['connected'],
        },
      },
    });
    expect(isOpen('OSPF')).toBe(false);
    expect(screen.getByText('1 interface; MD5 key; redistributes connected')).toBeTruthy();
    await addProtocol(user, 'RIP');
    expect(isOpen('RIP')).toBe(true);
    expect(isOpen('OSPF')).toBe(false);
    await user.click(card('RIP').getByRole('button', { name: 'Add interface', hidden: true }));
    await user.click(button('Remove OSPF'));
    expect(screen.queryByRole('group', { name: 'OSPF', hidden: true })).toBeNull();
    const routing = (await save())?.networkDevice?.routing;
    expect(routing?.ospf).toBeUndefined();
    expect(routing?.rip).toBeTruthy();
  });

  it('offers only the protocols that are off, and nothing once all are on', async () => {
    const { user } = open({ router: true, routes: [{ destination: '10.1.0.0/16', via: '10.0.0.1' }] });
    await user.click(button('Add protocol'));
    expect(screen.getAllByRole('menuitem', { hidden: true }).map((x) => x.textContent)).toEqual([
      'OSPF',
      'BGP',
      'RIP',
      'IS-IS',
      'VRRP',
    ]);
    await user.keyboard('{Escape}');
    for (const name of ['OSPF', 'BGP', 'RIP', 'IS-IS', 'VRRP']) await addProtocol(user, name);
    expect(screen.queryByRole('button', { name: 'Add protocol', hidden: true })).toBeNull();
  });

  it('does not save a number cell with other text, and opens the card that holds it', async () => {
    const { user, save } = open({
      router: true,
      routing: { ospf: { interfaces: [{ iface: 'eth1', area: '0', cost: 10 }] } },
    });
    const cost = box('Cost, row 1');
    await user.clear(cost);
    await user.type(cost, 'high');
    await user.tab();
    expect(cost.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('Row 1, Cost: Enter a whole number from 1 to 65535.')).toBeTruthy();
    expect(isOpen('OSPF')).toBe(true);
    expect(await save()).toBeUndefined();
  });

  it('shows no script of a number cell with other text, but what is wrong', async () => {
    const { user, networkScript } = open({
      firewall: true,
      forwardAllow: [{ inIface: 'eth1', outIface: 'eth3' }],
    });
    await user.type(box('Port, row 1'), 'http');
    await user.click(button('View script'));
    expect(networkScript).not.toHaveBeenCalled();
    expect(screen.getByText('Row 1, Port: Enter a whole number from 1 to 65535.')).toBeTruthy();
  });

  const TWO_NEIGHBORS = {
    router: true,
    routing: {
      bgp: {
        asn: 1,
        neighbors: [
          { address: '10.0.0.2', remoteAsn: 2, password: 'first' },
          { address: '10.0.0.3', remoteAsn: 3 },
        ],
      },
    },
  };

  it('removes one neighbor and leaves the others as they are, its cleared password included', async () => {
    const { user, save } = open(TWO_NEIGHBORS);
    await user.click(card('Neighbor 10.0.0.2').getByRole('button', { name: /^Clear/, hidden: true }));
    await user.click(button('Remove 10.0.0.2'));
    expect(screen.queryByRole('button', { name: /^Undo/, hidden: true })).toBeNull();
    const neighbors = (await save())?.networkDevice?.routing?.bgp?.neighbors;
    expect(neighbors).toHaveLength(1);
    expect(neighbors?.[0]).toMatchObject({ address: '10.0.0.3', remoteAsn: 3, password: '' });
  });

  it('opens the card with a number that keeps the node from being saved, and focuses it', async () => {
    const { user, save } = open(TWO_NEIGHBORS);
    await user.clear(card('Neighbor 10.0.0.3').getByRole('textbox', { name: 'Remote AS', hidden: true }));
    await user.click(title('BGP'));
    expect(isOpen('BGP')).toBe(false);
    expect(await save()).toBeUndefined();
    await waitFor(() => {
      expect(isOpen('BGP')).toBe(true);
    });
    expect(screen.getAllByText('1 error', { selector: 'summary *' })).toHaveLength(1);
    await waitFor(() => {
      expect(
        card('Neighbor 10.0.0.3').getByRole('textbox', { name: 'Remote AS', hidden: true }).matches(':focus'),
      ).toBe(true);
    });
  });

  it('counts the errors of a tunnel on its section', async () => {
    const { user, save } = open({
      router: true,
      vpn: {
        listenPort: 51820,
        address: '10.99.0.1/24',
        privateKey: 'k',
        peers: [{ publicKey: 'PUB', allowedIps: '10.99.0.2/32', persistentKeepalive: 25 }],
      },
    });
    await user.type(box('Keepalive (s), row 1'), 's');
    await user.clear(box('Listen port'));
    expect(await save()).toBeUndefined();
    expect(screen.getByText('2 errors', { selector: 'summary *' })).toBeTruthy();
  });

  it('keeps a card its error opened open while the error is corrected', async () => {
    const { user } = open({
      router: true,
      routing: { ospf: { interfaces: [{ iface: 'eth1', area: '0' }] } },
    });
    const cost = box('Cost, row 1');
    await user.type(cost, 'x');
    await user.tab();
    await user.clear(cost);
    expect(cost.getAttribute('aria-invalid')).toBeNull();
    expect(isOpen('OSPF')).toBe(true);
  });

  it('shows no script while a field is wrong', async () => {
    const { user, networkScript } = open({
      router: true,
      routing: { ospf: { interfaces: [{ iface: 'eth1', area: '0' }], auth: { keyId: 7, key: 'k' } } },
    });
    await user.clear(box('Key ID'));
    await user.type(box('Key ID'), '999');
    await user.click(button('View script'));
    expect(networkScript).not.toHaveBeenCalled();
    expect(screen.getByText('Enter a whole number from 1 to 255.')).toBeTruthy();
  });

  it('shows the wrong port of the one rule that made a switch route', async () => {
    const { user, save } = open({ dnat: [{ port: 80, destIp: '10.0.0.2', destPort: 80 }] });
    await user.type(box('Port, row 1'), 'x');
    expect(await save()).toBeUndefined();
    expect(box('Port, row 1').getAttribute('aria-invalid')).toBe('true');
  });

  it('gives a switch too its extra shell commands', async () => {
    const { user, save } = open({ customLines: ['true'] });
    await user.click(
      table(/^Extra shell commands/).getByRole('button', { name: 'Add command', hidden: true }),
    );
    await user.type(
      table(/^Extra shell commands/).getByRole('textbox', { name: /2/, hidden: true }),
      'ip route add blackhole 10.99.0.0/16',
    );
    expect((await save())?.networkDevice?.customLines).toEqual([
      'true',
      'ip route add blackhole 10.99.0.0/16',
    ]);
  });

  it('says what a half-filled rule lacks, and saves without the empty ones', async () => {
    const { user, save } = open({ router: true, routes: [{ destination: '10.1.0.0/16', via: '10.0.0.1' }] });
    await user.click(button('Add route'));
    await user.click(button('Add mirror'));
    await user.selectOptions(choice('To, row 1'), 'eth3');
    await user.click(button('Add limit'));
    expect(await save()).toBeUndefined();
    expect(screen.getByText('Row 1, Rate: Enter a value.')).toBeTruthy();
    await user.type(box('Rate, row 1'), '1mbit');
    const device = (await save())?.networkDevice;
    expect(device?.routes).toHaveLength(1);
    expect(device?.rateLimit).toMatchObject([{ iface: 'eth1', rate: '1mbit' }]);
  });

  it('keeps the sections of the role it opened with when the last rule of them goes', async () => {
    const { user } = open({
      routing: { ospf: { interfaces: [{ iface: 'eth1', area: '0' }] } },
      logDrops: true,
    });
    await user.click(button('Remove OSPF'));
    await user.click(screen.getByRole('checkbox', { name: 'Log dropped packets', hidden: true }));
    expect(button('Add protocol')).toBeTruthy();
    expect(title('Routing')).toBeTruthy();
    expect(title('Filtering')).toBeTruthy();
  });

  it('gives a protocol added back everything it had', async () => {
    const { user, save } = open(TWO_NEIGHBORS);
    await user.type(
      card('Neighbor 10.0.0.3').getByRole('textbox', { name: /^Prefix limit/, hidden: true }),
      '9',
    );
    await user.click(button('Remove BGP'));
    await addProtocol(user, 'BGP');
    const bgp = (await save())?.networkDevice?.routing?.bgp;
    expect(bgp?.asn).toBe(1);
    expect(bgp?.neighbors).toMatchObject([
      { address: '10.0.0.2', remoteAsn: 2, password: 'first' },
      { address: '10.0.0.3', remoteAsn: 3, maxPrefix: 9 },
    ]);
  });

  it('asks for a row of a protocol that has none, on its Add button', async () => {
    const { user, save } = open({ router: true });
    await addProtocol(user, 'OSPF');
    expect(await save()).toBeUndefined();
    expect(screen.getByText('Add at least one interface.')).toBeTruthy();
    await waitFor(() => {
      expect(button('Add interface').matches(':focus')).toBe(true);
    });
  });

  it('asks for a neighbor, then for what it lacks', async () => {
    const { user, save } = open({ router: true });
    await addProtocol(user, 'BGP');
    await user.type(box('AS number'), '1');
    expect(await save()).toBeUndefined();
    expect(screen.getByText('Add at least one neighbor.')).toBeTruthy();
    await waitFor(() => {
      expect(button('Add neighbor').matches(':focus')).toBe(true);
    });
    await user.click(button('Add neighbor'));
    expect(screen.queryByText('Add at least one neighbor.')).toBeNull();
    expect(box('Neighbor address').getAttribute('aria-invalid')).toBe('true');
  });

  it('moves focus to a neighbor just added, and to the Add buttons after a removal', async () => {
    const { user } = open(TWO_NEIGHBORS);
    const focused = async (element: () => HTMLElement) => {
      await waitFor(() => {
        expect(element().matches(':focus')).toBe(true);
      });
    };
    await user.click(button('Add neighbor'));
    await focused(() =>
      card('New neighbor').getByRole('textbox', { name: 'Neighbor address', hidden: true }),
    );
    await user.click(button('Remove 10.0.0.2'));
    await focused(() => button('Add neighbor'));
    await user.click(button('Remove BGP'));
    await focused(() => button('Add protocol'));
  });
});
