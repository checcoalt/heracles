import { useId, useState } from 'react';
import {
  Accordion,
  Button,
  Checkbox,
  EntryList,
  FieldGroup,
  Menu,
  NumberField,
  RadioGroup,
  Select,
  TextField,
} from '../../../components';
import {
  ActivityIcon,
  ArrowDownIcon,
  ArrowLeftIcon,
  ArrowRightIcon,
  ArrowUpIcon,
  NetworkIcon,
  PlusIcon,
  SettingsIcon,
  TrashIcon,
  WifiIcon,
  type IconComponent,
} from '../../../icons';
import { nextIfaceName } from '../canvas/linking';
import type { Edge, Medium, NodeInterface, WifiRole } from '../topology/types';
import { SecretField } from './SecretField';
import type { SectionProps } from './sectionProps';
import { GENERATE } from '../../../format/secrets';
import { LinkFields } from './LinkFields';

const ROLES: readonly { value: WifiRole; label: string; hint: string }[] = [
  { value: 'ap', label: 'Access point', hint: 'Serves stations on its SSID.' },
  { value: 'station', label: 'Station', hint: 'Joins an access point of the scenario.' },
  { value: 'mesh', label: 'Mesh', hint: 'Joins an 802.11s mesh with its peers.' },
  { value: 'monitor', label: 'Monitor', hint: 'Captures the channel; it never transmits.' },
];

