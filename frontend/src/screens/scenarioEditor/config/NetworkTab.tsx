import { useCallback, useState } from 'react';
import {
  Accordion,
  Button,
  Checkbox,
  EntryList,
  FieldGroup,
  Select,
  TextField,
  focusFirstError,
} from '../../../components';
import type { Node } from '../../../api/generated/heracles/v1/topology_pb';
import { networkToWire, routes } from '../../../api/networkConfig';
import { configFromWire, configured } from '../../../api/nodeConfig';
import { CodeDrawer } from '../../../features/code/CodeDrawer';
import { count } from '../../../format/plural';
import { GENERATE } from '../../../format/secrets';
import { FileIcon } from '../../../icons';
import type { NetworkConfig } from './nodeConfig';
import {
  ALLOW_RULES,
  MIRRORS,
  networkErrors,
  PEERS,
  PORT_FORWARDS,
  RATE_LIMITS,
  ROUTED_VLANS,
  VLANS,
  vlanInterfaces,
} from './networkRows';
import { RoutingProtocols } from './RoutingProtocols';
import { NumberText } from './NumberText';
import { RuleTable, type NetworkForm } from './RuleTable';
import { SecretField } from './SecretField';
import type { ConfigContext, SectionProps } from './sectionProps';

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
    n.routerId ? `ID ${n.routerId}` : '',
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

/** The script a deploy would run for the node, read-only. */
function ScriptDrawer({
  name,
  node,
  read,
  onClose,
}: {
  name: string;
  node: Node;
  read: ConfigContext['networkScript'];
  onClose: () => void;
}) {
  const load = useCallback(async () => ({ text: await read(node) }), [read, node]);
  return (
    <CodeDrawer
      title={`Script of ${name}`}
      meta="What a deploy would run with these settings. The keys and passwords of the fields are hidden; extra commands show as typed."
      what="the script"
      language="shell"
      load={load}
      onClose={onClose}
    />
  );
}

