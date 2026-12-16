import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it, vi } from 'vitest';
import {
  ChangeKind,
  ChangeSchema,
  CommitSchema,
  GitHubPullRequestOutcome,
  GitHubPullRequestPreviewSchema,
  GitHubPullRequestResultSchema,
  ListBranchesResponseSchema,
  PreparationSchema,
  PushOutcome,
  PushResponseSchema,
  RelationKind,
  RemoteFreshness,
  VersionControlErrorSchema,
  VersionControlReason,
  VersionControlStatusSchema,
} from './generated/heracles/v1/vcs_pb';
import { SourceRevisions } from './sourceRevisions';
import {
  changeFromWire,
  commitFromWire,
  commitIsStale,
  lineCounts,
  preparationFromWire,
  pullRequestFromWire,
  scenarioVcsApi,
  splitPatch,
  vcsFromWire,
  type VcsClient,
} from './vcs';

const AT = new Date('2026-12-15T10:00:00Z');
const PATCH_A =
  'diff --git a/src/a.py b/src/a.py\n--- a/src/a.py\n+++ b/src/a.py\n@@ -1 +1,2 @@\n-x = 1\n+x = 2\n+y = 3\n';
const PATCH_C = 'diff --git a/src/c.st b/src/c.st\n--- /dev/null\n+++ b/src/c.st\n@@ -0,0 +1 @@\n+PROGRAM\n';

const commit = (hash: string, message: string) =>
  create(CommitSchema, { hash, message, authorName: 'Octo', authoredAt: timestampFromDate(AT) });

describe('lineCounts and splitPatch', () => {
  it('counts added and removed lines, not the file headers', () => {
    expect(lineCounts(PATCH_A)).toBe('+2 -1');
  });

  it('gives each textual change its own section, in order, and none to a binary one', () => {
    const parts = splitPatch(PATCH_A + PATCH_C, [{ textual: true }, { textual: false }, { textual: true }]);
    expect(parts).toEqual([PATCH_A, undefined, PATCH_C]);
  });

  it('leaves the changes past a truncated patch without a diff', () => {
    expect(splitPatch(PATCH_A, [{ textual: true }, { textual: true }])).toEqual([PATCH_A, undefined]);
  });
});

describe('changeFromWire', () => {
  it('summarizes a change by its patch when there is one, by its kind or size otherwise', () => {
    const c = create(ChangeSchema, { path: 'a.py', kind: ChangeKind.MODIFIED, fromSize: 10n, toSize: 14n });
    expect(changeFromWire(c, PATCH_A)).toEqual({
      path: 'a.py',
      kind: 'modified',
      summary: '+2 -1',
      patch: PATCH_A,
    });
    expect(changeFromWire(c).summary).toBe('+4 B');
    expect(changeFromWire(create(ChangeSchema, { path: 'n', kind: ChangeKind.ADDED })).summary).toBe('new');
    expect(
      changeFromWire(create(ChangeSchema, { path: 'b', kind: ChangeKind.RENAMED, fromPath: 'a' })),
    ).toEqual({ path: 'b', kind: 'renamed', fromPath: 'a', summary: 'renamed' });
  });

  it('shows a kind it does not know as modified', () => {
    expect(changeFromWire(create(ChangeSchema, { path: 'x', kind: ChangeKind.UNSPECIFIED })).kind).toBe(
      'modified',
    );
  });
});

describe('commitFromWire', () => {
  it('keeps the first line of the message and a short id', () => {
    expect(commitFromWire(commit('0123456789abcdef', 'Tune the valve\n\nLonger text.'), true)).toEqual({
      hash: '0123456',
      message: 'Tune the valve',
      author: 'Octo',
      at: AT,
      onGitHub: true,
    });
  });
});

