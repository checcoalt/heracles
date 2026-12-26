import { create } from '@bufbuild/protobuf';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { describe, expect, it } from 'vitest';
import { CpuIcon } from '../../../icons';
import type { Drawing } from '../drawings/types';
import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import { withWire } from '../config/sampleConfig';
import type { NodeInterface, TopologyNodeData } from '../topology/types';
import { copy, freeName, paste, pasteMessage } from './clipboard';
import { addressOf, formatIp, nextFreeAddress, parseCidr } from './ipv4';
import { SAMPLE_MODEL } from './sampleModel';
import { linkBetween, linkEnds, linkTarget, nextIfaceName, type LinkTarget } from './linking';
import type { CanvasModel } from './model';
import { saveNodeData } from './rename';

const plc = (name: string, address: string): TopologyNodeData =>
  withWire({
    name,
    type: 'OpenPLC',
    category: 'control',
    icon: CpuIcon,
    interfaces: [
      { name: 'eth1', medium: 'ethernet', edge: 'top', address },
      { name: 'eth2', medium: 'ethernet', edge: 'top' },
    ],
  });
const placed = (node: TopologyNodeData, x = 0, y = 0): PlacedNode => ({ node, x, y });

describe('ipv4', () => {
  it('parses and formats CIDR addresses, refusing invalid ones', () => {
    expect(parseCidr('10.10.0.11/24')).toEqual({ ip: 168427531, prefix: 24 });
    expect(formatIp(168427531)).toBe('10.10.0.11');
    expect(parseCidr('10.10.0.300/24')).toBeUndefined();
    expect(parseCidr('10.10.0.1')).toBeUndefined();
    expect(addressOf('192.168.1.5/16')).toBe('192.168.1.5');
    expect(addressOf(undefined)).toBeUndefined();
  });

  it('finds the next free host in the subnet, wrapping and skipping network and broadcast', () => {
    expect(nextFreeAddress('10.10.0.11/24', new Set(['10.10.0.11', '10.10.0.12']))).toBe('10.10.0.13/24');
    expect(nextFreeAddress('10.10.0.254/24', new Set(['10.10.0.254']))).toBe('10.10.0.1/24');
    expect(nextFreeAddress('10.0.0.1/30', new Set(['10.0.0.1', '10.0.0.2']))).toBeUndefined();
  });
});

