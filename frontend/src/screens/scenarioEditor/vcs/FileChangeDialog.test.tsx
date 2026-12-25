import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { FileChangeDialog } from './FileChangeDialog';
import type { VcsChange } from './types';

const PATCH = [
  'diff --git a/files/plc/plant.py b/files/plc/plant.py',
  '--- a/files/plc/plant.py',
  '+++ b/files/plc/plant.py',
  '@@ -1 +1 @@',
  "-print('v1')",
  "+print('v2')",
  '',
].join('\n');

/** Opens the dialog over a reader. */
function open(load: () => Promise<VcsChange | undefined>) {
  render(<FileChangeDialog path="files/plc/plant.py" load={load} onClose={() => undefined} />);
}

describe('FileChangeDialog', () => {
  it('shows the diff with what kind of change it is', async () => {
    open(() =>
      Promise.resolve({ path: 'files/plc/plant.py', kind: 'modified', summary: '+1 -1', patch: PATCH }),
    );
    expect(await screen.findByText("print('v2')")).toBeTruthy();
    expect(screen.getByText('Modified, +1 -1')).toBeTruthy();
  });

  it.each([
    ['binary', /the file is binary/],
    ['too-large', /Too large to show/],
  ] as const)('says why a %s change has no text', async (noPatch, text) => {
    open(() => Promise.resolve({ path: 'files/plc/plant.py', kind: 'modified', summary: '+3 B', noPatch }));
    expect(await screen.findByText(text)).toBeTruthy();
  });

  it('says a file with no change is as committed', async () => {
    open(() => Promise.resolve(undefined));
    expect(await screen.findByText(/as the last commit records it/)).toBeTruthy();
  });

  it('gives the reason of a failed read and reads again on Retry', async () => {
    const load = vi
      .fn<() => Promise<VcsChange | undefined>>()
      .mockRejectedValueOnce(new Error('The backend is not reachable.'))
      .mockResolvedValueOnce(undefined);
    open(load);
    expect(await screen.findByText(/not reachable/)).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(/as the last commit records it/)).toBeTruthy();
    expect(load).toHaveBeenCalledTimes(2);
  });
});