describe('vcsFromWire', () => {
  it('reads an unlinked scenario as not linked, with its revision', () => {
    const v = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, { revision: 'r1', linked: false }),
      undefined,
      [],
    );
    expect(v.status.linked).toBe(false);
    expect(v.status.scenario).toBe('lab');
    expect(v.revision).toBe('r1');
  });

  it('maps a work branch on GitHub: unpublished commits, the relation, the preconditions', () => {
    const status = create(VersionControlStatusSchema, {
      revision: 'r7',
      linked: true,
      binding: {
        baseBranch: 'main',
        workBranch: 'tune',
        state: 'b3',
        remote: { base: { owner: 'octo', name: 'labs' }, publication: { owner: 'me', name: 'labs' } },
      },
      current: { hash: 'h2' },
      changes: [{ path: 'scenario.yaml', kind: ChangeKind.MODIFIED, fromSize: 5n, toSize: 5n }],
      remote: {
        publicationHead: 'h1',
        freshness: RemoteFreshness.CURRENT,
        verifiedAt: timestampFromDate(AT),
        publication: { known: true, kind: RelationKind.AHEAD, localOnly: 1 },
        base: { known: true, kind: RelationKind.AHEAD, localOnly: 2 },
      },
    });
    const list = create(ListBranchesResponseSchema, {
      branches: [{ name: 'main' }, { name: 'tune' }],
      baseBranch: 'main',
      workBranch: 'tune',
    });
    const v = vcsFromWire('lab', status, list, [commit('h2', 'two'), commit('h1', 'one')]);
    expect(v).toMatchObject({ revision: 'r7', binding: 'b3', head: 'h2', publicationHead: 'h1' });
    expect(v.status).toMatchObject({
      linked: true,
      branch: 'tune',
      base: 'main',
      aheadOfBase: 2,
      remote: {
        repository: 'me/labs',
        freshness: 'current',
        checkedAt: AT,
        relation: 'ahead',
        ahead: 1,
        behind: 0,
      },
    });
    expect(v.status.branches).toEqual([
      { name: 'main', role: 'base', onGitHub: false, localOnly: 0 },
      { name: 'tune', role: 'work', onGitHub: true, localOnly: 1 },
    ]);
    expect(v.status.history.map((c) => c.onGitHub)).toEqual([false, true]);
    expect(v.status.changes).toEqual([{ path: 'scenario.yaml', kind: 'modified', summary: 'changed' }]);
  });

  it('keeps a remote never verified as unknown, and when GitHub failed, the time of the try', () => {
    const base = {
      linked: true,
      binding: { baseBranch: 'main', remote: { base: { owner: 'o', name: 'r' } } },
    };
    const never = vcsFromWire('lab', create(VersionControlStatusSchema, base), undefined, []);
    expect(never.status.remote).toMatchObject({ repository: 'o/r', freshness: 'unknown', relation: 'same' });
    expect(never.status.branch).toBe('main');
    const failed = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, {
        ...base,
        remote: { freshness: RemoteFreshness.UNVERIFIABLE, attemptedAt: timestampFromDate(AT) },
      }),
      undefined,
      [],
    );
    expect(failed.status.remote).toMatchObject({ freshness: 'unreachable', checkedAt: AT });
  });

  it('has no remote and marks nothing as on GitHub for a local repository', () => {
    const v = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, { linked: true, binding: { baseBranch: 'main' } }),
      undefined,
      [commit('h1', 'one')],
    );
    expect(v.status.remote).toBeUndefined();
    expect(v.status.history[0]?.onGitHub).toBe(false);
  });
});

describe('preparationFromWire', () => {
  it('gives each change its diff and keeps the revision to adopt', () => {
    const p = preparationFromWire(
      create(PreparationSchema, {
        preparationId: 'p1',
        revision: 'r8',
        branch: 'tune',
        changes: [
          { path: 'a.py', kind: ChangeKind.MODIFIED, textual: true },
          { path: 'img.png', kind: ChangeKind.ADDED, textual: false },
        ],
        patch: PATCH_A,
      }),
    );
    expect(p).toEqual({
      id: 'p1',
      branch: 'tune',
      revision: 'r8',
      replaced: false,
      changes: [
        { path: 'a.py', kind: 'modified', summary: '+2 -1', patch: PATCH_A },
        { path: 'img.png', kind: 'added', summary: 'new' },
      ],
    });
  });
});

