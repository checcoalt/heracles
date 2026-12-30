import { act, renderHook, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it, vi, type Mock } from 'vitest';
import { ToastProvider } from '../../../components';
import { ApiError } from '../../../api/errors';
import { StaleRevisionError, type FileListing, type ScenarioFilesApi } from '../../../api/scenarioFiles';
import { useScenarioFiles } from './useScenarioFiles';

const LISTING: FileListing = {
  files: [
    { path: 'files/plc/plant.py', size: 10 },
    { path: 'files/hmi/logo.png', size: 4, binary: true },
  ],
  folders: ['files/plc', 'files/hmi', 'files/empty'],
  maxFileBytes: 2048,
  revision: 'r1',
};

/** The file calls as spies. */
type Spies = { [K in keyof ScenarioFilesApi]: Mock<ScenarioFilesApi[K]> };

/** A stand-in for the file calls: every write answers the next revision, every read the same text. */
function standIn(overrides: Partial<Spies> = {}): Spies {
  let rev = 1;
  const next = () => Promise.resolve(`r${String((rev += 1))}`);
  return {
    list: vi.fn(() => Promise.resolve(LISTING)),
    read: vi.fn(() => Promise.resolve({ content: 'x = 1\n', revision: 'r1' })),
    save: vi.fn(next),
    remove: vi.fn(next),
    makeFolder: vi.fn(next),
    rename: vi.fn(next),
    download: vi.fn(() => Promise.resolve(new Blob(['bytes']))),
    startDownload: vi.fn(),
    ...overrides,
  };
}

const wrapper = ({ children }: { children: ReactNode }) => <ToastProvider>{children}</ToastProvider>;

/** The hook on a stand-in, once its first listing has arrived; the canvas has nothing to save. */
async function ready(api: ScenarioFilesApi, saveCanvas = () => Promise.resolve()) {
  const view = renderHook(() => useScenarioFiles(api, saveCanvas), { wrapper });
  await waitFor(() => {
    expect(view.result.current.panel.loading).toBe(false);
  });
  return view;
}

describe('useScenarioFiles listing', () => {
  it('gives the panel the files, the folders and the upload limit, and the editor the paths', async () => {
    const { result } = await ready(standIn());
    const { panel, paths } = result.current;
    expect(panel.files).toEqual(LISTING.files);
    expect(panel.folders).toEqual(LISTING.folders);
    expect(panel.maxUploadBytes).toBe(2048);
    expect(panel.error).toBeUndefined();
    expect(paths).toEqual(['files/plc/plant.py', 'files/hmi/logo.png']);
  });

  it('keeps one empty list while there is no listing, so what follows it does not start again', async () => {
    const api = standIn({ list: vi.fn(() => Promise.reject(new ApiError('Down.', 'unreachable'))) });
    const { result, rerender } = await ready(api);
    const { files } = result.current.panel;
    rerender();
    expect(result.current.panel.files).toBe(files);
  });

  it('shows the reason when the listing fails, and Retry reads it again', async () => {
    const api = standIn({
      list: vi.fn(() => Promise.reject(new ApiError('The backend is down.', 'unreachable'))),
    });
    const { result } = renderHook(() => useScenarioFiles(api, () => Promise.resolve()), { wrapper });
    await waitFor(() => {
      expect(result.current.panel.error).toBe('The backend is down.');
    });
    api.list.mockImplementation(() => Promise.resolve(LISTING));
    act(() => {
      result.current.panel.onRetry?.();
    });
    await waitFor(() => {
      expect(result.current.panel.files).toHaveLength(2);
    });
    expect(result.current.panel.error).toBeUndefined();
  });

  it('keeps the list when a later read fails, and says from when it is', async () => {
    const api = standIn();
    const { result } = await ready(api);
    api.list.mockRejectedValueOnce(new ApiError('The backend is down.', 'unreachable'));
    act(() => {
      result.current.panel.onRetry?.();
    });
    await waitFor(() => {
      expect(result.current.panel.stale?.reason).toBe('The backend is down.');
    });
    expect(result.current.panel.files).toHaveLength(2);
    act(() => {
      result.current.panel.stale?.onRetry();
    });
    await waitFor(() => {
      expect(result.current.panel.stale).toBeUndefined();
    });
  });
});

