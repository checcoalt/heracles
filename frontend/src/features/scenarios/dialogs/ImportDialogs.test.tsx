import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { formatFull, ToastProvider } from '../../../components';
import { sampleImportCalls } from '../sampleScenarios';
import {
  ImportArchiveDialog,
  ImportGitHubDialog,
  ImportRepositoryDialog,
  RestoreDialog,
} from './ImportDialogs';
import type { Removal } from './Confirm';
import type { ImportCalls } from './repositories';

const taken = new Set(['swat-stage1']);

/** Stand-in calls with spies on the imports. */
function spied(): ImportCalls {
  const calls = sampleImportCalls();
  return {
    ...calls,
    importLocal: vi.fn(() => Promise.resolve()),
    importGitHub: vi.fn(() => Promise.resolve()),
    importArchive: vi.fn(() => Promise.resolve(['src/._a'])),
    restore: vi.fn(() => Promise.resolve()),
  };
}

function wrap(node: React.ReactNode) {
  return render(<ToastProvider>{node}</ToastProvider>);
}

/** Types the repository, finds its scenarios and waits for the branch's list. */
async function find(dialog: HTMLElement, label: string, text: string) {
  await userEvent.type(within(dialog).getByRole('textbox', { name: label }), text);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Find scenarios' }));
  await within(dialog).findByText(/^3 on main/, {}, { timeout: 3000 });
  // The id field comes with the scenario chosen.
  await within(dialog).findByRole('textbox', { name: 'Id' });
}

