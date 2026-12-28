import { timestampDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type Client } from '@connectrpc/connect';
import type { LocalSource, RemoteSource, RepositoryBrowse } from '../features/scenarios/dialogs/repositories';
import type {
  ChangeKind as UiChangeKind,
  CommitResult,
  Freshness,
  PullRequestPreview,
  Relation,
  SourcesChange,
  UnlinkCheck,
  VcsCalls,
  VcsChange,
  VcsCommit,
  VcsStatus,
  VcsView,
} from '../screens/scenarioEditor/vcs/types';
import { controlClient, vcsClient } from './client';
import { call, toApiError } from './errors';
import { count } from '../format/plural';
import { withSession } from './github';
import {
  ChangeKind,
  RemoteFreshness,
  VersionControlReason,
  VersionControlErrorSchema,
  type Binding,
  type Change,
  type Commit,
  type GitHubPullRequestPreview,
  type Preparation as WirePreparation,
  type RemovalReport,
  type VersionControlService,
  type VersionControlStatus,
} from './generated/heracles/v1/vcs_pb';
import type { SourceRevisions } from './sourceRevisions';

const KIND: Partial<Record<ChangeKind, UiChangeKind>> = {
  [ChangeKind.ADDED]: 'added',
  [ChangeKind.DELETED]: 'deleted',
  [ChangeKind.MODIFIED]: 'modified',
};

const FRESHNESS: Partial<Record<RemoteFreshness, Freshness>> = {
  [RemoteFreshness.CURRENT]: 'current',
  [RemoteFreshness.STALE]: 'stale',
  [RemoteFreshness.UNVERIFIABLE]: 'failed',
};

/** How a branch with `ahead` commits GitHub's lacks, and `behind` it lacks, compares with it. */
function relationOf(ahead: number, behind: number): Relation {
  if (ahead > 0 && behind > 0) return 'diverged';
  if (behind > 0) return 'behind';
  return ahead > 0 ? 'ahead' : 'same';
}

/** How many hex digits of a commit id the panel shows. */
const SHORT_HASH = 7;

/** "+4 -2": the lines a file's unified diff adds and removes, its file headers apart. */
export function lineCounts(patch: string): string {
  let added = 0;
  let removed = 0;
  // The headers come before the first hunk; after it, a line's first character alone says its kind.
  const lines = patch.split('\n');
  const first = lines.findIndex((l) => l.startsWith('@@'));
  for (const line of first < 0 ? [] : lines.slice(first)) {
    if (line.startsWith('+')) added += 1;
    else if (line.startsWith('-')) removed += 1;
  }
  return `+${String(added)} -${String(removed)}`;
}

/** A change's short summary when no patch says more: what happened to the file and its size. */
function sizeSummary(c: Change, kind: UiChangeKind): string {
  if (kind === 'added') return 'new';
  if (kind === 'deleted') return 'deleted';
  const delta = Number(c.toSize - c.fromSize);
  return delta === 0 ? 'changed' : `${delta > 0 ? '+' : ''}${String(delta)} B`;
}

/** One changed path as the panel lists it; a kind this client does not know shows as modified. */
export function changeFromWire(c: Change): VcsChange {
  const kind = KIND[c.kind] ?? 'modified';
  return {
    path: c.path,
    kind,
    summary: c.patch ? lineCounts(c.patch) : sizeSummary(c, kind),
    ...(c.patch && { patch: c.patch }),
    ...((c.noPatch === 'binary' || c.noPatch === 'too-large') && { noPatch: c.noPatch }),
  };
}

/** One commit as the history lists it, with its first line and short id. */
function commitFromWire(c: Commit, onGitHub: boolean): VcsCommit {
  return {
    hash: c.hash.slice(0, SHORT_HASH),
    message: c.message.split('\n')[0] ?? '',
    author: c.authorName,
    at: c.authoredAt ? timestampDate(c.authoredAt) : new Date(0),
    onGitHub,
  };
}

/** "owner/name" of the GitHub repository a scenario is linked to. */
function repoName(b: Binding | undefined): string {
  return b?.remote ? `${b.remote.owner}/${b.remote.name}` : '';
}

