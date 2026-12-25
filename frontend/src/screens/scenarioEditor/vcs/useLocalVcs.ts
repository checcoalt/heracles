import { useState } from 'react';
import { sampleRepositoryBrowse } from '../../../features/scenarios/sampleScenarios';
import { AHEAD_WITH_CHANGES, NOT_LINKED, SAMPLE_AUTHOR, SAMPLE_PULL_REQUESTS } from './sampleVcs';
import type { VcsBranch, VcsCommit, VcsStatus } from './types';
import { count } from '../../../format/plural';
import type { VersionControlPanelProps } from './VersionControlPanel';

/** A short hash for a commit made in the browser. */
function fakeHash(): string {
  return Math.floor(Math.random() * 0xfffffff)
    .toString(16)
    .padStart(7, '0');
}

/**
 * The Version control panel's data and callbacks kept in this browser tab, for stories and tests:
 * branches, commits, fetch, updates, push and links change local state only. `stale` makes every commit fail as if the scenario changed since the review.
 */
export function useLocalVcs(
  initial: VcsStatus,
  options: { stale?: boolean } = {},
): Pick<
  VersionControlPanelProps,
  | 'status'
  | 'onSwitchBranch'
  | 'onCreateBranch'
  | 'onFetch'
  | 'onUpdate'
  | 'onPush'
  | 'pullRequests'
  | 'onPrepareCommit'
  | 'onCommit'
  | 'onLinkGitHub'
  | 'onLinkLocal'
  | 'onInspectUnlink'
  | 'onUnlink'
  | 'browse'
> {
  const [status, setStatus] = useState(initial);
  const remoteOf = (s: VcsStatus) => s.remote;
  return {
    status,
    onSwitchBranch: (name) => {
      setStatus((s) => ({ ...s, branch: name }));
    },
    onCreateBranch: (name) => {
      setStatus((s) => ({
        ...s,
        branch: name,
        branches: [...s.branches, { name, role: 'work', onGitHub: false, localOnly: 0 }],
      }));
    },
    onFetch: () => {
      setStatus((s) => {
        const r = remoteOf(s);
        return r ? { ...s, remote: { ...r, freshness: 'current', checkedAt: new Date() } } : s;
      });
    },
    onUpdate: (source) => {
      setStatus((s) => {
        const r = remoteOf(s);
        if (!r) return s;
        const own = source === s.branch;
        const got: VcsCommit[] = Array.from({ length: own ? r.behind : s.behindBase }, (_, i) => ({
          hash: fakeHash(),
          message: `Commit ${String(i + 1)} from GitHub`,
          author: 'Octo Lab',
          at: new Date(),
          onGitHub: true,
        }));
        const updated = { ...s, history: [...got, ...s.history] };
        return own
          ? { ...updated, remote: { ...r, relation: 'same', behind: 0 } }
          : { ...updated, behindBase: 0 };
      });
    },
    onPush: () => {
      setStatus((s) => {
        const r = remoteOf(s);
        if (!r) return s;
        return {
          ...s,
          history: s.history.map((c) => ({ ...c, onGitHub: true })),
          remote: { ...r, relation: 'same', ahead: 0 },
        };
      });
    },
    pullRequests: SAMPLE_PULL_REQUESTS,
    browse: sampleRepositoryBrowse(),
    onPrepareCommit: () => ({
      id: `prep-${String(Date.now())}`,
      branch: status.branch,
      changes: [...status.changes],
      author: SAMPLE_AUTHOR,
    }),
    onCommit: (_id, message) => {
      if (options.stale) return 'stale';
      setStatus((s) => {
        const r = remoteOf(s);
        const commit: VcsCommit = {
          hash: fakeHash(),
          message,
          author: 'Octo Lab',
          at: new Date(),
          onGitHub: false,
        };
        return {
          ...s,
          changes: [],
          history: [commit, ...s.history],
          aheadOfBase: s.branch === s.base ? s.aheadOfBase : s.aheadOfBase + 1,
          ...(r
            ? {
                remote: {
                  ...r,
                  ahead: r.ahead + 1,
                  relation: r.relation === 'behind' || r.relation === 'diverged' ? 'diverged' : 'ahead',
                },
              }
            : {}),
        };
      });
      return 'committed';
    },
    onInspectUnlink: () =>
      Promise.resolve({
        revision: 'r1',
        onlyHere: status.branches
          .filter((b) => b.localOnly > 0)
          .map((b: VcsBranch) => `${b.name}: ${count(b.localOnly, 'commit')}`),
      }),
    onUnlink: () => {
      setStatus(NOT_LINKED);
    },
    onLinkGitHub: (to) => {
      const linked = { ...AHEAD_WITH_CHANGES, changes: [], history: AHEAD_WITH_CHANGES.history.slice(1) };
      setStatus(
        linked.remote
          ? { ...linked, remote: { ...linked.remote, repository: `${to.owner}/${to.name}` } }
          : linked,
      );
    },
    onLinkLocal: () => {
      const local: VcsStatus = { ...AHEAD_WITH_CHANGES, branch: 'main', changes: [], history: [] };
      delete local.remote;
      setStatus({
        ...local,
        history: AHEAD_WITH_CHANGES.history.slice(1).map((c) => ({ ...c, onGitHub: false })),
      });
    },
  };
}
