import { create } from '@bufbuild/protobuf';
import type { Meta, StoryObj } from '@storybook/react';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { SAMPLE_MODEL } from '../canvas/sampleModel';
import type { NodeInterface } from '../topology/types';
import { NodeConfigDialog, useNodeConfig, type NodeConfigDialogProps } from './NodeConfigDialog';
import { tabLabel } from './nodeConfig';
import { SAMPLE_PROTOCOLS } from './sampleConfig';
import { ALL_TABS, SHOWCASE_NODE } from './showcaseNode';

const byType = (type: string) => {
  const n = SAMPLE_MODEL.nodes.find((x) => x.node.type === type)?.node;
  if (!n) throw new Error(`no ${type} in the sample`);
  return n;
};
const SCRIPT = `set -e

iptables -t nat -A POSTROUTING -o 'eth0' -j MASQUERADE

exec sleep infinity
`;
const CTX = {
  aps: SAMPLE_MODEL.nodes.flatMap(({ node }) =>
    node.interfaces.filter((i) => i.role === 'ap').map((radio) => ({ node: node.name, radio })),
  ),
  buses: [{ name: 'can-a', members: [{ node: 'plc-1', iface: 'can0' }] }],
  files: ['files/plc/plc1.st', 'files/plc/plant.py'],
  fileUsers: new Map(),
  dnsNodes: [],
  protocols: SAMPLE_PROTOCOLS,
  networkScript: () => Promise.resolve(SCRIPT),
};

/** The showcase's device alone, on a network node. */
const FIREWALL = create(NodeSchema, {
  runtime: 'network',
  category: 'network',
  networkDevice: SHOWCASE_NODE.wire.networkDevice,
});

const PORTS: readonly NodeInterface[] = ['eth1', 'eth2', 'eth3', 'eth4'].map((name) => ({
  name,
  medium: 'ethernet',
  edge: 'top',
}));

const meta = {
  title: 'Screens/Scenario editor/Node configuration',
  component: NodeConfigDialog,
  args: {
    node: byType('OpenPLC'),
    taken: new Set(['sw-1']),
    ctx: CTX,
    onSave: () => undefined,
    onClose: () => undefined,
  },
} satisfies Meta<typeof NodeConfigDialog>;
export default meta;
type Story = StoryObj<typeof meta>;

/** An OpenPLC: Overview, Interfaces, OpenPLC, Signals, Protocols, Container, Security. */
export const OpenPlc: Story = {};

/** An access point: its radio card, role first. */
export const AccessPoint: Story = { args: { node: byType('Access point'), initialTab: 'Interfaces' } };

/** A VM node: the guest, its resources and readiness. */
export const VirtualMachine: Story = { args: { node: byType('HMI') } };

/** A switch: one Network tab with its groups. */
export const Network: Story = { args: { node: byType('Switch'), initialTab: 'Network' } };

/** A firewall that runs every protocol: the Network tab with each setting it can have. */
export const Firewall: Story = {
  args: {
    node: { ...SHOWCASE_NODE, name: 'fw-1', type: 'Firewall', wire: FIREWALL, interfaces: PORTS },
    initialTab: 'Network',
  },
};

/** Opened from a problem: the tab it names, with its count. */
export const FromProblem: Story = {
  args: {
    initialTab: 'Signals',
    problems: [
      {
        code: 'signal_two_writers',
        target: { kind: 'node', name: 'plc-1' },
        section: 'Signals',
        problem: 'P101.cmd has two writers.',
        remedy: 'Keep one.',
        severity: 'error',
      },
    ],
  },
};

/** While deployed: read only, the Overview opening with the running node. */
export const Deployed: Story = {
  args: {
    deployed: true,
    locked: 'Stop the scenario to change the topology.',
    onStop: () => undefined,
    runtime: {
      state: 'Running',
      since: 'for 12 min',
      facts: [
        ['eth1', '10.10.0.11/24'],
        ['container', 'heracles-swat-s1-plc-1'],
      ],
      usage: {
        cpuPercent: 142.33,
        cores: 8,
        memoryBytes: 182 * 1024 * 1024,
        memoryLimitBytes: 512 * 1024 * 1024,
      },
    },
  },
};

/** Every tab of the dialog laid out one under the other, each with the fields it shows. */
function AllTabs(props: NodeConfigDialogProps) {
  const c = useNodeConfig(props);
  return (
    <div
      style={{
        display: 'grid',
        gap: 'var(--space-8)',
        maxWidth: '52rem',
        margin: '0 auto',
        padding: 'var(--space-6)',
      }}
    >
      {c.tabs.map((id) => (
        <section
          key={id}
          style={{
            display: 'grid',
            gap: 'var(--space-4)',
            paddingBlockEnd: 'var(--space-6)',
            borderBlockEnd: 'var(--size-border-thin) solid var(--border-divider)',
          }}
        >
          <h2 style={{ margin: 0, fontSize: 'var(--type-h3-size)' }}>{tabLabel(id)}</h2>
          {c.content(id)}
        </section>
      ))}
    </div>
  );
}

/**
 * Showcase: every tab of the dialog on one node, each field filled, one under the other. No real
 * node kind has them all (the runner tabs, Network, VM and Hardware exclude each other); it is
 * here to judge the layouts.
 */
export const Showcase: Story = {
  args: {
    node: SHOWCASE_NODE,
    tabs: ALL_TABS,
    ctx: {
      ...CTX,
      files: ['files/plc/plc1.st', 'files/plc/plant.py', 'files/ctrl/pid.py'],
      dnsNodes: ['dns-1'],
    },
  },
  render: (args) => <AllTabs {...args} />,
};
