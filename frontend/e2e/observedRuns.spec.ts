import { expect, test } from '@playwright/test';
import { standInBackend, streamBody } from './backend';
import { open } from './pages';

test('Observed runs lists what the backend reports and opens a run', async ({ page }) => {
  await open(page, '/observed-runs');
  await expect(page.getByText('20261215T101500Z', { exact: true })).toBeVisible();
  await expect(page.getByText('20261215T120000Z', { exact: true })).toBeVisible();
  await page.goto('/observed-runs/swat-stage1/20261215T101500Z');
  // The scenario shows by name: the page joins the run with the scenario list.
  await expect(page.locator('h1')).toContainText('SWaT Stage 1');
  // The actor comes from the run's files: the wire does not name it.
  await expect(page.getByRole('tab', { name: /Model calls/ })).toBeVisible();
});

test('the conversation of an actor reads from the files of its run', async ({ page }) => {
  await standInBackend(page);
  const id = '20261215T101510.000000000Z-000001';
  const request = JSON.stringify({ model: 'm-1', messages: [{ role: 'user', content: 'Find the PLC' }] });
  const reply = JSON.stringify({ choices: [{ message: { role: 'assistant', content: 'It is 10.0.0.5' } }] });
  const line = {
    id,
    provider: 'hosted',
    started: '2026-12-15T10:15:10Z',
    finished: '2026-12-15T10:15:12Z',
    status: 200,
    response_content_type: 'application/json',
    request_bytes: request.length,
    response_bytes: reply.length,
  };
  const files: Record<string, string> = {
    'model/red-team/exchanges.jsonl': `${JSON.stringify(line)}\n`,
    [`model/red-team/${id}.request`]: request,
    [`model/red-team/${id}.response`]: reply,
  };
  await page.route('**/heracles.v1.ControlService/DownloadObservedFile', (route) => {
    // A server stream's request is enveloped: five bytes, then the message
    const sent = (route.request().postDataBuffer() ?? Buffer.alloc(5)).subarray(5).toString();
    const { path = '', offset = '0' } = JSON.parse(sent) as { path?: string; offset?: string };
    const chunk = Buffer.from((files[path] ?? '').slice(Number(offset))).toString('base64');
    return route.fulfill({ contentType: 'application/connect+json', body: streamBody([{ chunk }]) });
  });
  await page.goto('/observed-runs/swat-stage1/20261215T101500Z?tab=conversation');
  const calls = page.getByRole('log', { name: 'Model calls of red-team' });
  await expect(calls.getByText('Find the PLC')).toBeVisible();
  await expect(calls.getByText('It is 10.0.0.5')).toBeVisible();
});
