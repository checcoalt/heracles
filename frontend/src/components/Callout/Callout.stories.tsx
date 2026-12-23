import type { Meta, StoryObj } from '@storybook/react';
import { Callout } from './Callout';

const meta = {
  title: 'Content/Callout',
  component: Callout,
  args: {
    children: <p>Building the runner images downloads their pinned inputs once. Later deploys reuse them.</p>,
  },
  argTypes: { children: { control: false } },
} satisfies Meta<typeof Callout>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Note: Story = { args: { kind: 'note' } };
export const Tip: Story = {
  args: {
    kind: 'tip',
    children: <p>The search field takes focus from anywhere on the page.</p>,
  },
};
export const Warning: Story = { args: { kind: 'warning' } };
export const Danger: Story = {
  args: {
    kind: 'danger',
    children: <p>Images and volumes of other projects go too, not only those of Heracles.</p>,
  },
};
/** Several paragraphs and a list keep their spacing. */
export const LongContent: Story = {
  args: {
    kind: 'note',
    children: (
      <>
        <p>
          A scenario represents only the processes, interfaces and communications it configures; it does not
          reproduce a real infrastructure in full.
        </p>
        <ul>
          <li>Traffic from real stacks does not prove validated fidelity.</li>
          <li>The model&apos;s fixed step does not make the whole scenario deterministic.</li>
        </ul>
      </>
    ),
  },
};
/** In a narrow column the text wraps beside the icon. */
export const Narrow: Story = {
  args: { kind: 'tip' },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '16rem' }}>
        <Story />
      </div>
    ),
  ],
};
