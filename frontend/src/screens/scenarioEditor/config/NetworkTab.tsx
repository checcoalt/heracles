import {
  Accordion,
  Checkbox,
  EntryList,
  EntryTable,
  FieldGroup,
  NumberField,
  Select,
  TextField,
} from '../../../components';
import { ROUTING, type NetworkConfig, type RoutingProtocol } from './nodeConfig';
import { SecretField } from './SecretField';
import type { SectionProps } from './sectionProps';
import { count } from '../../../format/plural';
import {
  ALLOW_RULES,
  BGP_NEIGHBORS,
  MIRRORS,
  OSPF_INTERFACES,
  PASSIVE_INTERFACES,
  PEERS,
  PLAIN_INTERFACES,
  PORT_FORWARDS,
  RATE_LIMITS,
  ROUTES,
  VLANS,
  VRRP,
  withInterfaces,
  type LineTable,
} from './networkRows';
import { GENERATE } from '../../../format/secrets';

const PROTOCOL_LABEL: Record<RoutingProtocol, string> = {
  static: 'Static routes',
  ospf: 'OSPF',
  ospf6: 'OSPFv3',
  bgp: 'BGP',
  rip: 'RIP',
  ripng: 'RIPng',
  isis: 'IS-IS',
  vrrp: 'VRRP',
};

/** The protocols that run on a list of interfaces. */
const ON_INTERFACES: readonly RoutingProtocol[] = ['ospf', 'ospf6', 'rip', 'ripng', 'isis'];

/** "2 VLAN rules; spanning tree off". */
function switchingSummary(n: NetworkConfig): string {
  return [
    count(n.vlans.length, 'VLAN rule'),
    `spanning tree ${n.stp ? 'on' : 'off'}`,
    n.mirrors.length ? count(n.mirrors.length, 'mirror') : 'no mirroring',
    n.rateLimits.length ? count(n.rateLimits.length, 'rate limit') : '',
  ]
    .filter(Boolean)
    .join('; ');
}

function routingSummary(n: NetworkConfig): string {
  const parts = [
    n.protocols.length ? n.protocols.map((x) => PROTOCOL_LABEL[x]).join(', ') : 'no routing protocol',
    n.nat ? `NAT out of ${n.nat}` : '',
    n.dnat.length ? count(n.dnat.length, 'forwarded port') : '',
  ];
  return parts.filter(Boolean).join('; ');
}

function filteringSummary(n: NetworkConfig): string {
  return [count(n.forwardAllow.length, 'allow rule'), n.logDrops ? 'drops logged' : '']
    .filter(Boolean)
    .join('; ');
}

/** The table of a routing protocol's interfaces: OSPF ones carry an area and a cost. */
function interfaceTable(proto: RoutingProtocol): LineTable {
  if (proto === 'ospf' || proto === 'ospf6') return OSPF_INTERFACES;
  if (proto === 'ripng') return PLAIN_INTERFACES;
  return PASSIVE_INTERFACES;
}

interface RuleTableProps {
  label: string;
  noun: string;
  table: LineTable;
  /** The node's interfaces, offered in the table's interface columns. */
  ifaces: readonly string[];
  lines: readonly string[];
  onChange: (lines: string[]) => void;
  hint?: string;
  optional?: boolean;
}

/** A list of rules shown as a table: each line of the configuration is a row of its parts. */
function RuleTable({ table, ifaces, lines, onChange, ...rest }: RuleTableProps) {
  return (
    <EntryTable
      {...rest}
      columns={withInterfaces(table, ifaces)}
      rows={lines.map(table.toRow)}
      onChange={(rows) => {
        onChange(rows.map(table.toLine));
      }}
    />
  );
}

