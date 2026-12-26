import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { TEST_SECTIONS, blockStorage, keepProgress } from './testData';
import { TutorialsPage } from './TutorialsPage';
import { sampleTutorialCalls } from './sampleContent';

/** Progress as a returning reader left it: two chapters done, the third opened. */
const RETURNING = {
  chapters: {
    tour: { opened: 1, done: 2 },
    'first-process': { opened: 3, done: 4 },
    'closing-the-loop': { opened: 5 },
  },
};

const meta = {
  title: 'Screens/Tutorials/TutorialsPage',
  component: TutorialsPage,
  parameters: { layout: 'fullscreen' },
  // The stories share the browser's storage, so they cannot stand together on one page.
  tags: ['!autodocs'],
  args: { load: sampleTutorialCalls().load },
  beforeEach: () => {
    keepProgress({ chapters: {} });
  },
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/tutorials']}>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof TutorialsPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** First visit: the real catalog, Getting Started open, nothing started. */
export const FirstVisit: Story = {};

/** A returning reader: the section in progress opens, with Continue on the chapter opened. */
export const Returning: Story = {
  beforeEach: () => {
    keepProgress(RETURNING);
  },
};

/** The reader left two sections open; they open again. */
export const RememberedSections: Story = {
  beforeEach: () => {
    keepProgress({ ...RETURNING, openSections: ['processes', 'wireless'] });
  },
};

/** Every chapter done: the bar turns green, no section offers a next chapter. */
export const AllDone: Story = {
  args: { load: () => Promise.resolve(TEST_SECTIONS) },
  beforeEach: () => {
    keepProgress({
      chapters: Object.fromEntries(
        TEST_SECTIONS.flatMap((s) => s.chapters).map((c) => [c.slug, { opened: 1, done: 2 }]),
      ),
      openSections: ['basics', 'wireless'],
    });
  },
};

/** A long chapter title wraps. */
export const LongContent: Story = {
  args: { load: () => Promise.resolve(TEST_SECTIONS) },
  beforeEach: () => {
    keepProgress({ chapters: {}, openSections: ['basics', 'wireless'] });
  },
};

/** The catalog is still loading. */
export const Loading: Story = { args: { load: () => new Promise(() => undefined) } };

/** The backend did not answer. */
export const LoadFailed: Story = {
  args: { load: () => Promise.reject(new Error('The Heracles backend is not reachable at 127.0.0.1:8080.')) },
};

/** No chapters installed. */
export const Empty: Story = { args: { load: () => Promise.resolve([]) } };

/** The browser blocks storage: a note says progress lasts for the visit only. */
export const StorageBlocked: Story = {
  beforeEach: () => {
    const unblock = blockStorage();
    keepProgress({ chapters: {} });
    return unblock;
  },
};
