import type { Meta, StoryObj } from '@storybook/react';
import { FailIcon, PlusIcon, ScenariosIcon, SearchIcon, UploadIcon } from '../../icons';
import { Button } from '../Button';
import { EmptyState, Skeleton } from './EmptyState';

const meta = {
  title: 'Feedback/EmptyState',
  component: EmptyState,
  args: { icon: ScenariosIcon, title: 'No scenarios yet' },
  argTypes: { icon: { control: false }, actions: { control: false } },
} satisfies Meta<typeof EmptyState>;

export default meta;
type Story = StoryObj<typeof meta>;

/** First use: what the thing is, and the way to start. */
export const FirstUse: Story = {
  args: {
    children: 'A scenario is a network of nodes you can deploy and attack. Start from scratch or import one.',
    actions: (
      <>
        <Button label="New scenario" variant="primary" icon={PlusIcon} />
        <Button label="Import" icon={UploadIcon} />
      </>
    ),
  },
};
/** No results: name the filter and offer to clear it. */
export const NoResults: Story = {
  args: {
    icon: SearchIcon,
    compact: true,
    title: 'No scenarios match waterx',
    children: 'Check the spelling, or clear the filter to see all 5.',
    actions: <Button label="Clear filter" size="sm" />,
  },
};
/** Error: what went wrong, what to do, and Retry. */
export const Error: Story = {
  args: {
    icon: FailIcon,
    tone: 'danger',
    compact: true,
    title: 'The scenarios did not load.',
    children: 'The server did not answer within 10 seconds. Check that Heracles is running, then retry.',
    actions: <Button label="Retry" size="sm" />,
  },
};
/** Placeholders, only after about a second of loading. */
export const Loading: Story = {
  render: () => (
    <div style={{ display: 'grid', gap: 'var(--space-3)', maxWidth: '24rem' }}>
      <Skeleton width={0.5} />
      <Skeleton />
      <Skeleton width={0.8} />
    </div>
  ),
};
