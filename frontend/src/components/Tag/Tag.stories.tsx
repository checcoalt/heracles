import type { Meta, StoryObj } from '@storybook/react';
import { CheckIcon, FailIcon, WarningIcon } from '../../icons';
import { Tag } from './Tag';

const meta = {
  title: 'Data/Tag',
  component: Tag,
  args: { label: 'In use' },
} satisfies Meta<typeof Tag>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Neutral: Story = {};

export const Muted: Story = { args: { label: 'Unused', tone: 'muted' } };

/** A tone always comes with an icon, so the word and the shape carry the meaning too. */
export const Warning: Story = { args: { label: 'Dangling', tone: 'warning', icon: WarningIcon } };

export const Danger: Story = { args: { label: 'Missing', tone: 'danger', icon: FailIcon } };

export const Accent: Story = { args: { label: 'This branch', tone: 'accent' } };

export const Success: Story = { args: { label: 'Verified', tone: 'success', icon: CheckIcon } };

/** Every tone side by side, as they sit in a table column. */
export const All: Story = {
  render: () => (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-2)' }}>
      <Tag label="In use" />
      <Tag label="Unused" tone="muted" />
      <Tag label="This branch" tone="accent" />
      <Tag label="Dangling" tone="warning" icon={WarningIcon} />
      <Tag label="Missing" tone="danger" icon={FailIcon} />
      <Tag label="Verified" tone="success" icon={CheckIcon} />
    </div>
  ),
};
