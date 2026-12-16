import { clone, create } from '@bufbuild/protobuf';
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
 * A Wi-Fi interface's radio, as the interfaces tab edits it, from and to the backend. Secrets are
 * write-only: the canvas knows only that a passphrase is set, and a save sends one only when it was
 * typed; otherwise the stored one (the backend's placeholder) goes back as it came.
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
    ...(sec?.passphrase && { passphraseSet: true }),
    ...(ent?.radiusSharedSecret && { radiusSecretSet: true }),
    ...(ent && {
      enterprise: {
        radius: ent.radiusServerAddr,
        eap: keyOf(EAP, ent.eapMethod, 'tls'),
        identity: ent.identity,
      },
    }),
  };
}

/**
 * The radio of a Wi-Fi interface to save, starting from the one it had: what the tab edits is
 * replaced, the rest (certificates, an enterprise password) kept. `secrets` holds what was typed,
 * by the tab's keys: "<iface>.passphrase" and "<iface>.radius".
 */
export function radioToWire(
  i: NodeInterface,
  had: Radio | undefined,
  secrets: Readonly<Record<string, string>>,
): Radio {
  const r = had ? clone(RadioSchema, had) : create(RadioSchema);
  r.role = ROLES[i.role ?? 'station'];
  r.ssid = i.ssid ?? '';
  r.bridge = i.bridge ?? '';
  r.frequencyMhz = i.frequencyMhz ?? 0;
  r.hiddenSsid = i.hidden ?? false;
  r.port = i.hostRadio ?? '';
  r.macAllowlist = i.macFilter === 'allow' ? [...(i.macList ?? [])] : [];
  r.macDenylist = i.macFilter === 'deny' ? [...(i.macList ?? [])] : [];
  const passphrase = secrets[`${i.name}.passphrase`];
  const radius = secrets[`${i.name}.radius`];
  if (i.security === undefined && !had?.security && passphrase === undefined) return r;
  const sec = r.security ? clone(RadioSecuritySchema, r.security) : create(RadioSecuritySchema);
  sec.mode = MODES[i.security ?? 'open'] ?? SecurityMode.OPEN;
  sec.pmf = i.pmf ?? false;
  if (passphrase !== undefined) sec.passphrase = passphrase;
  else if (!i.passphraseSet) sec.passphrase = '';
  if (i.enterprise) {
    const ent = sec.enterprise
      ? clone(EnterpriseSecuritySchema, sec.enterprise)
      : create(EnterpriseSecuritySchema);
    ent.radiusServerAddr = i.enterprise.radius;
    ent.eapMethod = EAP[i.enterprise.eap] ?? EAPMethod.EAP_METHOD_TLS;
    ent.identity = i.enterprise.identity;
    if (radius !== undefined) ent.radiusSharedSecret = radius;
    sec.enterprise = ent;
  } else sec.enterprise = undefined;
  r.security = sec;
  return r;
}
