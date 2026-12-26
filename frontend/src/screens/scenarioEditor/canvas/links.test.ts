import { describe, expect, it } from 'vitest';
import { ActivityIcon } from '../../../icons';
import { sampleType } from '../config/sampleConfig';
import type { LibraryType } from '../types';
import type { Drawing } from '../drawings/types';
import { busFromType, isBusType, occupiedRects, usageByType } from './editorData';
import {
  addBus,
  busNameError,
  conditioningErrors,
  findLink,
  linkAt,
  linkMarks,
  linkKey,
  linkLabel,
  removeBus,
  removeLink,
  removeNodes,
  renameBus,
  setBus,
  setConditioning,
} from './links';
import { busCandidates } from './linking';
import { SAMPLE_MODEL } from './sampleModel';
import type { SceneBus } from '../topology/TopologyScene';

const first = SAMPLE_MODEL.links[0];
if (!first) throw new Error('the sample has no link');
const key = linkKey(first);

describe('links', () => {
  it('names a link by its two ends', () => {
    expect(linkLabel(first, 'ethernet')).toBe(
      `Ethernet, ${first.a.node} ${first.a.iface} to ${first.b.node} ${first.b.iface}`,
    );
    expect(findLink(SAMPLE_MODEL, key)).toBe(first);
    expect(linkAt(SAMPLE_MODEL.links, first.b.node, first.b.iface)).toBe(first);
  });

  it('removes a link and frees both of its interfaces', () => {
    const after = removeLink(SAMPLE_MODEL, key);
    expect(linkAt(after.links, first.a.node, first.a.iface)).toBeUndefined();
    expect(linkAt(after.links, first.b.node, first.b.iface)).toBeUndefined();
    expect(after.nodes).toBe(SAMPLE_MODEL.nodes);
    expect(after.links).toHaveLength(SAMPLE_MODEL.links.length - 1);
  });

  it('keeps only the set fields of a conditioning', () => {
    const after = setConditioning(SAMPLE_MODEL, key, { delayMs: 20 }, {});
    expect(findLink(after, key)?.aToB).toEqual({ delayMs: 20 });
    expect(findLink(after, key)?.aToB).not.toEqual({});
    expect(findLink(after, key)?.bToA).toEqual({});
  });

  it('marks what the canvas conditions, and while it runs only what was deployed and what is in force', () => {
    const [a, b, c] = SAMPLE_MODEL.links;
    if (!a || !b || !c) throw new Error('the sample has three links');
    const ends = ({ a: from, b: to }: typeof a) => ({ a: from, b: to });
    const onCanvas = [{ ...ends(a), aToB: { delayMs: 20 } }, ends(b)];
    expect([...linkMarks(onCanvas, undefined)]).toEqual([[linkKey(a), 'conditioned']]);
    const live = [
      { deployed: ends(a), current: ends(a) },
      { deployed: ends(b), current: { ...ends(b), bToA: { lossPercent: 1 } } },
      { deployed: { ...ends(c), aToB: { delayMs: 5 } }, current: { ...ends(c), aToB: { delayMs: 5 } } },
    ];
    expect([...linkMarks(onCanvas, live)]).toEqual([
      [linkKey(b), 'altered'],
      [linkKey(c), 'conditioned'],
    ]);
  });

  it('refuses jitter without a delay', () => {
    expect(conditioningErrors({ jitterMs: 5 })).toEqual({ jitterMs: 'Jitter needs a delay.' });
    expect(conditioningErrors({ jitterMs: 5, delayMs: 20 })).toEqual({});
  });

  it('renames a bus and sets its bitrate, its members staying', () => {
    const [bus] = SAMPLE_MODEL.buses;
    if (!bus) throw new Error('the sample has no bus');
    const { members } = bus;
    const after = renameBus(setBus(SAMPLE_MODEL, 'can-a', { bitrate: 1_000_000, members }), 'can-a', 'can-b');
    expect(after.buses).toEqual([{ ...bus, name: 'can-b', bitrate: 1_000_000 }]);
  });

  it('makes the CAN interface a new member lacks, on the side of the bus, and leaves the others', () => {
    const [bus] = SAMPLE_MODEL.buses;
    const members = [...(bus?.members ?? []), { node: 'sw-1', iface: 'can0' }];
    const after = setBus(SAMPLE_MODEL, 'can-a', { bitrate: undefined, members });
    expect(after.buses[0]).toMatchObject({ members, bitrate: undefined });
    const ports = (m: typeof after, node: string) =>
      m.nodes.find((n) => n.node.name === node)?.node.interfaces;
    expect(ports(after, 'sw-1')?.at(-1)).toEqual({ name: 'can0', medium: 'can', edge: 'bottom' });
    for (const n of ['plc-1', 'ecu-1']) expect(ports(after, n)).toBe(ports(SAMPLE_MODEL, n));
  });

  it('offers a bus the free CAN interface of each node, or a new one, but for guests and members', () => {
    const [bus] = SAMPLE_MODEL.buses;
    if (!bus) throw new Error('the sample has no bus');
    const model = {
      ...SAMPLE_MODEL,
      buses: [bus, { ...bus, id: 'b', name: 'can-b', members: [] }],
      nodes: SAMPLE_MODEL.nodes.map((n) =>
        n.node.name === 'ecu-1'
          ? {
              ...n,
              node: {
                ...n.node,
                interfaces: [
                  ...n.node.interfaces,
                  { name: 'can1', medium: 'can' as const, edge: 'top' as const },
                ],
              },
            }
          : n,
      ),
    };
    const offered = (name: string, members: SceneBus['members']) =>
      busCandidates(model, name, members).map((c) => `${c.node} ${c.isNew ? 'new ' : ''}${c.iface}`);
    // can0 of plc-1 and of ecu-1 is on can-a; hmi-1 is a vm.
    expect(offered('can-b', [])).toEqual([
      'sw-1 new can0',
      'plc-1 new can1',
      'ap-1 new can0',
      'ecu-1 can1',
      'flow-3 new can0',
    ]);
    expect(offered('can-b', [{ node: 'ecu-1', iface: 'can1' }])).not.toContain('ecu-1 can1');
    // One taken off in the dialog is free again.
    expect(offered('can-a', [])).toContain('plc-1 can0');
  });

  it('checks a bus name', () => {
    const bus = SAMPLE_MODEL.buses[0]?.name ?? '';
    expect(busNameError(SAMPLE_MODEL, bus, bus)).toBeUndefined();
    expect(busNameError(SAMPLE_MODEL, bus, '')).toBe('Enter a name.');
    expect(busNameError(SAMPLE_MODEL, bus, 'Can A')).toMatch(/letter or a digit/);
    expect(busNameError(SAMPLE_MODEL, bus, 'CAN_1')).toBeUndefined();
    expect(busNameError(SAMPLE_MODEL, bus, 'plc-1')).toBe('A node is already named plc-1.');
  });

  it('adds a bus with no members, and removes it alone', () => {
    const added = addBus(SAMPLE_MODEL, busFromType('can-bus-1', [100, 600]));
    expect(added.buses.at(-1)).toMatchObject({ name: 'can-bus-1', x: 100, y: 600, width: 240 });
    const bus = SAMPLE_MODEL.buses[0]?.name ?? '';
    const removed = removeBus(added, bus);
    expect(removed.buses.map((b) => b.name)).toEqual(['can-bus-1']);
    expect(removed.nodes.map((n) => n.node.interfaces)).toEqual(added.nodes.map((n) => n.node.interfaces));
  });

  it('removes nodes with their links, bus ends and attached flows', () => {
    const flow = (id: string, node: string): Drawing => ({
      id,
      kind: 'flow',
      color: 'red',
      label: '',
      from: { node, side: 'left' },
      to: { x: 0, y: 0 },
    });
    const model = {
      ...SAMPLE_MODEL,
      drawings: [flow('gone', 'plc-1'), flow('kept', 'sw-1')],
    };
    const after = removeNodes(model, new Set(['plc-1']));
    expect(after.links.some((l) => l.a.node === 'plc-1' || l.b.node === 'plc-1')).toBe(false);
    expect(after.buses[0]?.members).toEqual([{ node: 'ecu-1', iface: 'can0' }]);
    expect(after.drawings.map((d) => d.id)).toEqual(['kept']);
  });

  it('counts buses for bus types and keeps new items off them', () => {
    const can: LibraryType = sampleType({
      id: 'can-bus',
      name: 'CAN Bus',
      category: 'field',
      icon: ActivityIcon,
      runtime: 'bus',
    });
    expect(isBusType(can)).toBe(true);
    const usage = usageByType(SAMPLE_MODEL, [can]);
    expect(usage['can-bus']).toEqual(SAMPLE_MODEL.buses.map((b) => b.name));
    const bus = SAMPLE_MODEL.buses[0];
    expect(occupiedRects(SAMPLE_MODEL)).toContainEqual({
      x: bus?.x,
      y: bus?.y,
      width: bus?.width,
      height: 40,
    });
  });
});
