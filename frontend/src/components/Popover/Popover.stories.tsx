import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { Facts, Popover } from './Popover';

const meta = {
  title: 'Overlays/Popover',
  component: Popover,
  args: {
    label: 'eth0 on plc-1',
    title: 'eth0 on plc-1',
    children: (
      <Facts
        rows={[
          ['Address', <code key="a">10.0.1.10/24</code>],
          ['MAC', <code key="m">02:42:0a:00:01:0a</code>],
          ['Link', 'control-net'],
        ]}
      />
    ),
  },
  argTypes: { children: { control: false } },
  parameters: { layout: 'centered' },
} satisfies Meta<typeof Popover>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Closed: Story = {};
export const Open: Story = {
  // Room below the trigger, so the open layer shows whole.
  parameters: { layout: 'padded' },
  decorators: [
    (Story) => (
      <div style={{ minHeight: '28rem' }}>
        <Story />
      </div>
    ),
  ],
  play: async ({ canvasElement }) => {
    await userEvent.click(within(canvasElement).getByRole('button', { name: 'eth0 on plc-1' }));
  },
};
