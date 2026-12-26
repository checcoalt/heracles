import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { expect, it, vi } from 'vitest';
import { sampleScenarioCalls } from '../../features/scenarios/sampleScenarios';
import { ScenarioEditorPage, type ScenarioEditorPageProps } from './ScenarioEditorPage';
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
  render(<RouterProvider router={router} />);
}

it.each([
  ['cannot be opened', () => Promise.reject(new Error('The disk is full.')), 'The disk is full.'],
  ['does not exist', () => Promise.resolve(undefined), 'No scenario has the id lab'],
])('offers the way back to the list when the scenario %s', async (_, load, said) => {
  renderPage(vi.fn(load));
  expect(await screen.findByText(said)).toBeTruthy();
  await userEvent.click(screen.getByRole('button', { name: 'Back to scenarios' }));
  expect(screen.getByText('The list')).toBeTruthy();
});
