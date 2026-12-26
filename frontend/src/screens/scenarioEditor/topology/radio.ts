import { isPort } from '../../../features/nodeTypes/nodeTypeForm';
import { isIpv4 } from '../../../format/ip';
import type { NodeInterface, WifiRole } from './types';

/*
 * What a Wi-Fi radio may set, by its role and security mode: the rules the backend enforces. The
 * dialog checks and shows by them, a save sends only what they admit, and the canvas links by them.
 */

/** The fields of a radio that can be wrong. */
export const RADIO_FIELDS = [
  'ssid',
  'frequency',
  'passphrase',
  'bridge',
  'hostRadio',
  'radius',
  'radiusSecret',
  'identity',
  'password',
  'clientCert',
  'clientKey',
  'caCert',
] as const;
export type RadioField = (typeof RADIO_FIELDS)[number];

/** A radio's role: an access point unless it says otherwise. */
export function roleOf(i: NodeInterface): WifiRole {
  return i.role ?? 'ap';
}

/** Whether a mode authenticates each station through a RADIUS server. */
export function isEnterprise(mode: string): boolean {
  return mode.endsWith('enterprise');
}

/** Whether a mode shares one key between the stations. */
export function usesPassphrase(mode: string): boolean {
  return mode === 'wep' || mode === 'wpa2-psk' || mode === 'wpa3-sae';
}

/** Whether a radio of `role` can use a mode: a mesh is open or authenticates by SAE. */
export function modeAllowed(role: WifiRole, mode: string): boolean {
  return role !== 'mesh' || mode === 'open' || mode === 'wpa3-sae';
}

/** The security mode a radio uses: open when it sets none, or one its role cannot use. */
export function securityOf(i: NodeInterface): string {
  const mode = i.security ?? 'open';
  return modeAllowed(roleOf(i), mode) ? mode : 'open';
}

/** Whether management frames are protected by choice; the modes other than WPA2-PSK fix it. */
export function pmfOf(i: NodeInterface): boolean {
  return i.pmf === true && securityOf(i) === 'wpa2-psk';
}

/** What is wrong with a mode's key. */
function passphraseError(mode: string, key: string): string | undefined {
  if (mode === 'wep' && key.length !== 5 && key.length !== 13) return 'A WEP key has 5 or 13 characters.';
  if ((mode === 'wpa2-psk' || mode === 'wpa3-sae') && (key.length < 8 || key.length > 63))
    return 'Use 8 to 63 characters.';
  if (usesPassphrase(mode) && /[^ !#-~]/.test(key))
    return 'Use letters, digits and symbols, without double quotes or accents.';
  return undefined;
}

/** The channel of a new radio, in MHz: channel 1. */
export const DEFAULT_FREQUENCY_MHZ = 2412;

/** Whether a frequency is a Wi-Fi channel's. */
function isChannel(mhz: number): boolean {
  return (
    mhz === 2484 ||
    (mhz >= 2412 && mhz <= 2472 && (mhz - 2412) % 5 === 0) ||
    (mhz >= 5160 && mhz <= 5885 && mhz % 5 === 0)
  );
}

/** What is wrong with a radio, by field, but its bridge, which `checkNode` compares with the node's interfaces. */
export function radioErrors(i: NodeInterface): Partial<Record<RadioField, string>> {
  const role = roleOf(i);
  const mode = securityOf(i);
  const e: Partial<Record<RadioField, string>> = {};
  const need = (field: RadioField, value: string | undefined, message: string) => {
    if (!value) e[field] = message;
  };
  const needText = (field: RadioField, value: string | undefined, message: string) => {
    const limit = field === 'ssid' ? 32 : 253;
    need(field, value, message);
    if (value?.includes('"')) e[field] = 'It cannot hold a double quote.';
    else if (new TextEncoder().encode(value).length > limit) e[field] = `Use at most ${String(limit)} bytes.`;
  };
  if (role !== 'monitor')
    needText(
      'ssid',
      i.ssid,
      role === 'station' ? 'Choose the network it joins.' : 'Enter a name for the network.',
    );
  // A station follows its access point's channel.
  if (role !== 'station' && !isChannel(i.frequencyMhz ?? 0))
    e.frequency = 'Use a channel of 2.4 GHz (2412 to 2472, or 2484) or 5 GHz (5160 to 5885).';
  if (role === 'monitor') return e;
  const wrongKey = passphraseError(mode, i.passphrase ?? '');
  if (wrongKey) e.passphrase = wrongKey;
  if (role === 'ap' && i.hostRadio && mode === 'open') e.hostRadio = 'A real radio needs security.';
  if (!isEnterprise(mode)) return e;
  const ent = i.enterprise;
  if (role === 'ap') {
    const [host = '', port, ...rest] = (ent?.radius ?? '').split(':');
    if (!isIpv4(host) || !isPort(port) || rest.length > 0)
      e.radius = 'Use an IPv4 address and a port, as in 10.10.0.5:1812.';
    needText('radiusSecret', i.radiusSecret, 'Enter the secret shared with the RADIUS server.');
    return e;
  }
  needText('identity', ent?.identity, 'Enter the identity it presents.');
  if ((ent?.eap ?? 'tls') === 'tls') {
    need('clientCert', ent?.clientCert, 'Paste its certificate.');
    need('clientKey', ent?.clientKey, 'Paste the key of its certificate.');
    need('caCert', ent?.caCert, 'Paste the certificate of the authority it trusts.');
  } else needText('password', ent?.password, 'Enter its password.');
  return e;
}

/** What both ends of a Wi-Fi link must agree on. */
type Network = Pick<NodeInterface, 'ssid' | 'frequencyMhz' | 'security' | 'pmf'>;

/** The network a radio is on; the channel is part of it on a mesh, whose radios all name it. */
export function networkOf(i: NodeInterface): Network {
  return {
    ssid: i.ssid ?? '',
    ...(roleOf(i) === 'mesh' && i.frequencyMhz !== undefined && { frequencyMhz: i.frequencyMhz }),
    security: securityOf(i),
    pmf: pmfOf(i),
  };
}

/** Whether two radios are on the same network. */
export function sameNetwork(a: NodeInterface, b: NodeInterface): boolean {
  return JSON.stringify(networkOf(a)) === JSON.stringify(networkOf(b));
}

/**
 * The radio on `to`'s network. Its credentials stay its own, so a wrong one can be part of an
 * experiment; a key the network's mode cannot use gives way to the network's.
 */
export function joined(radio: NodeInterface, to: NodeInterface): NodeInterface {
  const key = radio.passphrase ?? '';
  return {
    ...radio,
    ...networkOf(to),
    passphrase: passphraseError(securityOf(to), key) ? (to.passphrase ?? '') : key,
  };
}
