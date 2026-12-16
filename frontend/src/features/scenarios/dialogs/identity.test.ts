import { describe, expect, it } from 'vitest';
import { checkId, idFromName } from './identity';

describe('scenario ids', () => {
  it('suggests an id from a name', () => {
    expect(idFromName('SWaT Stage 2')).toBe('swat-stage-2');
    expect(idFromName('  --Dam, testbed!  ')).toBe('dam-testbed');
    expect(idFromName('x'.repeat(60)).length).toBe(48);
  });

  it('refuses empty, malformed, long and taken ids', () => {
    const taken = new Set(['dam-testbed']);
    expect(checkId('', taken)).toBe('Enter an id.');
    expect(checkId('Dam', taken)).toContain('lowercase');
    expect(checkId('-dam', taken)).toContain('starting with');
    expect(checkId('a'.repeat(49), taken)).toContain('48 characters');
    expect(checkId('dam-testbed', taken)).toContain('already a scenario');
    expect(checkId('dam-2', taken)).toBeUndefined();
  });
});
