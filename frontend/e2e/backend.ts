import { readFileSync } from 'node:fs';
import type { Page, Route } from '@playwright/test';

/** One answer of the stand-in backend: the JSON body of a Connect unary call, or a failure. */
type Answer =
  | object
  | { error: { code: string; message: string; details?: { type: string; value: string }[] }; status: number };

/** The host checks the stand-in backend reports: one blocking problem, one warning, the rest passing. */
const CHECKS = [
  {
    id: 'docker_daemon',
    label: 'Docker daemon',
    status: 'CHECK_STATUS_OK',
    detail: 'Docker 27.3 answers.',
  },
  {
    id: 'wireless_stack',
    label: 'Wireless stack',
    status: 'CHECK_STATUS_ERROR',
    detail: 'mac80211_hwsim is not loaded.',
    fixHint: 'sudo modprobe mac80211_hwsim',
  },
  {
    id: 'kvm',
    label: 'KVM',
    status: 'CHECK_STATUS_WARNING',
    detail: '/dev/kvm: no such file or directory.',
    fixHint: 'sudo modprobe kvm_intel',
    scope: 'vm nodes',
  },
  { id: 'disk_space', label: 'Disk space', status: 'CHECK_STATUS_OK', detail: '120 GiB free.' },
];

const USAGE = {
  cpuPercent: 21.5,
  cpuCores: [0, 1, 2, 3].map((index) => ({ index, percent: 15 + index * 4 })),
  memUsedBytes: '12000000000',
  memTotalBytes: '33000000000',
  disk: { totalBytes: '500000000000', freeBytes: '120000000000', minFreeBytes: '20000000000' },
};

const DOCKER = {
  containers: [
    {
      id: 'c1',
      name: 'heracles-swat-plc-1',
      image: 'heracles/openplc:latest',
      state: 'running',
      status: 'Up 2 hours',
      createdAt: '1797000000',
      isHeracles: true,
      sizeBytes: '2048',
      scenarioId: 'swat-stage1',
      node: 'plc-1',
    },
    {
      id: 'c3',
      name: 'heracles-dam-plc-2',
      image: 'heracles/openplc:latest',
      state: 'paused',
      status: 'Up 3 hours (Paused)',
      createdAt: '1797000000',
      isHeracles: true,
      sizeBytes: '2048',
      scenarioId: 'dam-testbed',
      node: 'plc-2',
    },
    {
      id: 'c2',
      name: 'postgres-dev',
      image: 'postgres:17',
      state: 'exited',
      status: 'Exited (0) 3 days ago',
      createdAt: '1796000000',
      sizeBytes: '4096',
    },
  ],
  images: [
    {
      id: 'sha256:aa',
      tags: ['heracles/openplc:latest'],
      sizeBytes: '900000000',
      createdAt: '1797000000',
      isHeracles: true,
      inUse: true,
    },
  ],
  volumes: [{ name: 'pgdata', driver: 'local', sizeBytes: '50000000' }],
  networks: [{ id: 'n1', name: 'bridge', driver: 'bridge', builtin: true }],
  buildCacheRecords: 12,
  containerSpace: { sizeBytes: '8192', reclaimableBytes: '4096' },
  imageSpace: { sizeBytes: '900000000' },
  volumeSpace: { sizeBytes: '50000000', reclaimableBytes: '50000000' },
  buildCacheSpace: { sizeBytes: '300000000', reclaimableBytes: '120000000' },
};

const RUNS = [
  {
    scenarioId: 'swat-stage1',
    runId: '20261215T101500Z',
    started: '2026-12-15T10:15:00Z',
    closed: '2026-12-15T11:00:00Z',
    closeReason: 'destroy',
    sizeBytes: '52428800',
    formatVersion: 2,
    start: { at: '2026-12-15T10:15:02Z' },
  },
  {
    scenarioId: 'dam-testbed',
    runId: '20261215T120000Z',
    started: '2026-12-15T12:00:00Z',
    inProgress: true,
    sizeBytes: '1048576',
    formatVersion: 2,
  },
];

