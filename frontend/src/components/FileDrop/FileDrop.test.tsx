import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { FileDrop, checkFile, formatBytes } from './FileDrop';

const file = (name: string, size = 10) => new File([new Uint8Array(size)], name);

describe('FileDrop', () => {
  it('formats sizes in binary units', () => {
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(3 * 1024 * 1024)).toBe('3.0 MiB');
    expect(formatBytes(20 * 1024 * 1024)).toBe('20.0 MiB');
  });

  it('checks the ending case-insensitively and the size', () => {
    expect(checkFile(file('a.TAR.GZ'), ['.tar.gz'])).toBeUndefined();
    expect(checkFile(file('a.zip'), ['.tar.gz'])).toContain('is not an archive');
    expect(checkFile(file('a.tgz', 2048), ['.tgz'], 1024)).toContain('the limit is 1.0 KiB');
  });

  it('takes a chosen file and refuses a wrong one with a reason', async () => {
    const onFile = vi.fn();
    render(<FileDrop label="Archive" accept={['.tar.gz']} file={null} onFile={onFile} />);
    const input = screen.getByLabelText('Archive');
    await userEvent.upload(input, file('lab.tar.gz'));
    expect(onFile).toHaveBeenLastCalledWith(expect.objectContaining({ name: 'lab.tar.gz' }));
    fireEvent.change(input, { target: { files: [file('lab.zip')] } });
    expect(onFile).toHaveBeenLastCalledWith(null);
    expect(screen.getByText(/lab.zip is not an archive/)).toBeTruthy();
  });

  it('shows the chosen file with Remove, and locks it while uploading', async () => {
    const onFile = vi.fn();
    const { rerender } = render(
      <FileDrop label="Archive" accept={['.tar.gz']} file={file('lab.tar.gz')} onFile={onFile} />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Remove lab.tar.gz' }));
    expect(onFile).toHaveBeenCalledWith(null);
    rerender(
      <FileDrop
        label="Archive"
        accept={['.tar.gz']}
        file={file('lab.tar.gz')}
        onFile={onFile}
        progress={0.5}
      />,
    );
    expect(screen.queryByRole('button', { name: 'Remove lab.tar.gz' })).toBeNull();
    expect(screen.getByRole('progressbar')).toBeTruthy();
  });
});
