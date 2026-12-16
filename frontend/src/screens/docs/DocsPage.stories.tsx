import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { DocsPage } from './DocsPage';
import { loadSamplePage, SAMPLE_GUIDE, SAMPLE_SEARCH } from './sampleGuide';
import type { GuidePageBody, SearchSection } from '../../../build/guide/types';

const meta = {
  title: 'Screens/Docs/DocsPage',
  component: DocsPage,
  args: { guide: SAMPLE_GUIDE, loadPage: loadSamplePage, loadSearch: () => Promise.resolve(SAMPLE_SEARCH) },
  argTypes: { guide: { control: false }, loadPage: { control: false }, loadSearch: { control: false } },
  parameters: { layout: 'fullscreen', path: '/docs/guide/deploy-and-watch' },
  // Mounts the page at the story's path, as the router does.
  decorators: [
    (Story, { parameters }) => (
      <MemoryRouter initialEntries={[String(parameters.path)]}>
        <Routes>
          <Route path="/docs/*" element={<Story />} />
        </Routes>
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof DocsPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Reading a page: contents, the page, On this page. */
export const Reading: Story = {};
/** The first page: no previous page. */
export const FirstPage: Story = { parameters: { path: '/docs/guide/what-heracles-is' } };
/** A path that names no page. */
export const NotFound: Story = { parameters: { path: '/docs/guide/deploy-and-run' } };
/** The search index never arrives. */
export const SearchLoading: Story = {
  args: { loadSearch: () => new Promise<SearchSection[]>(() => undefined) },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.type(canvas.getByRole('searchbox', { name: /Search the docs/ }), 'snapshot');
    await canvas.findByText('Loading search');
  },
};
/** The search index fails to load. */
export const SearchFailed: Story = {
  args: { loadSearch: () => Promise.reject(new Error('chunk failed')) },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.type(canvas.getByRole('searchbox', { name: /Search the docs/ }), 'snapshot');
    await canvas.findByText('Search is not available.');
  },
};
/** In a medium window: the sections fold under the title. */
export const Medium: Story = {
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '58rem' }}>
        <Story />
      </div>
    ),
  ],
};
/** In a narrow window: the contents move into a drawer. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '40rem' }}>
        <Story />
      </div>
    ),
  ],
};

/** Types a query into the search field and waits for the results. */
const search =
  (query: string) =>
  async ({ canvasElement }: { canvasElement: HTMLElement }) => {
    const canvas = within(canvasElement);
    await userEvent.type(canvas.getByRole('searchbox', { name: /Search the docs/ }), query);
    await canvas.findByRole('heading', { level: 1, name: new RegExp(query) });
  };

/** Results grouped by page, the matches marked. */
export const SearchResultsShown: Story = { play: search('snapshot') };
/** Nothing matches. */
export const NoResults: Story = {
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.type(canvas.getByRole('searchbox', { name: /Search the docs/ }), 'snapshop');
    await canvas.findByText('No pages match "snapshop"');
  },
};
/** A build without guide pages: the not-found state with no page to offer. */
export const EmptyGuide: Story = { args: { guide: { sections: [], pages: {} } } };
/** A reference page: the contents show the Reference section, the page draws its diagram. */
export const ReferenceWithDiagram: Story = {
  parameters: { path: '/docs/modules/backend/orchestration/session' },
};
/** On the public site: no "Open on the web". */
export const PublicSite: Story = { args: { webLink: false } };
/** The page's text has not arrived yet: the title, and "Loading the page" after a moment. */
export const PageLoading: Story = { args: { loadPage: () => new Promise<GuidePageBody>(() => undefined) } };
/** The page's text did not load: the reason and Retry, with the contents still at hand. */
export const PageFailed: Story = { args: { loadPage: () => Promise.reject(new Error('chunk failed')) } };