describe('pullRequestFromWire', () => {
  it('maps the pair, the counts, the open pull request and what Create confirms', () => {
    const p = pullRequestFromWire(
      create(GitHubPullRequestPreviewSchema, {
        account: 'octo',
        head: { repository: { owner: 'me', name: 'labs' }, branch: 'tune', sha: 'hs' },
        base: { repository: { owner: 'octo', name: 'labs' }, branch: 'main', sha: 'bs' },
        commits: [{ hash: 'a' }, { hash: 'b' }],
        changes: [{ path: 'x' }],
        open: { number: 4, url: 'https://github.com/octo/labs/pull/4', title: 'Earlier' },
        suggestedTitle: 'Tune',
        suggestedBody: 'Body',
        bindingState: 'b3',
      }),
    );
    expect(p).toEqual({
      account: 'octo',
      head: 'me/labs:tune',
      base: 'octo/labs:main',
      commits: 2,
      files: 1,
      open: { number: 4, url: 'https://github.com/octo/labs/pull/4', title: 'Earlier' },
      title: 'Tune',
      body: 'Body',
      confirm: { binding: 'b3', headSha: 'hs', baseSha: 'bs' },
    });
  });

  it('says why a pull request is blocked', () => {
    const p = pullRequestFromWire(
      create(GitHubPullRequestPreviewSchema, {
        blocked: VersionControlReason.HEAD_NOT_PUBLISHED,
        blockedMessage: 'Push first.',
      }),
    );
    expect(p.blocked).toBe('Push first.');
  });
});

describe('commitIsStale', () => {
  const refusal = (code: Code, reason: VersionControlReason) =>
    new ConnectError('refused', code, undefined, [{ desc: VersionControlErrorSchema, value: { reason } }]);

  it('reads a moved preparation, head or binding as stale', () => {
    expect(commitIsStale(refusal(Code.FailedPrecondition, VersionControlReason.PREPARATION_EXPIRED))).toBe(
      true,
    );
    expect(commitIsStale(refusal(Code.Aborted, VersionControlReason.HEAD_CHANGED))).toBe(true);
  });

  it('reads any other refusal as a failure', () => {
    expect(commitIsStale(refusal(Code.InvalidArgument, VersionControlReason.AUTHOR_REQUIRED))).toBe(false);
    expect(commitIsStale(new Error('x'))).toBe(false);
  });
});

/** A client whose every method fails unless the test gives it. */
function standIn(methods: Partial<VcsClient>): VcsClient {
  return new Proxy(methods, {
    get: (target, key: string) =>
      (target as Record<string, unknown>)[key] ?? (() => Promise.reject(new Error(`no stand-in for ${key}`))),
  }) as VcsClient;
}