describe('useScenarioFiles editor', () => {
  it('saves at the revision the text was read at, then at the one the save produced', async () => {
    const api = standIn();
    const { result } = await ready(api);
    await act(() => result.current.panel.readFile('files/plc/plant.py'));
    await act(() => result.current.panel.onSave('files/plc/plant.py', 'x = 2\n'));
    await act(() => result.current.panel.onSave('files/plc/plant.py', 'x = 3\n'));
    expect(api.save.mock.calls).toEqual([
      ['files/plc/plant.py', 'x = 2\n', 'r1'],
      ['files/plc/plant.py', 'x = 3\n', 'r2'],
    ]);
    // The listing is read again for the new size.
    await waitFor(() => {
      expect(api.list.mock.calls.length).toBeGreaterThan(1);
    });
  });

  it('saves again at the new revision when only other sources changed', async () => {
    const api = standIn();
    api.save.mockImplementationOnce(() => Promise.reject(new StaleRevisionError('changed')));
    api.read
      .mockImplementationOnce(() => Promise.resolve({ content: 'x = 1\n', revision: 'r1' }))
      .mockImplementationOnce(() => Promise.resolve({ content: 'x = 1\n', revision: 'r5' }));
    const { result } = await ready(api);
    await act(() => result.current.panel.readFile('files/plc/plant.py'));
    await act(() => result.current.panel.onSave('files/plc/plant.py', 'x = 2\n'));
    expect(api.save).toHaveBeenLastCalledWith('files/plc/plant.py', 'x = 2\n', 'r5');
    expect(result.current.panel.theirs).toBeUndefined();
  });

  it('refuses to save over the file changed elsewhere, flags it, and Keep editing then saves at its revision', async () => {
    const api = standIn();
    api.save.mockImplementationOnce(() => Promise.reject(new StaleRevisionError('changed')));
    api.read
      .mockImplementationOnce(() => Promise.resolve({ content: 'x = 1\n', revision: 'r1' }))
      .mockImplementationOnce(() => Promise.resolve({ content: 'x = 9\n', revision: 'r5' }));
    const { result } = await ready(api);
    await act(() => result.current.panel.readFile('files/plc/plant.py'));
    await act(async () => {
      await expect(result.current.panel.onSave('files/plc/plant.py', 'x = 2\n')).rejects.toThrow(
        'files/plc/plant.py changed elsewhere since you opened it.',
      );
    });
    expect(result.current.panel.theirs).toEqual({ path: 'files/plc/plant.py', content: 'x = 9\n' });
    act(() => {
      result.current.panel.onConflictSettled?.();
    });
    expect(result.current.panel.theirs).toBeUndefined();
    await act(() => result.current.panel.onSave('files/plc/plant.py', 'x = 2\n'));
    expect(api.save).toHaveBeenLastCalledWith('files/plc/plant.py', 'x = 2\n', 'r5');
    expect(result.current.panel.theirs).toBeUndefined();
  });

  it('passes a failure other than a stale revision to the editor as it is', async () => {
    const api = standIn({ save: vi.fn(() => Promise.reject(new ApiError('Too large.', 'invalid'))) });
    const { result } = await ready(api);
    await act(async () => {
      await expect(result.current.panel.onSave('a.py', 'x')).rejects.toThrow('Too large.');
    });
    expect(api.read).not.toHaveBeenCalled();
  });

  it('collects the unsaved work of the open editors', async () => {
    const { result } = await ready(standIn());
    act(() => {
      result.current.panel.onBufferChange?.('files/plc/plant.py', 'dirty');
    });
    expect(result.current.buffers).toEqual({ 'files/plc/plant.py': 'dirty' });
    act(() => {
      result.current.panel.onBufferChange?.('files/plc/plant.py', undefined);
    });
    expect(result.current.buffers).toEqual({});
  });
});

