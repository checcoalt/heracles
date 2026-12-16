import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { userEvent, within } from 'storybook/test';
import {
  DEPLOYING_TABS,
  FAILED_TABS,
  NO_ACTIONS,
  RUNNING_TABS,
  SAMPLE_LIBRARY,
  SAMPLE_OVERLAYS,
  SAMPLE_USAGE,
} from './sampleEditor';
import { SAMPLE_NODES, fakeShell, useSampleTerminal } from './terminal/sampleTerminal';
import { useMockRun } from './useMockRun';
import { SampleFilesPanel } from './files/SampleFilesPanel';
import { SampleVcsPanel } from './vcs/SampleVcsPanel';
import { ScenarioEditor, type ScenarioEditorProps } from './ScenarioEditor';
import { SAMPLE_MODEL } from './canvas/sampleModel';
import { SAMPLE_CHECK } from './problems/sampleProblems';
import { useCanvas } from './canvas/useCanvas';

/** Stands in for the topology until the node card and link pieces exist. */
const CANVAS = <p className="sc-ed__placeholder">The topology goes here; the With engine story draws it.</p>;

const PANELS = {
  files: <SampleFilesPanel />,
  vcs: <SampleVcsPanel github="octo-lab/swat-s1" scenario="swat-s1" />,
};

const BASE: ScenarioEditorProps = {
  scenario: { id: 'swat-s1', name: 'Water treatment, stage 1' },
  save: 'saved',
  branch: { name: 'main', changes: 2 },
  run: { phase: 'stopped', record: false },
  actions: NO_ACTIONS,
  library: SAMPLE_LIBRARY,
  usage: SAMPLE_USAGE,
  terminalTabs: [],
  canvas: CANVAS,
  panels: PANELS,
  onOpenTutorial: () => undefined,
};

/** Fixes the editor's width, so a story shows one width class whatever the window. */
function Width({ px, children }: { px: number; children: React.ReactNode }) {
  return <div style={{ width: `${String(px)}px`, maxWidth: '100%' }}>{children}</div>;
}

const meta = {
  title: 'Screens/Scenario editor/ScenarioEditor',
  component: ScenarioEditor,
  parameters: { layout: 'fullscreen' },
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/scenarios/swat-s1']}>
        <S />
      </MemoryRouter>
    ),
  ],
  args: BASE,
} satisfies Meta<typeof ScenarioEditor>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Stopped, the library open: Record run, Build images and Deploy scenario in the header. */
export const Stopped: Story = {};

/** Deploying: the terminal opens on the deploy log, the topology is locked. */
export const Starting: Story = {
  args: {
    run: { phase: 'starting', progress: { done: 2, total: 6 }, record: true },
    terminalTabs: DEPLOYING_TABS,
    terminalNodes: SAMPLE_NODES.map((n) => ({ ...n, running: n.name === 'lit-101' || n.name === 'hmi-1' })),
    initial: { terminalOpen: true },
  },
};

/** The editor with node tabs opened and closed in the browser, and fake node shells. */
function WithTerminal(props: ScenarioEditorProps) {
  const { tabs, onOpenTab, onCloseTab } = useSampleTerminal(props.terminalTabs);
  return (
    <ScenarioEditor
      {...props}
      terminalTabs={tabs}
      onOpenTerminalTab={onOpenTab}
      onCloseTerminalTab={onCloseTab}
      connectShell={fakeShell}
    />
  );
}

/** Running and recording, with Version control open beside the library; + opens node tabs. */
export const Running: Story = {
  args: {
    run: { phase: 'running', record: true },
    terminalTabs: RUNNING_TABS,
    terminalNodes: SAMPLE_NODES,
    initial: { terminalOpen: true, panel: 'vcs' },
  },
  render: (args) => <WithTerminal {...args} />,
};

/** Paused: Resume is the primary action. */
export const Paused: Story = {
  args: { run: { phase: 'paused', record: false }, terminalTabs: RUNNING_TABS },
};

/** Stopping: only the phase shows until the containers are gone. */
export const Stopping: Story = {
  args: { run: { phase: 'stopping', record: false }, terminalTabs: RUNNING_TABS },
};

