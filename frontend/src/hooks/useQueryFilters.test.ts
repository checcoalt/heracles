import { describe, expect, it } from 'vitest';
import { joinList, readFilters, splitList, writeFilters } from './useQueryFilters';

const DEFAULTS = { q: '', state: '', sort: 'updated' };

describe('readFilters', () => {
  it('reads the keys it knows and keeps the defaults for the rest', () => {
    const params = new URLSearchParams('q=lab&other=1');
    expect(readFilters(params, DEFAULTS)).toEqual({ q: 'lab', state: '', sort: 'updated' });
  });

  it('falls back when a value is not allowed', () => {
    const params = new URLSearchParams('sort=sideways&state=running');
    const allowed = { sort: ['updated', 'name'], state: ['running', 'stopped'] };
    expect(readFilters(params, DEFAULTS, allowed)).toEqual({ q: '', state: 'running', sort: 'updated' });
  });
});

describe('writeFilters', () => {
  it('sets what changed, drops what is back to its default, and keeps foreign keys', () => {
    const params = new URLSearchParams('q=lab&sort=name&tab=2');
    const next = writeFilters(params, DEFAULTS, { q: '', state: 'running', sort: 'updated' });
    expect(next.toString()).toBe('tab=2&state=running');
  });

  it('does not touch the query it was given', () => {
    const params = new URLSearchParams('q=lab');
    writeFilters(params, DEFAULTS, { q: 'dam' });
    expect(params.toString()).toBe('q=lab');
  });
});

describe('lists', () => {
  it('round-trips a list and reads an empty value as no entries', () => {
    expect(splitList(joinList(['plc', 'hmi']))).toEqual(['plc', 'hmi']);
    expect(splitList('')).toEqual([]);
  });
});
