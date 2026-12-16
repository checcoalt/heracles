import type { Meta, StoryObj } from '@storybook/react';
import { Button } from '../Button';
import { Banner } from './Banner';

const meta = {
  title: 'Feedback/Banner',
  component: Banner,
  args: {
    title: 'Scenarios save as you edit.',
    children: 'Use the history to go back to any earlier version.',
  },
  argTypes: { actions: { control: false } },
} satisfies Meta<typeof Banner>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Info: Story = { args: { onDismiss: () => undefined } };
export const Success: Story = {
  args: {
    tone: 'success',
    title: 'Docker is reachable again.',
    children: undefined,
    onDismiss: () => undefined,
  },
};
export const Warning: Story = {
  args: {
    tone: 'warning',
    title: '2 nodes use images that are not built.',
    children: 'Build them before you deploy.',
  },
};
const DANGER = {
  tone: 'danger' as const,
  title: 'Docker is not reachable.',
  children: 'Heracles cannot build or deploy until the Docker daemon answers. Start it, then retry.',
  actions: <Button label="Retry" size="sm" />,
} as const;

export const Danger: Story = { args: DANGER };
/** In a narrow region the actions move under the text. */
export const Narrow: Story = {
  args: DANGER,
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '22rem' }}>
        <Story />
      </div>
    ),
  ],
};
