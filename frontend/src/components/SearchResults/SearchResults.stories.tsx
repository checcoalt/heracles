import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { SearchResults, type SearchResultGroup } from './SearchResults';

const GROUPS: SearchResultGroup[] = [
  {
    id: 'recording',
    title: 'Recording runs and snapshots',
    context: 'in Running',
    hits: [
      {
        id: 'take',
        href: '#take',
        heading: [{ text: 'Take a snapshot', mark: false }],
        snippet: [
          { text: 'A ', mark: false },
          { text: 'snapshot', mark: true },
          { text: ' saves the memory and disks of every VM node.', mark: false },
        ],
      },
      {
        id: 'limits',
        href: '#limits',
        heading: [{ text: 'Limits', mark: false }],
        snippet: [
          { text: 'A ', mark: false },
          { text: 'snapshot', mark: true },
          { text: ' covers VM nodes only.', mark: false },
        ],
      },
    ],
  },
  {
    id: 'glossary',
    title: 'Glossary',
    context: 'in Reference',
    hits: [
      {
        id: 'snapshot',
        href: '#snapshot',
        heading: [{ text: 'Snapshot', mark: true }],
        snippet: [],
      },
    ],
  },
];

const meta = {
  title: 'Navigation/SearchResults',
  component: SearchResults,
  decorators: [
    (Story) => (
      <MemoryRouter>
        <Story />
      </MemoryRouter>
    ),
  ],
  args: { groups: GROUPS },
} satisfies Meta<typeof SearchResults>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Grouped: Story = {};
/** Long snippets wrap within the reading measure. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};