/** The panel's view of a scenario without a repository to show, at `revision`. */
function notLinked(scenario: string, revision: string): VcsView {
  return {
    status: {
      linked: false,
      scenario,
      branch: '',
      base: '',
      branches: [],
      changes: [],
      history: [],
      aheadOfBase: 0,
      behindBase: 0,
    },
    revision,
    binding: '',
    head: '',
  };
}

/**
 * The panel's view of a scenario's version control. A branch GitHub does not have is ahead by what
 * the base branch there lacks; a remote never verified keeps the freshness "unknown", which the
 * panel says.
 */
export function vcsFromWire(scenario: string, s: VersionControlStatus): VcsView {
  const b = s.binding;
  if (!b) return notLinked(scenario, s.revision);
  const branch = b.workBranch || b.baseBranch;
  const r = s.remote;
  const ahead = (r?.branch ?? r?.base)?.localOnly ?? 0;
  const behind = r?.branch?.remoteOnly ?? 0;
  const freshness = FRESHNESS[r?.freshness ?? RemoteFreshness.UNSPECIFIED] ?? 'unknown';
  const checked = freshness === 'failed' ? r?.failedAt : r?.verifiedAt;
  const status: VcsStatus = {
    linked: true,
    scenario,
    branch,
    base: b.baseBranch,
    branches: s.branches.map((x) => ({
      name: x.name,
      role: x.name === b.baseBranch ? 'base' : 'work',
      onGitHub: x.onGithub,
      localOnly: x.name === branch ? ahead : 0,
    })),
    changes: s.changes.map(changeFromWire),
    history: s.history.map((c) => commitFromWire(c, b.remote !== undefined && c.published)),
    ...(s.historyMore && { historyMore: true }),
    aheadOfBase: r?.base?.localOnly ?? 0,
    behindBase: r?.base?.remoteOnly ?? 0,
    ...(b.remote && {
      remote: {
        repository: repoName(b),
        freshness,
        ...(checked && { checkedAt: timestampDate(checked) }),
        relation: relationOf(ahead, behind),
        ahead,
        behind,
      },
    }),
  };
  return {
    status,
    revision: s.revision,
    binding: b.state,
    head: s.current?.hash ?? '',
  };
}

/** What an unlink would leave without another copy, from a removal report. */
export function unlinkFromWire(r: RemovalReport): UnlinkCheck {
  return {
    revision: r.revision,
    onlyHere: r.branches
      .filter((b) => b.unpublished > 0)
      .map((b) => `${b.name}: ${count(b.unpublished, 'commit')}`),
    ...(r.storageDamaged && { damaged: true }),
    ...(r.remotePending && {
      refusal: 'A push or a pull request is being sent. Wait for it to end, then unlink.',
    }),
  };
}

/** What a pull request would propose, as its dialog shows it. */
export function pullRequestFromWire(p: GitHubPullRequestPreview): PullRequestPreview {
  const repository = repoName(p.binding);
  return {
    account: p.account,
    head: `${repository}:${p.binding?.workBranch ?? ''}`,
    base: `${repository}:${p.binding?.baseBranch ?? ''}`,
    commits: p.commits,
    files: p.files,
    ...(p.blocked && { blocked: p.blocked }),
    ...(p.open && { open: { number: p.open.number, url: p.open.url, title: p.open.title } }),
    title: p.suggestedTitle,
    body: p.suggestedBody,
    confirm: { binding: p.binding?.state ?? '', headSha: p.headSha },
  };
}

/** The reason a VersionControlError detail names, or UNSPECIFIED. */
export function vcsReason(e: unknown): VersionControlReason {
  if (!(e instanceof ConnectError)) return VersionControlReason.UNSPECIFIED;
  return e.findDetails(VersionControlErrorSchema)[0]?.reason ?? VersionControlReason.UNSPECIFIED;
}

/** Refusals that mean the scenario is linked, but its Git storage cannot be used. */
const DAMAGED = new Set([VersionControlReason.REPOSITORY_MISSING, VersionControlReason.RECOVERY_NEEDED]);

