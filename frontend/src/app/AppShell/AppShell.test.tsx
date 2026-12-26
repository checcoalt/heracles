import { create } from '@bufbuild/protobuf';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import {
  GetSessionResponseSchema,
  GitHubIntegrationState,
  GitHubSessionSchema,
} from '../../api/generated/heracles/v1/github_pb';

// The shell reads the GitHub session from the backend, which here has the integration off.
const getSession = vi.hoisted(() => vi.fn());
vi.mock('../../api/client', async (real) => ({
  ...(await real<typeof import('../../api/client')>()),
  githubClient: { getSession },
}));

const { AppShell } = await import('./AppShell');

/** The shell at `path`, with a page that names the address under it. */
function renderAt(path: string) {
  getSession.mockResolvedValue(
    create(GetSessionResponseSchema, {
      session: create(GitHubSessionSchema, { integration: { state: GitHubIntegrationState.DISABLED } }),
    }),
  );
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route element={<AppShell />}>
          <Route path="*" element={<h1>The page</h1>} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

/** The navigation of the shell. */
const navigation = () => screen.getByRole('navigation', { name: 'Main' });

describe('AppShell', () => {
  it('puts the page in the main region, beside the navigation with every section', () => {
    renderAt('/docker');
    const nav = navigation();
    expect(within(screen.getByRole('main')).getByRole('heading', { name: 'The page' })).toBeTruthy();
    expect(
      within(nav)
        .getAllByRole('link')
        .map((a) => a.textContent),
    ).toEqual([
      'Scenarios',
      'My nodes',
      'VM images',
      'Docker',
      'Observed runs',
      'Diagnostics',
      'Tutorials',
      'Docs',
      'Settings',
      'Help for this page',
    ]);
    expect(within(nav).getByRole('link', { current: 'page' }).textContent).toBe('Docker');
  });

  it('starts the tab order with a link that skips the navigation, to a region that takes focus', async () => {
    renderAt('/docker');
    await userEvent.tab();
    const skip = screen.getByRole('link', { name: 'Skip to content' });
    expect(skip.matches(':focus')).toBe(true);
    const main = screen.getByRole('main');
    expect(skip.getAttribute('href')).toBe(`#${main.id}`);
    main.focus();
    expect(main.matches(':focus')).toBe(true);
  });

  it('opens the help of the page shown, and offers none inside the docs', async () => {
    renderAt('/settings/github');
    const nav = navigation();
    const help = within(nav).getByRole('link', { name: 'Help for this page' });
    expect(help.getAttribute('href')).toBe('/docs/config-reference');
    await userEvent.click(help);
    expect(within(nav).getByRole('link', { current: 'page' }).textContent).toBe('Docs');
    expect(within(nav).queryByRole('link', { name: 'Help for this page' })).toBeNull();
  });

  it('leaves the room to the scenario editor, and gives the navigation back after it', async () => {
    renderAt('/scenarios/plant');
    const nav = navigation();
    expect(nav.classList).toContain('hs-sidebar--collapsed');
    expect(within(nav).queryByRole('button', { name: 'Collapse navigation' })).toBeNull();
    await userEvent.click(within(nav).getByRole('link', { name: 'Scenarios' }));
    expect(nav.classList).not.toContain('hs-sidebar--collapsed');
    expect(within(nav).getByRole('button', { name: 'Collapse navigation' })).toBeTruthy();
  });
});
