import type { Meta, StoryObj } from '@storybook/react';
import { Select } from './Select';

const PROTOCOLS = [
  { value: '', label: 'Choose a protocol' },
  { value: 'modbus', label: 'Modbus/TCP' },
  { value: 'enip', label: 'EtherNet/IP' },
  { value: 'dnp3', label: 'DNP3' },
  { value: 'mms', label: 'IEC 61850 MMS' },
];

const meta = {
  title: 'Forms/Select',
  component: Select,
  args: { label: 'Protocol', options: PROTOCOLS },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '24rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Select>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Placeholder: Story = {};
export const Chosen: Story = { args: { defaultValue: 'enip' } };
export const WithHint: Story = { args: { defaultValue: 'modbus', hint: 'The protocol the PLC speaks.' } };
export const Error: Story = { args: { error: 'Choose the protocol the scenario speaks.' } };
export const Unavailable: Story = {
  args: {
    label: 'Transport',
    options: [{ value: 'tcp', label: 'TCP' }],
    disabledReason: 'Modbus/TCP runs over TCP only.',
  },
};
export const Mono: Story = {
  args: {
    label: 'Interface',
    mono: true,
    options: [
      { value: 'eth0', label: 'eth0' },
      { value: 'eth1', label: 'eth1' },
    ],
  },
};
/** The toolbar size with the label for screen readers only. */
export const Toolbar: Story = { args: { size: 'sm', hideLabel: true, defaultValue: 'modbus' } };
