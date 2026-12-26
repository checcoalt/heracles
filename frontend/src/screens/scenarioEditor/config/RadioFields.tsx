import {
  Checkbox,
  EntryList,
  FieldGroup,
  NumberField,
  RadioGroup,
  Select,
  Textarea,
  TextField,
} from '../../../components';
import { GENERATE } from '../../../format/secrets';
import {
  DEFAULT_FREQUENCY_MHZ,
  isEnterprise,
  joined,
  modeAllowed,
  roleOf,
  sameNetwork,
  securityOf,
  usesPassphrase,
  type RadioField,
} from '../topology/radio';
import type { NodeInterface, WifiRole } from '../topology/types';
import { SecretField } from './SecretField';
import type { WifiNetwork } from './sectionProps';

export const ROLES: readonly { value: WifiRole; label: string; hint: string }[] = [
  { value: 'ap', label: 'Access point', hint: 'Serves stations on its SSID.' },
  { value: 'station', label: 'Station', hint: 'Joins an access point of the scenario.' },
  { value: 'mesh', label: 'Mesh', hint: 'Joins an 802.11s mesh with its peers.' },
  { value: 'monitor', label: 'Monitor', hint: 'Captures the channel; it never transmits.' },
];

const SECURITY_MODES = [
  { value: 'open', label: 'Open' },
  { value: 'wep', label: 'WEP' },
  { value: 'wpa2-psk', label: 'WPA2-PSK' },
  { value: 'wpa3-sae', label: 'WPA3-SAE' },
  { value: 'wpa2-enterprise', label: 'WPA2-Enterprise' },
  { value: 'wpa3-enterprise', label: 'WPA3-Enterprise' },
] as const;

const EAP = [
  { value: 'tls', label: 'EAP-TLS' },
  { value: 'peap-mschapv2', label: 'PEAP-MSCHAPv2' },
  { value: 'ttls-mschapv2', label: 'TTLS-MSCHAPv2' },
];

export interface RadioFieldsProps {
  radio: NodeInterface;
  onChange: (next: NodeInterface) => void;
  errorOf: (field: RadioField) => string | undefined;
  /** The access points a station can join. */
  aps: readonly WifiNetwork[];
  /** What the radio is linked to: both ends of a link share its network, so it is not changed here. */
  linkedTo?: string | undefined;
}