const SCENARIOS = [
  {
    id: 'swat-stage1',
    name: 'SWaT Stage 1',
    description: 'Raw water intake.',
    linkCount: 18,
    phase: 'PHASE_RUNNING',
    updatedAt: '2026-12-15T10:00:00Z',
    nodeTypes: [{ type: 'openplc', category: 'control', count: 3 }],
  },
  {
    id: 'modbus-lab',
    name: 'Modbus lab',
    linkCount: 2,
    phase: 'PHASE_STOPPED',
    updatedAt: '2026-12-12T10:00:00Z',
  },
  {
    id: 'dam-testbed',
    name: 'Dam testbed',
    linkCount: 52,
    phase: 'PHASE_PAUSED',
    updatedAt: '2026-12-13T10:00:00Z',
  },
  {
    id: 'ospf-lab',
    name: 'OSPF routing lab',
    linkCount: 4,
    phase: 'PHASE_FAILED',
    failure: 'Router r2 did not start.',
    updatedAt: '2026-12-14T10:00:00Z',
  },
];

const VM_LIBRARY = {
  images: [
    {
      name: 'debian12.qcow2',
      sizeBytes: '2000000000',
      verdict: {
        format: 'VM_IMAGE_FORMAT_QCOW2',
        formatText: 'qcow2 v3',
        virtualSizeBytes: '20000000000',
        usableAs: ['VM_IMAGE_ROLE_DISK'],
      },
      modifiedAt: '2026-12-10T08:00:00Z',
    },
    {
      name: 'windows.vmdk',
      sizeBytes: '9000000000',
      verdict: {
        format: 'VM_IMAGE_FORMAT_VMDK',
        formatText: 'VMware disk (vmdk)',
        problem: 'VMware disk (vmdk) is not a format QEMU boots here: convert it to qcow2.',
        fix: 'VM_IMAGE_FIX_CONVERT',
      },
      modifiedAt: '2026-12-11T08:00:00Z',
    },
  ],
  freeBytes: '120000000000',
  totalBytes: '500000000000',
  folder: '/home/op/.heracles/vm',
  maxUploadBytes: '4294967296',
};

const VM_IMAGE_USERS = {
  users: [
    {
      kind: 'VM_IMAGE_USER_KIND_SCENARIO',
      id: 'swat-stage1',
      name: 'SWaT Stage 1',
      images: ['debian12.qcow2'],
    },
  ],
};

const TUTORIALS = {
  sections: [
    {
      id: 'getting-started',
      title: 'Getting Started',
      description: 'The first scenario, step by step.',
      chapters: [
        {
          slug: 'tour',
          title: 'A Tour of Heracles',
          subtitle: 'What is where',
          topics: ['basics'],
          minutes: 1,
        },
      ],
    },
  ],
};

// "<svg ...><text>tank</text></svg>" in base64, as protobuf JSON carries bytes.
const TOUR_SVG = Buffer.from(
  '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40"><text x="4" y="24">tank</text></svg>',
).toString('base64');

// The sample canvas as the backend sends it, generated by src/api/topology.fixture.test.ts.
export const TOPOLOGY: object = JSON.parse(
  readFileSync(new URL('./fixtures/sampleTopology.json', import.meta.url), 'utf8'),
) as object;

/** What GetScenario answers for a scenario holding `topology` at `revision`. */
export function scenarioAt(topology: object, revision = 'r1'): object {
  return { scenario: { name: 'Modbus lab', topology }, revision };
}

// The sample PLC reads the plant's levels and drives its valves; the plant does the reverse.
const PLC_SIGNALS = {
  inputs: ['LIT101', 'FIT101', 'AIT201', 'LIT301', 'FIT301', 'PIT501'],
  outputs: ['MV101', 'P101', 'MV201'],
};

/** Signals of one direction, as the wire lists them. */
const side = (names: string[], direction: string) => names.map((name) => ({ name, direction }));

/** The nodes of the sample that declare signals: the PLC and the plant. */
const NODE_SIGNALS = [
  {
    node: 'plc-1',
    signals: [
      ...side(PLC_SIGNALS.inputs, 'SIGNAL_DIRECTION_INPUT'),
      ...side(PLC_SIGNALS.outputs, 'SIGNAL_DIRECTION_OUTPUT'),
    ],
  },
  {
    node: 'flow-3',
    signals: [
      ...side(PLC_SIGNALS.inputs.slice(0, 3), 'SIGNAL_DIRECTION_OUTPUT'),
      ...side(PLC_SIGNALS.outputs.slice(0, 2), 'SIGNAL_DIRECTION_INPUT'),
    ],
  },
];

