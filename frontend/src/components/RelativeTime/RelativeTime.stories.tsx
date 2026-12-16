import type { Meta, StoryObj } from '@storybook/react';
import { RelativeTime } from './RelativeTime';

const MIN = 60_000;
/** A moment `ms` before now. */
const ago = (ms: number) => new Date(Date.now() - ms);

const meta = {
  title: 'Data/RelativeTime',
  component: RelativeTime,
  args: { value: ago(12 * MIN) },
} satisfies Meta<typeof RelativeTime>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

/** From just now to a date: each moment reads as words, the full date is its tooltip. */
export const Scale: Story = {
  render: () => (
    <ul style={{ display: 'grid', gap: 'var(--space-2)', margin: 0, padding: 0, listStyle: 'none' }}>
      {[0, 12 * MIN, 3 * 60 * MIN, 26 * 60 * MIN, 4 * 1440 * MIN, 16 * 1440 * MIN, 400 * 1440 * MIN].map(
        (ms) => (
          <li key={ms}>
            <RelativeTime value={ago(ms)} />
          </li>
        ),
      )}
    </ul>
  ),
};

export const Invalid: Story = { args: { value: 'not a date' } };
