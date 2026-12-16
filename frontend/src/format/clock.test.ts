import { describe, expect, it } from 'vitest';
import { clock } from './clock';

describe('clock', () => {
  it('writes a 24-hour time, with seconds on request', () => {
    const d = new Date(2026, 11, 15, 14, 5, 9);
    expect(clock(d)).toBe('14:05');
    expect(clock(d, true)).toBe('14:05:09');
  });

  it('pads the hour and keeps midnight as 00', () => {
    expect(clock(new Date(2026, 0, 1, 0, 7, 0))).toBe('00:07');
  });
});
