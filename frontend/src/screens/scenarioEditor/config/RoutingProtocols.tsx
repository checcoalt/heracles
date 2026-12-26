import { useRef, type ReactNode } from 'react';
import {
  Accordion,
  Button,
  EntryList,
  FieldGroup,
  Menu,
  Select,
  TextField,
  type EntryTableRow,
} from '../../../components';
import { count } from '../../../format/plural';
import { PlusIcon, TrashIcon } from '../../../icons';
import { GENERATE } from '../../../format/secrets';
import { BgpNeighbors } from './BgpNeighbors';
import type { RoutingPassword } from './configTypes';
import {
  ISIS_INTERFACES,
  OSPF_INTERFACES,
  RIP_INTERFACES,
  ROUTES,
  VRRP,
  type RuleColumn,
} from './networkRows';
import { ROUTING, type NetworkConfig, type RoutingProtocol } from './nodeConfig';
import { NumberText } from './NumberText';
import { RuleTable, type NetworkForm } from './RuleTable';
import { SecretField } from './SecretField';

const PROTOCOL_LABEL: Record<RoutingProtocol, string> = {
  static: 'Static routes',
  ospf: 'OSPF',
  bgp: 'BGP',
  rip: 'RIP',
  isis: 'IS-IS',
  vrrp: 'VRRP',
};

/** The password RIP or IS-IS shares on its interfaces, and how it travels once there is one. */
function PasswordFields({
  protocol,
  auth,
  onChange,
}: {
  protocol: string;
  auth: RoutingPassword;
  onChange: (auth: RoutingPassword) => void;
}) {
  return (
    <>
      <SecretField
        label="Password"
        name={`${protocol} password`}
        generate={GENERATE.routingKey}
        clearable
        value={auth.key}
        hint={`Shared by every ${protocol} interface.`}
        onChange={(key) => {
          onChange({ ...auth, key });
        }}
      />
      {auth.key && (
        <Select
          label="Password sent as"
          aria-label={`${protocol} password sent as`}
          value={auth.mode}
          options={[
            { value: 'md5', label: 'MD5 digest' },
            { value: 'text', label: 'Clear text' },
          ]}
          onChange={(e) => {
            onChange({ ...auth, mode: e.target.value });
          }}
        />
      )}
    </>
  );
}

/** What a protocol's card says it has: "2 interfaces; MD5 key; redistributes connected". */
function summary(n: NetworkConfig, proto: RoutingProtocol): string {
  const ifaces = n.interfaces[proto];
  const from = n.redistribute[proto]?.filter(Boolean).join(', ');
  const parts: Record<RoutingProtocol, readonly string[]> = {
    static: [count(n.routes.length, 'route')],
    ospf: [n.ospfKey && 'MD5 key'],
    bgp: [n.bgpAsn && `AS ${n.bgpAsn}`, count(n.bgpNeighbors.length, 'neighbor')],
    rip: [n.ripAuth.key && 'password'],
    isis: [n.isisAuth.key && 'password'],
    vrrp: [count(n.vrrp.length, 'instance')],
  };
  return [ifaces && count(ifaces.length, 'interface'), ...parts[proto], from && `redistributes ${from}`]
    .filter(Boolean)
    .join('; ');
}

