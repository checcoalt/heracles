import { describe, expect, it } from 'vitest';
import { ActivityIcon } from '../../../icons';
import { withConfig } from '../config/sampleConfig';
import type { LibraryType } from '../types';
import { busFromType, isBusType, occupiedRects, usageByType } from './editorData';
import {
  addBus,
  busNameError,
  conditioningErrors,
  findLink,
  isConditioned,
  linkAt,
  linkKey,
  linkLabel,
  removeBus,
  removeLink,
  renameBus,
  setBusBitrate,
  setConditioning,
  syncTaps,
} from './links';
import { SAMPLE_MODEL } from './sampleModel';

const first = SAMPLE_MODEL.links[0];
if (!first) throw new Error('the sample has no link');
const key = linkKey(first);
const iface = (node: string, name: string) =>
  SAMPLE_MODEL.nodes.find((n) => n.node.name === node)?.node.interfaces.find((i) => i.name === name);

describe('links', () => {
  it('names a link by its two ends', () => {
    expect(linkLabel(first, 'ethernet')).toBe(
      `Ethernet, ${first.a.node} ${first.a.iface} to ${first.b.node} ${first.b.iface}`,
    );
    expect(findLink(SAMPLE_MODEL, key)).toBe(first);
    expect(linkAt(SAMPLE_MODEL, first.b.node, first.b.iface)).toBe(first);
  });

  it('removes a link and frees both of its interfaces', () => {
    expect(iface(first.a.node, first.a.iface)?.linkedTo).toBeDefined();
    const after = removeLink(SAMPLE_MODEL, key);
    expect(findLink(after, key)).toBeUndefined();
    const freed = (node: string, name: string) =>
      after.nodes.find((n) => n.node.name === node)?.node.interfaces.find((i) => i.name === name);
    expect(freed(first.a.node, first.a.iface)?.linkedTo).toBeUndefined();
    expect(freed(first.b.node, first.b.iface)?.linkedTo).toBeUndefined();
    expect(after.links).toHaveLength(SAMPLE_MODEL.links.length - 1);
  });

  it('keeps only the set fields of a conditioning', () => {
    const after = setConditioning(SAMPLE_MODEL, key, { delayMs: 20 }, {});
    expect(findLink(after, key)?.aToB).toEqual({ delayMs: 20 });
    expect(isConditioned(findLink(after, key)?.aToB)).toBe(true);
    expect(isConditioned(findLink(after, key)?.bToA)).toBe(false);
  });

  it('refuses jitter without a delay', () => {
    expect(conditioningErrors({ jitterMs: 5 })).toEqual({ jitterMs: 'Jitter needs a delay.' });
    expect(conditioningErrors({ jitterMs: 5, delayMs: 20 })).toEqual({});
  });

  it('renames a bus and moves its bitrate, members following', () => {
    const bus = SAMPLE_MODEL.buses[0];
    if (!bus) throw new Error('the sample has no bus');
    const after = renameBus(setBusBitrate(SAMPLE_MODEL, bus.name, '1 Mbit/s'), bus.name, 'can-b');
    expect(after.buses[0]).toMatchObject({ name: 'can-b', bitrate: '1 Mbit/s' });
    const members = after.nodes.flatMap((n) => n.node.interfaces.filter((i) => i.medium === 'can' && i.bus));
    expect(members.every((i) => i.bus === 'can-b' && i.bitrate === '1 Mbit/s')).toBe(true);
  });

  it('checks a bus name', () => {
    const bus = SAMPLE_MODEL.buses[0]?.name ?? '';
    expect(busNameError(SAMPLE_MODEL, bus, bus)).toBeUndefined();
    expect(busNameError(SAMPLE_MODEL, bus, '')).toBe('Enter a name.');
    expect(busNameError(SAMPLE_MODEL, bus, 'Can A')).toMatch(/lowercase/);
    expect(busNameError(SAMPLE_MODEL, bus, 'plc-1')).toBe('A node is already named plc-1.');
  });

  it('adds a bus with no members, and removes it leaving its members untapped', () => {
    const added = addBus(SAMPLE_MODEL, busFromType('can-bus-1', [100, 600]));
    expect(added.buses.at(-1)).toEqual({ name: 'can-bus-1', x: 100, y: 600, width: 240, taps: [] });
    expect(added.nodes).toBe(SAMPLE_MODEL.nodes);
    const bus = SAMPLE_MODEL.buses[0]?.name ?? '';
    const removed = removeBus(added, bus);
    expect(removed.buses.map((b) => b.name)).toEqual(['can-bus-1']);
    const can = removed.nodes.flatMap((n) => n.node.interfaces.filter((i) => i.medium === 'can'));
    expect(can.length).toBeGreaterThan(0);
    expect(can.every((i) => i.bus === undefined)).toBe(true);
  });

  it('reads a node bus taps from its CAN interfaces, keeping the order of the others', () => {
    const added = addBus(SAMPLE_MODEL, busFromType('can-b', [0, 0]));
    const moved = {
      ...added,
      nodes: added.nodes.map((n) =>
        n.node.name === 'plc-1'
          ? {
              ...n,
              node: {
                ...n.node,
                interfaces: n.node.interfaces.map((i) => (i.medium === 'can' ? { ...i, bus: 'can-b' } : i)),
              },
            }
          : n,
      ),
    };
    const after = syncTaps(moved, 'plc-1');
    expect(after.buses[0]?.taps).toEqual([{ node: 'ecu-1', iface: 'can0' }]);
    expect(after.buses[1]?.taps).toEqual([{ node: 'plc-1', iface: 'can0' }]);
    expect(syncTaps(SAMPLE_MODEL, 'plc-1').buses).toEqual(SAMPLE_MODEL.buses);
  });

  it('counts buses for bus types and keeps new items off them', () => {
    const can: LibraryType = withConfig({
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
