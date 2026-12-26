import { useId, useState } from 'react';
import { Accordion, Button, FieldGroup, Menu, Select, TextField } from '../../../components';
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
import { linkAt } from '../canvas/links';
import { DEFAULT_FREQUENCY_MHZ, RADIO_FIELDS, roleOf } from '../topology/radio';
import type { Edge, Medium, NodeInterface } from '../topology/types';
import type { SectionProps } from './sectionProps';
import { LinkFields } from './LinkFields';
import { RadioFields, ROLES } from './RadioFields';

const MEDIUM_LABEL = { ethernet: 'Ethernet', wifi: 'Wi-Fi radio', can: 'CAN' } as const;

const PIN_SIDES: readonly { value: Edge; label: string; icon: IconComponent }[] = [
  { value: 'top', label: 'Top', icon: ArrowUpIcon },
  { value: 'bottom', label: 'Bottom', icon: ArrowDownIcon },
  { value: 'left', label: 'Left', icon: ArrowLeftIcon },
  { value: 'right', label: 'Right', icon: ArrowRightIcon },
];

/** A short summary of an interface for its card's header. */
function summary(i: NodeInterface, linkedTo: string | undefined): string {
  const role =
    i.medium === 'wifi' ? ROLES.find((r) => r.value === roleOf(i))?.label.toLowerCase() : undefined;
  const where = linkedTo ? `to ${linkedTo}` : i.bus ? `on ${i.bus}` : 'free';
  return [i.address, role, i.ssid, where].filter(Boolean).join(', ');
}

/** The interfaces, one card each, then how the node reaches outside the scenario. */
export function InterfacesTab(p: SectionProps) {
  const panelId = useId();
  const resolversId = useId();
  const farEnd = (i: NodeInterface) => p.farEnds.get(`${p.node.name} ${i.name}`);
  // Interfaces whose link fields are open; a link with errors after Save opens by itself.
  const [opened, setOpened] = useState<ReadonlySet<string>>(new Set());
  const failing = p.interfaces.filter((i) => {
    const l = linkAt(p.links, p.node.name, i.name);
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
  /** Takes a CAN interface off its bus. */
  const leaveBus = (n: number) => {
    p.setInterfaces(
      p.interfaces.map((x, k) =>
        k === n ? (Object.fromEntries(Object.entries(x).filter(([f]) => f !== 'bus')) as NodeInterface) : x,
      ),
    );
  };
  const add = (medium: Medium) => {
    const name = nextIfaceName(p.interfaces, medium);
    // A CAN interface taps the first bus, on the bottom edge, nearer the bus bar.
    const bus = p.ctx.buses[0]?.name;
    p.setInterfaces([
      ...p.interfaces,
      medium === 'can'
        ? { name, medium, edge: 'bottom', ...(bus ? { bus } : {}) }
        : {
            name,
            medium,
            edge: 'top',
            ...(medium === 'wifi' && { role: 'ap' as const, frequencyMhz: DEFAULT_FREQUENCY_MHZ }),
          },
    ]);
  };

  /** The fields of one interface. */
  const card = (i: NodeInterface, n: number) => {
    const key = `iface.${String(n)}`;
    const linkedTo = farEnd(i);
    const linked = Boolean(linkedTo) || Boolean(i.bus);
    // A wired link of this interface: its conditioning opens under the card's last line.
    const link = i.medium === 'ethernet' ? linkAt(p.links, p.node.name, i.name) : undefined;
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
                hint="Empty: from the node's name."
                value={i.mac ?? ''}
                onChange={(e) => {
                  update(n, { mac: e.target.value.trim() });
                }}
                onBlur={() => {
                  p.blur(`${key}.mac`);
                }}
                error={p.errorOf(`${key}.mac`)}
              />
            )}
            {i.medium === 'can' && (
              <Select
                label="Bus"
                optional
                value={i.bus ?? ''}
                options={[
                  { value: '', label: 'Not on a bus' },
                  ...p.ctx.buses.map((b) => ({ value: b.name, label: b.name })),
                ]}
                hint="The CAN bus this interface taps."
                onChange={(e) => {
                  if (e.target.value) update(n, { bus: e.target.value });
                  else leaveBus(n);
                }}
              />
            )}
          </FieldGroup>
          {i.medium === 'wifi' && (
            <RadioFields
              radio={i}
              onChange={(next) => {
                update(n, next);
              }}
              errorOf={(field) => p.errorOf(`${key}.${field}`)}
              aps={p.ctx.aps}
              linkedTo={linkedTo}
            />
          )}
        </fieldset>
        {/* What the interface is linked to, with its link conditioning when wired. */}
        {linkedTo && (
          <div className="sc-cfg-link">
            <span>
              Linked to <span className="sc-cfg-link__end">{linkedTo}</span>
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
              Shared with <span className="sc-cfg-mono">{linkedTo}</span>: what each direction does to its
              frames; empty is clean.
              {p.deployed && ' The dialog of a running link changes those in force.'}
            </p>
            <fieldset disabled={p.readOnly} className="sc-cfg-tab">
              <LinkFields
                link={link}
                {...p.linkDraft(link)}
                onChange={(aToB, bToA) => {
                  p.setLinkDraft(link, aToB, bToA);
                }}
                {...(linkErrors && { errors: linkErrors })}
              />
            </fieldset>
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
          defaultOpen={[
            String(
              Math.max(
                0,
                p.interfaces.findIndex((i) => i.name === p.focusInterface),
              ),
            ),
          ]}
          sections={p.interfaces.map((i, n) => ({
            // By place: the name changes as it is typed.
            id: String(n),
            title: i.name || 'New interface',
            tag: MEDIUM_LABEL[i.medium],
            aside: summary(i, farEnd(i)),
            errors: ['name', 'address', 'mac', ...RADIO_FIELDS].filter((f) =>
              p.errorOf(`iface.${String(n)}.${f}`),
            ).length,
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
            // A guest cannot reach the simulated air.
            ...(p.cfg.runtime !== 'vm'
              ? [
                  {
                    kind: 'item' as const,
                    label: 'Wi-Fi radio',
                    icon: WifiIcon,
                    onSelect: () => {
                      add('wifi');
                    },
                  },
                ]
              : []),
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
          <TextField
            label="DNS resolver"
            mono
            optional
            placeholder="1.1.1.1 or a dns node"
            hint="A dns node of the scenario, or the IPv4 address of an outside server."
            list={resolversId}
            value={p.cfg.resolver}
            onChange={(e) => {
              p.set({ resolver: e.target.value.trim() });
            }}
            onBlur={() => {
              p.blur('resolver');
            }}
            error={p.errorOf('resolver')}
          />
          <datalist id={resolversId}>
            {p.ctx.dnsNodes.map((d) => (
              <option key={d} value={d} />
            ))}
          </datalist>
        </FieldGroup>
      </fieldset>
    </div>
  );
}
