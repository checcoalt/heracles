import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { Textarea, type TextareaProps } from './Textarea';

/** The textarea with its text kept in state. */
function Stateful(props: Omit<TextareaProps, 'value'> & { initial?: string }) {
  const { initial = '', ...rest } = props;
  const [value, setValue] = useState(initial);
  return (
    <Textarea
      {...rest}
      value={value}
      onChange={(e) => {
        setValue(e.target.value);
      }}
    />
  );
}

const meta = {
  title: 'Forms/Textarea',
  component: Stateful,
  args: { label: 'Notes', hint: 'What this scenario tests and how to run it.' },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '32rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Empty: Story = { args: { optional: true } };
export const WithLimit: Story = {
  args: { limit: 280, initial: 'Tests the spillway gate controller under a Modbus write flood.' },
};
export const NearLimit: Story = {
  args: { limit: 60, initial: 'Tests the spillway gate controller under a Modbus write' },
};
/** Past the limit the count turns red; typing is never blocked and nothing is cut. */
export const OverLimit: Story = {
  args: { limit: 40, initial: 'Tests the spillway gate controller under a Modbus write flood.' },
};
export const Error: Story = { args: { error: 'Enter a description, or mark the scenario as a draft.' } };
export const Mono: Story = {
  args: { label: 'Startup script', mono: true, initial: '#!/bin/sh\nip link set eth0 up' },
};
export const ReadOnly: Story = {
  args: {
    label: 'Startup script',
    mono: true,
    readOnly: true,
    hint: 'Read only: set by the node type.',
    initial: '#!/bin/sh\nip link set eth0 up',
  },
};
export const Disabled: Story = { args: { disabledReason: 'Stop the scenario to edit its notes.' } };
