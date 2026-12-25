import { fromBinary } from '@bufbuild/protobuf';
import { expect, test, type Page } from '@playwright/test';
import { standInBackend } from './backend';
import { AppendUploadRequestSchema } from '../src/api/generated/heracles/v1/management_pb';

/** A toast by its text; the live region's copy of it, hidden, is left out. */
function toast(page: Page, text: string) {
  return page.getByRole('region', { name: 'Notifications' }).getByRole('listitem').filter({ hasText: text });
}

/** A GitHub session with the integration on and no account connected. */
const SESSION = {
  session: {
    epoch: 'e1',
    stateVersion: '1',
    integration: { state: 'GIT_HUB_INTEGRATION_STATE_READY' },
    status: 'GIT_HUB_AUTH_STATUS_UNAUTHENTICATED',
    sessionPollIntervalMs: '60000',
  },
  csrfToken: 'csrf-1',
};

/** The local repository the stand-in backend knows, and the scenarios on its main branch. */
const REPOSITORY = {
  'GitHubService/GetSession': SESSION,
  'VersionControlService/InspectRepository': {
    fromBody: (body: unknown) => {
      const path = (body as { path?: string }).path ?? '';
      if (!path) return { roots: ['/home/op/labs'], repositories: ['/home/op/labs/plants'] };
      if (path !== '/home/op/labs/plants')
        return {
          status: 412,
          error: { code: 'failed_precondition', message: `${path} is not a Git repository.` },
        };
      return { roots: ['/home/op/labs'], path, head: 'main', branches: [{ name: 'main' }, { name: 'next' }] };
    },
  },
  'VersionControlService/ListRepositoryScenarios': { paths: ['scenarios/water-plant', 'labs/canbus'] },
};

test('Import from a Git repository finds its scenarios and imports the chosen one', async ({ page }) => {
  let sent: unknown;
  await standInBackend(page, {
    ...REPOSITORY,
    'VersionControlService/ImportScenario': {
      fromBody: (body) => {
        sent = body;
        return { revision: 'r1', binding: { scenarioPath: 'scenarios/water-plant', baseBranch: 'main' } };
      },
    },
  });
  await page.goto('/scenarios');
  await page.getByRole('button', { name: 'Import' }).click();
  await page.getByRole('menuitem', { name: /Git repository on this machine/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Import from a Git repository' });
  await expect(dialog.getByText(/Under \/home\/op\/labs/)).toBeVisible();
  await dialog.getByRole('textbox', { name: 'Repository path' }).fill('/home/op/labs/plants');
  await dialog.getByRole('button', { name: 'Find scenarios' }).click();
  await expect(dialog.getByRole('textbox', { name: 'Id' })).toHaveValue('water-plant');
  await dialog.getByRole('button', { name: 'Import' }).click();
  await expect(toast(page, 'Imported water-plant as water-plant.')).toBeVisible();
  expect(sent).toEqual({
    repositoryPath: '/home/op/labs/plants',
    branch: 'main',
    scenarioPath: 'scenarios/water-plant',
    scenarioId: 'water-plant',
  });
});

test('Import from a Git repository says why a path is refused', async ({ page }) => {
  await standInBackend(page, REPOSITORY);
  await page.goto('/scenarios');
  await page.getByRole('button', { name: 'Import' }).click();
  await page.getByRole('menuitem', { name: /Git repository on this machine/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Import from a Git repository' });
  await dialog.getByRole('textbox', { name: 'Repository path' }).fill('/tmp/nothing');
  await dialog.getByRole('button', { name: 'Find scenarios' }).click();
  await expect(dialog.getByText('/tmp/nothing is not a Git repository.')).toBeVisible();
});

test('Import an archive uploads it in slices and commits the upload', async ({ page }) => {
  const calls: string[] = [];
  await standInBackend(page, {
    'GitHubService/GetSession': SESSION,
    'ManagementService/BeginUpload': {
      fromBody: (body) => {
        calls.push(`begin ${JSON.stringify(body)}`);
        return { uploadId: 'u1', chunkBytes: '4' };
      },
    },
    'ManagementService/AppendUpload': {
      fromBytes: (body) => {
        const { offset, chunk } = fromBinary(AppendUploadRequestSchema, body);
        calls.push(`append ${String(offset)} ${Buffer.from(chunk).toString()}`);
      },
    },
    'ManagementService/CommitUpload': {
      fromBody: () => {
        calls.push('commit');
        return { ignoredFiles: ['src/files/._notes.txt'] };
      },
    },
  });
  await page.goto('/scenarios');
  await page.getByRole('button', { name: 'Import' }).click();
  await page.getByRole('menuitem', { name: /Archive/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Import an archive' });
  await dialog.locator('input[type="file"]').setInputFiles({
    name: 'water-plant.tar.gz',
    mimeType: 'application/gzip',
    buffer: Buffer.from('0123456789'),
  });
  await dialog.getByRole('button', { name: 'Import' }).click();
  await expect(toast(page, 'Imported water-plant as water-plant.')).toBeVisible();
  await expect(page.getByText(/Left out 1 file .*src\/files\/\._notes\.txt/).first()).toBeVisible();
  expect(calls).toEqual([
    'begin {"scenarioImport":{"scenarioId":"water-plant"},"sizeBytes":"10"}',
    'append 0 0123',
    'append 4 4567',
    'append 8 89',
    'commit',
  ]);
});

test('Restore lists the deleted scenarios and restores one under a free id', async ({ page }) => {
  let sent: unknown;
  const name = 'ospf-lab-20261211T101500Z-0123abcd';
  await standInBackend(page, {
    'GitHubService/GetSession': SESSION,
    'ManagementService/ListTrash': {
      scenarios: [{ name, scenarioId: 'ospf-lab', deletedAt: '2026-12-11T10:15:00Z' }],
    },
    'ManagementService/RestoreFromTrash': {
      fromBody: (body) => {
        sent = body;
        return {};
      },
    },
  });
  await page.goto('/scenarios');
  await page.getByRole('button', { name: 'Import' }).click();
  await page.getByRole('menuitem', { name: /Restore a deleted scenario/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Restore a deleted scenario' });
  await expect(dialog.getByRole('radio', { name: /ospf-lab/ })).toBeChecked();
  // ospf-lab is taken again in the list: it comes back under another id.
  await dialog.getByRole('textbox', { name: 'Id' }).fill('ospf-lab-2');
  await dialog.getByRole('button', { name: 'Restore' }).click();
  await expect(toast(page, 'Imported ospf-lab-2 as ospf-lab-2.')).toBeVisible();
  expect(sent).toEqual({ name, scenarioId: 'ospf-lab-2' });
});
