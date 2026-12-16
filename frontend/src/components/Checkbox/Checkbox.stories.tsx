import type { Meta, StoryObj } from '@storybook/react';
import { Checkbox } from './Checkbox';

const meta = {
  title: 'Forms/Checkbox',
  component: Checkbox,
  args: { label: 'Record packets on every link' },
} satisfies Meta<typeof Checkbox>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Unchecked: Story = {};
export const Checked: Story = { args: { defaultChecked: true } };
export const Indeterminate: Story = { args: { label: 'All nodes', indeterminate: true } };
export const WithDescription: Story = {
  args: { description: 'Writes a pcap file per link; captures can grow large.' },
};
export const Hover: Story = { args: { className: 'is-hover' } };
export const Focus: Story = { args: { className: 'is-focus' } };
export const Invalid: Story = { args: { invalid: true, label: 'I understand the lab network is shared' } };
export const Unavailable: Story = {
  args: { label: 'engineering-ws', disabledReason: 'Windows nodes restart from their own console.' },
};
export const UnavailableChecked: Story = { args: { ...Unavailable.args, defaultChecked: true } };
/** A long label wraps beside the box; the box stays on the first line. */
export const LongLabel: Story = {
  args: {
    label:
      'Keep the captures of every node when the scenario stops, including the ones of the lab hardware ports',
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};
