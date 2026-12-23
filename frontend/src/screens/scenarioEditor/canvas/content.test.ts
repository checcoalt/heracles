import { describe, expect, it } from 'vitest';
import { CpuIcon } from '../../../icons';
import type { Drawing } from '../drawings/types';
import type { PlacedNode } from '../topology/TopologyScene';
import { withConfig } from '../config/sampleConfig';
import type { TopologyNodeData } from '../topology/types';
import { busTaps } from '../topology/wiring';
import { copy, freeName, paste, pasteMessage } from './clipboard';
import { addressOf, formatIp, nextFreeAddress, parseCidr } from './ipv4';
import { SAMPLE_MODEL } from './sampleModel';
import { linkTarget, nextIfaceName, targetNote } from './linking';
import type { CanvasModel } from './model';

const plc = (name: string, address: string): TopologyNodeData =>
  withConfig({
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

  it('keeps a copy on its CAN bus, and off a bus the scenario does not have', () => {
    const clip = copy(SAMPLE_MODEL, 'swat-s1', ['ecu-1'], []);
    const here = paste(SAMPLE_MODEL, clip, 40, 40).content;
    expect(busTaps(here.nodes, 'can-a').map((t) => t.node)).toEqual(['plc-1', 'ecu-1', 'ecu-2']);
    expect(paste(content, clip, 0, 0).content.nodes.at(-1)?.node.interfaces[0]?.bus).toBeUndefined();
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

  it('ends on a free port, a new interface, or says why not', () => {
    const hmi = placed(plc('hmi-1', '10.10.0.21/24'));
    const links = [{ a: { node: 'plc-1', iface: 'eth1' }, b: { node: 'hmi-1', iface: 'eth1' } }];
    expect(linkTarget('plc-1', 'ethernet', hmi, links)).toEqual({
      node: 'hmi-1',
      ok: true,
      iface: 'eth2',
      isNew: false,
    });
    const full = placed({
      ...plc('sw-1', ''),
      interfaces: [{ name: 'eth1', medium: 'ethernet', edge: 'top' }],
    });
    const taken = [{ a: { node: 'sw-1', iface: 'eth1' }, b: { node: 'x', iface: 'eth1' } }];
    expect(targetNote(linkTarget('plc-1', 'ethernet', full, taken))).toBe('new eth2');
    expect(targetNote(linkTarget('plc-1', 'ethernet', { ...full, runtime: 'hardware' }, taken))).toBe(
      'no free port',
    );
    expect(targetNote(linkTarget('ap-1', 'wifi', { ...hmi, runtime: 'vm' }, links))).toBe('no Wi-Fi');
    expect(targetNote(linkTarget('hmi-1', 'ethernet', hmi, links))).toBe('the same node');
  });
});
