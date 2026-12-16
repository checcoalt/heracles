import type { Meta, StoryObj } from '@storybook/react';
import { Identifier } from './Identifier';

const IMAGE =
  'ghcr.io/heracles-cps/openplc-runner@sha256:4f2a9c0d17be5e3a8c64d1f0a27b9e5c3d8f16a2b4c7e9d0f1a3b5c7d9e1f2a4';

const meta = {
  title: 'Data/Identifier',
  component: Identifier,
  args: { value: 'plc-1' },
} satisfies Meta<typeof Identifier>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Short: Story = {};
export const Address: Story = { args: { value: '02:42:ac:11:00:02' } };
const NARROW: Story['decorators'] = [
  (Story) => (
    <div style={{ width: '22rem' }}>
      <Story />
    </div>
  ),
];

/** By default a long value wraps at any character. */
export const LongWraps: Story = { args: { value: IMAGE }, decorators: NARROW };
/** In a one-line slot: start and end kept, the middle faded; the tooltip has it all. */
export const Truncated: Story = { args: { value: IMAGE, truncate: true }, decorators: NARROW };
export const NoCopy: Story = { args: { value: 'swat-stage1', copy: false } };
