import { describe, expect, it } from 'vitest';
import {
  busNameError,
  conditioningErrors,
  findLink,
  isConditioned,
  linkAt,
  linkKey,
  linkLabel,
  removeLink,
  renameBus,
  setBusBitrate,
  setConditioning,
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
  });
});