export const SECURITY_MODES = [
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

const MEDIUM_LABEL = { ethernet: 'Ethernet', wifi: 'Wi-Fi radio', can: 'CAN' } as const;

const PIN_SIDES: readonly { value: Edge; label: string; icon: IconComponent }[] = [
  { value: 'top', label: 'Top', icon: ArrowUpIcon },
  { value: 'bottom', label: 'Bottom', icon: ArrowDownIcon },
  { value: 'left', label: 'Left', icon: ArrowLeftIcon },
  { value: 'right', label: 'Right', icon: ArrowRightIcon },
];

/** A short summary of an interface for its card's header. */
function summary(i: NodeInterface): string {
  const role =
    i.medium === 'wifi' ? ROLES.find((r) => r.value === (i.role ?? 'ap'))?.label.toLowerCase() : undefined;
  const where = i.linkedTo ? `to ${i.linkedTo}` : i.bus ? `on ${i.bus}` : 'free';
  return [i.address, role, i.ssid, where].filter(Boolean).join(', ');
}

/** The interfaces, one card each, then how the node reaches outside the scenario. */
export function InterfacesTab(p: SectionProps) {
  const panelId = useId();
  // Interfaces whose link fields are open; a link with errors after Save opens by itself.
  const [opened, setOpened] = useState<ReadonlySet<string>>(new Set());
  const failing = p.interfaces.filter((i) => {
    const l = p.links.find(
      (x) =>
        (x.a.node === p.node.name && x.a.iface === i.name) ||
        (x.b.node === p.node.name && x.b.iface === i.name),
    );
    const e = l && p.linkErrors(l);
    return e && Object.keys(e.aToB).length + Object.keys(e.bToA).length > 0;
  });
  const openLinks = new Set([...opened, ...failing.map((i) => i.name)]);
  const toggleLink = (iface: string) => {
    setOpened((s) => {
      const next = new Set(s);
      if (next.has(iface)) next.delete(iface);
      else next.add(iface);
      return next;
    });
  };
  const update = (n: number, change: Partial<NodeInterface>) => {
    p.setInterfaces(p.interfaces.map((x, k) => (k === n ? { ...x, ...change } : x)));
  };
  /** Clears an optional field of an interface. */
  const clear = (n: number, key: 'frequencyMhz' | 'bus') => {
    p.setInterfaces(
      p.interfaces.map((x, k) =>
        k === n ? (Object.fromEntries(Object.entries(x).filter(([f]) => f !== key)) as NodeInterface) : x,
      ),
    );
  };
  const add = (medium: Medium) => {
    const name = nextIfaceName(p.interfaces, medium);
    // A CAN interface taps the first bus, on the bottom edge, nearer the bus bar.
    const bus = p.ctx.buses[0];
    p.setInterfaces([
      ...p.interfaces,
      medium === 'can'
        ? { name, medium, edge: 'bottom', ...(bus ? { bus } : {}) }
        : { name, medium, edge: 'top', ...(medium === 'wifi' ? { role: 'ap' as const } : {}) },
    ]);
  };

  /** The fields of one interface. */
  const card = (i: NodeInterface, n: number) => {
    const key = `iface.${String(n)}`;
    const linked = Boolean(i.linkedTo) || Boolean(i.bus);
    const role = i.role ?? 'ap';
    const enterprise = i.security?.endsWith('enterprise') === true;
    const secretKey = `${i.name}.passphrase`;
    // A wired link of this interface: its conditioning opens under the card's last line.
    const link =
      i.medium === 'ethernet'
        ? p.links.find(
            (l) =>
              (l.a.node === p.node.name && l.a.iface === i.name) ||
              (l.b.node === p.node.name && l.b.iface === i.name),
          )
        : undefined;
    const linkOpen = openLinks.has(i.name);
    const linkPanel = `${panelId}-${i.name}-link`;
    const linkErrors = link && p.linkErrors(link);
    return (
      <div className="sc-cfg-tab">
        <fieldset disabled={p.readOnly} className="sc-cfg-tab">
          <FieldGroup columns={i.medium === 'can' ? 2 : 3}>
            <TextField
              label="Name"
              mono
              value={i.name}
              onChange={(e) => {
                update(n, { name: e.target.value.trim() });
              }}
              onBlur={() => {
                p.blur(`${key}.name`);
              }}
              error={p.errorOf(`${key}.name`)}
              {...(linked ? { disabledReason: 'Unlink to rename.' } : {})}
            />
            {i.medium !== 'can' && (
              <TextField
                label="Address"
                mono
                optional
                placeholder="e.g. 10.10.0.11/24"
                value={i.address ?? ''}
                onChange={(e) => {
                  update(n, { address: e.target.value.trim() });
                }}
                onBlur={() => {
                  p.blur(`${key}.address`);
                }}
                error={p.errorOf(`${key}.address`)}
              />
            )}
            {i.medium !== 'can' && (
              <TextField
                label="MAC"
                mono
                optional
                placeholder="e.g. 02:42:0a:0a:00:0b"
                hint="Empty: from the address."
                value={i.mac ?? ''}
                onChange={(e) => {
                  update(n, { mac: e.target.value.trim() });
                }}
              />
            )}
            {i.medium === 'can' && (
              <Select
                label="Bus"
                optional
                value={i.bus ?? ''}
                options={[
                  { value: '', label: 'Not on a bus' },
                  ...p.ctx.buses.map((b) => ({ value: b, label: b })),
                ]}
                hint="The CAN bus this interface taps."
                onChange={(e) => {
                  if (e.target.value) update(n, { bus: e.target.value });
                  else clear(n, 'bus');
                }}
              />
            )}
          </FieldGroup>
          {i.medium === 'wifi' && (
            <>
              <RadioGroup
                columns={2}
                legend="Role"
                options={ROLES.map((r) => ({ value: r.value, label: r.label, description: r.hint }))}
                value={role}
                onChange={(v) => {
                  update(n, { role: v as WifiRole });
                }}
              />
              {role === 'station' ? (
                <FieldGroup legend="Network" columns={2}>
                  <Select
                    label="Join a network"
                    value={i.ssid ?? ''}
                    hint="Fills the SSID and the security mode."
                    options={[
                      { value: '', label: 'Choose an access point' },
                      ...p.ctx.aps.map((a) => ({
                        value: a.ssid,
                        label: `${a.ssid} on ${a.node}, ${a.security}`,
                      })),
                    ]}
                    onChange={(e) => {
                      const ap = p.ctx.aps.find((a) => a.ssid === e.target.value);
                      update(n, { ssid: e.target.value, ...(ap ? { security: ap.security } : {}) });
                    }}
                  />
                  {i.security !== 'open' && (
                    <SecretField
                      label="Passphrase"
                      isSet={i.passphraseSet === true}
                      value={p.secrets[secretKey]}
                      hint="The network's passphrase; write-only."
                      onChange={(v) => {
                        p.setSecret(secretKey, v);
                      }}
                    />
                  )}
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
                          onChange={(e) => {
                            update(n, { ssid: e.target.value });
                          }}
                        />
                      )}
                      <NumberField
                        label="Frequency"
                        unit="MHz"
                        unitName="megahertz"
                        min={2412}
                        max={5885}
                        optional
                        value={i.frequencyMhz ?? null}
                        onChange={(v) => {
                          if (v === null) clear(n, 'frequencyMhz');
                          else update(n, { frequencyMhz: v });
                        }}
                      />
                    </FieldGroup>
                    {role === 'ap' && (
                      <Checkbox
                        label="Hidden SSID"
                        checked={i.hidden === true}
                        onChange={(e) => {
                          update(n, { hidden: e.target.checked });
                        }}
                      />
                    )}
                  </FieldGroup>
                  {role !== 'monitor' && (
                    <FieldGroup legend="Security">
                      <FieldGroup columns={2}>
                        <Select
                          label="Mode"
                          value={i.security ?? 'open'}
                          options={SECURITY_MODES.filter(
                            (m) => role === 'ap' || !m.value.endsWith('enterprise'),
                          )}
                          onChange={(e) => {
                            update(n, { security: e.target.value });
                          }}
                        />
                        {(i.security === 'wep' || i.security === 'wpa2-psk' || i.security === 'wpa3-sae') && (
                          <SecretField
                            label="Passphrase"
                            generate={i.security === 'wep' ? GENERATE.wepKey : GENERATE.passphrase}
                            isSet={i.passphraseSet === true}
                            value={p.secrets[secretKey]}
                            onChange={(v) => {
                              p.setSecret(secretKey, v);
                            }}
                          />
                        )}
                        {enterprise && (
                          <>
                            <TextField
                              label="RADIUS server"
                              mono
                              value={i.enterprise?.radius ?? ''}
                              onChange={(e) => {
                                update(n, {
                                  enterprise: {
                                    radius: e.target.value,
                                    eap: i.enterprise?.eap ?? 'tls',
                                    identity: i.enterprise?.identity ?? '',
                                  },
                                });
                              }}
                            />
                            <SecretField
                              label="RADIUS shared secret"
                              isSet={i.radiusSecretSet === true}
                              generate={GENERATE.radiusSecret}
                              value={p.secrets[`${i.name}.radius`]}
                              onChange={(v) => {
                                p.setSecret(`${i.name}.radius`, v);
                              }}
                            />
                            <Select
                              label="EAP method"
                              value={i.enterprise?.eap ?? 'tls'}
                              options={EAP}
                              onChange={(e) => {
                                update(n, {
                                  enterprise: {
                                    radius: i.enterprise?.radius ?? '',
                                    eap: e.target.value,
                                    identity: i.enterprise?.identity ?? '',
                                  },
                                });
                              }}
                            />
                          </>
                        )}
                      </FieldGroup>
                      {i.security !== 'open' && i.security !== 'wep' && (
                        <Checkbox
                          label="Protected management frames"
                          checked={i.pmf === true}
                          onChange={(e) => {
                            update(n, { pmf: e.target.checked });
                          }}
                        />
                      )}
                    </FieldGroup>
                  )}
                  {role === 'ap' && (
                    <FieldGroup legend="Access">
                      <FieldGroup columns={2}>
                        <Select
                          label="Bridge to"
                          optional
                          value={i.bridge ?? ''}
                          options={[
                            { value: '', label: 'None' },
                            ...p.interfaces
                              .filter((x) => x.medium === 'ethernet')
                              .map((x) => ({ value: x.name, label: x.name })),
                          ]}
                          onChange={(e) => {
                            update(n, { bridge: e.target.value });
                          }}
                        />
                        <TextField
                          label="Real host radio"
                          mono
                          optional
                          placeholder="simulated radio"
                          hint="A real radio needs security."
                          value={i.hostRadio ?? ''}
                          onChange={(e) => {
                            update(n, { hostRadio: e.target.value.trim() });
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
                          update(n, { macFilter: v as 'none' | 'allow' | 'deny' });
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
                            update(n, { macList: v });
                          }}
                        />
                      )}
                    </FieldGroup>
                  )}
                </>
              )}
            </>
          )}
        </fieldset>
        {/* What the interface is linked to, with its link conditioning when wired. */}
        {i.linkedTo && (
          <div className="sc-cfg-link">
            <span>
              Linked to <span className="sc-cfg-link__end">{i.linkedTo}</span>
            </span>
            {link && (
              <Button
                label="Configure link"
                icon={SettingsIcon}
                // aria-expanded gives it the catalog's open look while its fields show.
                variant="ghost"
                size="sm"
                aria-expanded={linkOpen}
                aria-controls={linkPanel}
                onClick={() => {
                  toggleLink(i.name);
                }}
              />
            )}
          </div>
        )}
        {link && linkOpen && (
          <div className="sc-cfg-linkbox" id={linkPanel}>
            <p className="sc-cfg-hint">
              Shared with <span className="sc-cfg-mono">{i.linkedTo}</span>: what each direction does to its
              frames; empty is clean.
            </p>
            <LinkFields
              link={link}
              {...p.linkDraft(link)}
              onChange={(aToB, bToA) => {
                p.setLinkDraft(link, aToB, bToA);
              }}
              {...(linkErrors && { errors: linkErrors })}
              readOnly={Boolean(p.readOnly)}
            />
          </div>
        )}
        {/* Card footer: where the pin sits on the node, and Remove at the end. */}
        <fieldset disabled={p.readOnly} className="sc-cfg-tab">
          <div className="sc-cfg-link">
            <div className="sc-cfg-edge" role="group" aria-label={`Pin side for ${i.name || 'interface'}`}>
              <span className="sc-cfg-edge__label" aria-hidden>
                Pin side
              </span>
              <div className="sc-cfg-edge__buttons">
                {PIN_SIDES.map((s) => (
                  <Button
                    key={s.value}
                    label={s.label}
                    icon={s.icon}
                    iconOnly
                    variant="ghost"
                    size="sm"
                    aria-pressed={i.edge === s.value}
                    onClick={() => {
                      update(n, { edge: s.value });
                    }}
                  />
                ))}
              </div>
            </div>
            <span className="sc-cfg-link__end-action">
              <Button
                label={`Remove ${i.name}`}
                icon={TrashIcon}
                variant="ghost"
                size="sm"
                reasonBeside
                {...(linked ? { disabledReason: 'Unlink to remove.' } : {})}
                onClick={() => {
                  p.setInterfaces(p.interfaces.filter((_, k) => k !== n));
                }}
              />
            </span>
          </div>
        </fieldset>
      </div>
    );
  };

  return (
    <div className="sc-cfg-tab">
      {p.interfaces.length > 0 && (
        <Accordion
          variant="card"
          defaultOpen={p.focusInterface ? [p.focusInterface] : p.interfaces.slice(0, 1).map((i) => i.name)}
          sections={p.interfaces.map((i, n) => ({
            id: i.name || String(n),
            title: i.name || 'New interface',
            tag: MEDIUM_LABEL[i.medium],
            aside: summary(i),
            children: card(i, n),
          }))}
        />
      )}
      <fieldset disabled={p.readOnly} className="sc-cfg-tab">
        <Menu
          label="Add interface"
          icon={PlusIcon}
          size="sm"
          entries={[
            {
              kind: 'item',
              label: 'Ethernet',
              icon: NetworkIcon,
              onSelect: () => {
                add('ethernet');
              },
            },
            {
              kind: 'item',
              label: 'Wi-Fi radio',
              icon: WifiIcon,
              onSelect: () => {
                add('wifi');
              },
            },
            // A CAN interface joins a bus: offered once the canvas has one, to a container, the only
            // runtime a bus's vcan interface reaches.
            ...(p.ctx.buses.length > 0 && p.cfg.runtime === 'container'
              ? [
                  {
                    kind: 'item' as const,
                    label: 'CAN interface',
                    icon: ActivityIcon,
                    onSelect: () => {
                      add('can');
                    },
                  },
                ]
              : []),
          ]}
        />
        <FieldGroup legend="Outside the scenario" columns={2}>
          <TextField
            label="Gateway"
            mono
            optional
            placeholder="e.g. 10.10.0.1"
            hint="Inside the subnet of one of its interfaces."
            value={p.cfg.gateway}
            onChange={(e) => {
              p.set({ gateway: e.target.value.trim() });
            }}
            onBlur={() => {
              p.blur('gateway');
            }}
            error={p.errorOf('gateway')}
          />
          <Select
            label="DNS resolver"
            optional
            value={p.cfg.resolver}
            hint="A dns node of the scenario, or none."
            options={[{ value: '', label: 'None' }, ...p.ctx.dnsNodes.map((d) => ({ value: d, label: d }))]}
            onChange={(e) => {
              p.set({ resolver: e.target.value });
            }}
          />
        </FieldGroup>
      </fieldset>
    </div>
  );
}
