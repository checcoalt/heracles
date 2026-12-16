import { timestampDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type Client } from '@connectrpc/connect';
import type { LocalSource, RemoteSource, RepositoryBrowse } from '../features/scenarios/dialogs/repositories';
import type {
  ChangeKind as UiChangeKind,
  CommitResult,
  Freshness,
  Preparation,
  PullRequestPreview,
  Relation,
  SourcesChange,
  VcsCalls,
  VcsChange,
  VcsCommit,
  VcsRemote,
  VcsStatus,
  VcsView,
} from '../screens/scenarioEditor/vcs/types';
import { vcsClient } from './client';
import { call, toApiError } from './errors';
import { withSession } from './github';
import {
  BranchOrigin,
  ChangeKind,
  GitHubPullRequestOutcome,
  PushOutcome,
  RelationKind,
  RemoteFreshness,
  VersionControlReason,
  VersionControlErrorSchema,
  type Change,
  type Commit,
  type GitHubPullRequestPreview,
  type GitHubPullRequestSide,
  type ListBranchesResponse,
  type Preparation as WirePreparation,
  type RemoteRepository,
  type RemoteStatus,
  type VersionControlService,
  type VersionControlStatus,
} from './generated/heracles/v1/vcs_pb';
import type { SourceRevisions } from './sourceRevisions';

const KIND: Partial<Record<ChangeKind, UiChangeKind>> = {
  [ChangeKind.ADDED]: 'added',
  [ChangeKind.DELETED]: 'deleted',
  [ChangeKind.MODIFIED]: 'modified',
  [ChangeKind.RENAMED]: 'renamed',
};

const FRESHNESS: Partial<Record<RemoteFreshness, Freshness>> = {
  [RemoteFreshness.CURRENT]: 'current',
  [RemoteFreshness.STALE]: 'stale',
  [RemoteFreshness.UNVERIFIABLE]: 'unreachable',
};

const RELATION: Partial<Record<RelationKind, Relation>> = {
  [RelationKind.SAME]: 'same',
  [RelationKind.AHEAD]: 'ahead',
  [RelationKind.BEHIND]: 'behind',
  [RelationKind.DIVERGED]: 'diverged',
};

/** How many hex digits of a commit id the panel shows. */
const SHORT_HASH = 7;

/** "+4 -2": the lines a unified diff adds and removes, its file headers apart. */
export function lineCounts(patch: string): string {
  let added = 0;
  let removed = 0;
  for (const line of patch.split('\n')) {
    if (line.startsWith('+++') || line.startsWith('---')) continue;
    if (line.startsWith('+')) added += 1;
    else if (line.startsWith('-')) removed += 1;
  }
  return `+${String(added)} -${String(removed)}`;
}

/**
 * The unified diff of each textual change, from a preparation's patch: the backend writes one
 * "diff --git" section per textual change, in the order of the changes.
 */
export function splitPatch(
  patch: string,
  changes: readonly Pick<Change, 'textual'>[],
): (string | undefined)[] {
  const sections = patch.split(/^(?=diff --git )/m).filter((s) => s.startsWith('diff --git '));
  let next = 0;
  return changes.map((c) => (c.textual ? sections[next++] : undefined));
}

/** A change's short summary when no patch says more: what happened to the file and its size. */
function sizeSummary(c: Change, kind: UiChangeKind): string {
  if (kind === 'added') return 'new';
  if (kind === 'deleted') return 'deleted';
  if (kind === 'renamed') return 'renamed';
  const delta = Number(c.toSize - c.fromSize);
  return delta === 0 ? 'changed' : `${delta > 0 ? '+' : ''}${String(delta)} B`;
}

/** One changed path as the panel lists it; a kind this client does not know shows as modified. */
export function changeFromWire(c: Change, patch?: string): VcsChange {
  const kind = KIND[c.kind] ?? 'modified';
  return {
    path: c.path,
    kind,
    ...(c.fromPath && { fromPath: c.fromPath }),
    summary: patch ? lineCounts(patch) : sizeSummary(c, kind),
    ...(patch && { patch }),
  };
}

