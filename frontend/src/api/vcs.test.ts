import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it, vi } from 'vitest';
import { GetConfigResponseSchema, PutConfigResponseSchema } from './generated/heracles/v1/control_pb';
import {
  ChangeKind,
  ChangeSchema,
  CommitResponseSchema,
  CommitSchema,
  GitHubPullRequestPreviewSchema,
  PreparationSchema,
  RemoteFreshness,
  RemovalReportSchema,
  PushResponseSchema,
  SwitchBranchResponseSchema,
  UnlinkScenarioResponseSchema,
  UpdateBranchResponseSchema,
  VersionControlErrorSchema,
  VersionControlReason,
  VersionControlStatusSchema,
} from './generated/heracles/v1/vcs_pb';
import { SourceRevisions } from './sourceRevisions';
import {
  changeFromWire,
  commitIsStale,
  lineCounts,
  pullRequestFromWire,
  scenarioVcsApi,
  unlinkFromWire,
  vcsFromWire,
  type AuthorClient,
  type VcsClient,
} from './vcs';

const AT = new Date('2026-12-15T10:00:00Z');
const PATCH_A =
  'diff --git a/src/a.py b/src/a.py\n--- a/src/a.py\n+++ b/src/a.py\n@@ -1 +1,2 @@\n-x = 1\n+x = 2\n+y = 3\n';

const commit = (hash: string, message: string, published = false) =>
  create(CommitSchema, { hash, message, authorName: 'Octo', authoredAt: timestampFromDate(AT), published });

describe('lineCounts', () => {
  it('counts added and removed lines, not the file headers', () => {
    expect(lineCounts(PATCH_A)).toBe('+2 -1');
  });

  it('counts lines that look like a file header, such as SQL comments', () => {
    const patch = '--- a/src/a.sql\n+++ b/src/a.sql\n@@ -1,2 +1,2 @@\n--- old note\n-x\n+++ y\n z\n';
    expect(lineCounts(patch)).toBe('+1 -2');
  });
});

describe('changeFromWire', () => {
  it('summarizes a change by its patch when there is one, by its kind or size otherwise', () => {
    const c = { path: 'a.py', kind: ChangeKind.MODIFIED, fromSize: 10n, toSize: 14n };
    expect(changeFromWire(create(ChangeSchema, { ...c, patch: PATCH_A }))).toEqual({
      path: 'a.py',
      kind: 'modified',
      summary: '+2 -1',
      patch: PATCH_A,
    });
    expect(changeFromWire(create(ChangeSchema, { ...c, noPatch: 'too-large' }))).toEqual({
      path: 'a.py',
      kind: 'modified',
      summary: '+4 B',
      noPatch: 'too-large',
    });
    expect(changeFromWire(create(ChangeSchema, { path: 'n', kind: ChangeKind.ADDED })).summary).toBe('new');
  });

  it('shows a kind it does not know as modified', () => {
    expect(changeFromWire(create(ChangeSchema, { path: 'x', kind: ChangeKind.UNSPECIFIED })).kind).toBe(
      'modified',
    );
  });
});

