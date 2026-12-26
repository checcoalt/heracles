import { describe, expect, it } from 'vitest';
import { GENERATE, randomBase64, randomSecret } from './secrets';

describe('randomSecret', () => {
  it('has the length asked, drawn from the alphabet', () => {
    const s = randomSecret(40, 'ab');
    expect(s).toHaveLength(40);
    expect(s).toMatch(/^[ab]+$/);
  });

  it('gives a different secret each time', () => {
    expect(randomSecret(24)).not.toBe(randomSecret(24));
  });

  it('uses every character of the alphabet, none more than chance allows', () => {
    const s = randomSecret(6000, 'abc');
    for (const c of 'abc') {
      const n = s.split(c).length - 1;
      expect(n).toBeGreaterThan(1700);
      expect(n).toBeLessThan(2300);
    }
  });
});

describe('GENERATE', () => {
  it('makes each secret in the form its protocol takes', () => {
    expect(GENERATE.passphrase()).toMatch(/^[A-Za-z0-9]{24}$/);
    expect(GENERATE.wepKey()).toHaveLength(13);
    expect(GENERATE.routingKey()).toHaveLength(16);
    expect(atob(randomBase64(32))).toHaveLength(32);
    expect(GENERATE.wireguardKey()).toMatch(/^[A-Za-z0-9+/]{43}=$/);
  });
});
