import { create } from '@bufbuild/protobuf';
import {
  isEnterprise,
  pmfOf,
  roleOf,
  securityOf,
  usesPassphrase,
} from '../screens/scenarioEditor/topology/radio';
import type { NodeInterface, WifiRole } from '../screens/scenarioEditor/topology/types';
import {
  EAPMethod,
  EnterpriseSecuritySchema,
  RadioRole,
  RadioSchema,
  RadioSecuritySchema,
  SecurityMode,
  type Radio,
} from './generated/heracles/v1/topology_pb';

/*
 * A Wi-Fi interface's radio, as the interfaces tab edits it, from and to the backend.
 */

const ROLES: Readonly<Record<WifiRole, RadioRole>> = {
  ap: RadioRole.AP,
  station: RadioRole.STATION,
  mesh: RadioRole.MESH,
  monitor: RadioRole.MONITOR,
};
const MODES: Readonly<Record<string, SecurityMode>> = {
  open: SecurityMode.OPEN,
  wep: SecurityMode.WEP,
  'wpa2-psk': SecurityMode.WPA2_PSK,
  'wpa3-sae': SecurityMode.WPA3_SAE,
  'wpa2-enterprise': SecurityMode.WPA2_ENTERPRISE,
  'wpa3-enterprise': SecurityMode.WPA3_ENTERPRISE,
};
const EAP: Readonly<Record<string, EAPMethod>> = {
  tls: EAPMethod.EAP_METHOD_TLS,
  'peap-mschapv2': EAPMethod.EAP_METHOD_PEAP_MSCHAPV2,
  'ttls-mschapv2': EAPMethod.EAP_METHOD_TTLS_MSCHAPV2,
};

/** The key of a table whose value is `value`, or `fallback`. */
function keyOf<K extends string>(table: Readonly<Record<K, number>>, value: number, fallback: K): K {
  return (Object.keys(table) as K[]).find((k) => table[k] === value) ?? fallback;
}

/** What the canvas shows and edits of a radio. */
export function radioFields(r: Radio): Partial<NodeInterface> {
  const sec = r.security;
  const ent = sec?.enterprise;
  return {
    role: keyOf(ROLES, r.role, 'station'),
    ...(r.ssid && { ssid: r.ssid }),
    ...(r.bridge && { bridge: r.bridge }),
    ...(r.frequencyMhz > 0 && { frequencyMhz: r.frequencyMhz }),
    ...(r.hiddenSsid && { hidden: true }),
    ...(r.port && { hostRadio: r.port }),
    ...(r.macAllowlist.length > 0 && { macFilter: 'allow' as const, macList: r.macAllowlist }),
    ...(r.macDenylist.length > 0 && { macFilter: 'deny' as const, macList: r.macDenylist }),
    ...(sec && sec.mode !== SecurityMode.UNSPECIFIED && { security: keyOf(MODES, sec.mode, 'open') }),
    ...(sec?.pmf && { pmf: true }),
    ...(sec?.passphrase && { passphrase: sec.passphrase }),
    ...(ent?.radiusSharedSecret && { radiusSecret: ent.radiusSharedSecret }),
    ...(ent && {
      enterprise: {
        radius: ent.radiusServerAddr,
        eap: keyOf(EAP, ent.eapMethod, 'tls'),
        identity: ent.identity,
        password: ent.password,
        clientCert: ent.clientCert,
        clientKey: ent.clientKey,
        caCert: ent.caCert,
      },
    }),
  };
}

/** The radio of a Wi-Fi interface to save: only what its role and security mode admit. */
export function radioToWire(i: NodeInterface): Radio {
  const role = roleOf(i);
  const ap = role === 'ap';
  const r = create(RadioSchema, { role: ROLES[role], frequencyMhz: i.frequencyMhz ?? 0 });
  if (role === 'monitor') return r;
  r.ssid = i.ssid ?? '';
  if (ap) {
    r.bridge = i.bridge ?? '';
    r.hiddenSsid = i.hidden ?? false;
    r.port = i.hostRadio ?? '';
    r.macAllowlist = i.macFilter === 'allow' ? [...(i.macList ?? [])] : [];
    r.macDenylist = i.macFilter === 'deny' ? [...(i.macList ?? [])] : [];
  }
  if (i.security === undefined) return r;
  const mode = securityOf(i);
  r.security = create(RadioSecuritySchema, {
    mode: MODES[mode] ?? SecurityMode.OPEN,
    pmf: pmfOf(i),
    passphrase: usesPassphrase(mode) ? (i.passphrase ?? '') : '',
  });
  if (isEnterprise(mode)) {
    const ent = i.enterprise;
    const eap = ent?.eap ?? 'tls';
    const tls = eap === 'tls';
    r.security.enterprise = create(
      EnterpriseSecuritySchema,
      ap
        ? { radiusServerAddr: ent?.radius ?? '', radiusSharedSecret: i.radiusSecret ?? '' }
        : {
            eapMethod: EAP[eap] ?? EAPMethod.EAP_METHOD_TLS,
            identity: ent?.identity ?? '',
            caCert: ent?.caCert ?? '',
            password: tls ? '' : (ent?.password ?? ''),
            clientCert: tls ? (ent?.clientCert ?? '') : '',
            clientKey: tls ? (ent?.clientKey ?? '') : '',
          },
    );
  }
  return r;
}
