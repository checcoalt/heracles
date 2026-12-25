import { describe, expect, it } from 'vitest';
import { isDeployed } from './phase';

describe('isDeployed', () => {
  it('counts every phase that holds containers, from starting to stopping', () => {
    for (const phase of ['starting', 'running', 'paused', 'stopping'] as const)
      expect(isDeployed(phase)).toBe(true);
    expect(isDeployed('stopped')).toBe(false);
    expect(isDeployed('failed')).toBe(false);
  });
});
