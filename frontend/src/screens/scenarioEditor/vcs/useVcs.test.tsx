import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { sampleRepositoryBrowse } from '../../../features/scenarios/sampleScenarios';
import { AHEAD_WITH_CHANGES, NOT_LINKED, SAMPLE_PULL_REQUESTS } from './sampleVcs';
import type { VcsCalls, VcsView } from './types';
import { gitMarksOf, useVcs } from './useVcs';

const VIEW: VcsView = {
  status: AHEAD_WITH_CHANGES,
  revision: 'r1',
  binding: 'b1',
  head: 'h1',
  publicationHead: 'p1',
};

/** Calls that answer with `view` and record what the hook asked. */
function calls(view: VcsView = VIEW): VcsCalls {
  const change = { revision: 'r2', replaced: false };
  return {
    load: vi.fn(() => Promise.resolve(view)),
    switchBranch: vi.fn(() => Promise.resolve({ revision: 'r2', replaced: true })),
    createBranch: vi.fn(() => Promise.resolve(change)),
    fetch: vi.fn(() => Promise.resolve()),
    reconcile: vi.fn(() => Promise.resolve('The push reached GitHub.')),
    pull: vi.fn(() => Promise.resolve(change)),
    push: vi.fn(() => Promise.resolve()),
    prepare: vi.fn(() =>
      Promise.resolve({ id: 'p1', branch: 'tune-valve', changes: [], revision: 'r3', replaced: false }),
    ),
    commit: vi.fn(() => Promise.resolve('committed' as const)),
    linkLocal: vi.fn(() => Promise.resolve(change)),
    linkGitHub: vi.fn(() => Promise.resolve(change)),
    previewPullRequest: SAMPLE_PULL_REQUESTS.preview,
    createPullRequest: SAMPLE_PULL_REQUESTS.create,
    diffFile: vi.fn(() => Promise.resolve(undefined)),
    browse: sampleRepositoryBrowse(),
  };
}

describe('useVcs', () => {
  it('loads, then gives the panel its status and the header its branch and changes', async () => {
    const { result } = renderHook(() => useVcs(calls()));
    expect(result.current.panel.loading).toBe(true);
    expect(result.current.branch).toBeUndefined();
    await waitFor(() => {
      expect(result.current.panel.status).toBe(AHEAD_WITH_CHANGES);
    });
    expect(result.current.branch).toEqual({ name: 'tune-valve', changes: 4 });
  });

  it('keeps the pull request calls through a new read, so an open dialog keeps its text', async () => {
    const all = calls();
    const { result } = renderHook(() => useVcs(all));
    const { pullRequests } = result.current.panel;
    act(() => {
      result.current.refresh();
    });
    await waitFor(() => {
      expect(result.current.panel.status).toBeDefined();
    });
    expect(result.current.panel.pullRequests).toBe(pullRequests);
  });

  it('finds the change of a Files panel path, which is relative to src/files', async () => {
    const { result } = renderHook(() => useVcs(calls()));
    await waitFor(() => {
      expect(result.current.panel.status).toBeDefined();
    });
    expect(result.current.changeOf('plc/plant.py')?.kind).toBe('modified');
    expect(result.current.changeOf('scenario.yaml')).toBeUndefined();
  });

  it('has no branch badge for a scenario not linked', async () => {
    const { result } = renderHook(() => useVcs(calls({ ...VIEW, status: NOT_LINKED })));
    await waitFor(() => {
      expect(result.current.panel.status).toBeDefined();
    });
    expect(result.current.branch).toBeUndefined();
  });

  it('acts on the view shown, reports the source change, and reads the status again', async () => {
    const c = calls();
    const onSourcesChange = vi.fn();
    const { result } = renderHook(() => useVcs(c, { onSourcesChange }));
    await waitFor(() => {
      expect(result.current.panel.status).toBeDefined();
    });
    await act(() => result.current.panel.onSwitchBranch('main'));
    expect(c.switchBranch).toHaveBeenCalledWith(VIEW, 'main');
    expect(onSourcesChange).toHaveBeenCalledWith({ revision: 'r2', replaced: true });
    await waitFor(() => {
      expect(c.load).toHaveBeenCalledTimes(2);
    });
  });

  it('reads the status again after a failed action too, and rejects with its reason', async () => {
    const c = calls();
    c.pull = vi.fn(() => Promise.reject(new Error('Diverged.')));
    const { result } = renderHook(() => useVcs(c));
    await waitFor(() => {
      expect(result.current.panel.status).toBeDefined();
    });
    await act(async () => {
      await expect(result.current.panel.onPull()).rejects.toThrow('Diverged.');
    });
    await waitFor(() => {
      expect(c.load).toHaveBeenCalledTimes(2);
    });
  });

  it('adopts the revision a preparation produced and gives the panel the preparation', async () => {
    const c = calls();
    const onSourcesChange = vi.fn();
    const { result } = renderHook(() => useVcs(c, { onSourcesChange }));
    await waitFor(() => {
      expect(result.current.panel.status).toBeDefined();
    });
    const prepared = await act(() => Promise.resolve(result.current.panel.onPrepareCommit?.(false)));
    expect(prepared).toEqual({ id: 'p1', branch: 'tune-valve', changes: [] });
    expect(onSourcesChange).toHaveBeenCalledWith({ revision: 'r3', replaced: false });
  });

  it('says why the state could not be read', async () => {
    const c = calls();
    c.load = () => Promise.reject(new Error('The Heracles backend is not reachable.'));
    const { result } = renderHook(() => useVcs(c));
    await waitFor(() => {
      expect(result.current.panel.error).toBe('The Heracles backend is not reachable.');
    });
  });
});

describe('gitMarksOf', () => {
  it('marks the changed files under src/files by their Files panel path, a rename as added', () => {
    expect(
      Object.fromEntries(
        gitMarksOf({
          ...AHEAD_WITH_CHANGES,
          changes: [
            { path: 'files/plc/plant.py', kind: 'modified', summary: '' },
            { path: 'files/notes/README.md', kind: 'renamed', fromPath: 'files/README.md', summary: '' },
            { path: 'files/old.txt', kind: 'deleted', summary: '' },
            { path: 'scenario.yaml', kind: 'modified', summary: '' },
          ],
        }),
      ),
    ).toEqual({ 'plc/plant.py': 'modified', 'notes/README.md': 'added', 'old.txt': 'deleted' });
  });

  it('marks nothing before the status is read', () => {
    expect(gitMarksOf(undefined).size).toBe(0);
  });
});