describe('scenarioVcsApi', () => {
  it('reads the status, branches and history of a linked scenario together', async () => {
    const client = standIn({
      getStatus: vi.fn(() =>
        Promise.resolve(
          create(VersionControlStatusSchema, {
            revision: 'r1',
            linked: true,
            binding: { baseBranch: 'main' },
          }),
        ),
      ),
      listBranches: vi.fn(() =>
        Promise.resolve(create(ListBranchesResponseSchema, { branches: [{ name: 'main' }] })),
      ),
      getHistory: vi.fn(() =>
        Promise.resolve({
          $typeName: 'heracles.v1.GetHistoryResponse' as const,
          commits: [commit('h1', 'one')],
        }),
      ),
    });
    const v = await scenarioVcsApi('lab', new SourceRevisions(), client).load();
    expect(v.status.history).toHaveLength(1);
    expect(client.getHistory).toHaveBeenCalledWith({ scenarioId: 'lab' });
  });

  it('marks a pending push or pull request this backend is not sending as uncertain', () => {
    const remote = (r: object) =>
      vcsFromWire(
        'lab',
        create(VersionControlStatusSchema, {
          linked: true,
          binding: { baseBranch: 'main', remote: { base: { owner: 'o', name: 'n' } } },
          remote: r,
        }),
        undefined,
        [],
      ).status.remote?.uncertain;
    expect(remote({ pending: { branch: 'main', uncertain: true } })).toBe('push');
    expect(remote({ pending: { branch: 'main' }, pushInFlight: true })).toBeUndefined();
    expect(remote({ pendingPullRequest: { title: 't' } })).toBe('pull request');
    expect(remote({})).toBeUndefined();
  });

  it('verifies the push first, then a pull request, and says what GitHub has', async () => {
    const reconcilePush = vi.fn(() =>
      Promise.resolve(create(PushResponseSchema, { outcome: PushOutcome.NOTHING_PENDING })),
    );
    const reconcileGitHubPullRequest = vi.fn(() =>
      Promise.resolve(
        create(GitHubPullRequestResultSchema, { outcome: GitHubPullRequestOutcome.NOT_CREATED }),
      ),
    );
    const api = scenarioVcsApi(
      'lab',
      new SourceRevisions(),
      standIn({ reconcilePush, reconcileGitHubPullRequest }),
    );
    expect(await api.reconcile()).toBe('GitHub has no such pull request. Open it again when ready.');
    reconcilePush.mockResolvedValueOnce(create(PushResponseSchema, { outcome: PushOutcome.PUBLISHED }));
    expect(await api.reconcile()).toBe('The push reached GitHub.');
    expect(reconcileGitHubPullRequest).toHaveBeenCalledOnce();
  });

  it('reads only the status of an unlinked scenario', async () => {
    const client = standIn({
      getStatus: () => Promise.resolve(create(VersionControlStatusSchema, { revision: 'r1' })),
    });
    expect((await scenarioVcsApi('lab', new SourceRevisions(), client).load()).status.linked).toBe(false);
  });

  it('prepares at the newest revision this tab wrote, and records the one it produced', async () => {
    const revisions = new SourceRevisions();
    await revisions.write('r1', () => Promise.resolve('r2'));
    const prepareCommit = vi.fn(() =>
      Promise.resolve(create(PreparationSchema, { preparationId: 'p1', revision: 'r3', branch: 'main' })),
    );
    const api = scenarioVcsApi('lab', revisions, standIn({ prepareCommit }));
    const view = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, {
        revision: 'r1',
        linked: true,
        binding: { baseBranch: 'main', state: 'b1' },
      }),
      undefined,
      [],
    );
    const p = await api.prepare(view, false);
    expect(prepareCommit).toHaveBeenCalledWith({
      scenarioId: 'lab',
      expectedRevision: 'r2',
      expectedBinding: 'b1',
      includeSecrets: false,
    });
    expect(p).toMatchObject({ id: 'p1', revision: 'r3', replaced: false });
    expect(p.includeSecrets).toBeUndefined();
    expect(revisions.latest('r1')).toBe('r3');
    const clear = await api.prepare(view, true);
    expect(prepareCommit).toHaveBeenLastCalledWith(expect.objectContaining({ includeSecrets: true }));
    expect(clear.includeSecrets).toBe(true);
  });

  it('reports a branch switch that replaced the sources', async () => {
    const switchBranch = vi.fn(() =>
      Promise.resolve({
        $typeName: 'heracles.v1.BranchResponse' as const,
        revision: 'r2',
        sourcesReplaced: true,
      }),
    );
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ switchBranch }));
    const view = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, {
        revision: 'r1',
        linked: true,
        binding: { baseBranch: 'main', state: 'b1' },
      }),
      undefined,
      [],
    );
    await expect(api.switchBranch(view, 'tune')).resolves.toEqual({ revision: 'r2', replaced: true });
    expect(switchBranch).toHaveBeenCalledWith({
      scenarioId: 'lab',
      expectedRevision: 'r1',
      expectedBinding: 'b1',
      name: 'tune',
    });
  });

  it('returns stale for a commit whose preparation moved, and rejects any other refusal', async () => {
    const stale = new ConnectError('moved', Code.Aborted);
    const wrong = new ConnectError('no author', Code.InvalidArgument);
    const commitCall = vi.fn().mockRejectedValueOnce(stale).mockRejectedValueOnce(wrong);
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ commit: commitCall }));
    await expect(api.commit('p1', 'msg')).resolves.toBe('stale');
    await expect(api.commit('p1', 'msg')).rejects.toMatchObject({ failure: 'invalid' });
  });
});
