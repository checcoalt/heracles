import type { Meta, StoryObj } from '@storybook/react';
import { SAMPLE_SCENARIOS } from '../sampleScenarios';
import {
  ImportArchiveDialog,
  ImportGitHubDialog,
  ImportRepositoryDialog,
  RestoreDialog,
} from './ImportDialogs';
import { NewScenarioDialog } from './NewScenarioDialog';
import {
  DeleteDialog,
  DuplicateDialog,
  EditDetailsDialog,
  ExportDialog,
  LogDrawer,
  StopDialog,
} from './RowDialogs';
import { sampleScenarioCalls } from '../sampleScenarios';
import { pretend } from '../../../api/pretend';

const calls = sampleScenarioCalls();
/** An action that takes a moment and succeeds. */
const wait = () => pretend();

const noop = () => undefined;
const taken = new Set(SAMPLE_SCENARIOS.map((s) => s.id));
const scenario = SAMPLE_SCENARIOS[0] ?? {
  id: 'swat-stage1',
  name: 'SWaT Stage 1',
  nodeTypes: [],
  links: 0,
  revision: 'r1',
  phase: 'running' as const,
  updatedAt: '2026-12-13T10:00:00Z',
};
const failed = SAMPLE_SCENARIOS.find((s) => s.phase === 'failed') ?? scenario;

/** Every dialog of the Scenarios page, open, with sample data. */
const meta = {
  title: 'Screens/Scenarios/Dialogs',
  parameters: { layout: 'fullscreen' },
} satisfies Meta;

export default meta;
type Story = StoryObj<typeof meta>;

export const NewScenario: Story = {
  render: () => <NewScenarioDialog open onClose={noop} taken={taken} onCreated={calls.create} />,
};

/** What every import dialog shares: the stand-in calls and the ids taken. */
const importing = { open: true, onClose: noop, taken, onImported: noop, calls: calls.imports };

export const ImportArchive: Story = {
  render: () => <ImportArchiveDialog {...importing} />,
};

/** Type a path (one with "empty" holds no scenario, "missing" is not found), then Find scenarios. */
export const ImportRepository: Story = {
  render: () => <ImportRepositoryDialog {...importing} inspect={calls.inspectRemoval} />,
};

export const ImportGitHubSignedOut: Story = {
  render: () => <ImportGitHubDialog {...importing} inspect={calls.inspectRemoval} signedIn={false} />,
};

/** Signed in: owner/name, then the branch and the scenario. */
export const ImportGitHub: Story = {
  render: () => <ImportGitHubDialog {...importing} inspect={calls.inspectRemoval} signedIn />,
};

export const Restore: Story = {
  render: () => <RestoreDialog {...importing} />,
};

export const EditDetails: Story = {
  render: () => <EditDetailsDialog open onClose={noop} scenario={scenario} iconId="Droplet" onSaved={wait} />,
};

export const Duplicate: Story = {
  render: () => <DuplicateDialog open onClose={noop} scenario={scenario} taken={taken} onDuplicated={wait} />,
};

export const Export: Story = {
  render: () => <ExportDialog open onClose={noop} scenario={scenario} onExported={calls.exportArchive} />,
};

export const Delete: Story = {
  render: () => (
    <DeleteDialog open onClose={noop} scenario={scenario} inspect={calls.inspectRemoval} onDeleted={wait} />
  ),
};

export const Stop: Story = {
  render: () => <StopDialog open onClose={noop} scenario={scenario} onStopped={wait} />,
};

export const DeployLog: Story = {
  render: () => (
    <LogDrawer
      open
      onClose={noop}
      scenario={failed}
      load={calls.deployLog}
      onDownload={noop}
      onCopied={noop}
    />
  ),
};