describe('vcsFromWire', () => {
  it('reads an unlinked scenario as not linked, with its revision', () => {
    const v = vcsFromWire('lab', create(VersionControlStatusSchema, { revision: 'r1' }));
    expect(v.status.linked).toBe(false);
    expect(v.status.scenario).toBe('lab');
    expect(v.revision).toBe('r1');
  });

  it('maps a work branch on GitHub: unpublished commits, the relation, the preconditions', () => {
    const status = create(VersionControlStatusSchema, {
      revision: 'r7',
      binding: {
        baseBranch: 'main',
        workBranch: 'tune',
        state: 'b3',
        remote: { owner: 'octo', name: 'labs' },
      },
      current: { hash: 'h2' },
      changes: [{ path: 'scenario.yaml', kind: ChangeKind.MODIFIED, fromSize: 5n, toSize: 5n }],
      remote: {
        freshness: RemoteFreshness.CURRENT,
        verifiedAt: timestampFromDate(AT),
        branch: { localOnly: 1 },
        base: { localOnly: 2, remoteOnly: 3 },
      },
      branches: [{ name: 'main', onGithub: true }, { name: 'other', onGithub: true }, { name: 'tune' }],
      // A merge lists a published commit between two that are not.
      history: [
        commit('0123456789abcdef', 'Merge the valve\n\nLonger text.'),
        commit('h1', 'one', true),
        commit('h2', 'two'),
      ],
      historyMore: true,
    });
    const v = vcsFromWire('lab', status);
    expect(v).toMatchObject({ revision: 'r7', binding: 'b3', head: 'h2' });
    expect(v.status).toMatchObject({
      linked: true,
      branch: 'tune',
      base: 'main',
      aheadOfBase: 2,
      behindBase: 3,
      remote: {
        repository: 'octo/labs',
        freshness: 'current',
        checkedAt: AT,
        relation: 'ahead',
        ahead: 1,
        behind: 0,
      },
    });
    expect(v.status.branches).toEqual([
      { name: 'main', role: 'base', onGitHub: true, localOnly: 0 },
      { name: 'other', role: 'work', onGitHub: true, localOnly: 0 },
      { name: 'tune', role: 'work', onGitHub: false, localOnly: 1 },
    ]);
    expect(v.status.history.map((c) => c.onGitHub)).toEqual([false, true, false]);
    expect(v.status.history[0]).toEqual({
      hash: '0123456',
      message: 'Merge the valve',
      author: 'Octo',
      at: AT,
      onGitHub: false,
    });
    expect(v.status.historyMore).toBe(true);
    expect(v.status.changes).toEqual([{ path: 'scenario.yaml', kind: 'modified', summary: 'changed' }]);
  });

  it('tells how the branch and its copy on GitHub compare, by what each lacks', () => {
    const relation = (remote: { branch?: { localOnly?: number; remoteOnly?: number } }) =>
      vcsFromWire(
        'lab',
        create(VersionControlStatusSchema, {
          binding: { baseBranch: 'main', workBranch: 'tune', remote: { owner: 'o', name: 'r' } },
          remote: { ...remote, base: { localOnly: 4, remoteOnly: 9 } },
        }),
      ).status.remote;
    expect(relation({ branch: {} })).toMatchObject({ relation: 'same', ahead: 0, behind: 0 });
    expect(relation({ branch: { remoteOnly: 2 } })).toMatchObject({ relation: 'behind', behind: 2 });
    expect(relation({ branch: { localOnly: 1, remoteOnly: 2 } })?.relation).toBe('diverged');
    // GitHub has no copy: all that the base lacks is to publish, and nothing is to pull.
    expect(relation({})).toMatchObject({ relation: 'ahead', ahead: 4, behind: 0 });
  });

  it('keeps a remote never verified as unknown, and when GitHub failed, the time of the try', () => {
    const base = {
      binding: { baseBranch: 'main', remote: { owner: 'o', name: 'r' } },
    };
    const never = vcsFromWire('lab', create(VersionControlStatusSchema, base));
    expect(never.status.remote).toMatchObject({ repository: 'o/r', freshness: 'unknown', relation: 'same' });
    expect(never.status.branch).toBe('main');
    const failed = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, {
        ...base,
        remote: { freshness: RemoteFreshness.UNVERIFIABLE, failedAt: timestampFromDate(AT) },
      }),
    );
    expect(failed.status.remote).toMatchObject({ freshness: 'failed', checkedAt: AT });
  });

  it('has no remote and marks nothing as on GitHub for a local repository', () => {
    const v = vcsFromWire(
      'lab',
      create(VersionControlStatusSchema, {
        binding: { baseBranch: 'main' },
        history: [commit('h1', 'one', true)],
      }),
    );
    expect(v.status.remote).toBeUndefined();
    expect(v.status.history[0]?.onGitHub).toBe(false);
  });
});

