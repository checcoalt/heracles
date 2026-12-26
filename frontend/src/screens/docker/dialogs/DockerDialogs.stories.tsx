import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { summarize } from '../inventory';
import { SAMPLE_INVENTORY, SAMPLE_SCENARIOS } from '../sampleInventory';
import { BulkRemoveDialog } from './BulkRemoveDialog';
import { CleanUpDialog } from './CleanUpDialog';
import { RemoveResourceDialog } from './RemoveResourceDialog';

const noop = () => undefined;
const SUMMARY = summarize(SAMPLE_INVENTORY);

const meta = {
  title: 'Screens/Docker/Dialogs',
  parameters: { layout: 'fullscreen' },
  decorators: [
    (S) => (
      <MemoryRouter>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta;

export default meta;
type Story = StoryObj<typeof meta>;

/** Clean up, opened from the page header: the three kinds that rarely hurt are checked. */
export const CleanUp: Story = {
  render: () => (
    <CleanUpDialog
      open
      onClose={noop}
      summary={SUMMARY}
      initial={['containers', 'images', 'buildCache']}
      prune={() => new Promise(() => undefined)}
      onPruned={noop}
    />
  ),
};

/** Opened from the Volumes tab's Prune: only that kind is checked. */
export const CleanUpOneKind: Story = {
  render: () => (
    <CleanUpDialog
      open
      onClose={noop}
      summary={SUMMARY}
      initial={['volumes']}
      prune={() => new Promise(() => undefined)}
      onPruned={noop}
    />
  ),
};

/** Removing a live container of a running scenario: the warning and the cleaner way out. */
export const RemoveLiveContainer: Story = {
  render: () => (
    <RemoveResourceDialog
      open
      onClose={noop}
      onConfirm={noop}
      target={{
        kind: 'containers',
        id: 'c4d6f6a34e58',
        label: 'heracles-dam-testbed-plc1',
        isHeracles: true,
        sizeBytes: 48.2 * 1024 ** 2,
        live: true,
        scenario: SAMPLE_SCENARIOS[0] ?? { id: 'dam-testbed', name: 'Dam testbed', running: true },
        node: 'plc1',
      }}
    />
  ),
};

/** Removing another tool's image: whoever uses it outside Heracles loses it. */
export const RemoveOtherImage: Story = {
  render: () => (
    <RemoveResourceDialog
      open
      onClose={noop}
      onConfirm={noop}
      target={{
        kind: 'images',
        id: 'sha256:f3c901bd7e22d8',
        label: 'nvidia/cuda:12.6.2-base',
        isHeracles: false,
      }}
    />
  ),
};

/** A mixed selection: two images go, the one a container uses stays, with the reason. */
export const RemoveSelection: Story = {
  render: () => (
    <BulkRemoveDialog
      open
      onClose={noop}
      onConfirm={noop}
      targets={[
        {
          kind: 'images',
          id: 'a',
          label: 'heracles/qemu-runner:latest',
          isHeracles: true,
          sizeBytes: 3.9 * 1024 ** 3,
        },
        {
          kind: 'images',
          id: 'b',
          label: 'nvidia/cuda:12.6.2-base',
          isHeracles: false,
          sizeBytes: 1.1 * 1024 ** 3,
        },
        {
          kind: 'images',
          id: 'c',
          label: 'heracles/network:latest',
          isHeracles: true,
          blocked: 'A container uses this image. Remove that container first.',
        },
      ]}
    />
  ),
};