/** Whether a refused commit is stale rather than wrong: it has to be reviewed again. */
export function commitIsStale(e: unknown): boolean {
  return (
    (e instanceof ConnectError && e.code === Code.Aborted) ||
    vcsReason(e) === VersionControlReason.PREPARATION_EXPIRED
  );
}

/** The client the calls use; tests pass a stand-in. */
export type VcsClient = Pick<
  Client<typeof VersionControlService>,
  | 'getStatus'
  | 'diffFile'
  | 'switchBranch'
  | 'createBranch'
  | 'fetchRemote'
  | 'updateBranch'
  | 'push'
  | 'prepareCommit'
  | 'commit'
  | 'linkScenario'
  | 'linkRemoteScenario'
  | 'inspectRemoval'
  | 'unlinkScenario'
  | 'previewGitHubPullRequest'
  | 'createGitHubPullRequest'
  | 'inspectRepository'
  | 'listRepositoryScenarios'
  | 'inspectRemoteRepository'
  | 'listRemoteScenarios'
>;

/** The settings calls a commit's author goes through; tests pass a stand-in. */
export type AuthorClient = Pick<typeof controlClient, 'getConfig' | 'putConfig'>;

/** The settings a commit's author is in. */
const AUTHOR = { name: 'vcs.author_name', email: 'vcs.author_email' };

/** The reads that find a repository and its scenarios, for imports and links. */
export function repositoryBrowse(client: VcsClient = vcsClient): RepositoryBrowse {
  return {
    localRepositories: () =>
      call(async () => {
        const r = await client.inspectRepository({ path: '' });
        return { roots: r.roots, repositories: r.repositories };
      }),
    inspectLocal: (path) =>
      call(async () => {
        const r = await client.inspectRepository({ path });
        return { path: r.path, head: r.head, branches: r.branches };
      }),
    localScenarios: (path, branch) =>
      call(async () => ({
        paths: (await client.listRepositoryScenarios({ path, branch })).paths,
        truncated: false,
      })),
    inspectGitHub: (owner, name) =>
      call(() =>
        withSession(async (headers) => {
          const r = await client.inspectRemoteRepository({ owner, name }, { headers });
          return { owner: r.owner, name: r.name, defaultBranch: r.defaultBranch, branches: r.branches };
        }),
      ),
    gitHubScenarios: (owner, name, branch) =>
      call(() =>
        withSession(async (headers) => {
          const r = await client.listRemoteScenarios({ owner, name, branch }, { headers });
          return { paths: r.paths, truncated: r.truncated };
        }),
      ),
  };
}

/**
 * The version control calls of scenario `scenarioId`. Writes that change the sources go through
 * `revisions`, in line with the saves of the editor's other views; a save that waits behind one that
 * replaced the sources, as a branch switch does, conflicts. Remote calls carry the GitHub session's
 * CSRF token.
 */
