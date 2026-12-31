import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../../components';
import { FileEditorDialog } from './FileEditorDialog';
import { FilesPanel, type FilesPanelProps } from './FilesPanel';
import { SAMPLE_CONTENTS, SAMPLE_FILES, SAMPLE_FOLDERS } from './sampleFiles';
import { buildTree, filterTree, footerText, nameProblem, visibleRows } from './tree';
import { useLocalFiles } from './useLocalFiles';

/** The panel on local state, with spies for the callbacks that leave the panel. */
function Live(props: Partial<FilesPanelProps>) {
  const local = useLocalFiles(SAMPLE_FILES, SAMPLE_FOLDERS, SAMPLE_CONTENTS);
  return <FilesPanel onDownload={() => undefined} onShowChange={() => undefined} {...local} {...props} />;
}

function renderPanel(props: Partial<FilesPanelProps> = {}) {
  return render(
    <ToastProvider>
      <Live {...props} />
    </ToastProvider>,
  );
}

const item = (name: RegExp | string) => screen.getByRole('treeitem', { name });

/** The hidden field behind Upload. */
function fileInput(container: HTMLElement): HTMLInputElement {
  const input = container.querySelector<HTMLInputElement>('input[type="file"]');
  if (!input) throw new Error('no file input');
  return input;
}

/** The dialog header's Close button, which comes first. */
function closeButton(): HTMLElement {
  const [first] = screen.getAllByRole('button', { name: 'Close' });
  if (!first) throw new Error('no Close button');
  return first;
}

describe('tree helpers', () => {
  it('puts folders first and filters by file name, keeping the folders on the way', () => {
    const tree = buildTree(SAMPLE_FILES, SAMPLE_FOLDERS);
    expect(tree.map((n) => n.name)).toEqual(['captures', 'firmware', 'hmi', 'notes', 'plc', 'historian.sql']);
    const shown = filterTree(tree, 'PLC');
    expect(visibleRows(shown, new Set(['files/plc'])).map((r) => r.node.path)).toEqual([
      'files/plc',
      'files/plc/plc1.st',
      'files/plc/plc2.st',
    ]);
  });

  it('counts files, users and changes, and matches under a filter', () => {
    const tree = buildTree(SAMPLE_FILES);
    expect(footerText(tree, 8, false)).toBe('8 files, 4 in use. 2 changes not committed.');
    expect(footerText(tree, 2, true)).toBe('2 of 8 files match. Esc clears the filter.');
  });

  it('says that version control does not keep an empty folder while there is one', () => {
    const empty = 'Version control does not keep an empty folder.';
    expect(footerText(buildTree(SAMPLE_FILES, ['files/firmware']), 8, false)).toContain(empty);
    expect(footerText(buildTree(SAMPLE_FILES, ['files/plc/old']), 8, false)).toContain(empty);
    expect(footerText(buildTree(SAMPLE_FILES, ['files/plc']), 8, false)).not.toContain(empty);
  });

  it('refuses empty names, slashes and names a sibling has', () => {
    expect(nameProblem(' ', [], 'files/plc')).toBe('Enter a name.');
    expect(nameProblem('a/b', [], 'files/plc')).toMatch(/cannot contain a slash/);
    expect(nameProblem('PLC1.st', ['plc1.st'], 'files/plc')).toBe(
      'src/files/plc/ already has an entry named PLC1.st.',
    );
    expect(nameProblem('plc1.st', ['plc1.st'], 'files/plc', 'plc1.st')).toBeUndefined();
  });
});

