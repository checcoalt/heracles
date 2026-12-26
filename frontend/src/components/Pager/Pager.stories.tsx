import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { Pager } from './Pager';

const meta = {
  title: 'Navigation/Pager',
  component: Pager,
  decorators: [
    (Story) => (
      <MemoryRouter>
        <Story />
      </MemoryRouter>
    ),
  ],
  args: {
    previous: { href: '#hardware', label: 'Hardware in the loop' },
    next: { href: '#recording', label: 'Recording runs and snapshots' },
  },
} satisfies Meta<typeof Pager>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Both: Story = {};
/** The first page has no previous one; the next keeps its side. */
export const FirstPage: Story = { args: { previous: undefined } };
export const LastPage: Story = { args: { next: undefined } };
/** In a narrow column the links stack. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '24rem' }}>
        <Story />
      </div>
    ),
  ],
};
