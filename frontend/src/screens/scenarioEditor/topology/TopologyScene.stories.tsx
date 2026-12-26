import type { Meta, StoryObj } from '@storybook/react';
import { FAR_NODES, LINKS, NEAR_BUSES, NEAR_NODES, PLANT, PLC } from './sampleTopology';
import { TopologyScene, linkKey } from './TopologyScene';

const meta = {
  title: 'Screens/Scenario editor/Topology/TopologyScene',
  component: TopologyScene,
  args: {
    label: 'Topology of swat-s1',
    zoom: 'card',
    width: 880,
    height: 620,
    nodes: NEAR_NODES,
    links: LINKS,
    buses: NEAR_BUSES,
  },
} satisfies Meta<typeof TopologyScene>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Near zoom: wide cards, orthogonal links in their medium, a CAN bus; plc-1 selected. */
export const Near: Story = {};

/** The same topology far away: symbols, pins as dots, names under them. */
export const Far: Story = { args: { zoom: 'symbol', nodes: FAR_NODES } };

/** A selected link turns accent. */
export const SelectedLink: Story = {
  args: {
    links: LINKS.map((l, i) => (i === 0 ? { ...l, selected: true } : l)),
    nodes: NEAR_NODES.map((n) => ({ ...n, selected: false })),
  },
};

/** Marks on links: one the scenario conditions, one changed while running. */
export const ConditionedLinks: Story = {
  args: {
    linkMarks: new Map(
      LINKS.slice(0, 2).map((l, i) => [
        linkKey(l),
        i === 0 ? ('conditioned' as const) : ('altered' as const),
      ]),
    ),
  },
};

/** Running: every node shows its state. */
export const Running: Story = {
  args: { nodes: NEAR_NODES.map((n) => ({ ...n, status: 'running' as const, selected: false })) },
};

/** Signals between a plant model and a PLC: one dotted wire per pair of nodes, with its count. */
export const SignalWires: Story = {
  args: {
    width: 760,
    height: 260,
    nodes: [
      { node: PLANT, x: 40, y: 100 },
      { node: { ...PLC, interfaces: [] }, x: 480, y: 100 },
    ],
    links: [],
    buses: [],
    wires: [{ from: 'plant-1', to: 'plc-1', count: 3 }],
  },
};
