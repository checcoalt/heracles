import { describe, expect, it } from 'vitest';
import { ALLOW_RULES, MIRRORS, withInterfaces } from './networkRows';

describe('network rule tables', () => {
  it('offer the node interfaces in interface columns', () => {
    const cols = withInterfaces(ALLOW_RULES, ['eth0', 'eth1']);
    expect(cols[0]?.options).toEqual([
      { value: 'eth0', label: 'eth0' },
      { value: 'eth1', label: 'eth1' },
    ]);
  });

  it('offer the directions of a mirror as the backend names them', () => {
    const direction = MIRRORS.find((c) => c.key === 'direction');
    expect(direction?.options).toMatchObject([{ value: 'both' }, { value: 'ingress' }, { value: 'egress' }]);
  });
});