/** One commit as the history lists it, with its first line and short id. */
export function commitFromWire(c: Commit, onGitHub: boolean): VcsCommit {
  return {
    hash: c.hash.slice(0, SHORT_HASH),
    message: c.message.split('\n')[0] ?? '',
    author: c.authorName,
    at: c.authoredAt ? timestampDate(c.authoredAt) : new Date(0),
    onGitHub,
  };
}

/** "owner/name". */
function repoName(r: RemoteRepository | undefined): string {
  return r ? `${r.owner}/${r.name}` : '';
}

/**
 * A remote operation recorded as pending that this backend is not sending now: its outcome is not
 * known until it is verified.
 */
function uncertainOf(r: RemoteStatus | undefined): Pick<VcsRemote, 'uncertain'> {
  if (r?.pending && !r.pushInFlight) return { uncertain: 'push' };
  if (r?.pendingPullRequest && !r.pullRequestInFlight) return { uncertain: 'pull request' };
  return {};
}

const PUSH_FOUND: Partial<Record<PushOutcome, string>> = {
  [PushOutcome.PUBLISHED]: 'The push reached GitHub.',
  [PushOutcome.NOT_PUBLISHED]: 'The push did not reach GitHub. Push again when ready.',
};

const PULL_REQUEST_FOUND: Partial<Record<GitHubPullRequestOutcome, string>> = {
  [GitHubPullRequestOutcome.CREATED]: 'GitHub has the pull request.',
  [GitHubPullRequestOutcome.REUSED]: 'GitHub has the pull request.',
  [GitHubPullRequestOutcome.NOT_CREATED]: 'GitHub has no such pull request. Open it again when ready.',
};

/**
 * The panel's view of a scenario's version control: the status, the branches and the selected
 * branch's history read together. The newest commits the publication lacks are marked "only
 * here"; a remote never verified keeps the freshness "unknown", which the panel says.
 */
export function vcsFromWire(
  scenario: string,
  s: VersionControlStatus,
  list: ListBranchesResponse | undefined,
  history: readonly Commit[],
): VcsView {
  const b = s.binding;
  if (!s.linked || !b)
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
      },
      revision: s.revision,
      binding: '',
      head: '',
      publicationHead: '',
    };
  const branch = b.workBranch || b.baseBranch;
  const r = s.remote;
  const github = b.remote;
  const pub = r?.publication;
  const known = pub?.known === true;
  // Never compared: the base's comparison stands in, as the history came from there.
  const unpublished = !github ? 0 : known ? pub.localOnly : r?.base?.known ? r.base.localOnly : 0;
  const freshness = FRESHNESS[r?.freshness ?? RemoteFreshness.UNSPECIFIED] ?? 'unknown';
  const checked = freshness === 'unreachable' ? r?.attemptedAt : r?.verifiedAt;
  const status: VcsStatus = {
    linked: true,
    scenario,
    branch,
    base: b.baseBranch,
    branches: (list?.branches ?? [{ name: branch }]).map((x) => ({
      name: x.name,
      role: x.name === b.baseBranch ? 'base' : 'work',
      // Only the selected branch's place on GitHub is known; the others read as local.
      onGitHub: x.name === branch && (r?.publicationHead ?? '') !== '',
      localOnly: x.name === branch && github ? unpublished : 0,
    })),
    changes: s.changes.map((c) => changeFromWire(c)),
    history: history.map((c, i) => commitFromWire(c, github !== undefined && i >= unpublished)),
    aheadOfBase: r?.base?.known ? r.base.localOnly : 0,
    ...(github && {
      remote: {
        repository: repoName(github.publication ?? github.base),
        freshness,
        ...(checked && { checkedAt: timestampDate(checked) }),
        relation: known ? (RELATION[pub.kind] ?? 'same') : 'same',
        ahead: known ? pub.localOnly : 0,
        behind: known ? pub.remoteOnly : 0,
        ...uncertainOf(r),
      },
    }),
  };
  return {
    status,
    revision: s.revision,
    binding: b.state,
    head: s.current?.hash ?? '',
    publicationHead: r?.publicationHead ?? '',
  };
}

