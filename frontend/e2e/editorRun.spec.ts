import { expect, test, type Page, type Route, type WebSocketRoute } from '@playwright/test';
import { standInBackend, streamBody } from './backend';
import { toast } from './pages';

// The run of the editor through ControlService: these journeys need the screen wired to
// useEditorRun, useNodeOps and useNodeTerminal over runApi; before that they fail.

/** One event of a deploy stream, as protobuf JSON carries it. */
const event = (message: string, level = 'EVENT_LEVEL_INFO') => ({
  level,
  component: 'orchestration',
  message,
  time: '2026-12-16T10:00:00Z',
});

/** Answers a server-streaming call with `messages`, then `end`. */
async function stream(route: Route, messages: object[], end: object = {}): Promise<void> {
  await route.fulfill({
    status: 200,
    contentType: 'application/connect+json',
    body: streamBody(messages, end),
  });
}

test('Deploy streams its events into the Deploy tab and the scenario runs', async ({ page }) => {
  let deployed = false;
  let request: { expectedRevision?: string; record?: boolean } = {};
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': {
      fromBody: () =>
        deployed
          ? { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running', ip: '10.0.0.2' }] }
          : { phase: 'PHASE_STOPPED' },
    },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', async (route) => {
    // A streaming call's body is enveloped: a flag byte and a 4-byte length before the JSON.
    request = JSON.parse(
      (route.request().postDataBuffer() ?? Buffer.alloc(5)).subarray(5).toString(),
    ) as typeof request;
    deployed = true;
    await stream(route, [event('deploying nodes'), event('node plc-1 started')]);
  });
  // The run's events start again from the first, then go on with what happens after the deploy.
  await page.route('**/heracles.v1.ControlService/Events', (route) =>
    stream(route, [
      event('deploying nodes'),
      event('node plc-1 started'),
      event('node plc-1 exited', 'EVENT_LEVEL_WARN'),
    ]),
  );
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(page.getByText('node plc-1 started')).toHaveCount(1);
  await expect(page.getByText('node plc-1 exited')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
  expect(request.expectedRevision).toBe('r1');
});

test('A deploy Docker cannot serve says so', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_STOPPED' },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', (route) =>
    stream(route, [], {
      error: {
        code: 'unavailable',
        message: 'Cannot connect to the Docker daemon.',
        // DependencyUnavailable { dependency: DEPENDENCY_DOCKER }, as protobuf bytes in base64.
        details: [{ type: 'heracles.v1.DependencyUnavailable', value: 'CAE' }],
      },
    }),
  );
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(toast(page, 'Could not deploy modbus-lab.')).toBeVisible();
  await expect(
    page.locator('.hs-toast').getByText(/Docker is not reachable: Cannot connect to the Docker daemon/),
  ).toBeVisible();
});

test('A warning is counted and does not block the deploy', async ({ page }) => {
  let deploys = 0;
  await standInBackend(page, {
    'ControlService/Status': { phase: 'PHASE_STOPPED' },
    'ControlService/CheckScenario': {
      problems: [
        {
          code: 'signal_unwritten',
          target: { kind: 'PROBLEM_TARGET_KIND_NODE', name: 'tank', field: 'inflow' },
          section: 'signals',
          message: 'Node "tank": it reads signal "inflow", which no node writes, so its value stays at 0.',
          remedy: 'Correct the name.',
          severity: 'PROBLEM_SEVERITY_WARNING',
        },
      ],
    },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', async (route) => {
    deploys += 1;
    await stream(route, []);
  });
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: /^1 warning does not block the deploy/ })).toBeVisible();
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect.poll(() => deploys).toBe(1);
});

test('The problems CheckScenario reports block the deploy', async ({ page }) => {
  let deploys = 0;
  await standInBackend(page, {
    'ControlService/Status': { phase: 'PHASE_STOPPED' },
    'ControlService/CheckScenario': {
      problems: [
        {
          code: 'bus_too_few_members',
          target: { kind: 'PROBLEM_TARGET_KIND_BUS', name: 'can-a' },
          section: 'bus',
          message: 'Bus "can-a" has 1 members; a bus needs at least 2.',
          remedy: 'Connect at least two nodes to the bus.',
        },
      ],
    },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', async (route) => {
    deploys += 1;
    await stream(route, []);
  });
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(page.getByText('Bus "can-a" has 1 members; a bus needs at least 2.')).toBeVisible();
  expect(deploys).toBe(0);
});

/** Opens the editor on a running scenario, whose plc-1 runs. */
async function openRunning(page: Page, answers: Parameters<typeof standInBackend>[1] = {}): Promise<void> {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running' }] },
    ...answers,
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
}

test('A node restarts in one click, from its card and from its menu', async ({ page }) => {
  const restarts: unknown[] = [];
  await openRunning(page, {
    'ControlService/RestartNode': {
      fromBody: (body) => {
        restarts.push(body);
        return {};
      },
    },
  });
  const plc = page.locator('[data-node="plc-1"] .sc-topo-node__body');
  await plc.hover();
  await page.getByRole('button', { name: 'Restart plc-1' }).click();
  await expect(toast(page, 'Restarted plc-1.')).toBeVisible();
  await plc.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Restart node' }).click();
  const restart = { scenarioId: 'modbus-lab', node: 'plc-1' };
  await expect.poll(() => restarts).toEqual([restart, restart]);
});

