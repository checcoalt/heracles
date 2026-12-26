import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../../components';
import type { Verdict } from '../types';
import { UploadDialog, type UploadDialogProps } from './UploadDialog';

const disk: Verdict = { format: 'qcow2', formatText: 'qcow2 v3', usableAs: ['disk'] };
const file = new File(['x'], 'disk.qcow2');

/** The dialog on disk.qcow2. */
function open(props: Partial<UploadDialogProps>) {
  const onUpload = vi.fn(() => Promise.resolve());
  render(
    <ToastProvider>
      <UploadDialog
        open
        onClose={vi.fn()}
        initialFile={file}
        maxBytes={1024}
        inspect={() => Promise.resolve(disk)}
        onUpload={onUpload}
        {...props}
      />
    </ToastProvider>,
  );
  return { onUpload, dialog: screen.getByRole('dialog') };
}

describe('UploadDialog', () => {
  it('uploads under the name typed, with the verdict it has, asked once', async () => {
    const inspect = vi.fn(() => Promise.resolve(disk));
    const { onUpload, dialog } = open({ inspect });
    expect(await within(dialog).findByText('qcow2 v3')).toBeTruthy();
    const name = within(dialog).getByRole('textbox', { name: 'Name in the library' });
    await userEvent.clear(name);
    await userEvent.type(name, 'free.qcow2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Upload' }));
    expect(onUpload).toHaveBeenCalledWith(file, 'free.qcow2', disk);
    expect(inspect).toHaveBeenCalledTimes(1);
  });

  it('shows why the backend refuses the upload, until the name changes', async () => {
    const onUpload = vi.fn(() => Promise.reject(new Error('the library already has an image of this name')));
    const { dialog } = open({ onUpload });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Upload' }));
    expect(await within(dialog).findByText(/already has an image of this name/)).toBeTruthy();
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name in the library' }), '2');
    expect(within(dialog).queryByText(/already has an image of this name/)).toBeNull();
  });

  it('leaves a file it could not check to the upload', async () => {
    const { onUpload, dialog } = open({ inspect: () => Promise.reject(new Error('offline')) });
    expect(await within(dialog).findByText('Heracles could not check this file yet.')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: /^Upload/ }));
    expect(onUpload).toHaveBeenCalledWith(file, 'disk.qcow2', undefined);
  });

  it('does not wait for the verdict, and starts one upload however often it is asked', async () => {
    const onUpload = vi.fn(() => new Promise<void>(() => undefined));
    const { dialog } = open({ inspect: () => new Promise(() => undefined), onUpload });
    await userEvent.dblClick(within(dialog).getByRole('button', { name: /^Upload/ }));
    expect(onUpload).toHaveBeenCalledTimes(1);
    expect(onUpload).toHaveBeenCalledWith(file, 'disk.qcow2', undefined);
  });

  it('shows the verdict of the file chosen last, whichever answer comes last', async () => {
    const answers: ((v: Verdict) => void)[] = [];
    const { dialog } = open({ inspect: () => new Promise((r) => answers.push(r)) });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove disk.qcow2' }));
    await userEvent.upload(
      within(dialog).getByLabelText(/File/, { selector: 'input' }),
      new File(['y'], 'b.img'),
    );
    await act(async () => {
      answers[1]?.({ format: 'raw', formatText: 'Raw', usableAs: ['usb'] });
      answers[0]?.(disk);
      await Promise.resolve();
    });
    expect(within(dialog).getByText('Raw')).toBeTruthy();
    expect(within(dialog).queryByText('qcow2 v3')).toBeNull();
  });
});
