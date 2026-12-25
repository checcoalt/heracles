import { describe, expect, it } from 'vitest';
import { filterNodeTypes } from './filterNodeTypes';
import { SAMPLE_NODE_TYPES } from '../../features/nodeTypes/sampleNodeTypes';

const all = { search: '', runtime: '' as const, category: 'any' };

describe('filterNodeTypes', () => {
  it('sorts by name and filters by runtime and function', () => {
    const names = filterNodeTypes(SAMPLE_NODE_TYPES, all).map((t) => t.name);
    expect(names).toEqual([...names].sort((a, b) => a.localeCompare(b)));
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, runtime: 'image' })).toHaveLength(3);
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, category: 'control' }).map((t) => t.id)).toEqual([
      'rtems',
      'zephyr',
    ]);
  });
  it('selects the types without a category', () => {
    const [first] = SAMPLE_NODE_TYPES;
    if (!first) throw new Error('no sample');
    const own = { ...first, id: 'own', category: '' };
    expect(filterNodeTypes([...SAMPLE_NODE_TYPES, own], { ...all, category: '' })).toEqual([own]);
  });
  it('keeps a type that cannot be used, whose runtime and function are unknown', () => {
    const [first] = SAMPLE_NODE_TYPES;
    if (!first) throw new Error('no sample');
    const broken = { ...first, category: '', loadError: 'unknown runtime' };
    expect(filterNodeTypes([broken], { search: '', runtime: 'vm', category: 'control' })).toEqual([broken]);
  });
  it('searches every word in names, ids and descriptions', () => {
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, search: 'ssh brute' }).map((t) => t.id)).toEqual([
      'weak-ssh-host',
    ]);
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, search: 'mikrotik_chr' })).toHaveLength(1);
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, search: 'nothing' })).toHaveLength(0);
  });
});
