import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { DockerPage, type DockerPageProps } from './DockerPage';
import { SAMPLE_INVENTORY, sampleDockerCalls } from './sampleInventory';
import { DockerUnreachableError } from './types';

/** The address the page is at. */
function Address() {
  const { search } = useLocation();
  return <p data-testid="address">{search}</p>;
}

function renderPage(props: Partial<DockerPageProps> = {}, address = '/docker') {
  return render(
    <MemoryRouter initialEntries={[address]}>
      <ToastProvider>
        <DockerPage {...sampleDockerCalls()} {...props} />
        <Address />
      </ToastProvider>
    </MemoryRouter>,
  );
}

/** Opens a row's menu and returns that menu, which jsdom keeps hidden as a popover. */
async function openMenu(row: string) {
  const trigger = screen.getByRole('button', { name: `Actions for ${row}` });
  await userEvent.click(trigger);
  const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
  if (!menu) throw new Error(`no menu for ${row}`);
  return within(menu);
}

/** The list of the open tab, its last table: Images has the ones of Heracles above. */
const table = () => {
  const list = screen.getAllByRole('table').at(-1);
  if (!list) throw new Error('no table');
  return list;
};

describe('DockerPage', { timeout: 20_000 }, () => {
  it('tells which of the images of Heracles are built, above every image', async () => {
    const images = SAMPLE_INVENTORY.images.filter((i) => !i.tags.includes('heracles/network:latest'));
    renderPage({ load: () => Promise.resolve({ ...SAMPLE_INVENTORY, images }) }, '/docker?tab=images');
    const own = await screen.findByRole('table', { name: /Images of Heracles/ });
    const row = (name: RegExp) => within(own).getByRole('row', { name });
    expect(within(row(/node-runner/)).getByText('Built')).toBeTruthy();
    expect(within(row(/network/)).getByText('Not built')).toBeTruthy();
    expect(within(row(/network/)).getByText('Built by the first deploy that needs it')).toBeTruthy();
    expect(within(own).getAllByRole('row')).toHaveLength(5);
  });

  it('shows the space used and the containers, largest first', async () => {
    renderPage();
    expect(await screen.findByText(/used, of which .* reclaimable/)).toBeTruthy();
    const rows = within(table()).getAllByRole('row').slice(1);
    expect(rows[0]?.textContent).toContain('heracles-swat-stage1-historian');
    expect(within(table()).getAllByRole('link', { name: 'Dam testbed' }).length).toBe(4);
  });

  it('opens a kind from the usage legend', async () => {
    renderPage();
    await userEvent.click(await screen.findByRole('button', { name: /Build cache/ }));
    expect(screen.getByRole('tab', { name: /Build cache/ }).getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('button', { name: 'Prune build cache' })).toBeTruthy();
  });

  it('keeps the tab and its filters in the address, for Back and for a link', async () => {
    renderPage({}, '/docker?tab=images&state=unused');
    await screen.findByRole('table', { name: 'Images' });
    expect(screen.getByRole('tab', { name: /Images/ }).getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('combobox', { name: 'Use' })).toHaveProperty('value', 'unused');
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'he');
    expect(screen.getByTestId('address').textContent).toBe('?tab=images&state=unused&q=he');
    // The open tab, chosen again, stays as it is.
    await userEvent.click(screen.getByRole('tab', { name: /Images/ }));
    expect(screen.getByTestId('address').textContent).toBe('?tab=images&state=unused&q=he');
    // Another kind has other filters: it starts without any.
    await userEvent.click(screen.getByRole('tab', { name: /Networks/ }));
    expect(screen.getByTestId('address').textContent).toBe('?tab=networks');
  });

  it('shows no owner filter for volumes, which record no maker, and sorts unknown sizes last', async () => {
    const [volume] = SAMPLE_INVENTORY.volumes;
    if (!volume) throw new Error('no sample volume');
    const volumes = [
      { ...volume, name: 'unknown', sizeBytes: -1 },
      { ...volume, name: 'small', sizeBytes: 1 },
      { ...volume, name: 'large', sizeBytes: 2 },
    ];
    renderPage(
      { load: () => Promise.resolve({ ...SAMPLE_INVENTORY, volumes }) },
      '/docker?tab=volumes&owner=other',
    );
    const list = await screen.findByRole('table');
    const names = () =>
      within(list)
        .getAllByRole('row')
        .slice(1)
        .map((r) => /unknown|small|large/.exec(r.textContent)?.[0]);
    expect(names()).toEqual(['large', 'small', 'unknown']);
    expect(screen.queryByText('Owner:')).toBeNull();
    await userEvent.click(within(list).getByRole('button', { name: 'Size' }));
    expect(names()).toEqual(['small', 'large', 'unknown']);
  });

  it('ignores a tab and a state the address makes up', async () => {
    renderPage({}, '/docker?tab=ships&state=dangling');
    await screen.findByRole('table');
    expect(screen.getByRole('tab', { name: /Containers/ }).getAttribute('aria-selected')).toBe('true');
    expect(within(table()).getAllByRole('row').length).toBe(SAMPLE_INVENTORY.containers.length + 1);
  });

  it('filters by owner and clears back to all', async () => {
    renderPage();
    await screen.findByRole('table');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Owner' }), 'other');
    expect(within(table()).getAllByRole('row').length).toBe(3);
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'kali');
    await userEvent.click(within(table()).getByRole('button', { name: 'Clear filters' }));
    expect(within(table()).getAllByRole('row').length).toBe(9);
  });

  it('warns before removing a container of a running scenario, then removes it', async () => {
    const calls = sampleDockerCalls();
    const remove = vi.fn(calls.remove);
    renderPage({ ...calls, remove });
    await screen.findByRole('table');
    const menu = await openMenu('heracles-dam-testbed-plc1');
    await userEvent.click(menu.getByRole('menuitem', { name: /Remove container/, hidden: true }));
    const dialog = screen.getByRole('dialog', { name: 'Remove heracles-dam-testbed-plc1?' });
    expect(within(dialog).getByText('Dam testbed is running.')).toBeTruthy();
    expect(dialog.textContent).toContain('cannot be started again');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove container' }));
    expect(remove).toHaveBeenCalledWith('containers', 'c4d6f6a34e58');
    await waitFor(
      () => {
        expect(within(table()).queryByText('heracles-dam-testbed-plc1')).toBeNull();
      },
      { timeout: 3000 },
    );
    expect((await screen.findAllByText('Removed heracles-dam-testbed-plc1.')).length).toBeGreaterThan(0);
  });

  it('keeps the row and says why when a removal fails', async () => {
    renderPage({ remove: () => Promise.reject(new Error('Docker refused.')) });
    await screen.findByRole('table');
    const menu = await openMenu('portainer');
    await userEvent.click(menu.getByRole('menuitem', { name: /Remove container/, hidden: true }));
    await userEvent.click(screen.getByRole('button', { name: 'Remove container' }));
    expect((await screen.findAllByText(/Could not remove portainer./)).length).toBeGreaterThan(0);
    expect(within(table()).getByText('portainer')).toBeTruthy();
  });

  it('refuses to remove an image a container uses, saying why', async () => {
    renderPage();
    await userEvent.click(await screen.findByRole('tab', { name: /Images/ }));
    const menu = await openMenu('heracles/network:latest');
    const item = menu.getByRole('menuitem', { name: /Remove image/, hidden: true });
    expect(item.getAttribute('aria-disabled')).toBe('true');
    expect(item.textContent).toContain('A container uses this image.');
  });

  it('cleans up kind by kind and reports a failed one', async () => {
    const prune = vi.fn((kind: string) =>
      kind === 'buildCache'
        ? Promise.reject(new Error('A build is running.'))
        : Promise.resolve({ deleted: 2, reclaimedBytes: 1024 }),
    );
    renderPage({ prune });
    await userEvent.click(await screen.findByRole('button', { name: 'Clean up' }));
    const dialog = screen.getByRole('dialog', { name: 'Clean up Docker' });
    await userEvent.click(within(dialog).getByRole('button', { name: /^Remove/ }));
    expect(await within(dialog).findByText(/build cache not pruned/)).toBeTruthy();
    expect(prune.mock.calls.map((c) => c[0])).toEqual(['containers', 'images', 'buildCache']);
    expect(within(dialog).getByText('A build is running.')).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: 'Retry failed' })).toBeTruthy();
  });

  it('says a clean up will stop once that was asked, and stops after the step', async () => {
    let finish: () => void = () => undefined;
    const prune = vi.fn(
      () =>
        new Promise<{ deleted: number; reclaimedBytes: number }>((resolve) => {
          finish = () => {
            resolve({ deleted: 1, reclaimedBytes: 1024 });
          };
        }),
    );
    renderPage({ prune });
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('button', { name: 'Clean up' }));
    const dialog = within(await screen.findByRole('dialog'));
    await userEvent.click(dialog.getByRole('button', { name: /^Remove/ }));
    await userEvent.click(dialog.getByRole('button', { name: 'Stop after this step' }));
    expect(dialog.getByText('Stopping when the current step ends.')).toBeTruthy();
    finish();
    expect(await dialog.findByText('Freed 1.0 KiB.')).toBeTruthy();
    expect(prune).toHaveBeenCalledOnce();
  });

  it('lists again after a clean up, rather than guessing what went', async () => {
    const load = vi
      .fn<DockerPageProps['load']>()
      .mockResolvedValueOnce(SAMPLE_INVENTORY)
      .mockResolvedValue({ ...SAMPLE_INVENTORY, containers: SAMPLE_INVENTORY.containers.slice(0, 1) });
    renderPage({ load, prune: () => Promise.resolve({ deleted: 7, reclaimedBytes: 1 }) });
    await userEvent.click(await screen.findByRole('button', { name: 'Clean up' }));
    const dialog = screen.getByRole('dialog', { name: 'Clean up Docker' });
    expect(within(dialog).getByText(/1 container, frees 2.3 MiB/)).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: /^Remove/ }));
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: /Containers/ }).textContent).toContain('1');
    });
    expect(load).toHaveBeenCalledTimes(2);
    expect(within(dialog).getAllByText('7 removed, 1 B freed')).toHaveLength(3);
  });

  it("never links another Heracles' resource to a scenario of this one", async () => {
    renderPage();
    await userEvent.click(await screen.findByRole('tab', { name: /Networks/ }));
    const row = screen.getByRole('row', { name: /heracles-9f3c21aa-dam-testbed-net/ });
    expect(within(row).getByText('Heracles')).toBeTruthy();
    expect(within(row).queryByRole('link')).toBeNull();
  });

  it('keeps the network of a running scenario even when no live container holds it', async () => {
    const load = () =>
      Promise.resolve({
        ...SAMPLE_INVENTORY,
        networks: SAMPLE_INVENTORY.networks.map((n) => ({ ...n, inUse: false })),
      });
    renderPage({ load });
    await userEvent.click(await screen.findByRole('tab', { name: /Networks/ }));
    const item = (await openMenu('heracles-dam-testbed-ot')).getByRole('menuitem', {
      name: /Remove network/,
      hidden: true,
    });
    expect(item.getAttribute('aria-disabled')).toBe('true');
    expect(item.textContent).toContain('Dam testbed is running');
  });

  it('asks for a kind when none is chosen', async () => {
    renderPage();
    await userEvent.click(await screen.findByRole('button', { name: 'Clean up' }));
    const dialog = screen.getByRole('dialog', { name: 'Clean up Docker' });
    for (const box of within(dialog).getAllByRole('checkbox', { checked: true })) await userEvent.click(box);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove selected' }));
    expect(within(dialog).getByText('Choose at least one kind to remove.')).toBeTruthy();
  });

  it('tells a stopped daemon from a stopped backend, and focuses Retry', async () => {
    renderPage({ load: () => Promise.reject(new DockerUnreachableError('permission denied.')) });
    expect(await screen.findByText('Docker is not reachable')).toBeTruthy();
    // Focus moves in an effect after the message renders.
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Retry' }).matches(':focus')).toBe(true);
    });
  });

  it('keeps the data and shows a banner when a refresh fails', async () => {
    let calls = 0;
    const load = () => {
      calls += 1;
      return calls === 1
        ? Promise.resolve(SAMPLE_INVENTORY)
        : Promise.reject(new Error('Docker did not answer within 10 s.'));
    };
    renderPage({ load });
    await userEvent.click(await screen.findByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('Could not refresh.')).toBeTruthy();
    expect(screen.getByRole('table')).toBeTruthy();
  });

  it('removes a selection, keeping what is in use and saying why', async () => {
    const calls = sampleDockerCalls();
    const remove = vi.fn(calls.remove);
    renderPage({ ...calls, remove });
    await userEvent.click(await screen.findByRole('tab', { name: /Images/ }));
    await userEvent.click(screen.getByRole('checkbox', { name: /heracles\/qemu-runner:latest/ }));
    await userEvent.click(screen.getByRole('checkbox', { name: /heracles\/network:latest/ }));
    expect(screen.getByText('2 selected')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Remove 2' }));
    const dialog = screen.getByRole('dialog', { name: 'Remove 1 image?' });
    expect(within(dialog).getByText('1 image stays:')).toBeTruthy();
    expect(
      within(dialog).getByText('A container uses this image. Remove that container first.'),
    ).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove 1 image' }));
    expect(remove).toHaveBeenCalledTimes(1);
    expect(remove).toHaveBeenCalledWith('images', 'sha256:a41f0c92e7b1d3');
    await waitFor(
      () => {
        expect(within(table()).queryByText('heracles/qemu-runner:latest')).toBeNull();
      },
      { timeout: 3000 },
    );
  });

  it('counts the rows in the table bar, next to the prune', async () => {
    const { container } = renderPage();
    await screen.findByRole('table');
    const bar = () => container.querySelector('.hs-bulkbar__count')?.textContent;
    expect(bar()).toBe('8 containers');
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'dam');
    expect(bar()).toBe('Showing 4 of 8 containers');
    expect(screen.getByRole('status', { name: '' }).textContent).toBe('Showing 4 of 8 containers');
  });

  it('returns focus to the row menu that opened a dialog', async () => {
    renderPage();
    await screen.findByRole('table');
    const menu = await openMenu('portainer');
    await userEvent.click(menu.getByRole('menuitem', { name: /Remove container/, hidden: true }));
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Actions for portainer' }));
    });
  });
});
