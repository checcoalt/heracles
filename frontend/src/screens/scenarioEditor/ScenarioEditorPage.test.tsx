import { render, screen } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ScenarioEditorPage, type ScenarioEditorPageProps } from './ScenarioEditorPage';

describe('ScenarioEditorPage', () => {
  it('leads back to the list when no scenario has the id', async () => {
    // Nothing past the load is reached without a scenario.
    const props = {
      load: vi.fn().mockResolvedValue(undefined),
      shells: vi.fn(),
    } as unknown as ScenarioEditorPageProps;
    const router = createMemoryRouter(
      [{ path: '/scenarios/:id', element: <ScenarioEditorPage {...props} /> }],
      { initialEntries: ['/scenarios/gone'] },
    );
    render(<RouterProvider router={router} />);
    expect(await screen.findByText('No scenario has the id gone')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Back to scenarios' }).getAttribute('href')).toBe('/scenarios');
  });
});
