import { describe, expect, it } from 'vitest';
import { joined, modeAllowed, radioErrors, sameNetwork } from './radio';
import type { NodeInterface } from './types';

describe('the channel of a network', () => {
  const radio = (change: Partial<NodeInterface>): NodeInterface => ({
    name: 'wlan0',
    medium: 'wifi',
    edge: 'top',
    ssid: 'plant',
    ...change,
  });
  const ap = radio({ role: 'ap', frequencyMhz: 5180 });

  it("is the access point's alone: a station follows it", () => {
    const station = radio({ role: 'station' });
    expect(sameNetwork(ap, station)).toBe(true);
    expect(joined(station, ap).frequencyMhz).toBeUndefined();
    expect(radioErrors(station)).toEqual({});
  });

  it('is one for every radio of a mesh', () => {
    const [a, b] = [2412, 2437].map((frequencyMhz) => radio({ role: 'mesh', frequencyMhz }));
    if (!a || !b) throw new Error('no radios');
    expect(sameNetwork(a, b)).toBe(false);
    expect(joined(a, b).frequencyMhz).toBe(2437);
  });
});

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

describe('a text the radio is configured with', () => {
  const radio = (change: object) =>
    radioErrors({ name: 'wlan0', medium: 'wifi', edge: 'top', ssid: 'plant', frequencyMhz: 2437, ...change });

  it('takes a key of printable ASCII without double quotes', () => {
    for (const [security, passphrase] of [
      ['wpa2-psk', 'pass"word'],
      ['wpa3-sae', 'passw\u00f6rd'],
      ['wep', 'k\u00e9y12'],
    ])
      expect(radio({ security, passphrase }).passphrase).toMatch(/double quotes or accents/);
    expect(radio({ security: 'wpa3-sae', passphrase: "a b#c|mac='~" }).passphrase).toBeUndefined();
  });

  it('takes no double quote in a name or a credential', () => {
    expect(radio({ ssid: 'pl"ant' }).ssid).toMatch(/double quote/);
    const station = {
      role: 'station',
      security: 'wpa2-enterprise',
      enterprise: { radius: '', eap: 'peap-mschapv2', identity: 'o"p', password: 'p"w' },
    };
    expect(radio(station)).toMatchObject({
      identity: expect.stringMatching(/double quote/) as string,
      password: expect.stringMatching(/double quote/) as string,
    });
    const ap = { security: 'wpa2-enterprise', radiusSecret: 's"t' };
    expect(radio(ap).radiusSecret).toMatch(/double quote/);
  });

  it('takes 32 bytes of SSID and 253 of a credential', () => {
    expect(radio({ ssid: '\u00e9'.repeat(16) }).ssid).toBeUndefined();
    expect(radio({ ssid: '\u00e9'.repeat(17) }).ssid).toMatch(/32 bytes/);
    const secret = (n: number) =>
      radio({ security: 'wpa2-enterprise', radiusSecret: 's'.repeat(n) }).radiusSecret;
    expect(secret(253)).toBeUndefined();
    expect(secret(254)).toMatch(/253 bytes/);
  });

  it('is open or WPA3-SAE on a mesh', () => {
    const modes = ['open', 'wep', 'wpa2-psk', 'wpa3-sae', 'wpa2-enterprise', 'wpa3-enterprise'];
    expect(modes.filter((m) => modeAllowed('mesh', m))).toEqual(['open', 'wpa3-sae']);
  });
});