/** What each call answers by default, by "Service/Method". */
const ANSWERS: Record<string, Stub> = {
  'DiagnosticsService/RunAll': { checks: CHECKS },
  'HostUsageService/Sample': USAGE,
  'ControlService/List': { summaries: SCENARIOS },
  // As the list says it.
  'ControlService/Status': {
    fromBody: (body) => {
      const s = SCENARIOS.find((x) => x.id === (body as { scenarioId?: string }).scenarioId);
      return { phase: s?.phase, failure: s?.failure };
    },
  },
  'ControlService/ConditionLink': {},
  'ControlService/ReadSignals': {
    signals: {
      level: { value: 0.75, seq: '120', writer: 'plant-1' },
      valve: { writer: 'plc-1' },
    },
  },
  'ControlService/ListDockerResources': DOCKER,
  'GitHubService/GetSession': {
    session: {
      epoch: 'e1',
      stateVersion: '1',
      integration: { state: 'GIT_HUB_INTEGRATION_STATE_READY' },
      status: 'GIT_HUB_AUTH_STATUS_UNAUTHENTICATED',
      sessionPollIntervalMs: '60000',
    },
    csrfToken: 'c',
  },
  'ManagementService/GetScenario': scenarioAt(TOPOLOGY),
  'ManagementService/ListProtocolTypes': {
    types: [
      {
        id: 'modbus_tcp',
        label: 'Modbus TCP',
        roles: [
          { id: 'server', label: 'Server' },
          { id: 'client', label: 'Client' },
        ],
        config: [
          { key: 'host', label: 'Host', kind: 'string', required: true, roles: ['client'] },
          { key: 'port', label: 'Port', kind: 'integer', default: '502', min: 1, max: 65535 },
        ],
        addressFormat: '{space}:{offset}:{direction}:{dtype}:{scale}',
      },
    ],
  },
  'ManagementService/ListNodeSignals': { nodes: NODE_SIGNALS },
  'ManagementService/PutTopology': { revision: 'r2' },
  'ManagementService/ListNodeTypes': {
    types: [
      { id: 'kali', node: { runtime: 'image', category: 'attack', ui: { label: 'Kali' } } },
      {
        id: 'dvwa',
        custom: true,
        revision: 'r1',
        node: {
          runtime: 'image',
          category: 'attack',
          image: { ref: 'vulnerables/web-dvwa:latest' },
          ui: { label: 'DVWA', description: 'A vulnerable web app.' },
        },
      },
    ],
  },
  'ManagementService/GetNodeTypeFile': {
    yaml: '# Written by hand\nruntime: image\nimage: {ref: vulnerables/web-dvwa:latest}\n',
    path: '/home/op/.heracles/nodes/custom/dvwa.yaml',
  },
  'ControlService/GetConfig': {
    config: {
      saved: {
        values: {
          'deployment.stop_timeout': '10s',
          'deployment.pull_always': 'true',
          'logging.level': 'info',
        },
      },
      running: {
        values: {
          'deployment.stop_timeout': '5s',
          'deployment.images.runner.image': 'heracles/node-runner:latest',
          'deployment.images.openplc.image': 'heracles/openplc-runner:latest',
          'deployment.images.network.image': 'heracles/network:latest',
          'deployment.images.qemu.image': 'heracles/qemu-runner:latest',
          'deployment.pull_always': 'true',
          'logging.level': 'info',
        },
      },
    },
  },
  'ManagementService/InspectVMImage': {
    verdict: { format: 'VM_IMAGE_FORMAT_QCOW2', formatText: 'qcow2 v3', usableAs: ['VM_IMAGE_ROLE_DISK'] },
  },
  'TutorialService/ListTutorials': TUTORIALS,
  'TutorialService/GetChapter': {
    markdown:
      '## Goal\n\nSee the pages.\n\n![Diagram of process, control](tour.svg)\n\n## Steps\n\nOpen Scenarios.\n',
    images: { 'tour.svg': TOUR_SVG },
  },
  'ManagementService/ListVMImages': VM_LIBRARY,
  'ManagementService/ListVMImageUsers': VM_IMAGE_USERS,
  'ManagementService/DeleteVMImage': {},
  'ControlService/ListObservedRuns': {
    runs: RUNS,
  },
  'ControlService/GetObservedRun': {
    fromBody: (body) => ({
      run: RUNS.find((r) => r.runId === (body as { runId?: string }).runId),
      files: [
        { path: 'run.json', sizeBytes: '512' },
        { path: 'model/red-team/exchanges.jsonl', sizeBytes: '2048' },
      ],
    }),
  },
  'ControlService/DeleteObservedRuns': { spaceReclaimedBytes: '52428800' },
  'ControlService/PruneDocker': { deleted: 1, spaceReclaimedBytes: '120000000' },
  'ControlService/RemoveDockerResource': {},
};