describe('ImportRepositoryDialog', () => {
  it('finds the scenarios of a branch and imports the chosen one under the suggested id', async () => {
    const calls = spied();
    const onImported = vi.fn();
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={onImported}
        calls={calls}
        inspect={vi.fn()}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await find(dialog, 'Repository path', '/home/you/labs/plants');
    expect(within(dialog).getByRole<HTMLInputElement>('textbox', { name: 'Id' }).value).toBe('swat-stage2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    expect(calls.importLocal).toHaveBeenCalledWith(
      { path: '/home/you/labs/plants', branch: 'main', scenarioPath: 'scenarios/swat-stage2' },
      'swat-stage2',
      undefined,
    );
    expect(onImported).toHaveBeenCalledWith({ id: 'swat-stage2', name: 'swat-stage2', how: 'imported' });
  });

  it('imports from the branch chosen last, however late an older one answers', async () => {
    const calls = spied();
    const answers = new Map<string, (paths: string[]) => void>();
    calls.browse = {
      ...calls.browse,
      inspectLocal: () =>
        Promise.resolve({ path: '/labs', head: 'main', branches: ['main', 'slow', 'fast'] }),
      localScenarios: (_key, branch) =>
        new Promise((r) => {
          answers.set(branch, (paths) => {
            r({ paths, truncated: false });
          });
        }),
    };
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={calls}
        inspect={vi.fn()}
      />,
    );
    const dialog = within(screen.getByRole('dialog'));
    await userEvent.type(dialog.getByRole('textbox', { name: 'Repository path' }), '/labs');
    await userEvent.click(dialog.getByRole('button', { name: 'Find scenarios' }));
    const branch = await dialog.findByRole('combobox', { name: 'Branch' });
    await userEvent.selectOptions(branch, 'slow');
    await userEvent.selectOptions(branch, 'fast');
    act(() => {
      answers.get('fast')?.(['new']);
    });
    await dialog.findByText(/^1 on fast/);
    await act(async () => {
      answers.get('slow')?.(['old']);
      answers.get('main')?.(['older']);
      await Promise.resolve();
    });
    await userEvent.click(dialog.getByRole('button', { name: 'Import' }));
    expect(calls.importLocal).toHaveBeenCalledWith(
      { path: '/labs', branch: 'fast', scenarioPath: 'new' },
      'new',
      undefined,
    );
  });

  it('says when the branch holds no scenario', async () => {
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={spied()}
        inspect={vi.fn()}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Repository path' }), '/empty');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Find scenarios' }));
    expect(await within(dialog).findByText(/No scenario on main/, {}, { timeout: 3000 })).toBeTruthy();
  });

  it('replaces a taken id only with what the replaced scenario loses read and its id typed', async () => {
    const calls = spied();
    const inspect = vi.fn(() =>
      Promise.resolve({
        risks: [{ title: 'Uncommitted changes', detail: '2 files.' }],
        revision: 'r9',
      }),
    );
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={calls}
        inspect={inspect}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await find(dialog, 'Repository path', '/r');
    const id = within(dialog).getByRole('textbox', { name: 'Id' });
    await userEvent.clear(id);
    await userEvent.type(id, 'swat-stage1');
    await userEvent.click(within(dialog).getByRole('radio', { name: /Replace swat-stage1/ }));
    expect(inspect).toHaveBeenCalledWith('swat-stage1');
    expect(await within(dialog).findByText('Uncommitted changes')).toBeTruthy();
    await userEvent.type(within(dialog).getByLabelText('Type swat-stage1 to confirm'), 'swat-stage1');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Replace swat-stage1' }));
    expect(calls.importLocal).toHaveBeenCalledWith(expect.anything(), 'swat-stage1', { revision: 'r9' });
  });

  /** Opens the dialog on a repository, with Replace chosen for the taken id swat-stage1. */
  const replacing = async (calls: ImportCalls, inspect: (id: string) => Promise<Removal>) => {
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={calls}
        inspect={inspect}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await find(dialog, 'Repository path', '/r');
    const id = within(dialog).getByRole('textbox', { name: 'Id' });
    await userEvent.clear(id);
    await userEvent.type(id, 'swat-stage1');
    await userEvent.click(within(dialog).getByRole('radio', { name: /Replace swat-stage1/ }));
    return within(dialog);
  };

  it('reads again what a refused replacement loses, so the next try replaces the scenario of now', async () => {
    const calls = spied();
    calls.importLocal = vi
      .fn(() => Promise.resolve())
      .mockRejectedValueOnce(new Error('The scenario changed.'));
    const inspect = vi
      .fn()
      .mockResolvedValueOnce({ risks: [], revision: 'r9' })
      .mockResolvedValue({ risks: [{ title: 'Unsaved work', detail: '1 file.' }], revision: 'r10' });
    const dialog = await replacing(calls, inspect);
    await userEvent.type(await dialog.findByLabelText('Type swat-stage1 to confirm'), 'swat-stage1');
    await userEvent.click(dialog.getByRole('button', { name: 'Replace swat-stage1' }));
    expect(await dialog.findByText('The scenario changed.')).toBeTruthy();
    expect(await dialog.findByText('Unsaved work')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Replace swat-stage1' }));
    expect(calls.importLocal).toHaveBeenLastCalledWith(expect.anything(), 'swat-stage1', { revision: 'r10' });
  });

  it('leaves the choice made while a replacement was refused', async () => {
    const calls = spied();
    let refuse: (e: Error) => void = () => undefined;
    calls.importLocal = vi.fn(() => new Promise<void>((_, reject) => (refuse = reject)));
    const inspect = vi.fn(() => Promise.resolve({ risks: [], revision: 'r9' }));
    const dialog = await replacing(calls, inspect);
    await userEvent.type(await dialog.findByLabelText('Type swat-stage1 to confirm'), 'swat-stage1');
    await userEvent.click(dialog.getByRole('button', { name: 'Replace swat-stage1' }));
    const rename = dialog.getByRole<HTMLInputElement>('radio', { name: /Import under another id/ });
    await userEvent.click(rename);
    refuse(new Error('The scenario changed.'));
    expect(await dialog.findByText('The scenario changed.')).toBeTruthy();
    expect(rename.checked).toBe(true);
    expect(inspect).toHaveBeenCalledOnce();
  });

  it('reads what replacing would lose again on Retry', async () => {
    const inspect = vi
      .fn()
      .mockRejectedValueOnce(new Error('The disk is gone.'))
      .mockResolvedValue({ risks: [], revision: 'r9' });
    const dialog = await replacing(spied(), inspect);
    expect(await dialog.findByText('The disk is gone.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Retry' }));
    expect(await dialog.findByLabelText('Type swat-stage1 to confirm')).toBeTruthy();
    expect(dialog.queryByText('The disk is gone.')).toBeNull();
  });

  it('lists only what the scenario being replaced loses, however late another one answers', async () => {
    const answers = new Map<string, (r: Removal) => void>();
    const inspect = (id: string) => new Promise<Removal>((resolve) => answers.set(id, resolve));
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={new Set(['water', 'tank'])}
        onImported={vi.fn()}
        calls={spied()}
        inspect={inspect}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await find(dialog, 'Repository path', '/r');
    const id = within(dialog).getByRole('textbox', { name: 'Id' });
    for (const name of ['water', 'tank']) {
      await userEvent.clear(id);
      await userEvent.type(id, name);
      await userEvent.click(within(dialog).getByRole('radio', { name: new RegExp(`^Replace ${name}`) }));
    }
    act(() =>
      answers.get('tank')?.({ risks: [{ title: 'Unpublished branch', detail: 'x' }], revision: 't' }),
    );
    expect(await within(dialog).findByText('Unpublished branch')).toBeTruthy();
    act(() => answers.get('water')?.({ risks: [], revision: 'w' }));
    expect(within(dialog).getByText('Unpublished branch')).toBeTruthy();
  });

  it('asks again whether to replace when another scenario is picked', async () => {
    const inspect = vi.fn(() =>
      Promise.resolve({ risks: [{ title: 'Unpublished branch', detail: 'x' }], revision: 'r' }),
    );
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={new Set(['swat-stage2', 'modbus-lab'])}
        onImported={vi.fn()}
        calls={spied()}
        inspect={inspect}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await find(dialog, 'Repository path', '/r');
    await userEvent.click(within(dialog).getByRole('radio', { name: /^Replace swat-stage2/ }));
    expect(await within(dialog).findByText('Unpublished branch')).toBeTruthy();
    await userEvent.selectOptions(
      within(dialog).getByRole('combobox', { name: 'Scenario' }),
      'scenarios/modbus-lab',
    );
    expect(within(dialog).getByRole('radio', { name: /^Replace modbus-lab/ })).toHaveProperty(
      'checked',
      false,
    );
    expect(within(dialog).queryByText('Unpublished branch')).toBeNull();
  });

  it('keeps the dialog open with the reason when the import is refused', async () => {
    const calls = spied();
    calls.importLocal = () => Promise.reject(new Error('The repository is a shallow clone.'));
    const onImported = vi.fn();
    wrap(
      <ImportRepositoryDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={onImported}
        calls={calls}
        inspect={vi.fn()}
      />,
    );
    const dialog = screen.getByRole('dialog');
    await find(dialog, 'Repository path', '/r');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    expect(await within(dialog).findByText('The repository is a shallow clone.')).toBeTruthy();
    expect(onImported).not.toHaveBeenCalled();
  });
});

