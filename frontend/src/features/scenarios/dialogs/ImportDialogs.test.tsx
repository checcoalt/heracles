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
import type { ImportCalls } from './repositories';

const taken = new Set(['swat-stage1']);

/** Stand-in calls with spies on the imports. */
function spied(): ImportCalls {
  const calls = sampleImportCalls();
  return {
    ...calls,
    importLocal: vi.fn(() => Promise.resolve()),
    importGitHub: vi.fn(() => Promise.resolve()),
    archiveLimit: () => Promise.resolve(1024),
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
    expect(onImported).toHaveBeenCalledWith({ id: 'swat-stage2', name: 'swat-stage2', replaced: false });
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

  it('refuses an archive larger than the backend takes', async () => {
    const calls = spied();
    wrap(<ImportArchiveDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByText(/up to 1.0 KiB/);
    await userEvent.upload(dialog.getByLabelText('Archive'), new File(['x'.repeat(2048)], 'big.tar.gz'));
    expect(dialog.getByText(/the limit is 1.0 KiB/)).toBeTruthy();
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
      replaced: false,
      ignored: ['src/._a'],
    });
  });
});

describe('RestoreDialog', () => {
  it('lists the deleted scenarios and restores the chosen one under its id', async () => {
    const calls = spied();
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    const dialog = screen.getByRole('dialog');
    await within(dialog).findByRole('radio', { name: /ospf-routing/ }, { timeout: 3000 });
    await userEvent.click(within(dialog).getByRole('radio', { name: /mqtt-old/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Restore' }));
    expect(calls.restore).toHaveBeenCalledWith('mqtt-old-20261130T080000Z-4567cdef', 'mqtt-old');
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

  it('says when the trash is empty', async () => {
    const calls = { ...spied(), trash: () => Promise.resolve([]) };
    wrap(<RestoreDialog open onClose={vi.fn()} taken={taken} onImported={vi.fn()} calls={calls} />);
    expect(await screen.findByText('The trash is empty.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
  });
});