/** A network device: switching, routing, filtering and tunnels, each a group with its summary. */
export function NetworkTab(p: SectionProps) {
  const n = p.cfg.network;
  const set = (change: Partial<NetworkConfig>) => {
    p.set({ network: { ...n, ...change } });
  };
  const toggle = (proto: RoutingProtocol, on: boolean) => {
    set({ protocols: on ? [...n.protocols, proto] : n.protocols.filter((x) => x !== proto) });
  };
  const ifaceNames = p.interfaces.map((i) => i.name);

  const switching = (
    <div className="sc-cfg-tab">
      <RuleTable
        label="VLAN rules"
        noun="VLAN rule"
        optional
        table={VLANS}
        ifaces={ifaceNames}
        lines={n.vlans}
        onChange={(vlans) => {
          set({ vlans });
        }}
      />
      <Checkbox
        label="Spanning tree"
        checked={n.stp}
        onChange={(e) => {
          set({ stp: e.target.checked });
        }}
      />
      <RuleTable
        label="Port mirroring"
        noun="mirror"
        optional
        table={MIRRORS}
        ifaces={ifaceNames}
        lines={n.mirrors}
        onChange={(mirrors) => {
          set({ mirrors });
        }}
      />
      <RuleTable
        label="Rate limits"
        noun="limit"
        optional
        table={RATE_LIMITS}
        ifaces={ifaceNames}
        lines={n.rateLimits}
        onChange={(rateLimits) => {
          set({ rateLimits });
        }}
      />
    </div>
  );

  const routing = (
    <div className="sc-cfg-tab">
      <TextField
        label="Router ID"
        mono
        optional
        placeholder="automatic"
        hint="Shared by every protocol."
        value={n.routerId}
        onChange={(e) => {
          set({ routerId: e.target.value.trim() });
        }}
      />
      <FieldGroup legend="Protocols">
        <div className="sc-cfg-checks">
          {ROUTING.map((proto) => (
            <Checkbox
              key={proto}
              label={PROTOCOL_LABEL[proto]}
              checked={n.protocols.includes(proto)}
              onChange={(e) => {
                toggle(proto, e.target.checked);
              }}
            />
          ))}
        </div>
      </FieldGroup>
      {n.protocols.includes('static') && (
        <RuleTable
          label="Static routes"
          noun="route"
          table={ROUTES}
          ifaces={ifaceNames}
          lines={n.routes}
          onChange={(routes) => {
            set({ routes });
          }}
        />
      )}
      {ON_INTERFACES.filter((x) => n.protocols.includes(x)).map((proto) => (
        <RuleTable
          key={proto}
          label={`${PROTOCOL_LABEL[proto]} interfaces`}
          noun="interface"
          table={interfaceTable(proto)}
          ifaces={ifaceNames}
          lines={n.interfaces[proto] ?? []}
          onChange={(v) => {
            set({ interfaces: { ...n.interfaces, [proto]: v } });
          }}
        />
      ))}
      {n.protocols.includes('ospf') && (
        <SecretField
          label="OSPF MD5 key"
          generate={GENERATE.ospfKey}
          isSet={n.ospfKeySet}
          clearable
          value={p.secrets['ospf.key']}
          hint="Key ID 1, shared by every OSPF interface."
          onChange={(v) => {
            p.setSecret('ospf.key', v);
          }}
        />
      )}
      {n.protocols.includes('isis') && (
        <TextField
          label="IS-IS NET"
          mono
          value={n.isisNet}
          placeholder="e.g. 49.0001.0100.1000.0001.00"
          hint="The network entity title of this router."
          onChange={(e) => {
            set({ isisNet: e.target.value.trim() });
          }}
        />
      )}
      {n.protocols.includes('bgp') && (
        <>
          <NumberField
            label="BGP AS number"
            min={1}
            max={4294967295}
            value={n.bgpAsn}
            onChange={(bgpAsn) => {
              set({ bgpAsn });
            }}
            steppers={false}
          />
          <RuleTable
            label="BGP neighbors"
            noun="neighbor"
            table={BGP_NEIGHBORS}
            ifaces={ifaceNames}
            lines={n.bgpNeighbors}
            onChange={(bgpNeighbors) => {
              set({ bgpNeighbors });
            }}
          />
        </>
      )}
      {n.protocols.includes('vrrp') && (
        <RuleTable
          label="VRRP instances"
          noun="instance"
          table={VRRP}
          ifaces={ifaceNames}
          lines={n.vrrp}
          onChange={(vrrp) => {
            set({ vrrp });
          }}
        />
      )}
      {n.protocols.some((x) => x !== 'static' && x !== 'vrrp') && (
        <EntryList
          label="Redistribute"
          noun="route source"
          mono
          optional
          placeholder="connected"
          hint="connected, static, or another protocol."
          values={n.redistribute}
          onChange={(redistribute) => {
            set({ redistribute });
          }}
        />
      )}
      <Select
        label="NAT out of"
        optional
        value={n.nat}
        hint="Masquerades traffic leaving this interface."
        options={[{ value: '', label: 'No NAT' }, ...ifaceNames.map((x) => ({ value: x, label: x }))]}
        onChange={(e) => {
          set({ nat: e.target.value });
        }}
      />
      <RuleTable
        label="Port forwarding"
        noun="forwarded port"
        optional
        table={PORT_FORWARDS}
        ifaces={ifaceNames}
        lines={n.dnat}
        onChange={(dnat) => {
          set({ dnat });
        }}
      />
      <EntryList
        label="Advanced: extra FRR lines"
        noun="line"
        mono
        optional
        placeholder="ip forwarding"
        hint="Appended to the generated configuration as they are."
        values={n.customLines}
        onChange={(customLines) => {
          set({ customLines });
        }}
      />
    </div>
  );

  const filtering = (
    <div className="sc-cfg-tab">
      <RuleTable
        label="Allow rules"
        noun="rule"
        hint="An empty cell matches anything."
        table={ALLOW_RULES}
        ifaces={ifaceNames}
        lines={n.forwardAllow}
        onChange={(forwardAllow) => {
          set({ forwardAllow });
        }}
      />
      <Checkbox
        label="Log dropped packets"
        checked={n.logDrops}
        onChange={(e) => {
          set({ logDrops: e.target.checked });
        }}
      />
    </div>
  );

  const tunnels = (
    <div className="sc-cfg-tab">
      <Checkbox
        label="WireGuard"
        checked={n.wireguard}
        onChange={(e) => {
          set({ wireguard: e.target.checked });
        }}
      />
      {n.wireguard && (
        <>
          <FieldGroup columns={2}>
            <NumberField
              label="Listen port"
              min={1}
              max={65535}
              optional
              value={n.wgPort}
              steppers={false}
              onChange={(wgPort) => {
                set({ wgPort });
              }}
            />
            <TextField
              label="Address"
              mono
              value={n.wgAddress}
              placeholder="e.g. 10.99.0.1/24"
              onChange={(e) => {
                set({ wgAddress: e.target.value.trim() });
              }}
            />
          </FieldGroup>
          <SecretField
            label="Private key"
            generate={GENERATE.wireguardKey}
            isSet={n.wgKeySet}
            value={p.secrets['wg.key']}
            onChange={(v) => {
              p.setSecret('wg.key', v);
            }}
          />
          <RuleTable
            label="Peers"
            noun="peer"
            table={PEERS}
            ifaces={ifaceNames}
            lines={n.wgPeers}
            onChange={(wgPeers) => {
              set({ wgPeers });
            }}
          />
        </>
      )}
    </div>
  );

  return (
    <div className="sc-cfg-tab">
      <Accordion
        variant="card"
        sections={[
          { id: 'switching', title: 'Switching', aside: switchingSummary(n), children: switching },
          ...(n.router || n.firewall
            ? [
                { id: 'routing', title: 'Routing', aside: routingSummary(n), children: routing },
                {
                  id: 'tunnels',
                  title: 'Tunnels',
                  aside: n.wireguard ? 'WireGuard' : 'off',
                  children: tunnels,
                },
              ]
            : []),
          ...(n.firewall
            ? [{ id: 'filtering', title: 'Filtering', aside: filteringSummary(n), children: filtering }]
            : []),
        ]}
      />
    </div>
  );
}
