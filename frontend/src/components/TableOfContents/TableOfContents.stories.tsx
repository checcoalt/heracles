import type { Meta, StoryObj } from '@storybook/react';
import { TableOfContents, type TocItem } from './TableOfContents';

const ITEMS: TocItem[] = [
  { id: 'what-a-deploy-does', text: 'What a deploy does', depth: 2 },
  { id: 'follow-the-progress', text: 'Follow the progress', depth: 2 },
  { id: 'change-the-build-inputs', text: 'Change the build inputs', depth: 3 },
  { id: 'when-a-deploy-fails', text: 'When a deploy fails', depth: 2 },
];

const meta = {
  title: 'Navigation/TableOfContents',
  component: TableOfContents,
  args: { items: ITEMS, current: 'follow-the-progress' },
} satisfies Meta<typeof TableOfContents>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Column: Story = {};
/** In a narrow column it folds into a disclosure under the title. */
export const Collapsible: Story = { args: { collapsible: true } };
/** Sections only. */
export const TopLevelOnly: Story = { args: { maxDepth: 2 } };
/** Long section names wrap. */
export const LongNames: Story = {
  args: {
    items: [
      { id: 'a', text: 'Restore a snapshot taken on another host with a different kernel', depth: 2 },
      { id: 'b', text: 'Limits', depth: 2 },
    ],
    current: 'a',
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '14rem' }}>
        <Story />
      </div>
    ),
  ],
};
