import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { Switch, type SwitchProps } from './Switch';

/** The switch with its state kept, as a page keeps it. */
function Stateful(props: SwitchProps) {
  const [on, setOn] = useState(props.checked);
  return (
    <Switch
      {...props}
      checked={on}
      onToggle={async (next) => {
        await props.onToggle(next);
        setOn(next);
      }}
    />
  );
}

const meta = {
  title: 'Forms/Switch',
  component: Stateful,
  args: { label: 'Show the minimap', checked: false, onToggle: (): void => undefined },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '28rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Stateful>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Off: Story = {};
export const On: Story = { args: { checked: true } };
export const WithDescription: Story = {
  args: { label: 'Record packets', description: 'Writes a pcap for every link of plc-1.' },
};
/** The change runs for 3 seconds: a spinner shows and clicks are ignored. */
export const Slow: Story = {
  args: {
    onToggle: () =>
      new Promise<void>((resolve) => {
        window.setTimeout(resolve, 3000);
      }),
  },
};
/** The change fails: the switch goes back and says why. */
export const Fails: Story = {
  args: {
    label: 'Record packets',
    onToggle: () =>
      Promise.reject(new Error('Could not start the capture: the node is not running. Deploy it first.')),
  },
};
