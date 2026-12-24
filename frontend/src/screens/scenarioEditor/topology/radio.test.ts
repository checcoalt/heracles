import { describe, expect, it } from 'vitest';
import { radioErrors } from './radio';

describe('the RADIUS server of an Enterprise access point', () => {
  const errorOf = (radius: string) =>
    radioErrors({
      name: 'wlan0',
      medium: 'wifi',
      edge: 'top',
      role: 'ap',
      ssid: 'plant',
      frequencyMhz: 2437,
      security: 'wpa2-enterprise',
      radiusSecret: 's3cret',
      enterprise: { radius, eap: 'tls', identity: '' },
    }).radius;

  it('is an IPv4 address and a port, as hostapd takes it', () => {
    expect(errorOf('10.10.0.5:1812')).toBeUndefined();
    for (const bad of [
      '',
      '10.10.0.5',
      '10.10.0.5:99999',
      'radius:1812',
      '[fd00::1]:1812',
      '10.10.0.5:1812:1',
    ])
      expect(errorOf(bad)).toMatch(/IPv4 address and a port/);
  });
});
