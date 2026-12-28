import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { DocsPage } from './DocsPage';
import { loadSamplePage, SAMPLE_GUIDE, SAMPLE_SEARCH } from './sampleGuide';
import type { GuidePageBody, SearchSection } from '../../../build/guide/types';

const renderAt = (
  path: string,
  loadSearch: () => Promise<SearchSection[]> = () => Promise.resolve(SAMPLE_SEARCH),
  loadPage: (slug: string) => Promise<GuidePageBody> = loadSamplePage,
) =>
  render(
    <ToastProvider>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route
            path="/docs/*"
            element={<DocsPage guide={SAMPLE_GUIDE} loadPage={loadPage} loadSearch={loadSearch} />}
          />
        </Routes>
      </MemoryRouter>
    </ToastProvider>,
  );

describe('DocsPage', () => {
  it('opens the first page at /docs', () => {
    renderAt('/docs');
    expect(screen.getByRole('heading', { level: 1, name: 'What Heracles is' })).toBeTruthy();
  });

  it('shows a page with its contents, sections and the pages around it', async () => {
    renderAt('/docs/guide/deploy-and-watch');
    await screen.findByRole('link', { name: 'Follow the progress' });
    expect(screen.getByRole('heading', { level: 1, name: 'Deploy and watch' })).toBeTruthy();
    expect(
      screen.getByRole('link', { name: 'Deploy and watch', current: 'page' }).getAttribute('aria-current'),
    ).toBe('page');
    expect(screen.getByRole('link', { name: 'Follow the progress' }).getAttribute('href')).toBe(
      '#follow-the-progress',
    );
    expect(screen.getByRole('link', { name: /Previous What Heracles is/ }).getAttribute('href')).toBe(
      '/docs/guide/what-heracles-is',
    );
    expect(screen.getByRole('link', { name: /Next Recording runs and snapshots/ })).toBeTruthy();
    expect(document.title).toBe('Deploy and watch - Docs - Heracles');
  });

  it('shows the current section in the contents, and switches to another', async () => {
    renderAt('/docs/guide/recording');
    expect(screen.getByRole('button', { name: 'Guide', pressed: true })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'orchestration/session' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Reference' }));
    await userEvent.click(screen.getByRole('link', { name: 'orchestration/session' }));
    expect(screen.getByRole('heading', { level: 1, name: 'orchestration/session' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Reference', pressed: true })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Reference' }).getAttribute('href')).toBe(
      '/docs/modules/backend/orchestration/session',
    );
  });

  it('opens a nested address, with a trailing slash too, and follows links to a heading', async () => {
    renderAt('/docs/modules/backend/orchestration/session/');
    expect(screen.getByRole('heading', { level: 1, name: 'orchestration/session' })).toBeTruthy();
    expect((await screen.findByRole('link', { name: 'recording' })).getAttribute('href')).toBe(
      '/docs/guide/recording#take-a-snapshot',
    );
    expect(screen.getByText('Diagram source')).toBeTruthy();
  });

  it('follows a link between guide pages inside the app', async () => {
    renderAt('/docs/guide/what-heracles-is');
    await userEvent.click(await screen.findByRole('link', { name: 'Deploy and watch' }));
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Deploy and watch' }));
  });

  it('searches the guide and opens a result', async () => {
    renderAt('/docs/guide/what-heracles-is');
    await userEvent.type(screen.getByRole('searchbox', { name: /Search the docs/ }), 'snapshot');
    expect(await screen.findByRole('heading', { level: 1, name: 'Results for "snapshot"' })).toBeTruthy();
    expect(screen.getByText('2 results in 1 page')).toBeTruthy();
    await userEvent.click(screen.getByRole('link', { name: /Take a snapshot/ }));
    expect(screen.getByRole('heading', { level: 1, name: 'Recording runs and snapshots' })).toBeTruthy();
    expect(screen.getByRole<HTMLInputElement>('searchbox', { name: /Search the docs/ }).value).toBe('');
  });

  it('says when nothing matches and clears the search', async () => {
    renderAt('/docs/guide/what-heracles-is');
    await userEvent.type(screen.getByRole('searchbox', { name: /Search the docs/ }), 'snapshop');
    expect(await screen.findByText('No pages match "snapshop"')).toBeTruthy();
    const [clear] = screen.getAllByRole('button', { name: 'Clear search' });
    if (!clear) throw new Error('no Clear search button');
    await userEvent.click(clear);
    expect(screen.getByRole('heading', { level: 1, name: 'What Heracles is' })).toBeTruthy();
  });

  it('keeps reading when the search index fails, and retries', async () => {
    const load = vi
      .fn<() => Promise<SearchSection[]>>()
      .mockRejectedValueOnce(new Error('chunk'))
      .mockResolvedValue(SAMPLE_SEARCH);
    renderAt('/docs/guide/what-heracles-is', load);
    await userEvent.type(screen.getByRole('searchbox', { name: /Search the docs/ }), 'limits');
    expect(await screen.findByText('Search is not available.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Results for "limits"' })).toBeTruthy();
  });

  it('clears the search with Escape', async () => {
    renderAt('/docs/guide/recording');
    const box = screen.getByRole('searchbox', { name: /Search the docs/ });
    await userEvent.type(box, 'limits');
    await screen.findByRole('heading', { level: 1, name: 'Results for "limits"' });
    await userEvent.keyboard('{Escape}');
    expect(screen.getByRole('heading', { level: 1, name: 'Recording runs and snapshots' })).toBeTruthy();
  });

  it('focuses the search with /', async () => {
    renderAt('/docs/guide/recording');
    await userEvent.keyboard('/');
    expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: /Search the docs/ }));
  });

  it('says when a page does not load, and loads it again', async () => {
    const load = vi
      .fn<(slug: string) => Promise<GuidePageBody>>()
      .mockRejectedValueOnce(new Error('chunk'))
      .mockImplementation(loadSamplePage);
    renderAt('/docs/guide/recording', undefined, load);
    expect(screen.getByRole('heading', { level: 1, name: 'Recording runs and snapshots' })).toBeTruthy();
    expect(await screen.findByText('This page did not load.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('heading', { level: 2, name: /Take a snapshot/ })).toBeTruthy();
  });

  it('offers the page on the web as a link that opens in a new tab', async () => {
    renderAt('/docs/guide/recording');
    const link = await screen.findByRole('link', { name: 'Open on the web (opens in a new tab)' });
    expect(link.getAttribute('href')).toMatch(/^https:/);
    expect(link.getAttribute('target')).toBe('_blank');
  });

  it('opens the page of an address whose section is not well formed', async () => {
    renderAt('/docs/guide/recording#100%');
    await screen.findByRole('navigation', { name: 'On this page' });
    expect(screen.getByRole('heading', { level: 1 })).toBeTruthy();
  });

  it('names a missing page and offers the first one', async () => {
    renderAt('/docs/guide/deploy-and-run');
    expect(screen.getByText('This page is not in the documentation')).toBeTruthy();
    expect(screen.getByText('/docs/guide/deploy-and-run')).toBeTruthy();
    await userEvent.click(screen.getByRole('link', { name: 'Go to What Heracles is' }));
    expect(screen.getByRole('heading', { level: 1, name: 'What Heracles is' })).toBeTruthy();
  });
});
