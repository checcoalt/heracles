import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { radioErrors } from '../screens/scenarioEditor/topology/radio';
import type { NodeInterface } from '../screens/scenarioEditor/topology/types';
import { EnterpriseSecuritySchema, RadioSchema } from './generated/heracles/v1/topology_pb';
import { radioFields, radioToWire } from './radio';

const AP = create(RadioSchema, {
  role: 'ap',
  ssid: 'plant',
  frequencyMhz: 2437,
  bridge: 'eth1',
  hiddenSsid: true,
  macAllowlist: ['02:00:00:00:00:01'],
  security: {
    mode: 'wpa2-enterprise',
    enterprise: { radiusServerAddr: '10.0.0.5:1812', radiusSharedSecret: 'stored' },
  },
});

/** A station of an Enterprise network with these credentials. */
const station = (enterprise: MessageInitShape<typeof EnterpriseSecuritySchema>) =>
  create(RadioSchema, {
    role: 'station',
    ssid: 'plant',
    security: { mode: 'wpa3-enterprise', enterprise },
  });
const TLS = station({
  eapMethod: 'tls',
  identity: 'plc',
  clientCert: 'cert',
  clientKey: 'key',
  caCert: 'ca',
});
const PEAP = station({
  eapMethod: 'peap-mschapv2',
  identity: 'plc',
  password: 'pw',
  caCert: 'ca',
});

/** The canvas interface of a radio. */
function iface(r = AP): NodeInterface {
  return { name: 'wlan0', medium: 'wifi', edge: 'top', ...radioFields(r) };
}

/** A pre-shared key access point as the dialog holds it, with every field it ever set. */
const PSK: NodeInterface = {
  ...iface(),
  security: 'wpa2-psk',
  passphrase: 'plant-secret',
  pmf: true,
};

describe('radio', () => {
  it('shows the role, the network and the security', () => {
    expect(iface()).toMatchObject({
      role: 'ap',
      ssid: 'plant',
      macFilter: 'allow',
      security: 'wpa2-enterprise',
      radiusSecret: 'stored',
      enterprise: { radius: '10.0.0.5:1812' },
    });
  });

  it.each([
    ['an Enterprise access point', AP],
    ['a certificate station', TLS],
    ['a password station', PEAP],
  ])('gives back %s unchanged, and finds nothing wrong with it', (_, r) => {
    expect(radioToWire(iface(r))).toEqual(r);
    expect(radioErrors(iface(r))).toEqual({});
  });

  it('sends only what the security mode admits', () => {
    expect(radioToWire(PSK).security).toMatchObject({ pmf: true, passphrase: 'plant-secret' });
    expect(radioToWire(PSK).security?.enterprise).toBeUndefined();
    const open = radioToWire({ ...PSK, security: 'open' }).security;
    expect(open).toMatchObject({ mode: 'open', pmf: false, passphrase: '' });
    expect(radioToWire({ ...PSK, security: 'wpa3-sae' }).security?.pmf).toBe(false);
    expect(radioToWire({ ...PSK, security: 'wpa2-enterprise' }).security?.passphrase).toBe('');
  });

  it('sends only what the role admits', () => {
    const monitor = radioToWire({ ...PSK, role: 'monitor' });
    expect(monitor).toEqual(create(RadioSchema, { role: 'monitor', frequencyMhz: 2437 }));
    const joined = radioToWire({ ...PSK, role: 'station', hostRadio: 'wlp2s0' });
    expect(joined).toMatchObject({
      frequencyMhz: 0,
      bridge: '',
      hiddenSsid: false,
      port: '',
      macAllowlist: [],
    });
    expect(radioToWire({ ...PSK, role: 'mesh', security: 'wep' }).security?.mode).toBe('open');
    // Changing the EAP method leaves the other one's credentials behind.
    const both = iface(TLS);
    const peap = { radius: '', identity: '', ...both.enterprise, eap: 'peap-mschapv2', password: 'pw' };
    expect(radioToWire({ ...both, enterprise: peap })).toEqual(PEAP);
  });

  it('says what a radio still misses', () => {
    const bare: NodeInterface = { name: 'wlan0', medium: 'wifi', edge: 'top' };
    expect(Object.keys(radioErrors(bare))).toEqual(['ssid', 'frequency']);
    expect(Object.keys(radioErrors({ ...bare, role: 'station' }))).toEqual(['ssid']);
    expect(Object.keys(radioErrors({ ...bare, role: 'monitor', frequencyMhz: 2437 }))).toEqual([]);
    expect(radioErrors({ ...PSK, frequencyMhz: 2413 }).frequency).toMatch(/channel/);
    expect(radioErrors({ ...PSK, passphrase: 'short' }).passphrase).toMatch(/8 to 63/);
    expect(radioErrors({ ...PSK, security: 'wep' }).passphrase).toMatch(/5 or 13/);
    expect(radioErrors({ ...PSK, security: 'open', hostRadio: 'wlp2s0' }).hostRadio).toMatch(/security/);
    const enterprise = { ...bare, ssid: 'x', frequencyMhz: 2437, security: 'wpa2-enterprise' };
    expect(Object.keys(radioErrors(enterprise))).toEqual(['radius', 'radiusSecret']);
    expect(Object.keys(radioErrors({ ...enterprise, role: 'station' }))).toEqual([
      'identity',
      'clientCert',
      'clientKey',
      'caCert',
    ]);
  });

  it('reads no RADIUS secret when the backend holds none', () => {
    const bare = create(RadioSchema, {
      role: 'ap',
      security: { mode: 'wpa2-enterprise', enterprise: { radiusServerAddr: '10.0.0.5:1812' } },
    });
    expect(iface(bare).radiusSecret).toBeUndefined();
  });
});

it('leaves out the stations of a MAC filter left empty', () => {
  const ap: NodeInterface = { name: 'wlan0', medium: 'wifi', edge: 'top', role: 'ap', ssid: 'plant' };
  const list = ['', '02:00:00:00:00:01', ' '];
  expect(radioToWire({ ...ap, macFilter: 'allow', macList: list }).macAllowlist).toEqual([
    '02:00:00:00:00:01',
  ]);
  expect(radioToWire({ ...ap, macFilter: 'deny', macList: list }).macDenylist).toEqual(['02:00:00:00:00:01']);
});
