import type { Meta, StoryObj } from '@storybook/react';
import { SAMPLE_RUNS, SAMPLE_SCENARIOS } from '../sampleRuns';
import type { ObservedRun } from '../types';
import { CleanUpRunsDialog } from './CleanUpRunsDialog';
import { DeleteRunsDialog } from './DeleteRunsDialog';

const nameOf = (id: string) => SAMPLE_SCENARIOS.find((s) => s.id === id)?.name ?? id;
const ok = () => new Promise<void>((resolve) => setTimeout(resolve, 900));
const fail = () => Promise.reject(new Error('Run 20261213T101455Z of swat-stage-1 is in progress.'));
const closed = SAMPLE_RUNS.filter((r) => !r.inProgress);
const recording = SAMPLE_RUNS.filter((r) => r.inProgress);

const meta = {
  title: 'Screens/ObservedRuns/Dialogs',
  component: DeleteRunsDialog,
  args: { open: true, onClose: () => undefined, nameOf, onConfirm: ok, runs: closed.slice(0, 1) },
} satisfies Meta<typeof DeleteRunsDialog>;

export default meta;
type Story = StoryObj<typeof meta>;

/** One run. */
export const DeleteOne: Story = {};

/** Many runs: the first five by name, then a count. */
export const DeleteMany: Story = { args: { runs: closed } };

/** A selection with a recording run: it stays, the rest go. */
export const DeleteMixed: Story = { args: { runs: [...recording, ...closed.slice(0, 2)] } };

/** Only a recording run: nothing to delete, only the reason. */
export const DeleteOnlyRecording: Story = { args: { runs: recording } };

/** The backend refuses: the dialog stays open with the reason. */
export const DeleteFails: Story = { args: { onConfirm: fail } };

/** A scenario name and a run list too long for one line. */
export const DeleteLongNames: Story = {
  args: {
    runs: closed.slice(0, 2).map((r: ObservedRun) => ({
      ...r,
      scenarioId: 'a-scenario-with-a-very-long-name-for-the-historian-and-the-plc-network',
    })),
  },
};

/** Clean up by age, all scenarios, 7 days. */
export const CleanUp: Story = {
  render: () => (
    <CleanUpRunsDialog
      open
      onClose={() => undefined}
      runs={SAMPLE_RUNS}
      scenarios={SAMPLE_SCENARIOS}
      nameOf={nameOf}
      onConfirm={ok}
    />
  ),
};

/** Nothing old enough: the delete button explains why it cannot run. */
export const CleanUpNothing: Story = {
  render: () => (
    <CleanUpRunsDialog
      open
      onClose={() => undefined}
      runs={SAMPLE_RUNS.slice(0, 1)}
      scenarios={SAMPLE_SCENARIOS}
      nameOf={nameOf}
      onConfirm={ok}
    />
  ),
};

/** The backend refuses the clean-up. */
export const CleanUpFails: Story = {
  render: () => (
    <CleanUpRunsDialog
      open
      onClose={() => undefined}
      runs={SAMPLE_RUNS}
      scenarios={SAMPLE_SCENARIOS}
      nameOf={nameOf}
      onConfirm={fail}
    />
  ),
};
