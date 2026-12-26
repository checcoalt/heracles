import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { userEvent, within } from 'storybook/test';
import type { TerminalTab } from '../types';
import {
  BACKEND_RESTARTED,
  BUILD_TAB,
  DEPLOYING_TABS,
  FAILED_TABS,
  RUNNING_TABS,
  SAMPLE_DEPLOY_NODES,
  SAMPLE_NODES,
  fakeShell,
  nodeTab,
  sampleShellHistory,
  useSampleTerminal,
} from './sampleTerminal';
import { TerminalDock, type TerminalDockProps } from './TerminalDock';
import type { TerminalNode } from './types';

interface HarnessProps {
  tabs: readonly TerminalTab[];
  summary: string;
  open?: boolean;
  selected?: string;
  nodes?: readonly TerminalNode[];
  initial?: TerminalDockProps['initial'];
}

/** The dock at the foot of a canvas-sized box, with its own open, size, tab and node-tab state. */
function Harness({
  tabs: base,
  summary,
  open: startOpen = true,
  selected: start,
  nodes = SAMPLE_NODES,
  initial,
}: HarnessProps) {
  const [open, setOpen] = useState(startOpen);
  const [maximized, setMaximized] = useState(false);
  const [selected, setSelected] = useState(start);
  const { tabs, onOpenTab, onCloseTab } = useSampleTerminal(base);
  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '34rem' }}>
      <div style={{ flex: maximized && open ? 0 : 1, background: 'var(--bg-canvas)' }} />
      <TerminalDock
        tabs={tabs}
        open={open}
        onOpenChange={setOpen}
        maximized={maximized}
        onMaximizedChange={setMaximized}
        selected={selected}
        onSelect={setSelected}
        summary={summary}
        nodes={nodes}
        deployNodes={SAMPLE_DEPLOY_NODES}
        onOpenTab={onOpenTab}
        onCloseTab={onCloseTab}
        connectShell={fakeShell}
        onDownload={() => undefined}
        {...(initial && { initial })}
      />
    </div>
  );
}

const meta = {
  title: 'Screens/Scenario editor/Terminal dock',
  component: Harness,
  parameters: { layout: 'fullscreen' },
  args: { tabs: RUNNING_TABS, summary: 'Running, 4 tabs' },
} satisfies Meta<typeof Harness>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Deploying: the steps column beside the log, plc-1 starting, the nodes after it waiting. */
export const Deploying: Story = {
  args: {
    tabs: DEPLOYING_TABS,
    summary: 'Deploying, 2 of 6 nodes',
    nodes: SAMPLE_NODES.map((n) => ({ ...n, running: n.name === 'lit-101' || n.name === 'hmi-1' })),
  },
};

/** The deploy failed at plc-1: its step is chosen, so the log shows only its lines under a chip. */
export const FailedStepChosen: Story = {
  args: {
    tabs: FAILED_TABS,
    summary: 'Deploy failed at plc-1.',
    nodes: SAMPLE_NODES.map((n) => ({ ...n, running: false })),
    initial: { views: { deploy: { step: 'plc-1' } } },
  },
};

/** Two groups: plc-1's container log on the left beside its shell, the splitter between them. */
export const TwoGroups: Story = {
  args: {
    selected: 'plc-1-logs',
    initial: { second: ['plc-1-shell'], split: 55 },
  },
};

/** A search with matches, the current one stronger, and the level filter hiding the DEBUG lines. */
export const SearchAndLevelFilter: Story = {
  args: {
    initial: { views: { deploy: { query: 'plc-1', current: 1, level: 'info' } } },
  },
};

/** Closed: the state in a sentence and the problem counts of the build and deploy logs. */
export const ClosedWithCounts: Story = {
  args: { tabs: FAILED_TABS, open: false, summary: 'Deploy failed at plc-1. Open the terminal for the log.' },
};

/** The + menu: each running node's logs and shell, and another shell on plc-1, which has one open. */
export const OpenForANode: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'Open for a node' }));
  },
};

/** Two shells of plc-1, told apart by a number, and one of eng-ws, a VM that has no other. */
export const SeveralShells: Story = {
  args: {
    tabs: [
      ...RUNNING_TABS,
      nodeTab('plc-1', 'shell', { id: 'plc-1-shell-2', label: 'plc-1 shell 2' }),
      nodeTab('eng-ws', 'shell'),
    ],
    selected: 'plc-1-shell-2',
  },
};

/** A shell whose connection closed: the output stays, dimmed, under the reason and Reconnect. */
export const DisconnectedShell: Story = {
  args: {
    tabs: [
      ...RUNNING_TABS.filter((t) => t.kind !== 'shell'),
      nodeTab('plc-1', 'shell', { text: sampleShellHistory('plc-1') }),
    ],
    initial: { shellClosed: { 'plc-1-shell': BACKEND_RESTARTED } },
    selected: 'plc-1-shell',
  },
};

/** plc-1 stopped: its log and shell keep their text, take no input, and say so. */
export const StoppedNode: Story = {
  args: {
    tabs: [
      ...RUNNING_TABS.filter((t) => t.kind !== 'shell' && t.kind !== 'logs'),
      nodeTab('plc-1', 'logs', { stopped: true }),
      nodeTab('plc-1', 'shell', { stopped: true, text: sampleShellHistory('plc-1') }),
    ],
    selected: 'plc-1-logs',
    nodes: SAMPLE_NODES.map((n) => ({ ...n, running: n.name !== 'plc-1' })),
    initial: { second: ['plc-1-shell'] },
  },
};

/** No deployment yet: nothing to show, and what will appear here. */
export const Empty: Story = {
  args: {
    tabs: [],
    summary: 'No deployment yet. Build and deploy logs, node logs and shells open here.',
    nodes: SAMPLE_NODES.map((n) => ({ ...n, running: false })),
  },
};

/** Try it by hand: open node tabs from +, drag one to the right half, type in a shell, search. */
export const Interactive: Story = {
  args: { tabs: [RUNNING_TABS[0] ?? BUILD_TAB, BUILD_TAB] },
};