describe('useScenarioFiles writes', () => {
  it('uploads each file into the folder, creates files and folders, and moves', async () => {
    const api = standIn();
    const { result } = await ready(api);
    const a = new File(['a'], 'a.st');
    const b = new File(['b'], 'b.st');
    act(() => {
      void result.current.panel.onUpload('files/plc', [a, b]);
      void result.current.panel.onCreateFile('files/notes.md');
      void result.current.panel.onCreateFile('files/plant.py', 'SENSORS = ()');
      result.current.panel.onCreateFolder('files/docs');
      result.current.panel.onRename('files/plc', 'files/control');
    });
    await waitFor(() => {
      expect(api.rename).toHaveBeenCalled();
    });
    expect(api.save).toHaveBeenCalledWith('files/plc/a.st', a, 'r1');
    expect(api.save).toHaveBeenLastCalledWith('files/plc/b.st', b, 'r1');
    expect(api.save).toHaveBeenCalledWith('files/notes.md', '', 'r1');
    expect(api.save).toHaveBeenCalledWith('files/plant.py', 'SENSORS = ()', 'r1');
    expect(api.makeFolder).toHaveBeenCalledWith('files/docs', 'r1');
    expect(api.rename).toHaveBeenCalledWith('files/plc', 'files/control', 'r1');
  });

  it('says why a write failed, telling a stale list apart', async () => {
    const api = standIn({ rename: vi.fn(() => Promise.reject(new StaleRevisionError('changed'))) });
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onRename('files/plc', 'files/control');
    });
    expect(await screen.findByText('Could not move files/plc to files/control.')).toBeTruthy();
    expect(
      screen.getByText('The scenario changed elsewhere since the list was read. The list is read again.'),
    ).toBeTruthy();
  });

  it('saves the canvas before a rename, so the nodes that name the file follow', async () => {
    const api = standIn();
    let saved: (() => void) | undefined;
    const { result } = await ready(
      api,
      () =>
        new Promise(
          (done) =>
            (saved = () => {
              done(undefined);
            }),
        ),
    );
    act(() => {
      result.current.panel.onRename('files/plc', 'files/control');
    });
    expect(api.rename).not.toHaveBeenCalled();
    saved?.();
    await waitFor(() => {
      expect(api.rename).toHaveBeenCalledWith('files/plc', 'files/control', 'r1');
    });
  });

  it('does not rename while the canvas cannot be saved, and says why', async () => {
    const api = standIn();
    const { result } = await ready(api, () => Promise.reject(new Error('node "plc-1" has no program')));
    act(() => {
      result.current.panel.onRename('files/plc', 'files/control');
    });
    expect(await screen.findByText('Could not move files/plc to files/control.')).toBeTruthy();
    expect(screen.getByText('node "plc-1" has no program')).toBeTruthy();
    expect(api.rename).not.toHaveBeenCalled();
  });

  it('rejects an upload, a new file and a deletion that failed, once it told why', async () => {
    const stale = () => Promise.reject(new StaleRevisionError('changed'));
    const api = standIn({ save: vi.fn(stale), remove: vi.fn(stale) });
    const { result } = await ready(api);
    await act(async () => {
      await expect(result.current.panel.onUpload('files', [new File(['a'], 'a.st')])).rejects.toThrow();
      await expect(result.current.panel.onCreateFile('files/a.py')).rejects.toThrow();
      await expect(result.current.panel.onDelete('files/empty')).rejects.toThrow();
    });
    expect(screen.getByText('Could not upload to src/files/.')).toBeTruthy();
    expect(screen.getByText('Could not create files/a.py.')).toBeTruthy();
    expect(screen.getByText('Could not delete files/empty.')).toBeTruthy();
    act(() => {
      result.current.panel.onUndoDelete('files/empty');
    });
    expect(api.makeFolder).not.toHaveBeenCalled();
  });

  it('keeps a deleted file to put it back on Undo, and recreates an empty folder', async () => {
    const api = standIn();
    const { result } = await ready(api);
    await act(async () => {
      await result.current.panel.onDelete('files/plc/plant.py');
      await result.current.panel.onDelete('files/empty');
    });
    expect(api.remove).toHaveBeenCalledTimes(2);
    expect(api.download).toHaveBeenCalledWith('files/plc/plant.py');
    act(() => {
      result.current.panel.onUndoDelete('files/plc/plant.py');
      result.current.panel.onUndoDelete('files/empty');
    });
    await waitFor(() => {
      expect(api.makeFolder).toHaveBeenCalledWith('files/empty', 'r1');
    });
    expect(api.save).toHaveBeenCalledWith('files/plc/plant.py', expect.any(Blob), 'r1');
  });

  it('still deletes a file it could not keep, and Undo then says so', async () => {
    const api = standIn({ download: vi.fn(() => Promise.reject(new ApiError('Gone.', 'failed'))) });
    const { result } = await ready(api);
    await act(async () => {
      await result.current.panel.onDelete('files/plc/plant.py');
    });
    expect(api.remove).toHaveBeenCalled();
    act(() => {
      result.current.panel.onUndoDelete('files/plc/plant.py');
    });
    expect(await screen.findByText('Could not restore files/plc/plant.py.')).toBeTruthy();
    expect(screen.getByText('Its content could not be kept. Gone.')).toBeTruthy();
    expect(api.save).not.toHaveBeenCalled();
  });

  it('does not keep a file larger than an upload may be', async () => {
    const api = standIn({ list: vi.fn(() => Promise.resolve({ ...LISTING, maxFileBytes: 5 })) });
    const { result } = await ready(api);
    await act(async () => {
      await result.current.panel.onDelete('files/plc/plant.py');
    });
    expect(api.remove).toHaveBeenCalled();
    expect(api.download).not.toHaveBeenCalled();
  });

  it('leaves a download to the browser, reading none of the file, and says so', async () => {
    const api = standIn();
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onDownload('files/hmi/logo.png');
    });
    expect(api.startDownload).toHaveBeenCalledWith('files/hmi/logo.png');
    expect(screen.getByText('Downloading logo.png: your browser shows the progress.')).toBeTruthy();
    expect(api.download).not.toHaveBeenCalled();
  });
});
