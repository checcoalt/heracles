import { describe, expect, it } from 'vitest';
import { ALLOW_RULES, VLANS, withInterfaces } from './networkRows';

describe('network rule tables', () => {
  it('offer the node interfaces in interface columns, with Any where a rule allows it', () => {
    const cols = withInterfaces(ALLOW_RULES, ['eth0', 'eth1']);
    expect(cols[0]?.options).toEqual([
      { value: '', label: 'Any' },
      { value: 'eth0', label: 'eth0' },
      { value: 'eth1', label: 'eth1' },
    ]);
    expect(withInterfaces(VLANS, ['eth0'])[0]?.options).toEqual([{ value: 'eth0', label: 'eth0' }]);
  });
});