describe('ImportGitHubDialog', () => {
  it('imports from owner/name once signed in', async () => {
    const calls = spied();
    wrap(
      <ImportGitHubDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={calls}
        inspect={vi.fn()}
        signedIn
      />,
    );
    const dialog = screen.getByRole('dialog');
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Repository' }), 'not a repo');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Find scenarios' }));
    expect(within(dialog).getByText(/Enter the repository as owner\/name/)).toBeTruthy();
    await userEvent.clear(within(dialog).getByRole('textbox', { name: 'Repository' }));
    await find(dialog, 'Repository', 'octo-lab/labs');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    expect(calls.importGitHub).toHaveBeenCalledWith(
      { owner: 'octo-lab', name: 'labs', branch: 'main', scenarioPath: 'scenarios/swat-stage2' },
      'swat-stage2',
      undefined,
    );
  });

  /** Finds octo/big, read by `browse`, in the import dialog. */
  const findIn = async (browse: Partial<ImportCalls['browse']>) => {
    const calls = spied();
    calls.browse = { ...calls.browse, ...browse };
    wrap(
      <ImportGitHubDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={calls}
        inspect={vi.fn()}
        signedIn
      />,
    );
    const dialog = within(screen.getByRole('dialog'));
    await userEvent.type(dialog.getByRole('textbox', { name: 'Repository' }), 'octo/big');
    await userEvent.click(dialog.getByRole('button', { name: 'Find scenarios' }));
    return { calls, dialog };
  };

  it('takes the folder typed when GitHub cut the list', async () => {
    const { calls, dialog } = await findIn({
      gitHubScenarios: () => Promise.resolve({ paths: [], truncated: true }),
    });
    const folder = await dialog.findByRole('textbox', { name: 'Scenario folder' }, { timeout: 3000 });
    expect(dialog.queryByText(/No scenario on/)).toBeNull();
    await userEvent.type(folder, 'plants/water');
    await userEvent.click(dialog.getByRole('button', { name: 'Import' }));
    expect(calls.importGitHub).toHaveBeenCalledWith(
      { owner: 'octo', name: 'big', branch: 'main', scenarioPath: 'plants/water' },
      'water',
      undefined,
    );
  });

  it('says a repository without commits has no branches', async () => {
    const { dialog } = await findIn({
      inspectGitHub: (owner, name) => Promise.resolve({ owner, name, defaultBranch: 'main', branches: [] }),
    });
    expect(await dialog.findByText(/has no branches yet/)).toBeTruthy();
    expect(dialog.queryByRole('combobox', { name: 'Branch' })).toBeNull();
  });

  it('says what is missing when no scenario is chosen', async () => {
    const calls = spied();
    wrap(
      <ImportGitHubDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={calls}
        inspect={vi.fn()}
        signedIn
      />,
    );
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Import' }));
    expect(screen.getByText('Find the repository and pick a scenario first.')).toBeTruthy();
    expect(calls.importGitHub).not.toHaveBeenCalled();
  });

  it('asks to connect an account first', () => {
    const onSignIn = vi.fn();
    wrap(
      <ImportGitHubDialog
        open
        onClose={vi.fn()}
        taken={taken}
        onImported={vi.fn()}
        calls={spied()}
        inspect={vi.fn()}
        signedIn={false}
        onSignIn={onSignIn}
      />,
    );
    expect(screen.getByText('Connect a GitHub account first')).toBeTruthy();
  });
});

