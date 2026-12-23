import { act, renderHook, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it, vi, type Mock } from 'vitest';
import { ToastProvider } from '../../../components';
import { ApiError } from '../../../api/errors';
import { StaleRevisionError, type FileListing, type ScenarioFilesApi } from '../../../api/scenarioFiles';
import { useScenarioFiles } from './useScenarioFiles';

const LISTING: FileListing = {
  files: [
    { path: 'plc/plant.py', size: 10 },
    { path: 'hmi/logo.png', size: 4, binary: true },
  ],
  folders: ['plc', 'hmi', 'empty'],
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
    limit: vi.fn(() => Promise.resolve<number | undefined>(2048)),
    read: vi.fn(() => Promise.resolve({ content: 'x = 1\n', revision: 'r1' })),
    save: vi.fn(next),
    upload: vi.fn(next),
    remove: vi.fn(next),
    makeFolder: vi.fn(next),
    rename: vi.fn(next),
    download: vi.fn(() => Promise.resolve(new Blob(['bytes']))),
    ...overrides,
  };
}

const wrapper = ({ children }: { children: ReactNode }) => <ToastProvider>{children}</ToastProvider>;

/** The hook on a stand-in, once its first listing has arrived. */
async function ready(api: ScenarioFilesApi) {
  const view = renderHook(() => useScenarioFiles(api), { wrapper });
  await waitFor(() => {
    expect(view.result.current.panel.loading).toBe(false);
  });
  return view;
}