describe('unlinkFromWire', () => {
  it('names the branches with commits only here, and why an unlink must wait', () => {
    const branches = [{ name: 'main' }, { name: 'tune', unpublished: 2 }, { name: 'x', unpublished: 1 }];
    expect(unlinkFromWire(create(RemovalReportSchema, { revision: 'r1', branches }))).toEqual({
      revision: 'r1',
      onlyHere: ['tune: 2 commits', 'x: 1 commit'],
    });
    const other = unlinkFromWire(create(RemovalReportSchema, { remotePending: true, storageDamaged: true }));
    expect(other.refusal).toMatch(/being sent/);
    expect(other.damaged).toBe(true);
  });
});

describe('pullRequestFromWire', () => {
  it('maps the pair, the counts, the open pull request and what Create confirms', () => {
    const p = pullRequestFromWire(
      create(GitHubPullRequestPreviewSchema, {
        account: 'octo',
        binding: {
          baseBranch: 'main',
          workBranch: 'tune',
          state: 'b3',
          remote: { owner: 'octo', name: 'labs' },
        },
        headSha: 'hs',
        commits: 2,
        files: 1,
        open: { number: 4, url: 'https://github.com/octo/labs/pull/4', title: 'Earlier' },
        suggestedTitle: 'Tune',
        suggestedBody: 'Body',
      }),
    );
    expect(p).toEqual({
      account: 'octo',
      head: 'octo/labs:tune',
      base: 'octo/labs:main',
      commits: 2,
      files: 1,
      open: { number: 4, url: 'https://github.com/octo/labs/pull/4', title: 'Earlier' },
      title: 'Tune',
      body: 'Body',
      confirm: { binding: 'b3', headSha: 'hs' },
    });
  });

  it('says why a pull request is blocked', () => {
    const p = pullRequestFromWire(create(GitHubPullRequestPreviewSchema, { blocked: 'Push first.' }));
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
  /** The view of a linked scenario at r1. */
  const view = vcsFromWire(
    'lab',
    create(VersionControlStatusSchema, { revision: 'r1', binding: { baseBranch: 'main', state: 'b1' } }),
  );
  const settings = (values: Record<string, string>): AuthorClient => ({
    getConfig: vi.fn(() =>
      Promise.resolve(create(GetConfigResponseSchema, { config: { saved: { values } } })),
    ),
    putConfig: vi.fn(() => Promise.resolve(create(PutConfigResponseSchema))),
  });

  it('shows a scenario whose Git storage is damaged, and rejects any other refusal', async () => {
    const refused = (reason: VersionControlReason) =>
      standIn({
        getStatus: () =>
          Promise.reject(
            new ConnectError('refused', Code.FailedPrecondition, undefined, [
              { desc: VersionControlErrorSchema, value: { reason } },
            ]),
          ),
      });
    const load = (client: VcsClient) => scenarioVcsApi('lab', new SourceRevisions(), client).load();
    for (const reason of [VersionControlReason.REPOSITORY_MISSING, VersionControlReason.RECOVERY_NEEDED])
      expect((await load(refused(reason))).status).toMatchObject({ linked: false, damaged: 'refused' });
    await expect(load(refused(VersionControlReason.LIMIT_EXCEEDED))).rejects.toMatchObject({
      failure: 'refused',
    });
  });

  it('prepares at the newest revision this tab wrote, with the author the settings name', async () => {
    const revisions = new SourceRevisions();
    await revisions.write('r1', () => Promise.resolve('r2'));
    const prepareCommit = vi.fn(() =>
      Promise.resolve(
        create(PreparationSchema, {
          preparationId: 'p1',
          branch: 'main',
          changes: [{ path: 'a.py', kind: ChangeKind.MODIFIED, patch: PATCH_A }],
        }),
      ),
    );
    const api = scenarioVcsApi(
      'lab',
      revisions,
      standIn({ prepareCommit }),
      settings({ 'vcs.author_name': 'Ada', 'vcs.author_email': '  ' }),
    );
    expect(await api.prepare(view, false)).toEqual({
      id: 'p1',
      branch: 'main',
      changes: [{ path: 'a.py', kind: 'modified', summary: '+2 -1', patch: PATCH_A }],
      author: { name: 'Ada', email: '' },
    });
    expect(prepareCommit).toHaveBeenCalledWith({
      scenarioId: 'lab',
      expectedRevision: 'r2',
      expectedBinding: 'b1',
      includeSecrets: false,
    });
    expect(revisions.latest('r1')).toBe('r2');
    const clear = await api.prepare(view, true);
    expect(prepareCommit).toHaveBeenLastCalledWith(expect.objectContaining({ includeSecrets: true }));
    expect(clear.includeSecrets).toBe(true);
  });

  it('saves the author asked for before it commits, and none when there is one', async () => {
    const order: string[] = [];
    const config = settings({});
    vi.mocked(config.putConfig).mockImplementation(() => {
      order.push('author');
      return Promise.resolve(create(PutConfigResponseSchema));
    });
    const commitCall = vi.fn(() => {
      order.push('commit');
      return Promise.resolve(create(CommitResponseSchema));
    });
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ commit: commitCall }), config);
    await api.commit('p1', 'msg', { name: 'Ada', email: 'ada@example.org' });
    expect(order).toEqual(['author', 'commit']);
    expect(config.putConfig).toHaveBeenCalledWith({
      updates: { 'vcs.author_name': 'Ada', 'vcs.author_email': 'ada@example.org' },
    });
    await api.commit('p2', 'msg');
    expect(config.putConfig).toHaveBeenCalledTimes(1);
  });

  it('unlinks at the revision checked', async () => {
    const unlinkScenario = vi.fn(() => Promise.resolve(create(UnlinkScenarioResponseSchema)));
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ unlinkScenario }));
    await api.unlink('r5');
    expect(unlinkScenario).toHaveBeenCalledWith({ scenarioId: 'lab', expectedRevision: 'r5' });
  });

  it('pushes the head the user reviewed, not one read since', async () => {
    const push = vi.fn(() => Promise.resolve(create(PushResponseSchema)));
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ push }));
    await api.push({ ...view, head: 'h1' });
    expect(push).toHaveBeenCalledWith(
      { scenarioId: 'lab', expectedBinding: 'b1', expectedHead: 'h1' },
      expect.anything(),
    );
  });

  it('updates from the branch asked for, and tells whether the sources changed', async () => {
    const updateBranch = vi
      .fn()
      .mockResolvedValueOnce(create(UpdateBranchResponseSchema, { revision: 'r2', sourcesReplaced: true }))
      .mockResolvedValueOnce(create(UpdateBranchResponseSchema, { revision: 'r2' }));
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ updateBranch }));
    await expect(api.update(view, 'main')).resolves.toEqual({ revision: 'r2', replaced: true });
    expect(updateBranch).toHaveBeenCalledWith({
      scenarioId: 'lab',
      expectedRevision: 'r1',
      expectedBinding: 'b1',
      sourceBranch: 'main',
    });
    await expect(api.update(view, 'main')).resolves.toEqual({ revision: 'r2', replaced: false });
  });

  it('lets no write of the replaced sources land on the ones a switch brought', async () => {
    for (const [sourcesReplaced, expected] of [
      [true, 'r1'],
      [false, 'r2'],
    ] as const) {
      const revisions = new SourceRevisions();
      const updateBranch = vi.fn().mockResolvedValue({ revision: 'r2', sourcesReplaced });
      const api = scenarioVcsApi('lab', revisions, standIn({ updateBranch }));
      const update = api.update({ ...view, revision: 'r1' }, 'main');
      // The canvas, edited meanwhile: its save waits in line, and conflicts when the sources are others.
      const save = vi.fn((at: string) => Promise.resolve(`${at}+`));
      const saved = revisions.write('r1', save);
      await Promise.all([update, saved]);
      expect(save).toHaveBeenCalledExactlyOnceWith(expected);
    }
  });

  it('reports a branch switch that replaced the sources', async () => {
    const switchBranch = vi.fn(() => Promise.resolve(create(SwitchBranchResponseSchema, { revision: 'r2' })));
    const api = scenarioVcsApi('lab', new SourceRevisions(), standIn({ switchBranch }));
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
