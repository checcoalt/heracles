import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { parseMarkdown } from './parse';
import { Prose } from './Prose';
import { SAMPLE_MARKDOWN } from '../../test/proseSample';

const meta = {
  title: 'Content/Prose',
  component: Prose,
  decorators: [
    (Story) => (
      <MemoryRouter>
        <Story />
      </MemoryRouter>
    ),
  ],
  args: { blocks: parseMarkdown(SAMPLE_MARKDOWN).blocks, anchors: true },
  argTypes: { blocks: { control: false }, renderCode: { control: false } },
} satisfies Meta<typeof Prose>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A guide page: every construct of the Markdown subset, with section links. */
export const GuidePage: Story = {};
/** A tutorial chapter: no section links. */
export const WithoutAnchors: Story = { args: { anchors: false } };
/** A wide table scrolls in its own box; long words and code wrap. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};
/** A diagram language drawn by the consumer instead of a code block. */
export const CustomCode: Story = {
  args: {
    blocks: parseMarkdown('Before the diagram.\n\n```diagram\nplant -> plc1\n```\n').blocks,
    renderCode: (lang: string, code: string) => (lang === 'diagram' ? <p>Diagram: {code}</p> : undefined),
  },
};
/** Nothing to show. */
export const Empty: Story = { args: { blocks: [] } };