/** A Connect server stream in JSON: each message enveloped, then the end-of-stream envelope. */
export function streamBody(messages: object[], end: object = {}): Buffer {
  const envelope = (flags: number, msg: object) => {
    const json = Buffer.from(JSON.stringify(msg));
    const head = Buffer.alloc(5);
    head.writeUInt8(flags, 0);
    head.writeUInt32BE(json.length, 1);
    return Buffer.concat([head, json]);
  };
  return Buffer.concat([...messages.map((m) => envelope(0, m)), envelope(2, end)]);
}

/** Fulfils a Connect unary call with JSON, as the backend does. */
async function answer(route: Route, body: Answer): Promise<void> {
  if ('error' in body) {
    await route.fulfill({
      status: body.status,
      contentType: 'application/json',
      body: JSON.stringify(body.error),
    });
    return;
  }
  await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
}

/**
 * Stands in for the backend: every Connect call gets a fixed answer, so the journeys never depend
 * on a running backend, which needs privileges a test runner does not have. `overrides` replaces
 * single answers; a call nobody answers fails as "unimplemented", so a missing stub shows.
 */
/** How to answer from the request's body, for a call whose answer depends on it. */
interface FromBody {
  fromBody: (body: unknown) => Answer;
}

/** A call the app makes in binary: gets the message's bytes, and answers an empty message. */
interface FromBytes {
  fromBytes: (body: Uint8Array) => void;
}

/** An answer, or how to build one from the request. */
type Stub = Answer | FromBody | FromBytes;

/** Whether a stub builds its answer from the request. */
function fromBody(stub: Stub): stub is FromBody {
  return typeof (stub as Partial<FromBody>).fromBody === 'function';
}

/** Whether a stub reads the request's bytes. */
function fromBytes(stub: Stub): stub is FromBytes {
  return typeof (stub as Partial<FromBytes>).fromBytes === 'function';
}

export async function standInBackend(page: Page, overrides: Record<string, Stub> = {}): Promise<void> {
  const answers: Partial<Record<string, Stub>> = { ...ANSWERS, ...overrides };
  await page.route('**/heracles.v1.*/*', async (route) => {
    const key = /heracles\.v1\.([A-Za-z]+\/[A-Za-z]+)/.exec(route.request().url())?.[1] ?? '';
    // The watch of a scenario nobody else touches: open, and silent.
    if (key === 'ManagementService/WatchScenario') return;
    const unknown: Answer = { status: 501, error: { code: 'unimplemented', message: `no stub for ${key}` } };
    const stub = answers[key] ?? unknown;
    if (fromBytes(stub)) {
      stub.fromBytes(route.request().postDataBuffer() ?? new Uint8Array());
      await route.fulfill({ status: 200, contentType: 'application/proto', body: '' });
      return;
    }
    await answer(route, fromBody(stub) ? stub.fromBody(route.request().postDataJSON() as unknown) : stub);
  });
}

/** A backend that is down: every call fails before it gets an answer. */
export async function backendDown(page: Page): Promise<void> {
  await page.route('**/heracles.v1.*/*', (route) => route.abort('connectionrefused'));
}