/** A prepared commit as the review dialog shows it: each change with its own diff. */
export function preparationFromWire(p: WirePreparation): Preparation & SourcesChange {
  const patches = splitPatch(p.patch, p.changes);
  return {
    id: p.preparationId,
    branch: p.branch,
    changes: p.changes.map((c, i) => changeFromWire(c, patches[i])),
    revision: p.revision,
    // Materializing node types into src/nodes/ is a source change, not a replacement.
    replaced: false,
  };
}

/** "owner/name:branch" of one side of a pull request. */
function side(s: GitHubPullRequestSide | undefined): string {
  return s ? `${repoName(s.repository)}:${s.branch}` : '';
}

/** What a pull request would propose, as its dialog shows it. */
export function pullRequestFromWire(p: GitHubPullRequestPreview): PullRequestPreview {
  const blocked =
    p.blocked === VersionControlReason.UNSPECIFIED ? '' : p.blockedMessage || 'GitHub refuses it now.';
  return {
    account: p.account,
    head: side(p.head),
    base: side(p.base),
    commits: p.commits.length,
    files: p.changes.length,
    ...(blocked && { blocked }),
    ...(p.open && { open: { number: p.open.number, url: p.open.url, title: p.open.title } }),
    title: p.suggestedTitle,
    body: p.suggestedBody,
    confirm: { binding: p.bindingState, headSha: p.head?.sha ?? '', baseSha: p.base?.sha ?? '' },
  };
}

/** The reason a VersionControlError detail names, or UNSPECIFIED. */
export function vcsReason(e: unknown): VersionControlReason {
  if (!(e instanceof ConnectError)) return VersionControlReason.UNSPECIFIED;
  return e.findDetails(VersionControlErrorSchema)[0]?.reason ?? VersionControlReason.UNSPECIFIED;
}

/** Refusals that mean the reviewed commit no longer matches the scenario: review it again. */
const STALE = new Set([
  VersionControlReason.PREPARATION_STALE,
  VersionControlReason.PREPARATION_EXPIRED,
  VersionControlReason.HEAD_CHANGED,
  VersionControlReason.BINDING_CHANGED,
]);

/** Whether a refused commit is stale rather than wrong. */
export function commitIsStale(e: unknown): boolean {
  return (e instanceof ConnectError && e.code === Code.Aborted) || STALE.has(vcsReason(e));
}

/** The client the calls use; tests pass a stand-in. */
export type VcsClient = Pick<
  Client<typeof VersionControlService>,
  | 'getStatus'
  | 'diffFile'
  | 'listBranches'
  | 'getHistory'
  | 'switchBranch'
  | 'createBranch'
  | 'fetchRemote'
  | 'pull'
  | 'previewPush'
  | 'push'
  | 'prepareCommit'
  | 'commit'
  | 'linkScenario'
  | 'linkRemoteScenario'
  | 'previewGitHubPullRequest'
  | 'createGitHubPullRequest'
  | 'inspectRepository'
  | 'listRepositoryScenarios'
  | 'inspectRemoteRepository'
  | 'listRemoteScenarios'
  | 'reconcilePush'
  | 'reconcileGitHubPullRequest'
>;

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
        return { path: r.path, head: r.head, branches: r.branches.map((b) => b.name) };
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
          const repo = r.repository;
          return {
            owner: repo?.identity?.owner ?? owner,
            name: repo?.identity?.name ?? name,
            defaultBranch: repo?.defaultBranch ?? '',
            branches: r.branches.map((b) => b.name),
            canPush: repo?.canPush === true,
          };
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
 * `revisions`, shared with the editor's other views, so the canvas's next save does not conflict
 * with a commit's materialization or a link; remote calls carry the GitHub session's CSRF token.
 */
