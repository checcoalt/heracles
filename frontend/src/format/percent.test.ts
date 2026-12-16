import { describe, expect, it } from 'vitest';
import { percent } from './percent';

describe('percent', () => {
  it('writes the share of the maximum', () => {
    expect(percent(1, 4)).toBe('25%');
  });

  it('stays between 0% and 100%', () => {
    expect(percent(9, 4)).toBe('100%');
    expect(percent(-1, 4)).toBe('0%');
  });

  it('is 0% when there is no maximum', () => {
    expect(percent(3, 0)).toBe('0%');
    expect(percent(3, Number.NaN)).toBe('0%');
  });
});
