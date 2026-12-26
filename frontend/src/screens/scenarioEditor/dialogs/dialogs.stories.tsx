import type { Meta, StoryObj } from '@storybook/react';
import {
  ClearCanvasDialog,
  DownloadLogsDialog,
  ResetNodeDialog,
  RestartVMDialog,
  SvgDialog,
} from './OtherDialogs';
import { RestoreDialog, SnapshotDialog } from './SnapshotDialogs';
import type { Snapshot } from './snapshots';

const SNAPS: Snapshot[] = [
  { name: 'clean-install', taken: new Date(Date.now() - 26 * 3600_000), sizeBytes: 1_100_000_000 },
  { name: 'before-attack', taken: new Date(Date.now() - 40 * 60_000), sizeBytes: 1_400_000_000 },
];
const none = () => undefined;
const ok = () => Promise.resolve();

const meta = {
  title: 'Screens/Scenario editor/Short dialogs',
  component: SnapshotDialog,
  args: { node: 'hmi-1', snapshots: SNAPS, onTake: ok, onClose: none },
} satisfies Meta<typeof SnapshotDialog>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Snapshot of a running VM, with its snapshots listed. */
export const Snapshot_: Story = { name: 'Snapshot' };

/** The list is still loading. */
export const SnapshotLoading: Story = { args: { snapshots: undefined } };

/** Restore, the latest chosen. */
export const Restore: Story = {
  render: () => (
    <RestoreDialog node="hmi-1" snapshots={SNAPS} onRestore={ok} onTakeSnapshot={none} onClose={none} />
  ),
};

/** Restore with nothing to restore. */
export const RestoreEmpty: Story = {
  render: () => (
    <RestoreDialog node="hmi-1" snapshots={[]} onRestore={ok} onTakeSnapshot={none} onClose={none} />
  ),
};

/** Download a node's logs. */
export const DownloadLogs: Story = {
  render: () => <DownloadLogsDialog node="plc-1" onDownload={none} onClose={none} />,
};

/** Save canvas as SVG. */
export const SaveSvg: Story = { render: () => <SvgDialog onSave={none} onClose={none} /> };

/** Reset a node. */
export const ResetNode: Story = {
  render: () => <ResetNodeDialog node="plc-1" onReset={none} onClose={none} />,
};

/** Restart a VM. */
export const RestartVM: Story = {
  render: () => <RestartVMDialog node="eng-ws" onRestart={none} onClose={none} />,
};

/** Clear canvas. */
export const ClearCanvas: Story = {
  render: () => (
    <ClearCanvasDialog
      scenario="swat-s1"
      what="12 nodes, 15 links and 6 drawings"
      onClear={none}
      onClose={none}
    />
  ),
};
