import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { sampleScenarioCalls } from '../../features/scenarios/sampleScenarios';
import { ScenarioEditorPage, type ScenarioEditorPageProps } from './ScenarioEditorPage';
import { sampleOpened } from './sampleEditor';
import { sampleRunCalls } from './sampleRun';
import { fakeShell } from './terminal/sampleTerminal';

/** The page at a scenario's address, opening it with `load`, in an app with a list to go back to. */
function renderPage(load: ScenarioEditorPageProps['load']) {
  const page = (
    <ScenarioEditorPage
      load={load}
      runCalls={sampleRunCalls()}
      shells={() => fakeShell}
      manage={sampleScenarioCalls()}
    />
  );
  const router = createMemoryRouter(
    [
      { path: '/scenarios/:id', element: page },
      { path: '/scenarios', element: <p>The list</p> },
    ],
    { initialEntries: ['/scenarios/lab'] },
  );
  render(
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>,
  );
  return router;
}

it('never shows a scenario under the address of another that does not open', async () => {
  const load = (id: string) =>
    id === 'lab'
      ? Promise.resolve(sampleOpened({ id, name: 'Lab', phase: 'stopped' }))
      : Promise.reject(new Error('The disk is full.'));
  const router = renderPage(load);
  expect(await screen.findByRole('region', { name: /canvas/i })).toBeTruthy();
  await act(() => router.navigate('/scenarios/copy'));
  expect(await screen.findByText('The disk is full.')).toBeTruthy();
  expect(screen.queryByRole('region', { name: /canvas/i })).toBeNull();
});

it.each([
  ['cannot be opened', () => Promise.reject(new Error('The disk is full.')), 'The disk is full.'],
  ['does not exist', () => Promise.resolve(undefined), 'No scenario has the id lab'],
])('offers the way back to the list when the scenario %s', async (_, load, said) => {
  renderPage(vi.fn(load));
  expect(await screen.findByText(said)).toBeTruthy();
  await userEvent.click(screen.getByRole('link', { name: 'Back to scenarios' }));
  expect(screen.getByText('The list')).toBeTruthy();
});