/** The routing protocols a router runs, each a card with its settings, and those it can add. */
export function RoutingProtocols({
  n,
  set,
  ifaces,
  form,
}: {
  n: NetworkConfig;
  set: (change: Partial<NetworkConfig>) => void;
  /** The interfaces a protocol can run on. */
  ifaces: readonly string[];
  form: NetworkForm;
}) {
  const addRef = useRef<HTMLDivElement>(null);
  const interfaces = (proto: RoutingProtocol, table: readonly RuleColumn[]) => (
    <RuleTable
      form={form}
      id={proto}
      label="Interfaces"
      noun="interface"
      table={table}
      ifaces={ifaces}
      rows={n.interfaces[proto] ?? []}
      onChange={(rows: EntryTableRow[]) => {
        set({ interfaces: { ...n.interfaces, [proto]: rows } });
      }}
    />
  );
  const redistribute = (proto: RoutingProtocol) => (
    <EntryList
      label="Redistribute"
      noun="route source"
      mono
      optional
      placeholder="connected"
      hint="connected, static, or another protocol this node runs."
      values={n.redistribute[proto] ?? []}
      onChange={(v) => {
        set({ redistribute: { ...n.redistribute, [proto]: v } });
      }}
    />
  );

  const settings = (proto: RoutingProtocol): ReactNode => {
    switch (proto) {
      case 'static':
        return (
          <RuleTable
            form={form}
            id="static"
            label="Routes"
            noun="route"
            table={ROUTES}
            ifaces={ifaces}
            rows={n.routes}
            onChange={(routes) => {
              set({ routes });
            }}
          />
        );
      case 'ospf':
        return (
          <>
            {interfaces(proto, OSPF_INTERFACES)}
            <SecretField
              label="MD5 key"
              generate={GENERATE.routingKey}
              clearable
              value={n.ospfKey}
              hint="Shared by every OSPF interface."
              onChange={(v) => {
                set({ ospfKey: v });
              }}
            />
            {n.ospfKey && (
              <NumberText
                form={form}
                id="ospf.keyId"
                label="Key ID"
                value={n.ospfKeyId}
                hint="The same on every router that shares the key."
                onChange={(ospfKeyId) => {
                  set({ ospfKeyId });
                }}
              />
            )}
            {redistribute(proto)}
          </>
        );
      case 'bgp':
        return (
          <>
            <NumberText
              form={form}
              id="bgp.asn"
              label="AS number"
              value={n.bgpAsn}
              onChange={(bgpAsn) => {
                set({ bgpAsn });
              }}
            />
            <BgpNeighbors
              form={form}
              neighbors={n.bgpNeighbors}
              onChange={(bgpNeighbors) => {
                set({ bgpNeighbors });
              }}
            />
            <EntryList
              label="Networks"
              noun="network"
              mono
              optional
              placeholder="10.10.0.0/24"
              hint="Prefixes this router originates."
              values={n.bgpNetworks}
              onChange={(bgpNetworks) => {
                set({ bgpNetworks });
              }}
            />
            {redistribute(proto)}
          </>
        );
      case 'rip':
        return (
          <>
            {interfaces(proto, RIP_INTERFACES)}
            <PasswordFields
              protocol="RIP"
              auth={n.ripAuth}
              onChange={(ripAuth) => {
                set({ ripAuth });
              }}
            />
            {redistribute(proto)}
          </>
        );
      case 'isis':
        return (
          <>
            <FieldGroup columns={2}>
              <TextField
                label="NET"
                mono
                value={n.isisNet}
                placeholder="e.g. 49.0001.0100.1000.0001.00"
                hint="The network entity title of this router."
                onChange={(e) => {
                  set({ isisNet: e.target.value.trim() });
                }}
                onBlur={() => {
                  form.blur('network.isis.net');
                }}
                error={form.errorOf('network.isis.net')}
              />
              <Select
                label="Level"
                value={n.isisLevel}
                options={[
                  { value: '', label: 'Default (levels 1 and 2)' },
                  { value: 'level-1', label: 'Level 1' },
                  { value: 'level-2', label: 'Level 2' },
                  { value: 'level-1-2', label: 'Levels 1 and 2' },
                ]}
                onChange={(e) => {
                  set({ isisLevel: e.target.value });
                }}
              />
            </FieldGroup>
            {interfaces(proto, ISIS_INTERFACES)}
            <PasswordFields
              protocol="IS-IS"
              auth={n.isisAuth}
              onChange={(isisAuth) => {
                set({ isisAuth });
              }}
            />
            {redistribute(proto)}
          </>
        );
      case 'vrrp':
        return (
          <RuleTable
            form={form}
            id="vrrp"
            label="Instances"
            noun="instance"
            table={VRRP}
            ifaces={ifaces}
            rows={n.vrrp}
            onChange={(vrrp) => {
              set({ vrrp });
            }}
          />
        );
    }
  };

  const on = ROUTING.filter((proto) => n.protocols.includes(proto));
  const off = ROUTING.filter((proto) => !n.protocols.includes(proto));
  return (
    <FieldGroup legend="Routing protocols">
      <Accordion
        variant="card"
        openAdded
        sections={on.map((proto) => ({
          id: proto,
          title: PROTOCOL_LABEL[proto],
          aside: summary(n, proto),
          errors: form.errorsIn(proto),
          children: (
            <div className="sc-cfg-tab" role="group" aria-label={PROTOCOL_LABEL[proto]}>
              {settings(proto)}
              <Button
                label={`Remove ${PROTOCOL_LABEL[proto]}`}
                icon={TrashIcon}
                variant="ghost"
                size="sm"
                onClick={() => {
                  // What it had stays in the draft, unsent, for when it is added again.
                  set({ protocols: n.protocols.filter((x) => x !== proto) });
                  requestAnimationFrame(() => addRef.current?.querySelector('button')?.focus());
                }}
              />
            </div>
          ),
        }))}
      />
      {off.length > 0 && (
        <div ref={addRef}>
          <Menu
            label="Add protocol"
            icon={PlusIcon}
            size="sm"
            entries={off.map((proto) => ({
              kind: 'item' as const,
              label: PROTOCOL_LABEL[proto],
              onSelect: () => {
                set({ protocols: [...n.protocols, proto] });
              },
            }))}
          />
        </div>
      )}
    </FieldGroup>
  );
}