describe('copy and paste', () => {
  const content: CanvasModel = {
    buses: [],
    nodes: [
      placed(plc('plc-1', '10.10.0.11/24'), 40, 60),
      placed(plc('hmi-1', '10.10.0.21/24'), 300, 60),
      placed(plc('sw-1', '10.10.0.1/24'), 600, 60),
    ],
    links: [
      { a: { node: 'plc-1', iface: 'eth1' }, b: { node: 'hmi-1', iface: 'eth1' }, aToB: { delayMs: 20 } },
    ],
    drawings: [
      { id: 'n', kind: 'note', color: 'neutral', text: 'x', x: 40, y: 200, width: 100, height: 60 },
      {
        id: 'f',
        kind: 'flow',
        color: 'red',
        label: '',
        from: { node: 'sw-1', side: 'left' },
        to: { x: 0, y: 0 },
      },
    ] as Drawing[],
  };

  it('copies the links between copied nodes and drops flows tied to nodes left behind', () => {
    const clip = copy(content, 'swat-s1', ['plc-1', 'hmi-1'], ['n', 'f']);
    expect(clip.links).toHaveLength(1);
    expect(clip.drawings.map((d) => d.id)).toEqual(['n']);
    expect(copy(content, 'swat-s1', ['plc-1'], []).links).toEqual([]);
  });

  it('copies a bus with those of its members that are copied, as a link with its two ends', () => {
    const one = copy(SAMPLE_MODEL, 'swat-s1', ['ecu-1'], []);
    expect(one.buses).toEqual([]);
    expect(paste(SAMPLE_MODEL, one, 40, 40).content.buses).toEqual(SAMPLE_MODEL.buses);

    const [plcNode, ecuNode, rest] = [
      SAMPLE_MODEL.nodes.find((n) => n.node.name === 'plc-1'),
      SAMPLE_MODEL.nodes.find((n) => n.node.name === 'ecu-1'),
      SAMPLE_MODEL.nodes.find((n) => n.node.name === 'hmi-1'),
    ];
    if (!plcNode || !ecuNode || !rest) throw new Error('the sample lacks a node');
    const wire = create(NodeSchema, {
      runtime: 'image',
      protocols: [{ protocol: 'canopen', role: 'slave', config: { bus: 'can-a', node_id: '5' } }],
    });
    const from = {
      ...SAMPLE_MODEL,
      nodes: [plcNode, { ...ecuNode, node: { ...ecuNode.node, wire } }, rest],
      buses: SAMPLE_MODEL.buses.map((b) => ({
        ...b,
        members: [...b.members, { node: 'hmi-1', iface: 'can0' }],
      })),
    };
    const { content: here } = paste(from, copy(from, 'swat-s1', ['plc-1', 'ecu-1'], []), 40, 60);
    const [was, bus] = here.buses;
    expect(here.buses).toHaveLength(2);
    expect(bus).toMatchObject({
      name: 'can-a-2',
      bitrate: 500_000,
      x: (was?.x ?? 0) + 40,
      y: (was?.y ?? 0) + 60,
    });
    expect(bus?.id).not.toBe(was?.id);
    expect(bus?.members).toEqual([
      { node: 'plc-2', iface: 'can0' },
      { node: 'ecu-2', iface: 'can0' },
    ]);
    // Its settings name the bus pasted with it.
    expect(here.nodes.at(-1)?.node.wire.protocols[0]?.config.bus).toBe('can-a-2');
  });

  it('names copies with the lowest free number', () => {
    expect(freeName('plc-1', new Set(['plc-1', 'plc-2']))).toBe('plc-3');
    expect(freeName('historian', new Set(['historian']))).toBe('historian-2');
  });

  it('pastes with free names and addresses, relinking the copies to each other', () => {
    const clip = copy(content, 'swat-s1', ['plc-1', 'hmi-1'], ['n']);
    const { content: next, report, pasted } = paste(content, clip, 40, 40);
    expect(pasted.nodes).toEqual(['plc-2', 'hmi-2']);
    const plc2 = next.nodes.find((n) => n.node.name === 'plc-2');
    expect(plc2).toMatchObject({ x: 80, y: 100 });
    expect(plc2?.node.interfaces[0]).toMatchObject({ address: '10.10.0.12/24' });
    expect(next.links.at(-1)).toEqual({
      a: { node: 'plc-2', iface: 'eth1' },
      b: { node: 'hmi-2', iface: 'eth1' },
      aToB: { delayMs: 20 },
    });
    expect(report.readdressed).toEqual([
      { node: 'plc-2', address: '10.10.0.12' },
      { node: 'hmi-2', address: '10.10.0.22' },
    ]);
    expect(next.drawings.at(-1)).toMatchObject({ kind: 'note', x: 80, y: 240 });
    expect(pasteMessage(clip, report, 'swat-s1')).toBe(
      'Pasted 2 nodes and 1 drawing. plc-2 got 10.10.0.12, hmi-2 got 10.10.0.22.',
    );
    expect(
      pasteMessage(
        { ...clip, source: 'swat-s2', drawings: [] },
        { renamed: new Map(), readdressed: [] },
        'swat-s1',
      ),
    ).toBe('Pasted 2 nodes from swat-s2.');
  });
});