export function scenarioVcsApi(
  scenarioId: string,
  revisions: SourceRevisions,
  client: VcsClient = vcsClient,
): VcsCalls {
  /** Runs a write at the newest revision of the view's, with the change it made to the sources. */
  const write = async (
    view: VcsView,
    run: (expectedRevision: string) => Promise<{ revision: string; sourcesReplaced?: boolean }>,
  ): Promise<SourcesChange> => {
    let replaced = false;
    try {
      const revision = await revisions.write(view.revision, async (expected) => {
        const r = await run(expected);
        replaced = r.sourcesReplaced === true;
        return r.revision;
      });
      return { revision, replaced };
    } catch (e) {
      throw toApiError(e);
    }
  };
  const head = { scenarioId };
  return {
    load: () =>
      call(async () => {
        const status = await client.getStatus(head);
        if (!status.linked) return vcsFromWire(scenarioId, status, undefined, []);
        const [list, history] = await Promise.all([client.listBranches(head), client.getHistory(head)]);
        return vcsFromWire(scenarioId, status, list, history.commits);
      }),
    diffFile: (path) =>
      call(async () => {
        const { change } = await client.diffFile({ ...head, path });
        return change && changeFromWire(change, change.patch || undefined);
      }),
    switchBranch: (view, name) =>
      write(view, (expectedRevision) =>
        client.switchBranch({ ...head, expectedRevision, expectedBinding: view.binding, name }),
      ),
    createBranch: (view, name) =>
      write(view, (expectedRevision) =>
        client.createBranch({
          ...head,
          expectedRevision,
          expectedBinding: view.binding,
          name,
          origin: BranchOrigin.CURRENT,
        }),
      ),
    fetch: () =>
      call(() =>
        withSession(async (headers) => {
          await client.fetchRemote(head, { headers });
        }),
      ),
    reconcile: () =>
      call(() =>
        withSession(async (headers) => {
          const push = await client.reconcilePush(head, { headers });
          const found = PUSH_FOUND[push.outcome];
          if (found) return found;
          const pr = await client.reconcileGitHubPullRequest(head, { headers });
          return PULL_REQUEST_FOUND[pr.outcome] ?? 'Nothing was waiting to be checked.';
        }),
      ),
    pull: (view) =>
      write(view, (expectedRevision) =>
        client.pull({
          ...head,
          expectedRevision,
          expectedBinding: view.binding,
          expectedHead: view.head,
          expectedTarget: view.publicationHead,
        }),
      ),
    push: (view) =>
      call(() =>
        withSession(async (headers) => {
          // The push sends exactly what a fresh preview shows, or nothing.
          const preview = await client.previewPush(head, { headers });
          if (preview.blocked !== VersionControlReason.UNSPECIFIED)
            throw new Error(preview.blockedMessage || 'GitHub refuses this push now.');
          await client.push(
            {
              ...head,
              expectedBinding: view.binding,
              expectedLocalHead: preview.localHead,
              expectedRemoteHead: preview.remoteHead,
            },
            { headers },
          );
        }),
      ),
    prepare: async (view, includeSecrets) => {
      let prepared: WirePreparation | undefined;
      await write(view, async (expectedRevision) => {
        prepared = await client.prepareCommit({
          ...head,
          expectedRevision,
          expectedBinding: view.binding,
          includeSecrets,
        });
        return prepared;
      });
      if (!prepared) throw new Error('The backend prepared no commit.');
      return { ...preparationFromWire(prepared), ...(includeSecrets && { includeSecrets }) };
    },
    commit: async (preparationId, message): Promise<CommitResult> => {
      try {
        await client.commit({ ...head, preparationId, message });
        return 'committed';
      } catch (e) {
        if (commitIsStale(e)) return 'stale';
        throw toApiError(e);
      }
    },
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
              baseSha: confirm.baseSha,
              title: text.title,
              body: text.body,
            },
            { headers },
          );
          if (!r.pullRequest) throw new Error('GitHub did not report the pull request.');
          return {
            number: r.pullRequest.number,
            url: r.pullRequest.url,
            reused: r.outcome === GitHubPullRequestOutcome.REUSED,
          };
        }),
      ),
    browse: repositoryBrowse(client),
  };
}
