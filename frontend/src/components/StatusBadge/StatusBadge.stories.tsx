import type { Meta, StoryObj } from '@storybook/react';
import { StatusBadge, type Status } from './StatusBadge';

const ALL: readonly Status[] = [
  'starting',
  'running',
  'degraded',
  'pausing',
  'paused',
  'stopping',
  'stopped',
  'failed',
  'unknown',
];

const meta = {
  title: 'Feedback/StatusBadge',
  component: StatusBadge,
  args: { status: 'running' },
} satisfies Meta<typeof StatusBadge>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const AllStates: Story = {
  render: () => (
    <div style={{ display: 'grid', gap: 'var(--space-3)' }}>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 'var(--space-3)' }}>
        {ALL.map((s) => (
          <StatusBadge key={s} status={s} />
        ))}
      </div>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 'var(--space-3)' }}>
        {ALL.map((s) => (
          <StatusBadge key={s} status={s} plain />
        ))}
      </div>
    </div>
  ),
};

/** In a slot under 7.5em only the icon shows; the word is the tooltip and stays readable. */
export const Collapsed: Story = {
  render: () => (
    <div style={{ display: 'flex', gap: 'var(--space-3)' }}>
      {ALL.map((s) => (
        <div key={s} style={{ width: '2.5rem' }}>
          <StatusBadge status={s} plain collapsible />
        </div>
      ))}
    </div>
  ),
};
