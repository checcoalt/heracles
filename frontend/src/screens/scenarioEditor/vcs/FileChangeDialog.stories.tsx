import type { Meta, StoryObj } from '@storybook/react';
import { FileChangeDialog } from './FileChangeDialog';
import type { VcsChange } from './types';

const noop = () => undefined;
const PATCH =
  'diff --git a/files/plc/plant.py b/files/plc/plant.py\n--- a/files/plc/plant.py\n+++ b/files/plc/plant.py\n@@ -1,3 +1,3 @@\n # The tank model.\n-INFLOW = 0.02\n+INFLOW = 0.025\n OUTFLOW = 0.018\n';
const MODIFIED: VcsChange = { path: 'files/plc/plant.py', kind: 'modified', summary: '+1 -1', patch: PATCH };

const meta = {
  title: 'Screens/Scenario editor/File change',
  component: FileChangeDialog,
  args: {
    path: 'files/plc/plant.py',
    load: (): Promise<VcsChange | undefined> => Promise.resolve(MODIFIED),
    onClose: noop,
  },
} satisfies Meta<typeof FileChangeDialog>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A text file changed since the last commit: its diff. */
export const Modified: Story = {};

/** A binary file changed: no text to compare, and why. */
export const Binary: Story = {
  args: {
    path: 'files/images/plant.png',
    load: () => Promise.resolve({ path: 'files/images/plant.png', kind: 'modified', summary: '12 KiB' }),
  },
};

/** The file is as committed again, though the letter was there when clicked. */
export const Unchanged: Story = { args: { load: () => Promise.resolve(undefined) } };

/** The change is on its way: the path, then a skeleton after a second. */
export const Loading: Story = { args: { load: () => new Promise<VcsChange>(noop) } };

/** The read failed: the reason, with Retry. */
export const Failed: Story = {
  args: {
    load: () => Promise.reject(new Error('The backend is not reachable. Check that heracles is running.')),
  },
};