/** A network device: switching, routing, filtering and tunnels, each a group with its summary. */
export function NetworkTab(p: SectionProps) {
  const n = p.cfg.network;
  const set = (change: Partial<NetworkConfig>) => {
    p.set({ network: { ...n, ...change } });
  };
  // The node as it was when its script was asked for.
  const [shown, setShown] = useState<Node>();
  // The sections of the role it opened with, what it carried of another role included: they stay as it is edited.
  const opened = configFromWire(p.node.wire).network;
  const routing = routes(networkToWire(opened));
  const filters = opened.firewall || opened.forwardAllow.length > 0 || opened.logDrops;
  const vlanAddresses = routing || opened.vlans.some((v) => v.addresses);
  const ports = p.interfaces.map((i) => i.name);
  const routed = [...ports, ...vlanInterfaces(n)];
  // Where forwarded traffic can also go: the tunnel, and outside the scenario.
  const crossed = [...routed, ...(n.wireguard ? ['wg0'] : []), 'eth0'];

  const wrong = Object.keys(networkErrors(n));
  const errorsIn = (...parts: string[]) =>
    wrong.filter((key) => parts.some((x) => key.startsWith(`network.${x}.`)) && p.errorOf(key)).length;
  const form: NetworkForm = { errorOf: p.errorOf, blur: p.blur, errorsIn };

  const switching = (
    <div className="sc-cfg-tab">
      <RuleTable
        id="vlans"
        form={form}
        label="VLAN rules"
        noun="VLAN rule"
        optional
        table={vlanAddresses ? ROUTED_VLANS : VLANS}
        ifaces={ports}
        {...(vlanAddresses && {
          hint: 'A trunk can have an address on each of its VLANs, as in 10:10.0.10.1/24.',
        })}
        rows={n.vlans}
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
        id="mirrors"
        form={form}
        label="Port mirroring"
        noun="mirror"
        optional
        table={MIRRORS}
        ifaces={ports}
        rows={n.mirrors}
        onChange={(mirrors) => {
          set({ mirrors });
        }}
      />
      <RuleTable
        id="rateLimits"
        form={form}
        label="Rate limits"
        noun="limit"
        optional
        table={RATE_LIMITS}
        ifaces={routed}
        rows={n.rateLimits}
        onChange={(rateLimits) => {
          set({ rateLimits });
        }}
      />
    </div>
  );

  const forwarding = (
    <div className="sc-cfg-tab">
      <TextField
        label="Router ID"
        mono
        optional
        placeholder="automatic"
        hint="Announced by the routing protocols; static routes use none."
        value={n.routerId}
        onChange={(e) => {
          set({ routerId: e.target.value.trim() });
        }}
      />
      <Select
        label="NAT out of"
        optional
        value={n.nat}
        hint="Masquerades traffic leaving this interface. eth0 leads outside the scenario."
        options={[
          { value: '', label: 'No NAT' },
          // An interface removed since stays a choice.
          ...[...new Set([...crossed, ...(n.nat ? [n.nat] : [])])].map((x) => ({ value: x, label: x })),
        ]}
        onChange={(e) => {
          set({ nat: e.target.value });
        }}
      />
      <RuleTable
        id="dnat"
        form={form}
        label="Port forwarding"
        noun="forwarded port"
        optional
        table={PORT_FORWARDS}
        ifaces={crossed}
        rows={n.dnat}
        onChange={(dnat) => {
          set({ dnat });
        }}
      />
    </div>
  );

  const filtering = (
    <div className="sc-cfg-tab">
      <RuleTable
        id="forwardAllow"
        form={form}
        label="Allow rules"
        noun="rule"
        hint="An empty protocol, source, destination or port matches anything."
        table={ALLOW_RULES}
        ifaces={crossed}
        rows={n.forwardAllow}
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
            <NumberText
              form={form}
              id="wireguard.port"
              label="Listen port"
              value={n.wgPort}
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
              onBlur={() => {
                p.blur('network.wireguard.address');
              }}
              error={p.errorOf('network.wireguard.address')}
            />
          </FieldGroup>
          <SecretField
            label="Private key"
            generate={GENERATE.wireguardKey}
            value={n.wgKey}
            error={p.errorOf('network.wireguard.key')}
            onChange={(v) => {
              set({ wgKey: v });
            }}
          />
          <RuleTable
            id="wireguard"
            form={form}
            label="Peers"
            noun="peer"
            table={PEERS}
            ifaces={crossed}
            rows={n.wgPeers}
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
      <fieldset disabled={p.readOnly} className="sc-cfg-tab">
        <Accordion
          variant="card"
          sections={[
            {
              id: 'switching',
              title: 'Switching',
              aside: switchingSummary(n),
              errors: errorsIn('vlans', 'mirrors', 'rateLimits'),
              children: switching,
            },
            ...(routing
              ? [
                  {
                    id: 'routing',
                    title: 'Routing',
                    aside: routingSummary(n),
                    errors: errorsIn('dnat'),
                    children: forwarding,
                  },
                ]
              : []),
            {
              id: 'tunnels',
              title: 'Tunnels',
              aside: n.wireguard ? 'WireGuard' : 'off',
              errors: errorsIn('wireguard'),
              children: tunnels,
            },
            ...(filters
              ? [
                  {
                    id: 'filtering',
                    title: 'Filtering',
                    aside: filteringSummary(n),
                    errors: errorsIn('forwardAllow'),
                    children: filtering,
                  },
                ]
              : []),
            {
              id: 'commands',
              title: 'Advanced',
              aside: count(n.customLines.length, 'extra shell command'),
              children: (
                <EntryList
                  label="Extra shell commands"
                  noun="command"
                  mono
                  optional
                  placeholder="ip route add blackhole 10.99.0.0/16"
                  hint="Run once at the end of the node's script, before its links are connected. One that fails stops the node."
                  values={n.customLines}
                  onChange={(customLines) => {
                    set({ customLines });
                  }}
                />
              ),
            },
          ]}
        />
        {routing && <RoutingProtocols n={n} set={set} ifaces={routed} form={form} />}
      </fieldset>
      <Button
        label="View script"
        icon={FileIcon}
        size="sm"
        onClick={() => {
          // The check of Save: what is wrong is shown, and no script of it.
          wrong.forEach(p.blur);
          if (wrong.length > 0) focusFirstError();
          else setShown(configured(p.node.wire, p.cfg));
        }}
      />
      {shown && (
        <ScriptDrawer
          name={p.name}
          node={shown}
          read={p.ctx.networkScript}
          onClose={() => {
            setShown(undefined);
          }}
        />
      )}
    </div>
  );
}
