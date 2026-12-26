import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { TEST_CONTENT, TEST_SECTIONS, TEST_TEMPLATE, blockStorage, keepProgress } from './testData';
import { TutorialChapterPage } from './TutorialChapterPage';
import { sampleTutorialCalls } from './sampleContent';

// The page has no calls of its own: every story starts from the stand-in ones.
const chapterCalls = sampleTutorialCalls();

const meta = {
  title: 'Screens/Tutorials/TutorialChapterPage',
  component: TutorialChapterPage,
  parameters: { layout: 'fullscreen' },
  // The stories share the browser's storage, so they cannot stand together on one page.
  tags: ['!autodocs'],
  args: { ...chapterCalls, slug: 'closing-the-loop' },
  beforeEach: () => {
    keepProgress({ chapters: {} });
  },
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/tutorials/x']}>
        <Routes>
          <Route path="/tutorials/:slug" element={<S />} />
        </Routes>
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof TutorialChapterPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A real chapter, with its diagram, its Try it card and, on wide windows, the side panel. */
export const Default: Story = {};

/** A chapter already done: the header says so and the end offers Mark as not done. */
export const Done: Story = {
  beforeEach: () => {
    keepProgress({ chapters: { 'closing-the-loop': { opened: 1, done: 2 } } });
  },
};

/** A wireless chapter: the card lists what the host needs beyond the core profile. */
export const WithRequirements: Story = { args: { slug: 'wifi-basics' } };

/** The first chapter: no Previous link, and no scenario to try. */
export const FirstChapter: Story = { args: { slug: 'tour' } };

/** In a narrow window the side panel folds away and the contents become a closed disclosure. */
export const Narrow: Story = {
  decorators: [
    (S) => (
      <div style={{ maxWidth: '40rem' }}>
        <S />
      </div>
    ),
  ],
};

/** Small fixed content with a title long enough to wrap. */
export const LongTitle: Story = {
  args: {
    slug: 'wifi',
    loadCatalog: () => Promise.resolve(TEST_SECTIONS),
    loadChapter: () => Promise.resolve(TEST_CONTENT),
    loadTemplate: () => Promise.resolve(TEST_TEMPLATE),
  },
};

/** The template behind Try it did not load: the card offers Retry, the chapter still reads. */
export const TemplateFailed: Story = {
  args: { loadTemplate: () => Promise.reject(new Error('The template closing-the-loop is missing.')) },
};

/** A diagram file the chapter names is missing. */
export const DiagramMissing: Story = {
  args: {
    slug: 'loop',
    loadCatalog: () => Promise.resolve(TEST_SECTIONS),
    loadChapter: () => Promise.resolve({ ...TEST_CONTENT, images: {} }),
    loadTemplate: () => Promise.resolve(TEST_TEMPLATE),
  },
};

/** The chapter is loading. */
export const Loading: Story = { args: { loadChapter: () => new Promise(() => undefined) } };

/** The chapter failed to load. */
export const LoadFailed: Story = {
  args: {
    loadChapter: () => Promise.reject(new Error('The Heracles backend is not reachable at 127.0.0.1:8080.')),
  },
};

/** No chapter has this slug. */
export const NotFound: Story = { args: { slug: 'no-such-chapter' } };

/** Storage blocked: a short note under the subtitle. */
export const StorageBlocked: Story = {
  beforeEach: () => {
    const unblock = blockStorage();
    keepProgress({ chapters: {} });
    return unblock;
  },
};
