import { expect, test } from '@playwright/test';
import { standInBackend } from './backend';

const PATCH =
  'diff --git a/src/files/plc/plant.py b/src/files/plc/plant.py\n--- a/src/files/plc/plant.py\n+++ b/src/files/plc/plant.py\n@@ -1 +1 @@\n-INFLOW = 0.02\n+INFLOW = 0.025\n';

/** A scenario on its work branch "tune", one file changed, published to GitHub. */
const LINKED = {
  'GitHubService/GetSession': {
    session: {
      epoch: 'e1',
      stateVersion: '1',
      integration: { state: 'GIT_HUB_INTEGRATION_STATE_READY' },
      status: 'GIT_HUB_AUTH_STATUS_AUTHORIZED',
      account: { login: 'octo', profileUrl: 'https://github.com/octo' },
      sessionPollIntervalMs: '60000',
    },
    csrfToken: 'csrf-1',
  },
  'VersionControlService/GetStatus': {
    revision: 'r1',
    binding: {
      scenarioPath: 'scenarios/swat',
      baseBranch: 'main',
      workBranch: 'tune',
      state: 'b1',
      remote: { owner: 'octo', name: 'labs' },
    },
    current: { hash: 'c2c2c2c2c2' },
    changes: [{ path: 'files/plc/plant.py', kind: 'CHANGE_KIND_MODIFIED', fromSize: '20', toSize: '21' }],
    remote: {
      freshness: 'REMOTE_FRESHNESS_CURRENT',
      verifiedAt: '2026-12-15T10:00:00Z',
      branch: {},
      base: { localOnly: 1 },
    },
    branches: [
      { name: 'main', onGithub: true },
      { name: 'tune', onGithub: true },
    ],
    history: [
      {
        hash: 'c2c2c2c2c2',
        message: 'Add the historian',
        authorName: 'Octo',
        authoredAt: '2026-12-15T09:00:00Z',
        published: true,
      },
    ],
  },
};

test('The editor shows the branch, and commits the reviewed changes with their diff', async ({ page }) => {
  let committed: unknown;
  let saved: unknown;
  await standInBackend(page, {
    ...LINKED,
    'VersionControlService/PrepareCommit': {
      preparationId: 'p1',
      branch: 'tune',
      changes: [{ path: 'files/plc/plant.py', kind: 'CHANGE_KIND_MODIFIED', patch: PATCH }],
    },
    'ControlService/PutConfig': {
      fromBody: (body) => {
        saved = body;
        return {};
      },
    },
    'VersionControlService/Commit': {
      fromBody: (body) => {
        committed = body;
        return { commit: { hash: 'c3c3c3c3c3' } };
      },
    },
  });
  await page.goto('/scenarios/swat-stage1');
  await page.getByRole('button', { name: 'Version control: branch tune, 1 change' }).click();
  await expect(page.getByText('1 change not in a commit')).toBeVisible();
  await page.getByRole('button', { name: 'Review and commit' }).click();
  const review = page.getByRole('dialog', { name: 'Commit 1 change to tune' });
  await expect(review.getByText('INFLOW = 0.025')).toBeVisible();
  // The settings name no author yet: the review asks for it, once.
  await review.getByRole('textbox', { name: 'Your name' }).fill('Octo');
  await review.getByRole('textbox', { name: 'Your email' }).fill('octo@example.org');
  await review.getByRole('textbox', { name: 'Commit message' }).fill('Raise the inflow');
  await review.getByRole('button', { name: 'Commit 1 change' }).click();
  // The toast, not its copy in the live region that a screen reader hears.
  await expect(page.locator('.hs-toast__text', { hasText: 'Committed 1 change to tune' })).toBeVisible();
  expect(saved).toEqual({
    updates: { 'vcs.author_name': 'Octo', 'vcs.author_email': 'octo@example.org' },
  });
  expect(committed).toEqual({ scenarioId: 'swat-stage1', preparationId: 'p1', message: 'Raise the inflow' });
});

test('A file Git letter shows its change since the last commit', async ({ page }) => {
  let asked: unknown;
  await standInBackend(page, {
    ...LINKED,
    'ManagementService/ListScenarioFiles': {
      entries: [
        { path: 'files/plc', isDir: true },
        { path: 'files/plc/plant.py', sizeBytes: '21' },
      ],
      revision: 'r1',
    },
    'VersionControlService/DiffFile': {
      fromBody: (body) => {
        asked = body;
        return {
          change: { path: 'files/plc/plant.py', kind: 'CHANGE_KIND_MODIFIED', patch: PATCH },
        };
      },
    },
  });
  await page.goto('/scenarios/swat-stage1');
  await page.getByRole('button', { name: 'Scenario files' }).click();
  // The folder opens to show the file and its letter.
  const tree = page.getByRole('tree', { name: 'Files in src/files' });
  await tree.getByRole('treeitem', { name: /plc/ }).first().click();
  await page.getByRole('button', { name: 'Modified: show the change since the last commit' }).click();
  const dialog = page.getByRole('dialog', { name: 'files/plc/plant.py' });
  await expect(dialog.getByText('INFLOW = 0.025')).toBeVisible();
  expect(asked).toEqual({ scenarioId: 'swat-stage1', path: 'files/plc/plant.py' });
});

