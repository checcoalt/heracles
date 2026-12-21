import type { Meta, StoryObj } from '@storybook/react-vite';
import { InlineCode } from './InlineCode';

const meta = {
  title: 'Catalog/InlineCode',
  component: InlineCode,
} satisfies Meta<typeof InlineCode>;

export default meta;
type Story = StoryObj<typeof meta>;

export const InSentence: Story = {
  args: { children: 'github.enabled = true' },
  render: (args) => (
    <p>
      Set <InlineCode {...args} /> in <InlineCode>config.toml</InlineCode> and restart Heracles.
    </p>
  ),
};
