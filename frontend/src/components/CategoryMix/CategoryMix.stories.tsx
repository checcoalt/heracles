import type { Meta, StoryObj } from '@storybook/react';
import { CategoryMix } from './CategoryMix';

const ALL = [
  { category: 'field', count: 6 },
  { category: 'control', count: 8 },
  { category: 'network', count: 4 },
  { category: 'services', count: 2 },
  { category: 'endpoints', count: 8 },
  { category: 'engineering', count: 1 },
  { category: 'attack', count: 3 },
  { category: 'defense', count: 4 },
  { category: 'debugging', count: 3 },
  { category: 'custom', count: 1 },
];

const meta = {
  title: 'Data/CategoryMix',
  component: CategoryMix,
  args: { counts: ALL.slice(0, 2).concat(ALL.slice(6, 8)) },
  decorators: [
    (S) => (
      <div style={{ width: '16rem' }}>
        <S />
      </div>
    ),
  ],
} satisfies Meta<typeof CategoryMix>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

/** All ten categories, each in its own color. */
export const EveryCategory: Story = { args: { counts: ALL } };

export const Compact: Story = { args: { compact: true } };

export const Empty: Story = { args: { counts: [] } };