describe('ImportArchiveDialog', () => {
  it('refuses a taken id: an archive never replaces a scenario', async () => {
    const calls = spied();
    wrap(<ImportArchiveDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = screen.getByRole('dialog');
    const file = new File(['x'], 'swat-stage1.tar.gz', { type: 'application/gzip' });
    await userEvent.upload(within(dialog).getByLabelText('Archive'), file);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    expect(within(dialog).getByText('swat-stage1 is already a scenario. Choose another id.')).toBeTruthy();
    expect(within(dialog).queryByRole('radio', { name: /Replace/ })).toBeNull();
    expect(calls.importArchive).not.toHaveBeenCalled();
  });

  it('uploads the archive under the id suggested by its name', async () => {
    const calls = spied();
    const onImported = vi.fn();
    wrap(<ImportArchiveDialog open onClose={vi.fn()} taken={taken} onImported={onImported} calls={calls} />);
    const dialog = screen.getByRole('dialog');
    const file = new File(['x'], 'water-plant.tar.gz', { type: 'application/gzip' });
    await userEvent.upload(within(dialog).getByLabelText('Archive'), file);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    expect(calls.importArchive).toHaveBeenCalledWith(
      file,
      'water-plant',
      expect.any(Function),
      expect.any(AbortSignal),
    );
    expect(onImported).toHaveBeenCalledWith({
      id: 'water-plant',
      name: 'water-plant',
      how: 'imported',
      ignored: ['src/._a'],
    });
  });

  it('stops an upload on Cancel upload, and keeps the archive chosen', async () => {
    const onImported = vi.fn();
    const importArchive = vi.fn<ImportCalls['importArchive']>(
      (_file, _id, progress, signal) =>
        new Promise((_resolve, reject) => {
          progress(0.4);
          signal?.addEventListener('abort', () => {
            reject(new DOMException('Cancelled', 'AbortError'));
          });
        }),
    );
    const calls = { ...spied(), importArchive };
    wrap(<ImportArchiveDialog open onClose={vi.fn()} taken={taken} onImported={onImported} calls={calls} />);
    const dialog = screen.getByRole('dialog');
    await userEvent.upload(within(dialog).getByLabelText('Archive'), new File(['x'], 'water-plant.tar.gz'));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel upload' }));
    expect(await within(dialog).findByRole('button', { name: 'Remove water-plant.tar.gz' })).toBeTruthy();
    expect(within(dialog).queryByText('The import failed.')).toBeNull();
    expect(onImported).not.toHaveBeenCalled();
  });
});

describe('RestoreDialog', () => {
  it('lists the deleted scenarios and restores the chosen one under its id', async () => {
    const calls = spied();
    const onImported = vi.fn();
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={onImported} calls={calls} />);
    const dialog = screen.getByRole('dialog');
    await within(dialog).findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    await userEvent.click(within(dialog).getByRole('radio', { name: /mqtt-old/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Restore' }));
    expect(calls.restore).toHaveBeenCalledWith('mqtt-old-20261130T080000Z-4567cdef', 'mqtt-old');
    expect(onImported).toHaveBeenCalledWith({ id: 'mqtt-old', name: 'mqtt-old', how: 'restored' });
  });

  it('says why the trash could not be read, and reads it again on Retry', async () => {
    const calls = spied();
    const trash = vi.fn(calls.trash).mockRejectedValueOnce(new Error('Disk error.'));
    wrap(
      <RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={{ ...calls, trash }} />,
    );
    const dialog = screen.getByRole('dialog');
    expect(await within(dialog).findByText('Disk error.')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Retry' }));
    expect(await within(dialog).findByRole('radio', { name: /mqtt-old/ }, { timeout: 3000 })).toBeTruthy();
  });

  it('deletes one permanently only after asking, then lists what is left', async () => {
    const calls = spied();
    const purge = vi.spyOn(calls, 'purge');
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = screen.getByRole('dialog');
    await within(dialog).findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete permanently' }));
    expect(within(dialog).getByText('Delete ospf-routing permanently?')).toBeTruthy();
    expect(purge).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete permanently' }));
    expect(purge).toHaveBeenCalledWith('ospf-routing-20261211T101500Z-0123abcd');
    await waitFor(
      () => {
        expect(within(dialog).queryByRole('radio', { name: /ospf-routing/ })).toBeNull();
        expect(within(dialog).getByRole('textbox', { name: 'Id' })).toHaveProperty('value', 'mqtt-old');
      },
      { timeout: 3000 },
    );
  });

  it('tells two deletions of one scenario apart by their date and time', async () => {
    const at = (hour: number) => new Date(2026, 10, 30, hour, 15, 7);
    const calls = {
      ...spied(),
      trash: () =>
        Promise.resolve([9, 8].map((h) => ({ name: `lab-${String(h)}`, scenario: 'lab', deletedAt: at(h) }))),
    };
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    for (const h of [9, 8]) expect(await screen.findByText(`Deleted ${formatFull(at(h))}`)).toBeTruthy();
  });

  it('reads the list again after a deletion that failed', async () => {
    const calls = { ...spied(), purge: () => Promise.reject(new Error('Permission denied.')) };
    const trash = vi.spyOn(calls, 'trash');
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    trash.mockResolvedValueOnce([]);
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(await dialog.findByText('The trash is empty.')).toBeTruthy();
    expect(dialog.getByText('Permission denied.')).toBeTruthy();
  });

  it('asks about no other scenario when the one it failed to delete has left the trash', async () => {
    const calls = {
      ...spied(),
      purge: vi.fn(() => Promise.reject(new Error('Permission denied.'))),
      restore: () => Promise.reject(new Error('Disk full.')),
    };
    const [, other] = await calls.trash();
    if (!other) throw new Error('The sample trash holds two scenarios.');
    const trash = vi.spyOn(calls, 'trash');
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    trash.mockResolvedValueOnce([other]);
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    // The list is back with what is left, and the reason above it.
    expect(await dialog.findByRole('radio', { name: /mqtt-old/ })).toBeTruthy();
    expect(dialog.queryByText(/^Delete .* permanently\?$/)).toBeNull();
    expect(dialog.getByText('The deletion failed.')).toBeTruthy();
    expect(dialog.getByText('Permission denied.')).toBeTruthy();
    expect(calls.purge).toHaveBeenCalledTimes(1);
    // A failure is named after the action that failed, and a new question starts without it.
    await userEvent.click(dialog.getByRole('button', { name: 'Restore' }));
    expect(await dialog.findByText('The restore failed.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(dialog.getByText('Delete mqtt-old permanently?')).toBeTruthy();
    expect(dialog.queryByText('Disk full.')).toBeNull();
  });

  it('tries again to delete the same scenario when another one has come first in the trash', async () => {
    const purge = vi.fn(() => Promise.reject(new Error('Permission denied.')));
    const calls = { ...spied(), purge };
    const before = await calls.trash();
    const newer = { name: 'lab-new', scenario: 'lab', deletedAt: new Date(2026, 11, 20) };
    const trash = vi.spyOn(calls, 'trash');
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    const reread = Promise.resolve([newer, ...before]);
    trash.mockReturnValueOnce(reread);
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(await dialog.findByText('Permission denied.')).toBeTruthy();
    await act(() => reread);
    expect(dialog.getByText('Delete ospf-routing permanently?')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    const asked = 'ospf-routing-20261211T101500Z-0123abcd';
    expect(purge.mock.calls).toEqual([[asked], [asked]]);
    await userEvent.click(dialog.getByRole('button', { name: 'Keep it' }));
    expect(dialog.getByText('The deletion failed.')).toBeTruthy();
  });

  it('says which of two copies of one scenario it asks about, by its date and time', async () => {
    const copy = (hour: number) => ({
      name: `lab-${String(hour)}`,
      scenario: 'lab',
      deletedAt: new Date(2026, 10, 30, hour, 15, 7),
    });
    const [nine, eight] = [copy(9), copy(8)];
    const trash = vi.fn(() => Promise.resolve([eight])).mockResolvedValueOnce([nine, eight]);
    const calls = { ...spied(), trash, purge: () => Promise.reject(new Error('Permission denied.')) };
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    const lost = (deletedAt: Date) =>
      `Deleted ${formatFull(deletedAt)}. Its files, passwords, local history and recorded runs cannot be brought back.`;
    await dialog.findAllByRole('radio', { name: /lab/ });
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(dialog.getByText(lost(nine.deletedAt))).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await dialog.findByRole('radio', { name: /lab/ });
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(dialog.getByText(lost(eight.deletedAt))).toBeTruthy();
  });

  it('does not ask again about a deleted scenario when an older list answers late', async () => {
    const purge = vi.fn(() => Promise.resolve()).mockRejectedValueOnce(new Error('Permission denied.'));
    const calls = { ...spied(), purge };
    const before = await calls.trash();
    const trash = vi.spyOn(calls, 'trash');
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    let answer: (list: typeof before) => void = () => undefined;
    const late = new Promise<typeof before>((resolve) => {
      answer = resolve;
    });
    trash.mockReturnValueOnce(late);
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await dialog.findByText('Permission denied.');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await dialog.findByRole('radio', { name: /mqtt-old/ });
    await act(async () => {
      answer(before);
      await late;
    });
    // The old list has landed, and it brings no question with it.
    expect(dialog.queryByText('Delete ospf-routing permanently?')).toBeNull();
    expect(dialog.getByRole('radio', { name: /ospf-routing/ })).toBeTruthy();
    expect(purge).toHaveBeenCalledTimes(2);
  });

  it('says that the list is old when it could not be read again', async () => {
    const calls = { ...spied(), purge: () => Promise.reject(new Error('Permission denied.')) };
    const trash = vi.spyOn(calls, 'trash');
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    trash.mockRejectedValueOnce(new Error('Disk error.'));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(await dialog.findByText(/Showing the deleted scenarios as of .* Disk error\./)).toBeTruthy();
  });

  it('keeps the focus in the dialog when the last one is deleted', async () => {
    const calls = { ...spied(), purge: () => Promise.resolve() };
    const [last] = await calls.trash();
    if (!last) throw new Error('The sample trash is empty.');
    calls.trash = () => Promise.resolve([last]);
    const onClose = vi.fn();
    wrap(<RestoreDialog open onClose={onClose} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await userEvent.click(await dialog.findByRole('button', { name: 'Delete permanently' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete permanently' }));
    expect(await dialog.findByText('The trash is empty.')).toBeTruthy();
    // The focus is on Close, not lost with the button that went away
    await userEvent.keyboard('{Enter}');
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('says when the trash is empty', async () => {
    const calls = { ...spied(), trash: () => Promise.resolve([]) };
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    expect(await screen.findByText('The trash is empty.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
  });
});