/** The fields of a Wi-Fi interface: its role, its network, and what the role and the security mode admit. */
export function RadioFields({ radio: i, onChange, errorOf, aps, linkedTo }: RadioFieldsProps) {
  const role = roleOf(i);
  const mode = securityOf(i);
  const update = (change: Partial<NodeInterface>) => {
    onChange({ ...i, ...change });
  };
  const passphrase = usesPassphrase(mode) && (
    <SecretField
      label="Passphrase"
      {...(role !== 'station' && { generate: mode === 'wep' ? GENERATE.wepKey : GENERATE.passphrase })}
      value={i.passphrase ?? ''}
      error={errorOf('passphrase')}
      onChange={(v) => {
        update({ passphrase: v });
      }}
    />
  );
  return (
    <>
      <fieldset disabled={linkedTo !== undefined} className="sc-cfg-tab">
        <RadioGroup
          columns={2}
          legend="Role"
          options={ROLES.map((r) => ({ value: r.value, label: r.label, description: r.hint }))}
          value={role}
          {...(linkedTo !== undefined && { hint: 'Unlink to change the role.' })}
          onChange={(v) => {
            // A station has no channel to keep.
            const channel = v !== 'station' && { frequencyMhz: i.frequencyMhz ?? DEFAULT_FREQUENCY_MHZ };
            update({ role: v as WifiRole, ...channel });
          }}
        />
      </fieldset>
      {role === 'station' ? (
        <FieldGroup legend="Network" columns={2}>
          <StationNetwork
            radio={i}
            aps={aps}
            linkedTo={linkedTo}
            error={errorOf('ssid')}
            onChange={onChange}
          />
          {passphrase}
          {isEnterprise(mode) && <StationCredentials radio={i} errorOf={errorOf} onChange={update} />}
        </FieldGroup>
      ) : (
        <>
          <FieldGroup legend="Network">
            <FieldGroup columns={2}>
              {role !== 'monitor' && (
                <TextField
                  label={role === 'mesh' ? 'Mesh ID' : 'SSID'}
                  mono
                  value={i.ssid ?? ''}
                  error={errorOf('ssid')}
                  onChange={(e) => {
                    update({ ssid: e.target.value });
                  }}
                />
              )}
              <NumberField
                label="Frequency"
                unit="MHz"
                unitName="megahertz"
                min={2412}
                max={5885}
                value={i.frequencyMhz ?? null}
                error={errorOf('frequency')}
                onChange={(v) => {
                  if (v !== null) update({ frequencyMhz: v });
                }}
              />
            </FieldGroup>
            {role === 'ap' && (
              <Checkbox
                label="Hidden SSID"
                checked={i.hidden === true}
                onChange={(e) => {
                  update({ hidden: e.target.checked });
                }}
              />
            )}
          </FieldGroup>
          {role !== 'monitor' && (
            <FieldGroup legend="Security">
              <FieldGroup columns={2}>
                <Select
                  label="Mode"
                  value={mode}
                  options={SECURITY_MODES.filter((m) => modeAllowed(role, m.value))}
                  onChange={(e) => {
                    update({ security: e.target.value });
                  }}
                />
                {passphrase}
                {isEnterprise(mode) && (
                  <>
                    <TextField
                      label="RADIUS server"
                      mono
                      placeholder="e.g. 10.10.0.5:1812"
                      value={i.enterprise?.radius ?? ''}
                      error={errorOf('radius')}
                      onChange={(e) => {
                        update({ enterprise: { ...enterpriseOf(i), radius: e.target.value.trim() } });
                      }}
                    />
                    <SecretField
                      label="RADIUS shared secret"
                      generate={GENERATE.radiusSecret}
                      value={i.radiusSecret ?? ''}
                      error={errorOf('radiusSecret')}
                      onChange={(v) => {
                        update({ radiusSecret: v });
                      }}
                    />
                  </>
                )}
              </FieldGroup>
              {mode === 'wpa2-psk' && (
                <Checkbox
                  label="Protected management frames"
                  checked={i.pmf === true}
                  onChange={(e) => {
                    update({ pmf: e.target.checked });
                  }}
                />
              )}
            </FieldGroup>
          )}
          {role === 'ap' && (
            <FieldGroup legend="Access">
              <FieldGroup columns={2}>
                <TextField
                  label="Bridge to"
                  mono
                  optional
                  placeholder="e.g. br0"
                  hint="A bridge of the node: br0 on a switch."
                  value={i.bridge ?? ''}
                  error={errorOf('bridge')}
                  onChange={(e) => {
                    update({ bridge: e.target.value.trim() });
                  }}
                />
                <TextField
                  label="Real host radio"
                  mono
                  optional
                  placeholder="simulated radio"
                  hint="A real radio needs security."
                  value={i.hostRadio ?? ''}
                  error={errorOf('hostRadio')}
                  {...(linkedTo !== undefined && { disabledReason: 'Unlink to use a real radio.' })}
                  onChange={(e) => {
                    update({ hostRadio: e.target.value.trim() });
                  }}
                />
              </FieldGroup>
              <RadioGroup
                inline
                legend="MAC filter"
                options={[
                  { value: 'none', label: 'None' },
                  { value: 'allow', label: 'Allow list' },
                  { value: 'deny', label: 'Deny list' },
                ]}
                value={i.macFilter ?? 'none'}
                onChange={(v) => {
                  update({ macFilter: v as 'none' | 'allow' | 'deny' });
                }}
              />
              {(i.macFilter ?? 'none') !== 'none' && (
                <EntryList
                  label={i.macFilter === 'allow' ? 'Allowed stations' : 'Denied stations'}
                  noun="MAC address"
                  mono
                  placeholder="e.g. 02:42:0a:14:00:15"
                  values={i.macList ?? []}
                  onChange={(v) => {
                    update({ macList: v });
                  }}
                />
              )}
            </FieldGroup>
          )}
        </>
      )}
    </>
  );
}