export function scenarioVcsApi(
  scenarioId: string,
  revisions: SourceRevisions,
  client: VcsClient = vcsClient,
  settings: AuthorClient = controlClient,
): VcsCalls {
  /** Runs a write at the newest revision of the view's, with the change it made to the sources. */
  const write = async (
    view: VcsView,
    run: (expectedRevision: string) => Promise<{ revision: string; sourcesReplaced?: boolean }>,
  ): Promise<SourcesChange> => {
    let replaced = false;
    try {
      const noted = async (expected: string) => {
        const r = await run(expected);
        replaced = r.sourcesReplaced === true;
        return r.revision;
      };
      const revision = await revisions.write(view.revision, noted, () => replaced);
      return { revision, replaced };
    } catch (e) {
      throw toApiError(e);
    }
  };
  const head = { scenarioId };
  return {
    load: () =>
      call(async () => {
        try {
          return vcsFromWire(scenarioId, await client.getStatus(head));
        } catch (e) {
          if (!DAMAGED.has(vcsReason(e))) throw e;
          const view = notLinked(scenarioId, '');
          return { ...view, status: { ...view.status, damaged: toApiError(e).message } };
        }
      }),
    diffFile: (path) =>
      call(async () => {
        const { change } = await client.diffFile({ ...head, path });
        return change && changeFromWire(change);
      }),
    switchBranch: (view, name) =>
      write(view, async (expectedRevision) => ({
        ...(await client.switchBranch({ ...head, expectedRevision, expectedBinding: view.binding, name })),
        sourcesReplaced: true,
      })),
    createBranch: (view, name) =>
      call(async () => {
        await client.createBranch({ ...head, expectedBinding: view.binding, name });
      }),
    fetch: () =>
      call(() =>
        withSession(async (headers) => {
          await client.fetchRemote(head, { headers });
        }),
      ),
    update: (view, sourceBranch) =>
      write(view, (expectedRevision) =>
        client.updateBranch({ ...head, expectedRevision, expectedBinding: view.binding, sourceBranch }),
      ),
    push: (view) =>
      call(() =>
        withSession(async (headers) => {
          // The commit the user reviewed: one made since is refused, not sent.
          await client.push({ ...head, expectedBinding: view.binding, expectedHead: view.head }, { headers });
        }),
      ),
    prepare: async (view, includeSecrets) => {
      let prepared: WirePreparation | undefined;
      // In line with the writes of the sources, which it reads.
      await write(view, async (revision) => {
        prepared = await client.prepareCommit({
          ...head,
          expectedRevision: revision,
          expectedBinding: view.binding,
          includeSecrets,
        });
        return { revision };
      });
      if (!prepared) throw new Error('The backend prepared no commit.');
      const saved = (await call(() => settings.getConfig({}))).config?.saved?.values ?? {};
      return {
        id: prepared.preparationId,
        branch: prepared.branch,
        changes: prepared.changes.map(changeFromWire),
        author: { name: (saved[AUTHOR.name] ?? '').trim(), email: (saved[AUTHOR.email] ?? '').trim() },
        ...(includeSecrets && { includeSecrets }),
      };
    },
    commit: async (preparationId, message, author): Promise<CommitResult> => {
      try {
        if (author)
          await settings.putConfig({
            updates: { [AUTHOR.name]: author.name, [AUTHOR.email]: author.email },
          });
        await client.commit({ ...head, preparationId, message });
        return 'committed';
      } catch (e) {
        if (commitIsStale(e)) return 'stale';
        throw toApiError(e);
      }
    },
    inspectUnlink: () => call(async () => unlinkFromWire(await client.inspectRemoval(head))),
    unlink: (expectedRevision) =>
      call(async () => {
        await client.unlinkScenario({ ...head, expectedRevision });
      }),
    linkLocal: (view, to: LocalSource) =>
      write(view, (expectedRevision) =>
        client.linkScenario({
          ...head,
          expectedRevision,
          repositoryPath: to.path,
          branch: to.branch,
          scenarioPath: to.scenarioPath,
        }),
      ),
    linkGitHub: (view, to: RemoteSource) =>
      write(view, (expectedRevision) =>
        withSession((headers) =>
          client.linkRemoteScenario(
            {
              ...head,
              expectedRevision,
              owner: to.owner,
              name: to.name,
              branch: to.branch,
              scenarioPath: to.scenarioPath,
            },
            { headers },
          ),
        ),
      ),
    previewPullRequest: () =>
      call(() =>
        withSession(async (headers) =>
          pullRequestFromWire(await client.previewGitHubPullRequest(head, { headers })),
        ),
      ),
    createPullRequest: (confirm, text) =>
      call(() =>
        withSession(async (headers) => {
          const r = await client.createGitHubPullRequest(
            {
              ...head,
              expectedBinding: confirm.binding,
              headSha: confirm.headSha,
              title: text.title,
              body: text.body,
            },
            { headers },
          );
          if (!r.pullRequest) throw new Error('GitHub did not report the pull request.');
          return {
            number: r.pullRequest.number,
            url: r.pullRequest.url,
            reused: r.reused,
          };
        }),
      ),
    browse: repositoryBrowse(client),
  };
}
