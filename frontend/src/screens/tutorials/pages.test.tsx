import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { ToastProvider } from '../../components';
import { PROGRESS_KEY } from './progress';
import { TEST_CONTENT, TEST_SECTIONS, TEST_TEMPLATE, memoryStorage } from './testData';
import { TutorialChapterPage } from './TutorialChapterPage';
import { TutorialsPage } from './TutorialsPage';

/** The one element of a list, failing the test when there is none. */
function only<T>(items: T[]): T {
  const [item] = items;
  if (item === undefined) throw new Error('nothing found');
  return item;
}

const loadCatalog = () => Promise.resolve(TEST_SECTIONS);
const loadChapter = () => Promise.resolve(TEST_CONTENT);
const loadTemplate = () => Promise.resolve(TEST_TEMPLATE);

/** Both pages in one router, starting at `path`. */
function renderAt(path: string, storage = memoryStorage()) {
  const router = createMemoryRouter(
    [
      { path: '/tutorials', element: <TutorialsPage load={loadCatalog} storage={storage} /> },
      {
        path: '/tutorials/:slug',
        element: (
          <TutorialChapterPage
            loadCatalog={loadCatalog}
            loadChapter={loadChapter}
            loadTemplate={loadTemplate}
            create={() => Promise.resolve()}
            taken={new Set(['closing-the-loop'])}
            storage={storage}
          />
        ),
      },
      { path: '/scenarios/:id', element: <p>editor</p> },
    ],
    { initialEntries: [path] },
  );
  render(
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>,
  );
  return { router, storage };
}

describe('TutorialsPage', { timeout: 20_000 }, () => {
  it('opens the first section on a first visit, with its chapters as a path', async () => {
    renderAt('/tutorials');
    const path = await screen.findByRole('list', { name: 'Getting Started chapters' });
    expect(within(path).getAllByRole('link')).toHaveLength(3);
    expect(screen.getByText('Getting Started').closest('details')?.open).toBe(true);
    expect(screen.getByText('Wireless Networks').closest('details')?.open).toBe(false);
    // Nothing is in progress yet: the titles are the way in, no Continue button.
    expect(within(path).queryByRole('button')).toBeNull();
    expect(within(path).getByRole('link', { name: '1. A Tour of Heracles' })).toBeTruthy();
  });

  it('opens the section of the chapter in progress, and a search opens what it matches', async () => {
    const storage = memoryStorage({ [PROGRESS_KEY]: JSON.stringify({ chapters: { wifi: { opened: 1 } } }) });
    renderAt('/tutorials', storage);
    const onward = await screen.findByRole('link', { name: 'Continue this chapter' });
    expect(onward.getAttribute('href')).toBe('/tutorials/wifi');
    expect(screen.getByText('Wireless Networks').closest('details')?.open).toBe(true);
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search chapters' }), 'tank');
    expect(screen.getByText('Getting Started').closest('details')?.open).toBe(true);
    expect(screen.queryByText('Wireless Networks')).toBeNull();
  });

  it('says when nothing matches and clears the filters', async () => {
    renderAt('/tutorials');
    await userEvent.type(await screen.findByRole('searchbox', { name: 'Search chapters' }), 'zzz');
    expect(screen.getByText('No chapters match these filters')).toBeTruthy();
    // The empty state's own way out; the filter bar offers the same.
    const clear = screen.getAllByRole('button', { name: 'Clear filters' });
    await userEvent.click(only(clear.slice(-1)));
    expect(screen.getByRole('list', { name: 'Getting Started chapters' })).toBeTruthy();
  });

  it('offers Retry when the catalog fails to load', async () => {
    const router = createMemoryRouter([
      {
        path: '/',
        element: (
          <TutorialsPage load={() => Promise.reject(new Error('Backend down'))} storage={memoryStorage()} />
        ),
      },
    ]);
    render(
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>,
    );
    expect(await screen.findByText('Backend down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
  });
});

describe('TutorialChapterPage', { timeout: 20_000 }, () => {
  it('shows the chapter with its place, diagram and contents, and marks it opened', async () => {
    const { storage } = renderAt('/tutorials/loop');
    expect(await screen.findByRole('heading', { level: 1, name: 'Closing the Loop' })).toBeTruthy();
    expect(screen.getByText(/Getting Started, chapter 3 of 3/)).toBeTruthy();
    expect(screen.getByRole('img', { name: 'Diagram of tank, plc' })).toBeTruthy();
    expect(storage.data.get(PROGRESS_KEY)).toContain('"loop":{"opened"');
    expect(screen.getByRole('link', { name: /Next.*wireless network/ })).toBeTruthy();
  });

  it('marks done, with Undo, and back', async () => {
    renderAt('/tutorials/loop');
    await userEvent.click(await screen.findByRole('button', { name: 'Mark as done' }));
    expect(screen.getByText('You finished this chapter.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
    expect(screen.getByRole('button', { name: 'Mark as done' })).toBeTruthy();
  });

  it('creates a scenario under a free name and opens it', async () => {
    const { router } = renderAt('/tutorials/loop');
    const tries = await screen.findAllByRole('button', { name: 'Try it yourself' });
    await userEvent.click(only(tries.slice(0, 1)));
    const dialog = await screen.findByRole('dialog', { name: 'Try Closing the Loop' });
    expect(within(dialog).getByRole('textbox', { name: 'Id' })).toHaveProperty('value', 'closing-the-loop-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create and open' }));
    await screen.findByText('editor', {}, { timeout: 5000 });
    expect(router.state.location.pathname).toBe('/scenarios/closing-the-loop-2');
  });

  it('says when the chapter does not exist', async () => {
    renderAt('/tutorials/nope');
    expect(await screen.findByText('There is no chapter called nope')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All tutorials' }).getAttribute('href')).toBe('/tutorials');
  });

  // Escape and a summary's Enter are native browser behavior jsdom lacks; Storybook covers them.
  it('opens Try it from the keyboard, with focus inside the dialog', async () => {
    renderAt('/tutorials/loop');
    const buttons = await screen.findAllByRole('button', { name: 'Try it yourself' });
    only(buttons.slice(0, 1)).focus();
    await userEvent.keyboard('{Enter}');
    const dialog = await screen.findByRole('dialog', { name: 'Try Closing the Loop' });
    expect(dialog.contains(document.activeElement)).toBe(true);
  });
});
