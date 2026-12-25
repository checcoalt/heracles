import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../../components';
import type { Verdict } from '../types';
import { UploadDialog } from './UploadDialog';

const disk: Verdict = { format: 'qcow2', formatText: 'qcow2 v3', usableAs: ['disk'] };

describe('UploadDialog', () => {
  it('uploads only under a name the backend takes, and shows its reason for any other', async () => {
    const inspect = vi.fn((_file: File, name: string) =>
      Promise.resolve(name === 'free.qcow2' ? disk : { ...disk, nameProblem: `${name} is taken` }),
    );
    const onUpload = vi.fn();
    const file = new File(['x'], 'taken.qcow2');
    render(
      <ToastProvider>
        <UploadDialog
          open
          onClose={vi.fn()}
          initialFile={file}
          maxBytes={1024}
          inspect={inspect}
          onUpload={onUpload}
        />
      </ToastProvider>,
    );
    const dialog = within(screen.getByRole('dialog'));
    expect(await dialog.findByText('taken.qcow2 is taken')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Upload' }));
    expect(onUpload).not.toHaveBeenCalled();
    const name = dialog.getByRole('textbox', { name: 'Name in the library' });
    await userEvent.clear(name);
    await userEvent.type(name, 'free.qcow2');
    expect(dialog.queryByText(/is taken/)).toBeNull();
    await userEvent.click(dialog.getByRole('button', { name: 'Upload' }));
    expect(onUpload).toHaveBeenCalledWith(file, 'free.qcow2', disk);
  });

  it('leaves a file it could not check to the upload', async () => {
    const onUpload = vi.fn();
    const file = new File(['x'], 'disk.qcow2');
    render(
      <ToastProvider>
        <UploadDialog
          open
          onClose={vi.fn()}
          initialFile={file}
          maxBytes={1024}
          inspect={() => Promise.reject(new Error('offline'))}
          onUpload={onUpload}
        />
      </ToastProvider>,
    );
    const dialog = within(screen.getByRole('dialog'));
    expect(await dialog.findByText('Heracles could not check this file yet.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: /^Upload/ }));
    expect(onUpload).toHaveBeenCalledWith(file, 'disk.qcow2', undefined);
  });

  /** The dialog on disk.qcow2, with each question to the backend left for the test to answer. */
  const asked = () => {
    const answers: ((v: Verdict) => void)[] = [];
    const onUpload = vi.fn();
    const view = render(
      <ToastProvider>
        <UploadDialog
          open
          onClose={vi.fn()}
          initialFile={new File(['x'], 'disk.qcow2')}
          maxBytes={1024}
          inspect={() => new Promise((r) => answers.push(r))}
          onUpload={onUpload}
        />
      </ToastProvider>,
    );
    const answer = (n: number, v: Verdict) =>
      act(async () => {
        answers[n]?.(v);
        await Promise.resolve();
      });
    return { ...view, answer, onUpload, dialog: within(screen.getByRole('dialog')) };
  };

  it('starts one upload, however often it is asked while the name is checked', async () => {
    const { answer, onUpload, dialog } = asked();
    await userEvent.dblClick(dialog.getByRole('button', { name: /^Upload/ }));
    await answer(1, disk);
    await answer(2, disk);
    expect(onUpload).toHaveBeenCalledTimes(1);
  });

  it('starts none once it is gone', async () => {
    const { answer, onUpload, dialog, unmount } = asked();
    await userEvent.click(dialog.getByRole('button', { name: /^Upload/ }));
    unmount();
    await answer(1, disk);
    expect(onUpload).not.toHaveBeenCalled();
  });

  it('shows the newest answer, whichever comes last', async () => {
    const { answer, dialog } = asked();
    await userEvent.click(dialog.getByRole('textbox', { name: 'Name in the library' }));
    await userEvent.tab();
    await answer(1, { ...disk, nameProblem: 'taken' });
    await answer(0, disk);
    expect(dialog.getByText('taken')).toBeTruthy();
  });
});
