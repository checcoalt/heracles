import type { Meta, StoryObj } from '@storybook/react';
import { Switch } from './Switch';

const meta = {
  title: 'Forms/Switch',
  component: Switch,
  args: { label: 'Show the minimap', defaultChecked: false, onToggle: (): void => undefined },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '28rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Switch>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Off: Story = {};
export const On: Story = { args: { defaultChecked: true } };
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
export const Unavailable: Story = {
  args: {
    label: 'Expose the API on the network',
    disabledReason: 'Set in config.toml; restart Heracles to change it.',
  },
};
