import type { Meta, StoryObj } from '@storybook/react';
import { Banner } from '../Banner';
import { Button } from '../Button';
import { SaveBar } from './SaveBar';

const meta = {
  title: 'Forms/SaveBar',
  component: SaveBar,
  args: {
    count: 3,
    hint: 'Saved to config.toml; backend values apply after a restart.',
    onSave: () => undefined,
    onDiscard: () => undefined,
    onReview: () => undefined,
  },
  decorators: [
    (Story) => (
      <div
        style={{ display: 'flex', flexDirection: 'column', minHeight: '16rem', justifyContent: 'flex-end' }}
      >
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof SaveBar>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const One: Story = { args: { count: 1 } };

/** Without a list of changes, the bar offers Discard and Save only. */
export const NoReview: Story = {
  render: function Render(args) {
    const rest = { ...args };
    delete rest.onReview;
    return <SaveBar {...rest} />;
  },
};

/** Save is running: Discard leaves, the count says what is being saved. */
export const Busy: Story = { args: { busy: true } };

/** The save was refused: the reason sits on top, the changes stay. */
export const Failed: Story = {
  args: {
    error: (
      <Banner
        tone="danger"
        title="config.toml was not saved."
        actions={<Button label="Go to the setting" size="sm" />}
      >
        api.address: &quot;heracles.local:8080&quot; must be an IP literal or an empty host. Your 3 changes
        are kept.
      </Banner>
    ),
  },
};

/** With no changes the bar is not shown. */
export const Empty: Story = { args: { count: 0 } };

/** Long hint and narrow container: the actions wrap under the text. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ width: '22rem' }}>
        <Story />
      </div>
    ),
  ],
};
