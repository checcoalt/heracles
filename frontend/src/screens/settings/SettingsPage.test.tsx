import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { sampleBackend } from './sampleBackend';
import { SAMPLE_CONFIG_IN_SYNC, SAMPLE_CONFIG_PIN_ERROR } from './sampleConfig';
import { SettingsPage, type SettingsPageProps } from './SettingsPage';
import { ConfigRejectedError } from './types';

/** Renders the page in a data router, at a group, with an Other page to leave to. */
function renderPage(given: Partial<SettingsPageProps> = {}, path = '/settings/deployment') {
  // A fresh in-memory backend per test, with the test's calls over it.
  const props = { ...sampleBackend(), ...given };
  const router = createMemoryRouter(
    [
      { path: '/settings/:group?', element: <SettingsPage {...props} /> },
      { path: '/scenarios', element: <p>Scenarios page</p> },
    ],
    { initialEntries: [path] },
  );
  render(
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>,
  );
  return router;
}

/** The save bar's count. */
const barStatus = () =>
  within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('status').textContent;

/** The control of a setting, by its label. */
const field = (name: string) => screen.getByRole('textbox', { name });

describe('SettingsPage', { timeout: 60_000 }, () => {
  it('opens a group from the navigation and keeps tuning keys under Advanced', async () => {
    const router = renderPage({}, '/settings');
    expect(await screen.findByRole('heading', { name: 'Interface', level: 2 })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Deployment' }));
    expect(router.state.location.pathname).toBe('/settings/deployment');
    expect(field('Stop timeout')).toBeTruthy();
    expect(screen.getByText('Advanced settings (11)').closest('details')?.open).toBe(false);
  });

  it('saves a change in one PutConfig and keeps it marked for a restart', async () => {
    const backend = sampleBackend(SAMPLE_CONFIG_IN_SYNC);
    const save = vi.fn(backend.save);
    renderPage({ load: backend.load, save });
    const stop = await screen.findByRole('textbox', { name: 'Stop timeout' });
    await userEvent.clear(stop);
    await userEvent.type(stop, '10s');
    expect(barStatus()).toBe('1 unsaved change');
    expect(screen.getByText('Saved: 5s')).toBeTruthy();
    expect(screen.getByRole('button', { name: /^Deployment\s*1 unsaved$/ })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(save).toHaveBeenCalledOnce();
    });
    expect(save.mock.calls[0]?.[0]).toEqual({
      updates: { 'deployment.stop_timeout': '10s' },
      listUpdates: {},
      removals: [],
    });
    expect(await screen.findByText('Saved to config.toml.')).toBeTruthy();
    expect(screen.getByText('1 saved change applies after a restart.')).toBeTruthy();
    expect(screen.getByText('Running now: 5s')).toBeTruthy();
  });

  it('refuses to save an invalid value and focuses it', async () => {
    const save = vi.fn();
    renderPage({ save });
    const stop = await screen.findByRole('textbox', { name: 'Stop timeout' });
    await userEvent.clear(stop);
    await userEvent.type(stop, '5 seconds');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(save).not.toHaveBeenCalled();
    expect(screen.getByText('Enter a duration such as 500ms, 5s or 2m.')).toBeTruthy();
    expect(document.activeElement).toBe(stop);
  });

  it('shows the backend refusal on the bar and on the setting, keeping the drafts', async () => {
    const save = vi.fn(() =>
      Promise.reject(
        new ConfigRejectedError('api.address must be an IP literal or an empty host.', 'api.address'),
      ),
    );
    renderPage({ save }, '/settings/server');
    const address = await screen.findByRole('textbox', { name: 'Listen address' });
    await userEvent.clear(address);
    await userEvent.type(address, 'heracles.local:8080');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('config.toml was not saved.')).toBeTruthy();
    expect(screen.getAllByText(/must be an IP literal/).length).toBe(2);
    expect(barStatus()).toBe('1 unsaved change');
  });

  it('finds a setting by key across groups, advanced ones included', async () => {
    renderPage();
    await screen.findByRole('textbox', { name: 'Stop timeout' });
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'netem_limit');
    expect(await screen.findByText('1 setting matches')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Network media' })).toBeTruthy();
    await userEvent.clear(screen.getByRole('searchbox', { name: 'Search settings' }));
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'nothing-like-this');
    expect(screen.getByText('No settings match "nothing-like-this"')).toBeTruthy();
  });

  it('discards with an Undo toast', async () => {
    renderPage();
    const stop = await screen.findByRole('textbox', { name: 'Stop timeout' });
    await userEvent.type(stop, '0');
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect((field('Stop timeout') as HTMLInputElement).value).toBe('5s');
    await userEvent.click(await screen.findByRole('button', { name: 'Undo' }));
    expect((field('Stop timeout') as HTMLInputElement).value).toBe('5s0');
  });

  it('overrides a framework image pin and clears it back to the default', async () => {
    renderPage();
    const field = await screen.findByRole('textbox', { name: 'Override FRR_VERSION' });
    await userEvent.type(field, 'frr-10.7.2');
    expect(screen.getByRole('button', { name: 'Reset FRR_VERSION to default' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Reset FRR_VERSION to default' }));
    expect((field as HTMLInputElement).value).toBe('');
    expect(screen.queryByText('1 unsaved change')).toBeNull();
  });

  it('resets a saved pin through a removal, flags an undeclared override and an unreadable Dockerfile', async () => {
    const backend = sampleBackend({
      ...SAMPLE_CONFIG_PIN_ERROR,
      saved: { ...SAMPLE_CONFIG_PIN_ERROR.saved, 'deployment.images.network.build_args.TYPO': 'x' },
    });
    const save = vi.fn(backend.save);
    renderPage({ load: backend.load, save });
    expect(await screen.findByText('Not in the Dockerfile: builds refuse it')).toBeTruthy();
    expect(screen.getByText('The OpenPLC Dockerfile could not be read.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Reset UV_IMAGE to default' }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(save).toHaveBeenCalledOnce();
    });
    expect(save.mock.calls[0]?.[0].removals).toEqual(['deployment.images.runner.build_args.UV_IMAGE']);
  });

  it('asks before leaving with drafts', async () => {
    const router = renderPage();
    const stop = await screen.findByRole('textbox', { name: 'Stop timeout' });
    await userEvent.type(stop, '0');
    await act(async () => {
      await router.navigate('/scenarios');
    });
    const dialog = within(await screen.findByRole('dialog', { name: 'Leave without saving?' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Discard changes' }));
    expect(await screen.findByText('Scenarios page')).toBeTruthy();
  });

  it('keeps browser preferences working when the backend does not answer', async () => {
    renderPage({ load: () => Promise.reject(new Error('connection refused.')) }, '/settings/interface');
    expect(await screen.findByText('Could not load the settings')).toBeTruthy();
    expect(screen.getByRole('radio', { name: 'High contrast' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
  });

  it('filters to the keys waiting for a restart', async () => {
    renderPage();
    await userEvent.click(await screen.findByRole('button', { name: 'Show them' }));
    expect(screen.getByRole('heading', { name: 'Waiting for a restart' })).toBeTruthy();
    expect(screen.getByRole('textbox', { name: 'Readiness timeout' })).toBeTruthy();
    expect(screen.getByRole('combobox', { name: 'Level' })).toBeTruthy();
  });
});
