import { describe, expect, it } from 'vitest';
import { durationOf, msOf } from './duration';

describe('durations', () => {
  it.each([0, 0.001, 0.4, 20, 999.999, 1500.25, 4_294_967.295])('keep %s ms there and back', (ms) => {
    const wire = durationOf(ms);
    expect(msOf(wire)).toBe(ms);
    expect(wire.nanos).toBeLessThan(1e9);
  });
});
