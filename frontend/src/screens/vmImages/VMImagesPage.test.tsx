import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { EMPTY_LIBRARY, KVM_FOUND, SAMPLE_LIBRARY, SAMPLE_USERS, sampleImageCalls } from './sampleImages';
import type { ImageUser } from './types';
import { VMImagesPage, type VMImagesPageProps } from './VMImagesPage';

function renderPage(props: Partial<VMImagesPageProps> = {}) {
  const calls = { ...sampleImageCalls(), ...props };
  return render(
    <MemoryRouter initialEntries={['/vm-images']}>
      <ToastProvider>
        <Link to="/elsewhere">Elsewhere</Link>
        <Link to="/vm-images">Back to the images</Link>
        <Routes>
          <Route path="/vm-images" element={<VMImagesPage {...calls} />} />
          <Route path="*" element={null} />
        </Routes>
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

/** Opens the upload dialog, chooses a file and uploads it under its own name. */
async function uploadFile(name: string) {
  await userEvent.click(await screen.findByRole('button', { name: 'Upload image' }));
  const dialog = await screen.findByRole('dialog');
  const input = dialog.querySelector('input[type="file"]');
  if (!(input instanceof HTMLInputElement)) throw new Error('no file input');
  await userEvent.upload(input, new File(['0123456789'], name));
  await userEvent.click(await within(dialog).findByRole('button', { name: 'Upload' }));
  return within(dialog);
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
        Promise.resolve(
          () =>
            new Promise<void>((r) => {
              finish = r;
            }),
        ),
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

  it('finds an upload where it is after another page, and cancels it from there', async () => {
    const upload: VMImagesPageProps['upload'] = () =>
      Promise.resolve(
        (progress, signal) =>
          new Promise((_resolve, reject) => {
            progress(0.5);
            signal.addEventListener('abort', () => {
              reject(new DOMException('Cancelled', 'AbortError'));
            });
          }),
      );
    renderPage({ upload });
    await uploadFile('new.qcow2');
    await screen.findByText('Uploading new.qcow2');

    await userEvent.click(screen.getByRole('link', { name: 'Elsewhere' }));
    expect(screen.queryByText('Uploading new.qcow2')).toBeNull();
    const closing = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(closing);
    expect(closing.defaultPrevented).toBe(true);

    await userEvent.click(screen.getByRole('link', { name: 'Back to the images' }));
    expect(await screen.findByText('Uploading new.qcow2')).toBeTruthy();
    expect(screen.getByText('5 B of 10 B')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Cancel upload' }));
    expect(await screen.findByText('Upload of new.qcow2 cancelled.', { selector: 'p' })).toBeTruthy();
    expect(screen.queryByText('Uploading new.qcow2')).toBeNull();
    const after = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(after);
    expect(after.defaultPrevented).toBe(false);
  });

  it('refuses a second upload under the name of one that runs', async () => {
    const upload = vi.fn<VMImagesPageProps['upload']>(() =>
      Promise.resolve(() => new Promise(() => undefined)),
    );
    renderPage({ upload });
    await uploadFile('new.qcow2');
    await screen.findByText('Uploading new.qcow2');
    const dialog = await uploadFile('new.qcow2');
    expect(await dialog.findByText(/new.qcow2 is being uploaded already/)).toBeTruthy();
    expect(upload).toHaveBeenCalledOnce();
  });

  it('keeps an image that was sent on screen, whatever the next listing says', async () => {
    const load = vi
      .fn<VMImagesPageProps['load']>()
      .mockResolvedValueOnce(SAMPLE_LIBRARY)
      .mockRejectedValue(new Error('Timed out.'));
    renderPage({ load, upload: () => Promise.resolve(() => Promise.resolve()) });
    await uploadFile('new.qcow2');
    expect(await screen.findByText('Could not refresh.')).toBeTruthy();
    expect(titles()).toContain('new.qcow2');
  });

  it('gives a command that works in a folder with a space in its path', async () => {
    renderPage({ load: () => Promise.resolve({ ...SAMPLE_LIBRARY, folder: '/home/you/my labs/vm' }) });
    await screen.findByRole('list', { name: 'VM images' });
    const row = screen.getByText('opnsense-24.7.vmdk').closest('li');
    if (!row) throw new Error('no row');
    await userEvent.click(within(row).getByRole('button', { name: 'Fix' }));
    expect((await screen.findByRole('dialog')).textContent).toContain("cd '/home/you/my labs/vm'");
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

  it('says the space of an image is freed once the scenarios that run it stop', async () => {
    renderPage();
    await screen.findAllByRole('button', { name: '1 node type and 1 scenario' });
    await userEvent.click(
      (await openMenu('vyos-1.4.qcow2')).getByRole('menuitem', { name: /Delete image/, hidden: true }),
    );
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.getByText(/are freed when the scenarios running now stop/)).toBeTruthy();
    expect(dialog.getByText(/A scenario that names it fails its next deploy/)).toBeTruthy();
  });

  it('lists the images while their users are read, calling none unused', async () => {
    renderPage({ loadUsers: () => new Promise(() => undefined) });
    await screen.findByRole('list', { name: 'VM images' });
    expect(titles()).toHaveLength(10);
    expect(screen.queryByText('Unused', { ignore: 'option' })).toBeNull();
  });

  it('says who could not be read, and asks for the name of an image they may use', async () => {
    const remove = vi.fn(() => Promise.resolve());
    const old: ImageUser = {
      kind: 'scenario',
      id: 'old',
      name: 'Old lab',
      images: [],
      loadError: 'bad yaml',
    };
    renderPage({ remove, loadUsers: () => Promise.resolve([...SAMPLE_USERS, old]) });
    expect(await screen.findByText('1 scenario could not be read.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Old lab' }).getAttribute('href')).toBe('/scenarios/old');
    expect(screen.getByText('bad yaml')).toBeTruthy();
    expect(screen.queryByText('Unused', { ignore: 'option' })).toBeNull();
    await userEvent.click(
      (await openMenu('pfsense-2.7.qcow2')).getByRole('menuitem', { name: /Delete image/, hidden: true }),
    );
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.getByText('It is not known whether anything uses this image.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete image' }));
    expect(remove).not.toHaveBeenCalled();
    await userEvent.type(dialog.getByRole('textbox'), 'pfsense-2.7.qcow2');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete image' }));
    expect(remove).toHaveBeenCalledWith('pfsense-2.7.qcow2');
  });

  it('says when the users could not be read at all, and reads them again', async () => {
    const loadUsers = vi.fn().mockRejectedValueOnce(new Error('refused.')).mockResolvedValue(SAMPLE_USERS);
    renderPage({ loadUsers });
    expect(await screen.findByText('Could not read who uses the images.')).toBeTruthy();
    expect(screen.queryByText('Unused', { ignore: 'option' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect((await screen.findAllByText('Unused', { ignore: 'option' })).length).toBeGreaterThan(0);
    expect(screen.queryByText('Could not read who uses the images.')).toBeNull();
  });

  it('calls no image unused after a refresh that could not read the users', async () => {
    const loadUsers = vi.fn().mockResolvedValueOnce(SAMPLE_USERS).mockRejectedValue(new Error('refused.'));
    renderPage({ loadUsers });
    expect((await screen.findAllByText('Unused', { ignore: 'option' })).length).toBeGreaterThan(0);
    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('Could not read who uses the images.')).toBeTruthy();
    expect(screen.queryByText('Unused', { ignore: 'option' })).toBeNull();
  });

  it('leads from a disk to a new node type that boots it', async () => {
    renderPage();
    const [link] = await screen.findAllByRole('link', { name: 'New VM node type' });
    expect(link?.getAttribute('href')).toMatch(/^\/my-nodes\/new\?vm=/);
  });

  it('shows what the KVM check found, and that it is not verified when it could not tell', async () => {
    const detail = '/dev/kvm: no such file, so a vm node starts only with accel: emulated';
    const { unmount } = renderPage({
      checkKvm: () => Promise.resolve({ ...KVM_FOUND, status: 'warning', detail }),
    });
    expect(await screen.findByText('vm nodes may not start with KVM.')).toBeTruthy();
    expect(screen.getByText(detail, { exact: false })).toBeTruthy();
    unmount();
    const unverified = '/dev/kvm not verified: the image is not built';
    const second = renderPage({
      checkKvm: () => Promise.resolve({ ...KVM_FOUND, status: 'info', detail: unverified }),
    });
    expect(await screen.findByText('KVM is not verified.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Diagnostics' }).getAttribute('href')).toBe('/diagnostics');
    expect(screen.getByText(unverified)).toBeTruthy();
    second.unmount();
    renderPage({ checkKvm: () => Promise.reject(new Error('The backend took too long.')) });
    expect(await screen.findByText('KVM is not verified.')).toBeTruthy();
    expect(screen.queryByText('vm nodes may not start with KVM.')).toBeNull();
  });

  it('warns about an unusable upload, refuses a taken name, then uploads', async () => {
    const upload = vi.fn((_f: File, name: string) =>
      name === 'vyos-1.4.qcow2'
        ? Promise.reject(new Error('the library already has an image of this name'))
        : Promise.resolve((progress: (s: number) => void) => {
            progress(1);
            return Promise.resolve();
          }),
    );
    const [any] = SAMPLE_LIBRARY.images;
    if (!any) throw new Error('no sample image');
    const listed = {
      ...SAMPLE_LIBRARY,
      images: [...SAMPLE_LIBRARY.images, { ...any, name: 'opnsense-new.vmdk' }],
    };
    renderPage({
      upload,
      load: () => Promise.resolve(upload.mock.calls.length > 1 ? listed : SAMPLE_LIBRARY),
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Upload image' }));
    const dialog = within(await screen.findByRole('dialog'));
    const vmdk = new File([new Uint8Array([0x4b, 0x44, 0x4d, 0x56, 0, 0, 0, 0])], 'vyos-1.4.qcow2');
    await userEvent.upload(dialog.getByLabelText(/File/, { selector: 'input' }), vmdk);
    expect(await dialog.findByText('A vm node cannot use this file.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Upload anyway' }));
    expect(await dialog.findByText(/already has an image of this name/)).toBeTruthy();
    // Nothing started: no row, no progress.
    expect(screen.queryByText('Uploading vyos-1.4.qcow2')).toBeNull();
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
