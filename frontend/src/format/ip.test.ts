import { describe, expect, it } from 'vitest';
import { isCidr, isIpv4 } from './ip';

describe('IPv4 addresses', () => {
  it.each(['0.0.0.0', '10.10.0.11', '255.255.255.255'])('take %s', (s) => {
    expect(isIpv4(s)).toBe(true);
  });
  it.each(['', '10.0.0', '10.0.0.256', '010.0.0.1', 'fd00::1', '::ffff:10.0.0.1', 'dns-1'])(
    'refuse "%s"',
    (s) => {
      expect(isIpv4(s)).toBe(false);
    },
  );
  it('take a prefix length from 0 to 32', () => {
    expect(['10.0.0.1/0', '10.0.0.1/9', '10.0.0.1/32'].every(isCidr)).toBe(true);
    expect(
      ['10.0.0.1', '10.0.0.1/', '10.0.0.1/33', '10.0.0.1/024', '10.0.0.1/24/1', 'fd00::1/64', '/24'].some(
        isCidr,
      ),
    ).toBe(false);
  });
});
