import type { Meta, StoryObj } from '@storybook/react';
import { Conversation } from './Conversation';
import { manyCalls, sampleReader } from './sampleConversation';

const meta = {
  title: 'Features/Conversation',
  component: Conversation,
  args: { run: 'run-1', actor: 'defender', live: false, visible: true, read: sampleReader('defender') },
} satisfies Meta<typeof Conversation>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Tools and their results, a refusal and the next provider, a lost answer and one cut short. */
export const Whole: Story = {};

/** A long conversation opens on its last calls. */
export const Long: Story = { args: { read: sampleReader('defender', manyCalls(45)) } };

/** In a panel of its own height, as in the editor: it starts from the end and follows it. */
export const InAPanel: Story = {
  args: { live: true, read: sampleReader('defender', manyCalls(12)) },
  decorators: [
    (S) => (
      <div style={{ display: 'flex', height: '20rem' }}>
        <S />
      </div>
    ),
  ],
};

/** Bodies that are no conversation show as they were recorded. */
export const NotAConversation: Story = {
  args: { read: sampleReader('defender', [{ messages: [], answer: 'tick' }]) },
};

/** The actor has made no call yet. */
export const NoCalls: Story = { args: { live: true, read: sampleReader('defender', []) } };

/** The first read is under way. */
export const Loading: Story = { args: { read: () => new Promise(() => undefined) } };

/** The first read failed. */
export const Failed: Story = {
  args: { read: () => Promise.reject(new Error('The Heracles backend is not reachable.')) },
};