describe('FilesPanel tree', () => {
  it('moves with the arrows and opens and closes folders with Right and Left', async () => {
    renderPanel();
    const tree = screen.getByRole('tree', { name: 'Files in src/files' });
    const first = item('captures');
    expect(first.tabIndex).toBe(0);
    first.focus();
    await userEvent.keyboard('{ArrowDown}{ArrowDown}');
    expect(document.activeElement).toBe(item('hmi'));
    expect(item('hmi').getAttribute('aria-expanded')).toBe('false');
    await userEvent.keyboard('{ArrowRight}');
    expect(item('hmi').getAttribute('aria-expanded')).toBe('true');
    await userEvent.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(item(/^logo\.png/));
    await userEvent.keyboard('{ArrowLeft}');
    expect(document.activeElement).toBe(item('hmi'));
    await userEvent.keyboard('{ArrowLeft}');
    expect(item('hmi').getAttribute('aria-expanded')).toBe('false');
    await userEvent.keyboard('{End}');
    expect(document.activeElement).toBe(item(/^historian\.sql/));
    expect(
      within(tree)
        .getAllByRole('treeitem')
        .filter((el) => el.tabIndex === 0),
    ).toHaveLength(1);
  });

  it('keeps the files under a notice when they could not be listed again', async () => {
    const onRetry = vi.fn();
    renderPanel({ stale: { reason: 'The backend is down.', asOf: new Date(), onRetry } });
    expect(screen.getByText(/Showing the files as of .* The backend is down\./)).toBeTruthy();
    expect(screen.getByRole('tree', { name: 'Files in src/files' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('shows users, size and the Git letter, which opens the change', async () => {
    const onShowChange = vi.fn();
    renderPanel({ initial: { open: ['files/plc'] }, onShowChange });
    const plant = item('plant.py, used by plant-1, 2.1 KiB, modified');
    await userEvent.click(
      within(plant).getByRole('button', { name: 'Modified: show the change since the last commit' }),
    );
    expect(onShowChange).toHaveBeenCalledWith('files/plc/plant.py');
  });

  it('keeps the folders of matches open and clears the filter with Esc', async () => {
    renderPanel();
    const filter = screen.getByRole('searchbox', { name: 'Filter by name' });
    await userEvent.type(filter, 'plc');
    expect(item('plc').getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByText('2 of 8 files match. Esc clears the filter.')).toBeTruthy();
    await userEvent.keyboard('{Escape}');
    expect((filter as HTMLInputElement).value).toBe('');
    expect(screen.getByText(/^8 files, 4 in use. 2 changes not committed\./)).toBeTruthy();
  });

  it('downloads a binary file on Enter instead of opening the editor', async () => {
    const onDownload = vi.fn();
    renderPanel({ initial: { open: ['files/hmi'] }, onDownload });
    item(/^logo\.png/).focus();
    await userEvent.keyboard('{Enter}');
    expect(onDownload).toHaveBeenCalledWith('files/hmi/logo.png');
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('FilesPanel rename', () => {
  it('validates on Enter, shows the error under the field, and renames when valid', async () => {
    renderPanel({ initial: { open: ['files/plc'] } });
    item(/^plant\.py/).focus();
    await userEvent.keyboard('{F2}');
    const field = screen.getByRole('textbox', { name: 'New name for plant.py' });
    await userEvent.clear(field);
    await userEvent.type(field, 'plc1.st{Enter}');
    expect(screen.getByText('src/files/plc/ already has an entry named plc1.st.')).toBeTruthy();
    expect(field.getAttribute('aria-invalid')).toBe('true');
    await userEvent.clear(field);
    await userEvent.type(field, 'model.py{Enter}');
    expect(screen.queryByRole('textbox', { name: 'New name for plant.py' })).toBeNull();
    expect(document.activeElement).toBe(item(/^model\.py/));
  });

  it('cancels with Esc and keeps the old name', async () => {
    renderPanel({ initial: { open: ['files/plc'] } });
    item(/^plant\.py/).focus();
    await userEvent.keyboard('{F2}');
    await userEvent.type(screen.getByRole('textbox', { name: 'New name for plant.py' }), 'x{Escape}');
    expect(item(/^plant\.py/)).toBeTruthy();
  });

  it('creates a new file in the focused folder', async () => {
    renderPanel({ initial: { open: ['files/plc'] } });
    await userEvent.click(screen.getByText('plc1.st'));
    await userEvent.click(screen.getByRole('button', { name: 'New file' }));
    await userEvent.type(
      screen.getByRole('textbox', { name: 'Name of the new file in src/files/plc/' }),
      'plc3.st{Enter}',
    );
    expect(item(/^plc3\.st/)).toBeTruthy();
  });
});

describe('FilesPanel delete', () => {
  it('asks before deleting a file a node uses, naming the node and what stops working', async () => {
    renderPanel({ initial: { open: ['files/plc'] } });
    item(/^plant\.py/).focus();
    await userEvent.keyboard('{Delete}');
    const dialog = screen.getByRole('dialog', { name: 'Delete plant.py?' });
    expect(
      within(dialog).getByText(
        'plant-1 runs it as its plant script. After deleting, plant-1 will not deploy until you pick another plant script.',
      ),
    ).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
    expect(screen.queryByRole('treeitem', { name: /^plant\.py/ })).toBeNull();
  });

  it('asks before deleting a picture the canvas shows', async () => {
    const users = [{ node: 'the canvas', verb: 'shows' as const, as: 'picture' }];
    const onDelete = vi.fn();
    renderPanel({
      files: [{ path: 'files/panel.png', size: 10, binary: true, users }],
      folders: [],
      onDelete,
    });
    item(/^panel\.png, used by the canvas/).focus();
    await userEvent.keyboard('{Delete}');
    expect(
      screen.getByText('The canvas shows it as a picture, which stays blank after deleting.'),
    ).toBeTruthy();
    expect(onDelete).not.toHaveBeenCalled();
  });

  it('deletes an unused file at once and offers Undo', async () => {
    renderPanel();
    item(/^historian\.sql/).focus();
    await userEvent.keyboard('{Delete}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('treeitem', { name: /^historian\.sql/ })).toBeNull();
    await userEvent.click(await screen.findByRole('button', { name: 'Undo' }));
    expect(item(/^historian\.sql/)).toBeTruthy();
  });

  it('says a file was deleted only once it was, and nothing when it was not', async () => {
    let settle: { done: () => void; fail: (e: Error) => void } | undefined;
    const onDelete = vi.fn(() => new Promise<void>((done, fail) => (settle = { done, fail })));
    renderPanel({ onDelete });
    item(/^historian\.sql/).focus();
    await userEvent.keyboard('{Delete}');
    expect(screen.queryByText('Deleted files/historian.sql')).toBeNull();
    settle?.fail(new Error('stale'));
    await expect(onDelete.mock.results[0]?.value).rejects.toThrow('stale');
    expect(screen.queryByText('Deleted files/historian.sql')).toBeNull();
    item(/^historian\.sql/).focus();
    await userEvent.keyboard('{Delete}');
    settle?.done();
    expect(await screen.findByText('Deleted files/historian.sql')).toBeTruthy();
  });

  it('refuses to delete a folder that is not empty, and says so', async () => {
    renderPanel();
    item('plc').focus();
    await userEvent.keyboard('{Delete}');
    expect(item('plc')).toBeTruthy();
    expect(screen.getByText('files/plc/ is not empty.')).toBeTruthy();
  });
});

describe('FilesPanel uploads and drops', () => {
  it('refuses a file past the limit, naming it', async () => {
    const { container } = renderPanel({ maxUploadBytes: 1024 });
    const big = new File(['x'.repeat(2048)], 'dump.bin');
    await userEvent.upload(fileInput(container), big);
    expect(screen.getByText('dump.bin is too large to upload.')).toBeTruthy();
    expect(screen.getByText('The limit is 1.0 KiB a file; it is 2.0 KiB.')).toBeTruthy();
  });

  it('says files were uploaded only once they were', async () => {
    let done: (() => void) | undefined;
    const onUpload = vi.fn(() => new Promise<void>((resolve) => (done = resolve)));
    const { container } = renderPanel({ onUpload });
    await userEvent.upload(fileInput(container), new File(['x'], 'new.st'));
    expect(onUpload).toHaveBeenCalledWith('files', [expect.any(File)]);
    expect(screen.queryByText('Uploaded 1 file to src/files/')).toBeNull();
    done?.();
    expect(await screen.findByText('Uploaded 1 file to src/files/')).toBeTruthy();
  });

  it('asks before an upload replaces a file', async () => {
    const { container } = renderPanel();
    await userEvent.upload(fileInput(container), new File(['x'], 'historian.sql'));
    expect(screen.getByRole('dialog', { name: 'Replace historian.sql?' })).toBeTruthy();
  });

  it('names the folder files from the computer would land in', () => {
    renderPanel();
    const row = screen.getByText('plc').closest('.sc-files__row');
    if (!row) throw new Error('no row');
    fireEvent.dragOver(row, {
      dataTransfer: { types: ['Files'], items: [{ kind: 'file' }, { kind: 'file' }] },
    });
    expect(screen.getByText('Drop to upload 2 files into src/files/plc/')).toBeTruthy();
  });

  it('shows the empty state with Upload files', () => {
    render(
      <ToastProvider>
        <FilesPanel
          files={[]}
          readFile={() => Promise.resolve('')}
          onSave={() => undefined}
          onUpload={() => undefined}
          onCreateFile={() => undefined}
          onCreateFolder={() => undefined}
          onRename={() => undefined}
          onDelete={() => undefined}
          onUndoDelete={() => undefined}
          onDownload={() => undefined}
          onShowChange={() => undefined}
        />
      </ToastProvider>,
    );
    expect(screen.getByText('No files yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Upload files' }).className).toContain('hs-btn--primary');
  });
});

describe('FileEditorDialog', () => {
  const file = {
    path: 'files/plc/plant.py',
    size: 10,
    users: [{ node: 'plant-1', verb: 'runs' as const, as: 'plant script' }],
  };

  function renderEditor(props: Partial<Parameters<typeof FileEditorDialog>[0]> = {}) {
    const onSave = vi.fn();
    const onClose = vi.fn();
    render(
      <ToastProvider>
        <FileEditorDialog file={file} content={'x = 1\n'} onSave={onSave} onClose={onClose} {...props} />
      </ToastProvider>,
    );
    return { onSave, onClose };
  }

  it('opens from the tree on Enter and shows language, size and users', async () => {
    renderPanel({ initial: { open: ['files/plc'] } });
    item(/^plant\.py/).focus();
    await userEvent.keyboard('{Enter}');
    const dialog = screen.getByRole('dialog', { name: 'files/plc/plant.py' });
    expect(await within(dialog).findByText(/^Python, .+, used by plant-1$/)).toBeTruthy();
    expect(within(dialog).getByText('Ln 1, Col 1')).toBeTruthy();
  });

  it('says why the text could not be read, and Retry reads it again', async () => {
    const readFile = vi
      .fn<(path: string) => Promise<string>>()
      .mockRejectedValueOnce(new Error('The backend is down.'))
      .mockResolvedValueOnce('x = 1\n');
    renderPanel({ initial: { open: ['files/plc'] }, readFile });
    item(/^plant\.py/).focus();
    await userEvent.keyboard('{Enter}');
    expect(await screen.findByText('Could not load files/plc/plant.py.')).toBeTruthy();
    expect(screen.getByText('The backend is down.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(
      (await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'files/plc/plant.py' })).value,
    ).toBe('x = 1\n');
    expect(readFile).toHaveBeenCalledTimes(2);
  });

  it('reads the other version before offering Reload, and reports the unsaved work', async () => {
    const readFile = vi
      .fn<(path: string) => Promise<string>>()
      .mockResolvedValueOnce('x = 1\n')
      .mockResolvedValueOnce('x = 2\n');
    const onBufferChange = vi.fn();
    const { rerender } = renderPanel({ initial: { open: ['files/plc'] }, readFile, onBufferChange });
    item(/^plant\.py/).focus();
    await userEvent.keyboard('{Enter}');
    const area = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'files/plc/plant.py' });
    await userEvent.type(area, 'y');
    expect(onBufferChange).toHaveBeenLastCalledWith('files/plc/plant.py', 'dirty');
    rerender(
      <ToastProvider>
        <Live
          initial={{ open: ['files/plc'] }}
          readFile={readFile}
          onBufferChange={onBufferChange}
          theirs={{ path: 'files/plc/plant.py', content: 'x = 2\n' }}
        />
      </ToastProvider>,
    );
    expect(await screen.findByText('files/plc/plant.py changed elsewhere since you opened it.')).toBeTruthy();
    expect(readFile).toHaveBeenCalledOnce();
    await userEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(area.value).toBe('x = 2\n');
    // Taking their version leaves nothing unsaved.
    expect(onBufferChange).toHaveBeenLastCalledWith('files/plc/plant.py', undefined);
  });

  it('saves with Ctrl+S and marks unsaved edits until then', async () => {
    const { onSave } = renderEditor();
    const area = screen.getByRole('textbox', { name: 'files/plc/plant.py' });
    await userEvent.type(area, 'y');
    expect(screen.getByText('Unsaved edits')).toBeTruthy();
    await userEvent.keyboard('{Control>}s{/Control}');
    expect(onSave).toHaveBeenCalledWith('x = 1\ny');
    expect(screen.queryByText('Unsaved edits')).toBeNull();
  });

  it('asks to save or discard when closing with unsaved edits', async () => {
    const { onSave, onClose } = renderEditor();
    await userEvent.type(screen.getByRole('textbox', { name: 'files/plc/plant.py' }), 'y');
    await userEvent.click(closeButton());
    const guard = screen
      .getByText('Save your changes to files/plc/plant.py before closing?')
      .closest('[role="alert"]');
    if (!(guard instanceof HTMLElement)) throw new Error('no guard');
    await userEvent.click(within(guard).getByRole('button', { name: 'Keep editing' }));
    expect(screen.queryByText('Save your changes to files/plc/plant.py before closing?')).toBeNull();
    await userEvent.click(closeButton());
    await userEvent.click(screen.getByRole('button', { name: 'Save and close' }));
    expect(onSave).toHaveBeenCalledOnce();
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('closes at once without edits, and says when the nodes see an edit while deployed', async () => {
    const { onClose } = renderEditor({ deployed: true });
    expect(screen.getByText('Running: plant-1 reads it at its next deploy.')).toBeTruthy();
    await userEvent.click(closeButton());
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('never saves over a change made elsewhere until the user chooses', async () => {
    const onConflictSettled = vi.fn();
    const { onSave } = renderEditor({ theirs: 'x = 2\n', onConflictSettled });
    expect(screen.getByText('files/plc/plant.py changed elsewhere since you opened it.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText('Reload or keep editing first.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(onConflictSettled).toHaveBeenCalledOnce();
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'files/plc/plant.py' }).value).toBe(
      'x = 2\n',
    );
  });

  it('keeps the dialog open with the cause when saving fails', async () => {
    renderEditor({
      onSave: () => Promise.reject(new Error('The disk is full.')),
    });
    await userEvent.type(screen.getByRole('textbox', { name: 'files/plc/plant.py' }), 'y');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(screen.getByText('files/plc/plant.py was not saved.')).toBeTruthy();
    expect(screen.getByText('The disk is full.')).toBeTruthy();
  });
});
