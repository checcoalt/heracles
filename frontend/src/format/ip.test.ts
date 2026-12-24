import { describe, expect, it } from 'vitest';
import { isCidr, isIp, isIpv4 } from './ip';

describe('IP addresses', () => {
  it.each(['0.0.0.0', '10.10.0.11', '255.255.255.255'])('take %s as IPv4', (s) => {
    expect(isIpv4(s)).toBe(true);
    expect(isIp(s)).toBe(true);
  });
  it.each(['', '10.0.0', '10.0.0.256', '010.0.0.1', 'fd00::1', 'dns-1'])('do not take "%s" as IPv4', (s) => {
    expect(isIpv4(s)).toBe(false);
  });
  it.each(['::', 'fd00::11', '::ffff:10.0.0.1'])('take %s as IPv6', (s) => {
    expect(isIp(s)).toBe(true);
  });
  it.each(['fd00:::1', 'fe80::1%eth0', '1:2:3', 'plc-1', 'a]/'])('refuse %s', (s) => {
    expect(isIp(s)).toBe(false);
  });
  it('take a prefix length within the family', () => {
    expect(['10.0.0.1/0', '10.0.0.1/32', 'fd00::1/64', 'fd00::1/128'].every(isCidr)).toBe(true);
    expect(['10.0.0.1', '10.0.0.1/33', '10.0.0.1/024', 'fd00::1/129', '/24', 'x/24'].some(isCidr)).toBe(
      false,
    );
  });
});
