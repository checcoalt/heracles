import { describe, expect, it } from 'vitest';
import { count } from './plural';

describe('count', () => {
  it('uses the singular only for one', () => {
    expect(count(1, 'commit')).toBe('1 commit');
    expect(count(0, 'commit')).toBe('0 commits');
    expect(count(3, 'commit')).toBe('3 commits');
  });

  it('takes an irregular plural', () => {
    expect(count(2, 'entry', 'entries')).toBe('2 entries');
    expect(count(1, 'entry', 'entries')).toBe('1 entry');
  });
});