/** The deploy failed: what happened and what to do, over the canvas and in the log. */
export const Failed: Story = {
  args: {
    run: {
      phase: 'failed',
      record: false,
      failure: {
        title: 'Deploy failed at plc-1.',
        detail:
          'The image openplc-runner:3.0 is not built. Build the images, then deploy again. Nodes already started were stopped.',
      },
    },
    terminalTabs: FAILED_TABS,
    terminalNodes: SAMPLE_NODES.map((n) => ({ ...n, running: false })),
    initial: { terminalOpen: true },
  },
};

/** A scenario with an actor node always records: a fixed mark replaces the switch. */
export const AlwaysRecorded: Story = {
  args: { run: { phase: 'stopped', record: true, actorNode: 'kali-agent' } },
};

/** The grid off. */
export const GridOff: Story = { args: { initial: { view: { grid: false } } } };

/**
 * The three view overlays on, each in its corner: host resources, the minimap (something lies
 * outside the view) and the legend. Closing a card turns its View menu item off.
 */
export const ViewOverlays: Story = {
  args: {
    initial: { libraryOpen: false, view: { resources: true, minimap: true, legend: true } },
    overlays: SAMPLE_OVERLAYS,
  },
};

/** No nodes yet: how to start. */
export const Empty: Story = { args: { empty: true } };

/** Loading the scenario. */
export const Loading: Story = { args: { loading: true } };

/** The backend is not reachable: edits wait in this tab, Deploy and Build need it. */
export const Offline: Story = { args: { online: false, pendingChanges: 3, initial: { libraryOpen: false } } };

/** An expanded editor (1000 px): opening a right-hand panel puts the library away. */
export const ExpandedWidth: Story = {
  args: { initial: { panel: 'vcs' } },
  decorators: [
    (S) => (
      <Width px={1000}>
        <S />
      </Width>
    ),
  ],
};

/** A medium editor (720 px): the library lies over the canvas; Build moves into the More menu. */
export const MediumWidth: Story = {
  decorators: [
    (S) => (
      <Width px={720}>
        <S />
      </Width>
    ),
  ],
};

/** A type's card open from the library: what it is, how it runs, where it is used, Add to canvas. */
export const LibraryCardOpen: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'OpenPLC' }));
  },
};

/** While deployed a card still opens, and says why nothing can be added. */
export const LibraryCardDeployed: Story = {
  args: { run: { phase: 'running', record: false }, terminalTabs: RUNNING_TABS },
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Caldera' }));
  },
};

/** The run, simulated in the browser, and the nodes Add to canvas places and Undo removes. */
function Playground() {
  const { run, tabs: runTabs, actions } = useMockRun();
  const { tabs, onOpenTab, onCloseTab } = useSampleTerminal(runTabs);
  const [usage, setUsage] = useState(SAMPLE_USAGE);
  const running = run.phase === 'running' || run.phase === 'paused';
  return (
    <ScenarioEditor
      {...BASE}
      run={run}
      terminalTabs={tabs}
      terminalNodes={SAMPLE_NODES.map((n) => ({ ...n, running }))}
      onOpenTerminalTab={onOpenTab}
      onCloseTerminalTab={onCloseTab}
      connectShell={fakeShell}
      actions={actions}
      usage={usage}
      onPlace={(type, { name }) => {
        setUsage((u) => ({ ...u, [type.id]: [...(u[type.id] ?? []), name] }));
      }}
      onUndoPlace={(name) => {
        setUsage((u) =>
          Object.fromEntries(Object.entries(u).map(([k, v]) => [k, v.filter((n) => n !== name)])),
        );
      }}
    />
  );
}

/** The frame with the canvas engine: zoom, undo, Draw, drops and Add to canvas act on the topology. */
function EngineFrame() {
  const engine = useCanvas(SAMPLE_MODEL, 'swat-s1');
  return <ScenarioEditor {...BASE} engine={engine} />;
}

/** The frame driving the canvas engine. */
export const WithEngine: Story = { render: () => <EngineFrame /> };

/** Problems block the deploy: the header counts them; Deploy opens the list. */
export const WithProblems: Story = { args: { problems: SAMPLE_CHECK, initial: { panel: 'problems' } } };

/** The check could not run: the header says so with Retry. */
export const CheckFailed: Story = {
  args: { problems: { status: 'error', problems: [] }, onRetryCheck: () => undefined },
};

/**
 * Try the frame by hand: deploy, pause, stop, panels, menus, type cards, Add to canvas, A and Ctrl+J;
 * while running, + in the terminal opens node logs and fake shells.
 */
export const Interactive: Story = { render: () => <Playground /> };
