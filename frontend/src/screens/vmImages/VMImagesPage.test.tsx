import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { EMPTY_LIBRARY, SAMPLE_LIBRARY, sampleImageCalls } from './sampleImages';
import { VMImagesPage, type VMImagesPageProps } from './VMImagesPage';

function renderPage(props: Partial<VMImagesPageProps> = {}) {
  return render(
    <MemoryRouter initialEntries={['/vm-images']}>
      <ToastProvider>
        <VMImagesPage {...sampleImageCalls()} {...props} />
      </ToastProvider>
    </MemoryRouter>,
  );
}

/** The rows of the list, by their titles. */
const titles = () =>
  within(screen.getByRole('list', { name: 'VM images' }))
    .getAllByRole('listitem')
    .map((li) => li.querySelector('.hs-row__title')?.textContent);

/** Opens a row's menu and returns it. */
async function openMenu(name: string) {
  const trigger = screen.getByRole('button', { name: `More actions for ${name}` });
  await userEvent.click(trigger);
  const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
  if (!menu) throw new Error(`no menu for ${name}`);
  return within(menu);
}

describe('VMImagesPage', { timeout: 20_000 }, () => {
  it('lists the images by name with the free space on their disk', async () => {
    renderPage();
    await screen.findByRole('list', { name: 'VM images' });
    expect(titles()[0]).toBe('debian-12-netinst.iso');
    expect(titles()).toHaveLength(10);
    expect(screen.getByText('312 GiB free')).toBeTruthy();
  });

  it('shows the files that need work from the banner, then clears back', async () => {
    renderPage();
    await userEvent.click(await screen.findByRole('button', { name: 'Show them' }));
    expect(titles()).toEqual(['kali-overlay.qcow2', 'mikrotik-chr-7.15.img.xz', 'opnsense-24.7.vmdk']);
    expect(screen.queryByRole('button', { name: 'Show them' })).toBeNull();
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'nothing');
    const [clearAll] = screen.getAllByRole('button', { name: 'Clear filters' });
    if (!clearAll) throw new Error('no Clear filters');
    await userEvent.click(clearAll);
    expect(titles()).toHaveLength(10);
  });

  it('shows the command that fixes a file', async () => {
    renderPage();
    await screen.findByRole('list', { name: 'VM images' });
    const row = screen.getByText('opnsense-24.7.vmdk').closest('li');
    if (!row) throw new Error('no row');
    await userEvent.click(within(row).getByRole('button', { name: 'Fix' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain(
      'qemu-img convert -p -f vmdk -O qcow2 opnsense-24.7.vmdk opnsense-24.7.qcow2',
    );
  });

  it('keeps the row of a running upload through a refresh, then lists it again', async () => {
    let finish: () => void = () => undefined;
    const load = vi.fn(() => Promise.resolve(SAMPLE_LIBRARY));
    renderPage({
      load,
      upload: () =>
        new Promise<void>((r) => {
          finish = r;
        }),
    });
    await screen.findByRole('list', { name: 'VM images' });
    await userEvent.click(screen.getByRole('button', { name: 'Upload image' }));
    const dialog = await screen.findByRole('dialog');
    const input = dialog.querySelector('input[type="file"]');
    if (!(input instanceof HTMLInputElement)) throw new Error('no file input');
    await userEvent.upload(input, new File(['x'], 'new.qcow2'));
    await userEvent.click(await within(dialog).findByRole('button', { name: 'Upload' }));
    await waitFor(() => {
      expect(titles()).toContain('new.qcow2');
    });

    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => {
      expect(load).toHaveBeenCalledTimes(2);
    });
    expect(titles().filter((t) => t === 'new.qcow2')).toHaveLength(1);

    finish();
    await waitFor(() => {
      expect(load).toHaveBeenCalledTimes(3);
    });
  });

  it('asks for the name before deleting an image in use', async () => {
    const remove = vi.fn(() => Promise.resolve());
    renderPage({ remove });
    await screen.findByRole('list', { name: 'VM images' });
    await userEvent.click(
      (await openMenu('vyos-1.4.qcow2')).getByRole('menuitem', { name: /Delete image/, hidden: true }),
    );
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.getByText('1 node type and 1 scenario use this image.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete image' }));
    expect(remove).not.toHaveBeenCalled();
    expect(dialog.getByText(/Type vyos-1.4.qcow2 exactly/)).toBeTruthy();
    await userEvent.type(dialog.getByRole('textbox'), 'vyos-1.4.qcow2');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete image' }));
    await waitFor(() => {
      expect(screen.queryByText('vyos-1.4.qcow2')).toBeNull();
    });
    expect(remove).toHaveBeenCalledWith('vyos-1.4.qcow2');
  });

  it('warns about an unusable upload, refuses a taken name, then uploads', async () => {
    const upload = vi.fn((_f: File, _n: string, progress: (s: number) => void) => {
      progress(1);
      return Promise.resolve();
    });
    const [any] = SAMPLE_LIBRARY.images;
    if (!any) throw new Error('no sample image');
    const listed = {
      ...SAMPLE_LIBRARY,
      images: [...SAMPLE_LIBRARY.images, { ...any, name: 'opnsense-new.vmdk' }],
    };
    renderPage({ upload, load: () => Promise.resolve(upload.mock.calls.length ? listed : SAMPLE_LIBRARY) });
    await userEvent.click(await screen.findByRole('button', { name: 'Upload image' }));
    const dialog = within(await screen.findByRole('dialog'));
    const vmdk = new File([new Uint8Array([0x4b, 0x44, 0x4d, 0x56, 0, 0, 0, 0])], 'vyos-1.4.qcow2');
    await userEvent.upload(dialog.getByLabelText(/File/, { selector: 'input' }), vmdk);
    expect(await dialog.findByText('A vm node cannot use this file.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Upload anyway' }));
    expect(dialog.getByText(/already has an image of this name/)).toBeTruthy();
    const name = dialog.getByRole('textbox', { name: 'Name in the library' });
    await userEvent.clear(name);
    await userEvent.type(name, 'opnsense-new.vmdk');
    await userEvent.click(dialog.getByRole('button', { name: 'Upload anyway' }));
    expect((await screen.findAllByText('Uploaded opnsense-new.vmdk.')).length).toBeGreaterThan(0);
    expect(titles()).toContain('opnsense-new.vmdk');
  });

  it('invites a first upload when the library is empty', async () => {
    renderPage({ load: () => Promise.resolve(EMPTY_LIBRARY) });
    expect(await screen.findByText('No VM images yet')).toBeTruthy();
  });

  it('says when the backend is not reachable and retries', async () => {
    const load = vi.fn().mockRejectedValueOnce(new Error('refused.')).mockResolvedValue(SAMPLE_LIBRARY);
    renderPage({ load });
    await userEvent.click(await screen.findByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('list', { name: 'VM images' })).toBeTruthy();
  });
});