test('Two shells of one node are two sessions, each ended by closing its tab', async ({ page }) => {
  const shells: { socket: WebSocketRoute; typed: string; closed: boolean }[] = [];
  await page.routeWebSocket(/\/nodes\/plc-1\/shell$/, (socket) => {
    const shell = { socket, typed: '', closed: false };
    shells.push(shell);
    socket.send(Buffer.from(`shell ${String(shells.length)} is open`));
    // Input is binary; the terminal's size comes as text
    socket.onMessage((m) => {
      if (typeof m !== 'string') shell.typed += m.toString();
    });
    socket.onClose(() => {
      shell.closed = true;
    });
  });
  await openRunning(page);
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Shell' }).click();
  await expect(page.getByRole('group', { name: 'plc-1 shell', exact: true })).toContainText(
    'shell 1 is open',
  );
  await page.getByRole('button', { name: 'Open for a node' }).click();
  await page.getByRole('menuitem', { name: 'New plc-1 shell' }).click();
  const second = page.getByRole('group', { name: 'plc-1 shell 2' });
  await expect(second).toContainText('shell 2 is open');
  await second.locator('textarea').pressSequentially('id');
  await expect.poll(() => shells.map((s) => s.typed)).toEqual(['', 'id']);

  await page.getByRole('tab', { name: 'plc-1 shell', exact: true }).click();
  await page.keyboard.press('Delete');
  await expect.poll(() => shells.map((s) => s.closed)).toEqual([true, false]);
  await expect(second).toContainText('shell 2 is open');
});

test('A failed run shows whether Deploy again records', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_FAILED', failure: 'plc-1 did not start' },
  });
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: 'Deploy again' })).toBeVisible();
  await expect(page.getByRole('switch', { name: 'Record run' })).toBeVisible();
});

test('Record run stays as it was left when the editor opens again', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_STOPPED' },
  });
  await page.goto('/scenarios/modbus-lab');
  const record = page.getByRole('switch', { name: 'Record run' });
  await expect(record).not.toBeChecked();
  // The label covers the switch
  await page.getByText('Record run').click();
  await page.reload();
  await expect(record).toBeChecked();
});

test('Reset node asks first, saying what is erased, then resets the node', async ({ page }) => {
  const resets: unknown[] = [];
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running' }] },
    'ControlService/ResetNode': {
      fromBody: (body) => {
        resets.push(body);
        return {};
      },
    },
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Reset node' }).click();
  const dialog = page.getByRole('dialog', { name: 'Reset plc-1?' });
  await expect(dialog.getByText(/What it wrote is erased/)).toBeVisible();
  expect(resets).toEqual([]);
  await dialog.getByRole('button', { name: 'Reset node' }).click();
  await expect(toast(page, 'Reset plc-1.')).toBeVisible();
  expect(resets).toEqual([{ scenarioId: 'modbus-lab', node: 'plc-1' }]);
});

test('A running link is changed from its dialog, marked on the canvas, and taken back', async ({ page }) => {
  const ends = { a: { node: 'sw-1', iface: 'eth1' }, b: { node: 'plc-1', iface: 'eth1' } };
  const sent: { outbound?: { lossPercent?: number } }[] = [];
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': {
      fromBody: () => ({
        phase: 'PHASE_RUNNING',
        nodes: [{ name: 'plc-1', state: 'running' }],
        links: [{ deployed: ends, current: { ...ends, aToB: sent.at(-1)?.outbound } }],
      }),
    },
    'ControlService/ConditionLink': {
      fromBody: (body) => {
        sent.push(body as (typeof sent)[number]);
        return {};
      },
    },
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
  await page.locator('[data-link="sw-1.eth1-plc-1.eth1"]').dispatchEvent('dblclick');
  const dialog = page.getByRole('dialog', { name: /^Running link/ });
  await dialog.getByRole('textbox', { name: /Loss/ }).first().fill('5');
  await dialog.getByRole('button', { name: 'Apply now' }).click();
  // The footer has a status of its own while the change is sent
  const state = dialog.locator('.sc-cfg-hint[role=status]');
  await expect(state).toContainText("other values than the scenario's");
  await expect(
    page.getByRole('img', { name: /^Running link with other values/, includeHidden: true }),
  ).toHaveCount(1);
  await dialog.getByRole('button', { name: 'Back to scenario values' }).click();
  await expect(state).toContainText("has the scenario's values");
  await expect(
    page.getByRole('img', { name: /^Running link with other values/, includeHidden: true }),
  ).toHaveCount(0);
  expect(sent[0]).toMatchObject({ scenarioId: 'modbus-lab', node: 'sw-1', iface: 'eth1' });
  expect(sent[0]?.outbound?.lossPercent).toBe(5);
});

test('The Signals tab shows the live values while the scenario runs', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running' }] },
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: 'Terminal', exact: true }).click();
  await page.getByRole('tab', { name: 'Signals' }).click();
  await expect(page.getByRole('row', { name: /level/ })).toContainText('0.75');
  await expect(page.getByRole('row', { name: /valve/ })).toContainText('Never written');
  await page.getByRole('searchbox', { name: 'Search signals' }).fill('plant');
  await expect(page.getByRole('row', { name: /valve/ })).toHaveCount(0);
});
