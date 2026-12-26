import type { Meta, StoryObj } from '@storybook/react';
import { ACTOR, LINKS, PLC, SWITCH } from './sampleTopology';
import { TopologyNode } from './TopologyNode';
import type { NodeInterface } from './types';
import { farEnds } from './wiring';

/** Room around the node for its pins, fanned signals, actions and cards. */
function Stage({ children }: { children: React.ReactNode }) {
  return <div style={{ padding: '6rem 9rem 4rem' }}>{children}</div>;
}

const meta = {
  title: 'Screens/Scenario editor/Topology/TopologyNode',
  component: TopologyNode,
  decorators: [
    (S) => (
      <Stage>
        <S />
      </Stage>
    ),
  ],
  args: {
    node: PLC,
    farEnds: farEnds(LINKS),
    zoom: 'card',
    onOpen: () => undefined,
    actions: {
      onLogs: () => undefined,
      onShell: () => undefined,
      onStop: () => undefined,
      onRestart: () => undefined,
    },
  },
} satisfies Meta<typeof TopologyNode>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Near zoom, stopped: the type under the name. */
export const Card: Story = {};

/** Running and selected: category border and glow, signals fanned out, actions above. */
export const CardRunningSelected: Story = { args: { status: 'running', selected: true } };

/** A deploy in progress: the state replaces the type. */
export const CardStarting: Story = { args: { status: 'starting' } };

/** Failed: icon and word. */
export const CardFailed: Story = { args: { status: 'failed' } };

/** An AI actor: the badge on the tile. */
export const Actor: Story = {
  args: { node: ACTOR, status: 'running', selected: true },
};

/** More interfaces than the edge holds: the last slot folds the rest into +N. */
export const ManyInterfaces: Story = {
  args: {
    node: {
      ...SWITCH,
      name: 'core-sw',
      interfaces: Array.from({ length: 10 }, (_, i): NodeInterface => ({
        name: `eth${String(i + 1)}`,
        medium: 'ethernet',
        edge: 'bottom',
      })),
    },
  },
};

/** While a link is dragged: eth2 can take it, can0 cannot. */
export const DragTargets: Story = { args: { targets: { eth2: 'valid', can0: 'invalid', eth1: 'invalid' } } };

/** Its code does not say its signals: a warning gives the reason. */
export const SignalsNotRead: Story = {
  args: { node: { ...PLC, signalsError: 'Node "plc-1": files/plc1.zip does not exist.' } },
};

/** Far zoom: the symbol, the card's icon tile at twice its size, name and state under it. */
export const Symbol: Story = { args: { zoom: 'symbol' } };

/** Far zoom while running. */
export const SymbolRunning: Story = { args: { zoom: 'symbol', status: 'running' } };

/** Far zoom with more than three interfaces on an edge. */
export const SymbolManyInterfaces: Story = { args: { zoom: 'symbol', node: SWITCH } };
