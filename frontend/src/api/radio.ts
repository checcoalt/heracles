import { filled } from '../format/filled';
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
  EnterpriseSecuritySchema,
  RadioSchema,
  RadioSecuritySchema,
  type Radio,
} from './generated/heracles/v1/topology_pb';

/*
 * A Wi-Fi interface's radio, as the interfaces tab edits it, from and to the backend.
 */

/** What the canvas shows and edits of a radio. */
export function radioFields(r: Radio): Partial<NodeInterface> {
  const sec = r.security;
  const ent = sec?.enterprise;
  return {
    role: r.role as WifiRole,
    ...(r.ssid && { ssid: r.ssid }),
    ...(r.bridge && { bridge: r.bridge }),
    ...(r.frequencyMhz > 0 && { frequencyMhz: r.frequencyMhz }),
    ...(r.hiddenSsid && { hidden: true }),
    ...(r.port && { hostRadio: r.port }),
    ...(r.macAllowlist.length > 0 && { macFilter: 'allow' as const, macList: r.macAllowlist }),
    ...(r.macDenylist.length > 0 && { macFilter: 'deny' as const, macList: r.macDenylist }),
    ...(sec?.mode && { security: sec.mode }),
    ...(sec?.pmf && { pmf: true }),
    ...(sec?.passphrase && { passphrase: sec.passphrase }),
    ...(ent?.radiusSharedSecret && { radiusSecret: ent.radiusSharedSecret }),
    ...(ent && {
      enterprise: {
        radius: ent.radiusServerAddr,
        eap: ent.eapMethod || 'tls',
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
  const r = create(RadioSchema, { role, frequencyMhz: role === 'station' ? 0 : (i.frequencyMhz ?? 0) });
  if (role === 'monitor') return r;
  r.ssid = i.ssid ?? '';
  if (ap) {
    r.bridge = i.bridge ?? '';
    r.hiddenSsid = i.hidden ?? false;
    r.port = i.hostRadio ?? '';
    r.macAllowlist = i.macFilter === 'allow' ? filled(i.macList ?? []) : [];
    r.macDenylist = i.macFilter === 'deny' ? filled(i.macList ?? []) : [];
  }
  if (i.security === undefined) return r;
  const mode = securityOf(i);
  r.security = create(RadioSecuritySchema, {
    mode,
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
            eapMethod: eap,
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
