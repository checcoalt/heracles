import { describe, expect, it } from 'vitest';
import type { NodeInterface } from '../topology/types';
import { mergeInterfaces } from './mergeInterfaces';

const eth = (name: string, more: Partial<NodeInterface> = {}): NodeInterface => ({
  name,
  medium: 'ethernet',
  edge: 'top',
  ...more,
});
const BASE = [eth('eth1'), eth('eth2', { address: '10.0.0.2/24' })];

describe('mergeInterfaces', () => {
  it('keeps what each side added and changed, mine after theirs', () => {
    const mine = [
      eth('eth1', { address: '10.0.0.1/24' }),
      eth('eth2', { address: '10.0.0.2/24' }),
      eth('eth3'),
    ];
    const theirs = [eth('eth1', { edge: 'left' }), eth('eth2', { address: '10.0.0.9/24' }), eth('can0')];
    expect(mergeInterfaces(BASE, mine, theirs)).toEqual([
      eth('eth1', { address: '10.0.0.1/24', edge: 'left' }),
      eth('eth2', { address: '10.0.0.9/24' }),
      eth('can0'),
      eth('eth3'),
    ]);
  });

  it('takes mine on the same field, and a field I emptied stays empty', () => {
    const mine = [eth('eth1', { edge: 'right' }), eth('eth2')];
    const theirs = [eth('eth1', { edge: 'left' }), eth('eth2', { address: '10.0.0.2/24', edge: 'left' })];
    expect(mergeInterfaces(BASE, mine, theirs)).toEqual([
      eth('eth1', { edge: 'right' }),
      eth('eth2', { edge: 'left' }),
    ]);
  });

  it('takes away what one side removed and the other left alone, and keeps what the other changed', () => {
    const [eth1, eth2] = BASE;
    if (!eth1 || !eth2) throw new Error('no base');
    expect(mergeInterfaces(BASE, [eth1], BASE)).toEqual([eth1]);
    expect(mergeInterfaces(BASE, BASE, [eth2])).toEqual([eth2]);
    const changed = eth('eth2', { address: '10.0.0.7/24' });
    expect(mergeInterfaces(BASE, [eth1], [eth1, changed])).toEqual([eth1, changed]);
    expect(mergeInterfaces(BASE, [eth1, changed], [eth1])).toEqual([eth1, changed]);
  });

  it('keeps the order of the side that changed the list when the other did not', () => {
    const [eth1, eth2] = BASE;
    if (!eth1 || !eth2) throw new Error('no base');
    const theirs = [{ ...eth1, name: 'lan' }, eth2];
    expect(mergeInterfaces(BASE, BASE, theirs)).toEqual(theirs);
    expect(mergeInterfaces(BASE, theirs, BASE)).toEqual(theirs);
  });

  it('follows a rename on one side into the changes of the other, in the order there is now', () => {
    const [eth1, eth2] = BASE;
    if (!eth1 || !eth2) throw new Error('no base');
    const mine = [{ ...eth1, name: 'lan' }, eth2];
    const theirs = [{ ...eth1, edge: 'left' as const }, { ...eth2, name: 'wan' }, eth('eth3')];
    expect(mergeInterfaces(BASE, mine, theirs)).toEqual([
      eth('lan', { edge: 'left' }),
      { ...eth2, name: 'wan' },
      eth('eth3'),
    ]);
  });

  it('keeps the name of one renamed to a name that is taken meanwhile', () => {
    const [eth1, eth2] = BASE;
    if (!eth1 || !eth2) throw new Error('no base');
    const mine = [{ ...eth1, name: 'lan', address: '10.0.0.1/24' }, eth2];
    expect(mergeInterfaces(BASE, mine, [...BASE, eth('lan')])).toEqual([
      eth('eth1', { address: '10.0.0.1/24' }),
      eth2,
      eth('lan'),
    ]);
  });

  it('keeps the name of one renamed here and removed there, when its new name is taken', () => {
    const [eth1, eth2] = BASE;
    if (!eth1 || !eth2) throw new Error('no base');
    const mine = [{ ...eth1, name: 'lan' }, eth2];
    const names = mergeInterfaces(BASE, mine, [eth2, eth('lan'), eth('eth3')]).map((i) => i.name);
    expect(names).toEqual([eth2.name, 'lan', 'eth3', eth1.name]);
  });
});
