import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import type { NodeInterface } from '../screens/scenarioEditor/topology/types';
import { EAPMethod, RadioRole, RadioSchema, SecurityMode } from './generated/heracles/v1/topology_pb';
import { radioFields, radioToWire } from './radio';

const AP = create(RadioSchema, {
  role: RadioRole.AP,
  ssid: 'plant',
  frequencyMhz: 2437,
  macAllowlist: ['02:00:00:00:00:01'],
  security: {
    mode: SecurityMode.WPA2_ENTERPRISE,
    pmf: true,
    passphrase: '[REDACTED]',
    enterprise: {
      radiusServerAddr: '10.0.0.5',
      radiusSharedSecret: '[REDACTED]',
      eapMethod: EAPMethod.EAP_METHOD_PEAP_MSCHAPV2,
      identity: 'ap',
      caCert: 'files/ca.pem',
    },
  },
});

/** The canvas interface of a radio. */
function iface(r = AP): NodeInterface {
  return { name: 'wlan0', medium: 'wifi', edge: 'top', ...radioFields(r) };
}

describe('radio', () => {
  it('shows the role, the network and the security, a stored secret as its placeholder', () => {
    expect(iface()).toMatchObject({
      role: 'ap',
      ssid: 'plant',
      macFilter: 'allow',
      security: 'wpa2-enterprise',
      pmf: true,
      passphrase: '[REDACTED]',
      radiusSecret: '[REDACTED]',
      enterprise: { radius: '10.0.0.5', eap: 'peap-mschapv2', identity: 'ap' },
    });
  });

  it('gives back the radio unchanged, with what the tab does not show', () => {
    expect(radioToWire(iface(), AP)).toEqual(AP);
  });

  it('stores what was typed, and drops a passphrase cleared to open', () => {
    const typed = radioToWire({ ...iface(), passphrase: 'new-pass', radiusSecret: 's3' }, AP);
    expect(typed.security?.passphrase).toBe('new-pass');
    expect(typed.security?.enterprise?.radiusSharedSecret).toBe('s3');
    const open = radioToWire({ ...iface(), security: 'open', passphrase: '' }, AP);
    expect(open.security?.mode).toBe(SecurityMode.OPEN);
    expect(open.security?.passphrase).toBe('');
  });

  it('reads no RADIUS secret when the backend holds none', () => {
    const bare = create(RadioSchema, {
      role: RadioRole.AP,
      security: { mode: SecurityMode.WPA2_ENTERPRISE, enterprise: { radiusServerAddr: '10.0.0.5' } },
    });
    expect(iface(bare).radiusSecret).toBeUndefined();
  });
});