describe('linking', () => {
  it('names new interfaces with the lowest free number per medium', () => {
    expect(nextIfaceName(plc('a', '').interfaces, 'ethernet')).toBe('eth3');
    expect(nextIfaceName([], 'wifi')).toBe('wlan0');
    expect(nextIfaceName([], 'can')).toBe('can0');
  });

  /** A node with one Wi-Fi interface, on the network "plant" unless told otherwise; a station has no channel. */
  const radio = (name: string, change: Partial<NodeInterface>): PlacedNode =>
    placed({
      ...plc(name, ''),
      interfaces: [
        {
          name: 'wlan0',
          medium: 'wifi',
          edge: 'top',
          ssid: 'plant',
          ...(change.role !== 'station' && { frequencyMhz: 2437 }),
          security: 'wpa2-psk',
          passphrase: 'plant-secret',
          ...change,
        },
      ],
    });
  const onRuntime = (n: PlacedNode, runtime: string): PlacedNode => ({
    ...n,
    node: { ...n.node, wire: create(NodeSchema, { runtime }) },
  });
  const wire = (a: string, b: string, iface = 'eth1'): SceneLink => ({
    a: { node: a, iface },
    b: { node: b, iface },
  });
  /** Where a link from `from`'s port ends on `to`, with these links drawn. */
  const target = (from: PlacedNode, iface: string, to: PlacedNode, links: SceneLink[] = []) =>
    linkTarget(
      { nodes: [from, to], links },
      { node: from.node.name, iface, medium: iface.startsWith('wlan') ? 'wifi' : 'ethernet' },
      to,
    );

  /** The two ends of a link, or why there is none. */
  const said = (t: LinkTarget) => (t.ok ? linkEnds(t) : t.reason);

  it('ends on a free port, a new interface, or says why not', () => {
    const plc1 = placed(plc('plc-1', '10.10.0.11/24'));
    const hmi = placed(plc('hmi-1', '10.10.0.21/24'));
    const cabled = [wire('sw-1', 'hmi-1')];
    expect(target(plc1, 'eth2', hmi, cabled)).toMatchObject({
      ok: true,
      end: { name: 'eth2' },
      isNew: false,
    });
    const full = placed({
      ...plc('sw-1', ''),
      interfaces: [{ name: 'eth1', medium: 'ethernet', edge: 'top' }],
    });
    expect(said(target(plc1, 'eth2', full, cabled))).toBe('eth2 to new eth2');
    const device = placed({ ...plc('device-1', ''), interfaces: [] });
    expect(said(target(plc1, 'eth2', onRuntime(device, 'hardware')))).toBe('eth2 to new eth1');
    for (const runtime of ['vm', 'hardware'])
      expect(said(target(radio('ap-1', {}), 'wlan0', onRuntime(hmi, runtime)))).toBe('no Wi-Fi');
    expect(said(target(hmi, 'eth1', hmi))).toBe('the same node');
  });

  it('starts from the first free port that reaches the other node, else from a new Ethernet one', () => {
    const plc1 = placed(plc('plc-1', ''));
    const hmi = placed(plc('hmi-1', ''));
    const eth = (name: string): NodeInterface => ({ name, medium: 'ethernet', edge: 'top' });
    const withEth = (n: PlacedNode): PlacedNode => ({
      ...n,
      node: { ...n.node, interfaces: [...n.node.interfaces, eth('eth1')] },
    });
    const ap = withEth(radio('ap-1', {}));
    const station = radio('flow-1', { role: 'station' });
    const mesh = radio('m-1', { role: 'mesh' });
    const between = (from: PlacedNode, to: PlacedNode, links: SceneLink[] = []) =>
      said(linkBetween({ nodes: [from, to], links }, from, to));
    expect(between(plc1, hmi, [wire('sw-1', 'plc-1')])).toBe('eth2 to eth1');
    expect(between(plc1, hmi, [wire('sw-1', 'plc-1'), wire('sw-1', 'plc-1', 'eth2')])).toBe(
      'new eth3 to eth1',
    );
    expect(between(ap, station)).toBe('wlan0 to wlan0');
    expect(between(ap, hmi)).toBe('eth1 to eth1');
    expect(between(ap, hmi, [wire('sw-1', 'ap-1')])).toBe('new eth2 to eth1');
    expect(between(mesh, hmi)).toBe('new eth1 to eth1');
    expect(between(mesh, radio('m-2', { role: 'mesh' }))).toBe('wlan0 to wlan0');
    expect(between(radio('mon', { role: 'monitor' }), hmi)).toBe('new eth1 to eth1');
  });

  it.each([
    ['right', 'left', 600, 100],
    ['left', 'right', -600, 100],
    ['bottom', 'top', 300, 300],
    ['top', 'bottom', 300, -300],
  ] as const)('gives both ends the port they lack, on the edges that face: %s and %s', (near, far, x, y) => {
    const bare = (name: string) => ({ ...plc(name, ''), interfaces: [] });
    expect(target(placed(bare('a')), 'eth1', placed(bare('b'), x, y))).toMatchObject({
      ok: true,
      start: { name: 'eth1', medium: 'ethernet', edge: near },
      end: { name: 'eth1', medium: 'ethernet', edge: far },
      isNew: true,
    });
  });

  it('draws no second cable from a port', () => {
    const [a, b] = [placed(plc('plc-1', '')), placed(plc('hmi-1', ''))];
    expect(said(target(a, 'eth1', b, [wire('plc-1', 'sw-1')]))).toBe('eth1 is linked already');
  });

  it('pairs an access point with stations, which take its network', () => {
    const ap = radio('ap-1', {});
    const lost = radio('flow-1', { role: 'station', ssid: 'other', security: 'open' });
    const joins = { ssid: 'plant', security: 'wpa2-psk', passphrase: 'plant-secret' };
    const taken = [wire('ap-1', 'flow-9', 'wlan0')];
    // The access point serves another station already: it still takes one more.
    expect(target(ap, 'wlan0', lost, taken)).toMatchObject({ isNew: false, end: joins });
    expect(target(lost, 'wlan0', ap, taken)).toMatchObject({ isNew: false, start: joins });
    expect(target(ap, 'wlan0', placed(plc('plc-1', '')))).toMatchObject({
      isNew: true,
      end: { name: 'wlan0', role: 'station', ...joins },
    });
    // A station gives a node without a radio an access point, on a channel of its own.
    expect(target(radio('flow-1', { role: 'station' }), 'wlan0', placed(plc('plc-1', '')))).toMatchObject({
      isNew: true,
      end: { name: 'wlan0', role: 'ap', frequencyMhz: 2412, ...joins },
    });
    // Two access points never share a link: the other one grows a station.
    expect(target(ap, 'wlan0', radio('ap-2', {}))).toMatchObject({ isNew: true, end: { role: 'station' } });
  });

  it('refuses a Wi-Fi link the backend would refuse', () => {
    const other = placed(plc('plc-1', ''));
    const enterprise = radio('ap-1', {
      security: 'wpa2-enterprise',
      enterprise: { radius: '10.0.0.5:1812', eap: 'tls', identity: '' },
      radiusSecret: 's3cret',
    });
    expect(said(target(enterprise, 'wlan0', other))).toMatch(/its own credentials/);
    expect(said(target(radio('ap-1', { ssid: '' }), 'wlan0', other))).toBe('configure ap-1 wlan0 first');
    expect(said(target(radio('ap-1', { hostRadio: 'wlp2s0' }), 'wlan0', other))).toMatch(/real radio/);
    expect(said(target(radio('mon', { role: 'monitor' }), 'wlan0', other))).toMatch(/only captures/);
  });

  it('keeps the linked stations and the whole mesh on a network that changed', () => {
    const links = [wire('ap-1', 'flow-1', 'wlan0'), wire('m-2', 'm-1', 'wlan0'), wire('m-2', 'm-3', 'wlan0')];
    const mesh = (name: string) => radio(name, { role: 'mesh' });
    const model: CanvasModel = {
      nodes: [
        radio('ap-1', {}),
        radio('flow-1', { role: 'station', passphrase: 'wrong-on-purpose' }),
        radio('flow-2', { role: 'station' }),
        mesh('m-1'),
        mesh('m-2'),
        mesh('m-3'),
      ],
      links,
      buses: [],
      drawings: [],
    };
    const change = (name: string, to: Partial<NodeInterface>) => {
      const node = model.nodes.find((n) => n.node.name === name)?.node;
      if (!node) throw new Error(`no ${name}`);
      const next = saveNodeData(model, name, {
        ...node,
        interfaces: node.interfaces.map((i) => ({ ...i, ...to })),
      });
      return (of: string) => next.nodes.find((n) => n.node.name === of)?.node.interfaces[0];
    };
    const ap = change('ap-1', { ssid: 'new', frequencyMhz: 5180, security: 'wpa3-sae' });
    expect(ap('flow-1')).toMatchObject({
      ssid: 'new',
      security: 'wpa3-sae',
      passphrase: 'wrong-on-purpose',
    });
    expect(ap('flow-2')?.ssid).toBe('plant');
    expect(change('m-1', { ssid: 'far', frequencyMhz: 5180 })('m-3')).toMatchObject({
      ssid: 'far',
      frequencyMhz: 5180,
    });
  });
});