describe('useScenarioFiles listing', () => {
  it('gives the panel the files, the folders and the upload limit, and the editor the paths', async () => {
    const { result } = await ready(standIn());
    const { panel, paths, hasImages } = result.current;
    expect(panel.files).toEqual(LISTING.files);
    expect(panel.folders).toEqual(LISTING.folders);
    expect(panel.maxUploadBytes).toBe(2048);
    expect(panel.error).toBeUndefined();
    expect(paths).toEqual(['plc/plant.py', 'hmi/logo.png']);
    expect(hasImages).toBe(true);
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
    const { result } = renderHook(() => useScenarioFiles(api), { wrapper });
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
});

describe('useScenarioFiles editor', () => {
  it('saves at the revision the text was read at, then at the one the save produced', async () => {
    const api = standIn();
    const { result } = await ready(api);
    await act(() => result.current.panel.readFile('plc/plant.py'));
    await act(() => result.current.panel.onSave('plc/plant.py', 'x = 2\n'));
    await act(() => result.current.panel.onSave('plc/plant.py', 'x = 3\n'));
    expect(api.save.mock.calls).toEqual([
      ['plc/plant.py', 'x = 2\n', 'r1'],
      ['plc/plant.py', 'x = 3\n', 'r2'],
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
    await act(() => result.current.panel.readFile('plc/plant.py'));
    await act(() => result.current.panel.onSave('plc/plant.py', 'x = 2\n'));
    expect(api.save).toHaveBeenLastCalledWith('plc/plant.py', 'x = 2\n', 'r5');
    expect(result.current.panel.theirs).toBeUndefined();
  });

  it('refuses to save over the file changed elsewhere, flags it, and Keep editing then saves at its revision', async () => {
    const api = standIn();
    api.save.mockImplementationOnce(() => Promise.reject(new StaleRevisionError('changed')));
    api.read
      .mockImplementationOnce(() => Promise.resolve({ content: 'x = 1\n', revision: 'r1' }))
      .mockImplementationOnce(() => Promise.resolve({ content: 'x = 9\n', revision: 'r5' }));
    const { result } = await ready(api);
    await act(() => result.current.panel.readFile('plc/plant.py'));
    await act(async () => {
      await expect(result.current.panel.onSave('plc/plant.py', 'x = 2\n')).rejects.toThrow(
        'plc/plant.py changed elsewhere since you opened it.',
      );
    });
    expect(result.current.panel.theirs).toEqual({ path: 'plc/plant.py', content: 'x = 9\n' });
    act(() => {
      result.current.panel.onConflictSettled?.();
    });
    expect(result.current.panel.theirs).toBeUndefined();
    await act(() => result.current.panel.onSave('plc/plant.py', 'x = 2\n'));
    expect(api.save).toHaveBeenLastCalledWith('plc/plant.py', 'x = 2\n', 'r5');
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
      result.current.panel.onBufferChange?.('plc/plant.py', 'dirty');
    });
    expect(result.current.buffers).toEqual({ 'plc/plant.py': 'dirty' });
    act(() => {
      result.current.panel.onBufferChange?.('plc/plant.py', undefined);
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
      result.current.panel.onUpload('plc', [a, b]);
      result.current.panel.onCreateFile('notes.md');
      result.current.panel.onCreateFolder('docs');
      result.current.panel.onRename('plc', 'control');
    });
    await waitFor(() => {
      expect(api.rename).toHaveBeenCalled();
    });
    expect(api.upload.mock.calls).toEqual([
      ['plc/a.st', a, 'r1'],
      ['plc/b.st', b, 'r1'],
    ]);
    expect(api.save).toHaveBeenCalledWith('notes.md', '', 'r1');
    expect(api.makeFolder).toHaveBeenCalledWith('docs', 'r1');
    expect(api.rename).toHaveBeenCalledWith('plc', 'control', 'r1');
  });

  it('says why a write failed, telling a stale list apart', async () => {
    const api = standIn({ rename: vi.fn(() => Promise.reject(new StaleRevisionError('changed'))) });
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onRename('plc', 'control');
    });
    expect(await screen.findByText('Could not move plc to control.')).toBeTruthy();
    expect(
      screen.getByText('The scenario changed elsewhere since the list was read. The list is read again.'),
    ).toBeTruthy();
  });

  it('keeps a deleted file to put it back on Undo, and recreates an empty folder', async () => {
    const api = standIn();
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onDelete('plc/plant.py');
      result.current.panel.onDelete('empty');
    });
    await waitFor(() => {
      expect(api.remove).toHaveBeenCalledTimes(2);
    });
    expect(api.download).toHaveBeenCalledWith('plc/plant.py');
    act(() => {
      result.current.panel.onUndoDelete('plc/plant.py');
      result.current.panel.onUndoDelete('empty');
    });
    await waitFor(() => {
      expect(api.makeFolder).toHaveBeenCalledWith('empty', 'r1');
    });
    expect(api.upload).toHaveBeenCalledWith('plc/plant.py', expect.any(Blob), 'r1');
  });

  it('still deletes a file it could not keep, and Undo then says so', async () => {
    const api = standIn({ download: vi.fn(() => Promise.reject(new ApiError('Gone.', 'failed'))) });
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onDelete('plc/plant.py');
    });
    await waitFor(() => {
      expect(api.remove).toHaveBeenCalled();
    });
    act(() => {
      result.current.panel.onUndoDelete('plc/plant.py');
    });
    expect(await screen.findByText('Could not restore plc/plant.py.')).toBeTruthy();
    expect(screen.getByText('Its content could not be kept. Gone.')).toBeTruthy();
    expect(api.upload).not.toHaveBeenCalled();
  });

  it('does not keep a file larger than an upload may be', async () => {
    const api = standIn({ limit: vi.fn(() => Promise.resolve(5)) });
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onDelete('plc/plant.py');
    });
    await waitFor(() => {
      expect(api.remove).toHaveBeenCalled();
    });
    expect(api.download).not.toHaveBeenCalled();
  });

  it('says why a download failed', async () => {
    const api = standIn({
      download: vi.fn(() => Promise.reject(new ApiError('No such file.', 'not-found'))),
    });
    const { result } = await ready(api);
    act(() => {
      result.current.panel.onDownload('hmi/logo.png');
    });
    expect(await screen.findByText('Could not download hmi/logo.png.')).toBeTruthy();
  });
});