test('Version control opens a pull request with the title the preview suggests', async ({ page }) => {
  let created: unknown;
  await standInBackend(page, {
    ...LINKED,
    'VersionControlService/GetStatus': { ...LINKED['VersionControlService/GetStatus'], changes: [] },
    'VersionControlService/PreviewGitHubPullRequest': {
      account: 'octo',
      binding: LINKED['VersionControlService/GetStatus'].binding,
      headSha: 'hs',
      commits: 1,
      files: 1,
      suggestedTitle: 'Add the historian',
    },
    'VersionControlService/CreateGitHubPullRequest': {
      fromBody: (body) => {
        created = body;
        return { pullRequest: { number: 9, url: 'https://github.com/octo/labs/pull/9' } };
      },
    },
  });
  await page.goto('/scenarios/swat-stage1');
  await page.getByRole('button', { name: 'Version control: branch tune, No changes' }).click();
  await page.getByRole('button', { name: 'Open a pull request' }).click();
  const dialog = page.getByRole('dialog', { name: 'Open a pull request' });
  await expect(dialog.getByRole('textbox', { name: 'Title' })).toHaveValue('Add the historian');
  await dialog.getByRole('button', { name: 'Open pull request' }).click();
  await expect(page.locator('.hs-toast__text', { hasText: 'Opened pull request #9' })).toBeVisible();
  expect(created).toMatchObject({ scenarioId: 'swat-stage1', expectedBinding: 'b1', headSha: 'hs' });
});

test('Version control pushes the commits reviewed, and brings in the base branch', async ({ page }) => {
  const status = { ...LINKED['VersionControlService/GetStatus'], changes: [] };
  let remote: object = { ...status.remote, branch: { localOnly: 1 } };
  let pushed: unknown;
  let updated: unknown;
  await standInBackend(page, {
    ...LINKED,
    'VersionControlService/GetStatus': { fromBody: () => ({ ...status, remote }) },
    'VersionControlService/Push': {
      fromBody: (body) => {
        pushed = body;
        remote = { ...status.remote, base: { remoteOnly: 2 } };
        return {};
      },
    },
    'VersionControlService/UpdateBranch': {
      fromBody: (body) => {
        updated = body;
        remote = { ...status.remote, base: {} };
        return { revision: 'r2', sourcesReplaced: true };
      },
    },
  });
  await page.goto('/scenarios/swat-stage1');
  await page.getByRole('button', { name: 'Version control: branch tune, No changes' }).click();
  await page.getByRole('button', { name: 'Review and push' }).click();
  await page.getByRole('dialog').getByRole('button', { name: /^Push/ }).click();
  await page.getByRole('button', { name: 'Update from main' }).click();
  await expect.poll(() => updated).toBeDefined();
  // The sources were replaced: the editor opens again, with the panel closed.
  await page.getByRole('button', { name: 'Version control: branch tune, No changes' }).click();
  await expect(page.getByText('nothing new for main')).toBeVisible();
  expect(pushed).toEqual({ scenarioId: 'swat-stage1', expectedBinding: 'b1', expectedHead: 'c2c2c2c2c2' });
  expect(updated).toEqual({
    scenarioId: 'swat-stage1',
    expectedRevision: 'r1',
    expectedBinding: 'b1',
    sourceBranch: 'main',
  });
});

test('Unlink names the commits that exist only here, and takes the scenario out of its repository', async ({
  page,
}) => {
  let unlinked: unknown;
  await standInBackend(page, {
    ...LINKED,
    'VersionControlService/InspectRemoval': {
      revision: 'r1',
      linked: true,
      branches: [{ name: 'main' }, { name: 'tune', unpublished: 2 }],
      token: 'tok-1',
    },
    'VersionControlService/UnlinkScenario': {
      fromBody: (body) => {
        unlinked = body;
        return {};
      },
    },
  });
  await page.goto('/scenarios/swat-stage1');
  await page.getByRole('button', { name: 'Version control: branch tune, 1 change' }).click();
  await page.getByRole('button', { name: 'Unlink from the repository' }).click();
  const dialog = page.getByRole('dialog', { name: 'Unlink from the repository?' });
  await expect(dialog.getByText('tune: 2 commits')).toBeVisible();
  await dialog.getByRole('button', { name: 'Unlink' }).click();
  await expect(page.locator('.hs-toast__text', { hasText: 'Unlinked.' })).toBeVisible();
  expect(unlinked).toEqual({ scenarioId: 'swat-stage1', expectedRevision: 'r1' });
});
