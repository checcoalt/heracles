import type { Meta, StoryObj } from '@storybook/react';
import { Kbd } from './Kbd';

const meta = {
  title: 'Data/Kbd',
  component: Kbd,
  args: { keys: ['Mod', 'Z'], mac: false },
} satisfies Meta<typeof Kbd>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Combination: Story = {};
/** On macOS the modifier is Cmd, written as a word. */
export const MacOS: Story = { args: { keys: ['Mod', 'Alt', 'K'], mac: true } };
/** Arrows are SVG icons with a name for screen readers. */
export const Arrows: Story = { args: { keys: ['Shift', 'ArrowRight'] } };
export const InText: Story = {
  render: () => (
    <p>
      Undo with <Kbd keys={['Mod', 'Z']} mac={false} />, or move a node with{' '}
      <Kbd keys={['Shift', 'ArrowUp']} />.
    </p>
  ),
};
