import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { NumberField, type NumberFieldProps } from './NumberField';

/** The field with its value kept in state. */
function Stateful(props: Omit<NumberFieldProps, 'onChange'>) {
  const [value, setValue] = useState(props.value);
  return <NumberField {...props} value={value} onChange={setValue} />;
}

const meta = {
  title: 'Forms/NumberField',
  component: Stateful,
  args: {
    label: 'Scan cycle',
    unit: 'ms',
    unitName: 'milliseconds',
    min: 10,
    max: 5000,
    value: 250,
    hint: 'From 10 to 5000 ms.',
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '24rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
/** At a limit the stepper stays visible; its tooltip says why it does nothing. */
export const AtMinimum: Story = { args: { value: 10 } };
export const NoSteppers: Story = {
  render: () => (
    <Stateful label="Replicas" min={1} max={8} value={1} steppers={false} optional hint="Empty means 1." />
  ),
};
export const Error: Story = {
  args: {
    value: 6000,
    error: '6000 is out of range. Enter a whole number from 10 to 5000 milliseconds, such as 250.',
  },
};
export const Disabled: Story = { args: { disabledReason: 'Stop the scenario to change its scan cycle.' } };

/** A percentage with one decimal, as for link loss: 0.5 is valid, arrows step by 0.1, Shift by 1. */
export const Decimals: Story = {
  args: {
    label: 'Loss',
    unit: '%',
    unitName: 'percent',
    min: 0,
    max: 100,
    value: 0.5,
    decimals: 1,
    optional: true,
    hint: 'Share of packets dropped, from 0 to 100 %.',
  },
};
