import { useCallback, useMemo } from 'react';
import { useResource } from '../../../hooks/useResource';
import type { GitMark } from '../files/types';
import type { SourcesChange, VcsCalls, VcsStatus, VcsView } from './types';
import type { VersionControlPanelProps } from './VersionControlPanel';

export interface UseVcsOptions {
  /** A write changed the sources: adopt the revision, or read everything again when replaced. */
  onSourcesChange?: (change: SourcesChange) => void;
}

/** One scenario's version control as the editor uses it: the panel, the header's branch, the changes. */
export interface Vcs {
  /** The Version control panel's props. */
  panel: Omit<VersionControlPanelProps, 'initial'>;
  /** The header's branch badge; undefined while not linked or not read yet. */
  branch: { name: string; changes: number } | undefined;
  /** The Git letter of each changed file under src/files, by its Files panel path. */
  gitMarks: ReadonlyMap<string, GitMark>;
  /** Reads the status again, after the editor saved. */
  refresh: () => void;
}

/** Where src/files sits among the changes' paths, which are relative to src/. */
const FILES = 'files/';

/**
 * The Git letter of each changed file under src/files, keyed as the Files panel names it. */
export function gitMarksOf(status: VcsStatus | undefined): ReadonlyMap<string, GitMark> {
  const marks = new Map<string, GitMark>();
  for (const c of status?.changes ?? [])
    if (c.path.startsWith(FILES)) marks.set(c.path.slice(FILES.length), c.kind);
  return marks;
}

/**
 * Reads a scenario's version control and turns the panel's actions into calls. Every action
 * presents the view the user acted on, reports what it did to the sources, then reads the status
 * again; a failure rejects with the backend's reason, which the panel shows.
 */
export function useVcs(calls: VcsCalls, { onSourcesChange }: UseVcsOptions = {}): Vcs {
  const resource = useResource<VcsView>(calls.load);
  const { data: view, reload } = resource;

  /** Runs a write on the view shown, reports its source change, and reads the status again. */
  const write = useCallback(
    async (run: (v: VcsView) => Promise<SourcesChange | undefined>) => {
      if (!view) throw new Error('The version control state is not read yet.');
      try {
        const change = await run(view);
        if (change) onSourcesChange?.(change);
      } finally {
        reload();
      }
    },
    [view, reload, onSourcesChange],
  );

  const status = view?.status;
  // One object while the calls stay: the pull request dialog reads its preview again on a new one.
  const pullRequests = useMemo(
    () => ({ preview: calls.previewPullRequest, create: calls.createPullRequest }),
    [calls],
  );
  return {
    panel: {
      ...(status && { status }),
      loading: resource.status === 'loading',
      ...(resource.status === 'failed' && { error: resource.failure }),
      onRetry: reload,
      onSwitchBranch: (name) => write((v) => calls.switchBranch(v, name)),
      onCreateBranch: (name) =>
        write(async (v) => {
          await calls.createBranch(v, name);
          return undefined;
        }),
      onFetch: () =>
        write(async () => {
          await calls.fetch();
          return undefined;
        }),
      onPull: () => write((v) => calls.pull(v)),
      onPush: () =>
        write(async (v) => {
          await calls.push(v);
          return undefined;
        }),
      onPrepareCommit: async (includeSecrets) => {
        if (!view) throw new Error('The version control state is not read yet.');
        return calls.prepare(view, includeSecrets);
      },
      onCommit: async (id, message, author) => {
        try {
          return await calls.commit(id, message, author);
        } finally {
          reload();
        }
      },
      onInspectUnlink: calls.inspectUnlink,
      onUnlink: (revision) =>
        write(async () => {
          await calls.unlink(revision);
          return undefined;
        }),
      onLinkLocal: (to) => write((v) => calls.linkLocal(v, to)),
      onLinkGitHub: (to) => write((v) => calls.linkGitHub(v, to)),
      browse: calls.browse,
      pullRequests,
    },
    branch: status?.linked ? { name: status.branch, changes: status.changes.length } : undefined,
    gitMarks: gitMarksOf(status),
    refresh: reload,
  };
}
