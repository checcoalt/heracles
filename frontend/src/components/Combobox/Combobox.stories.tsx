import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { userEvent, within } from 'storybook/test';
import { Combobox, type ComboboxProps } from './Combobox';
import type { ComboOption } from './useListbox';

const NODES: readonly ComboOption[] = [
  { id: 'plc-1', label: 'plc-1', group: 'Control', meta: '10.0.1.10' },
  { id: 'plc-2', label: 'plc-2', group: 'Control', meta: '10.0.1.11' },
  { id: 'plc-3', label: 'plc-3', group: 'Control', disabledReason: 'Not running' },
  { id: 'historian', label: 'historian', group: 'Services', meta: '10.0.2.5' },
];

/** The combobox with its value kept in state. */
function Stateful(props: Omit<ComboboxProps, 'onChange'>) {
  const [value, setValue] = useState(props.value);
  return <Combobox {...props} value={value} onChange={setValue} />;
}

const meta = {
  title: 'Forms/Combobox',
  component: Stateful,
  args: {
    label: 'Target node',
    noun: 'node',
    options: NODES,
    value: null,
    hint: 'The node the probe connects to.',
  },
  argTypes: { options: { control: false } },
  parameters: { layout: 'padded' },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '24rem', minHeight: '22rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Empty: Story = {};
export const Chosen: Story = { args: { value: 'plc-2' } };
/** Typing filters; the match is bold and underlined, not color alone. */
export const Filtering: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.type(within(canvasElement).getByRole('combobox'), 'plc');
  },
};
export const NoMatch: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.type(within(canvasElement).getByRole('combobox'), 'plcx');
  },
};
export const Error: Story = { args: { error: 'No node named "plcx". Choose one from the list.' } };