/** A radio's 802.1X settings, with the defaults of those it does not have yet. */
function enterpriseOf(i: NodeInterface): NonNullable<NodeInterface['enterprise']> {
  return i.enterprise ?? { radius: '', eap: 'tls', identity: '' };
}

/** The access point a station joins: it takes that network's name and security. */
function StationNetwork({
  radio,
  aps,
  linkedTo,
  error,
  onChange,
}: Pick<RadioFieldsProps, 'radio' | 'aps' | 'linkedTo' | 'onChange'> & { error: string | undefined }) {
  const key = (a: WifiNetwork) => `${a.node} ${a.radio.name}`;
  const current = aps.find((a) => sameNetwork(a.radio, radio));
  return (
    <Select
      label="Join a network"
      value={current ? key(current) : ''}
      error={error}
      hint="Takes the access point's SSID and security, and follows its channel."
      {...(linkedTo !== undefined && {
        disabledReason: `On the network of ${linkedTo}. Unlink to choose another.`,
      })}
      options={[
        { value: '', label: radio.ssid && !current ? radio.ssid : 'Choose an access point' },
        ...aps.map((a) => ({
          value: key(a),
          label: `${a.radio.ssid ?? ''} on ${a.node}, ${securityOf(a.radio)}`,
        })),
      ]}
      onChange={(e) => {
        const ap = aps.find((a) => key(a) === e.target.value);
        if (ap) onChange(joined(radio, ap.radio));
      }}
    />
  );
}

/** What a station presents to an 802.1X network: a certificate, or an identity and a password. */
function StationCredentials({
  radio,
  errorOf,
  onChange,
}: {
  radio: NodeInterface;
  errorOf: RadioFieldsProps['errorOf'];
  onChange: (change: Partial<NodeInterface>) => void;
}) {
  const ent = enterpriseOf(radio);
  const tls = ent.eap === 'tls';
  const set = (change: Partial<typeof ent>) => {
    onChange({ enterprise: { ...ent, ...change } });
  };
  const pem = '-----BEGIN CERTIFICATE-----';
  return (
    <>
      <Select
        label="EAP method"
        value={ent.eap}
        options={EAP}
        onChange={(e) => {
          set({ eap: e.target.value });
        }}
      />
      <TextField
        label="Identity"
        mono
        value={ent.identity}
        error={errorOf('identity')}
        onChange={(e) => {
          set({ identity: e.target.value });
        }}
      />
      {tls ? (
        <>
          <Textarea
            label="Client certificate"
            mono
            placeholder={pem}
            value={ent.clientCert ?? ''}
            error={errorOf('clientCert')}
            onChange={(e) => {
              set({ clientCert: e.target.value });
            }}
          />
          <SecretField
            label="Client key"
            multiline
            value={ent.clientKey ?? ''}
            error={errorOf('clientKey')}
            onChange={(v) => {
              set({ clientKey: v });
            }}
          />
        </>
      ) : (
        <SecretField
          label="Password"
          value={ent.password ?? ''}
          error={errorOf('password')}
          onChange={(v) => {
            set({ password: v });
          }}
        />
      )}
      <Textarea
        label="CA certificate"
        mono
        optional={!tls}
        placeholder={pem}
        hint="The authority that signed the RADIUS server's certificate."
        value={ent.caCert ?? ''}
        error={errorOf('caCert')}
        onChange={(e) => {
          set({ caCert: e.target.value });
        }}
      />
    </>
  );
}
