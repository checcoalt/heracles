import type { Meta, StoryObj } from '@storybook/react';
import { Chip } from './Chip';

const noop = () => undefined;

const meta = {
  title: 'Data/Chip',
  component: Chip,
  args: { label: 'OpenPLC' },
} satisfies Meta<typeof Chip>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Plain: Story = {};

export const Removable: Story = { args: { kind: 'Contains', onRemove: noop } };

/** A long value wraps inside the chip instead of being cut. */
export const LongValue: Story = {
  render: () => (
    <div style={{ width: '14rem' }}>
      <Chip kind="Search" label="remote telemetry units over an 802.11s mesh" onRemove={noop} />
    </div>
  ),
};
