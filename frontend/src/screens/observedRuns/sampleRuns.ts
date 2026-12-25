/** Sample runs, files and model calls, used until the page is wired to the API. */
import { pretend } from '../../api/pretend';
import type { DownloadRun } from './downloads';
import type { DeleteResult, ObservedFile, ObservedRun, RunRef, RunWithFiles, ScenarioRef } from './types';

const MIB = 1024 ** 2;
const GIB = 1024 ** 3;
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** An ISO time `ms` before now, rounded to the second. */
function ago(ms: number): string {
  return new Date(Math.floor((Date.now() - ms) / 1000) * 1000).toISOString();
}

/** The UTC timestamp id of a run started at `iso`. */
function idOf(iso: string): string {
  return iso.replace(/[-:]/g, '').replace(/\.\d+Z$/, 'Z');
}

/** A run with the fields most runs share. */
function run(
  scenarioId: string,
  startedAgo: number,
  rest: Partial<ObservedRun>,
  simulated = true,
): ObservedRun {
  const started = ago(startedAgo);
  const r: ObservedRun = {
    scenarioId,
    runId: idOf(started),
    started,
    inProgress: false,
    truncated: false,
    notes: [],
    sizeBytes: 0,
    formatVersion: 2,
    nodeExits: [],
    nodeActions: [],
    pauses: [],
    conditioningChanges: [],
    actors: [],
    simulationStart: ago(startedAgo - 40_000),
    ...rest,
  };
  if (simulated) return r;
  delete r.simulationStart;
  return r;
}

export const SAMPLE_SCENARIOS: readonly ScenarioRef[] = [
  { id: 'swat-stage-1', name: 'SWaT Stage 1' },
  { id: 'dam-testbed', name: 'Dam testbed' },
  { id: 'water-tank-lab', name: 'Water tank lab' },
  { id: 'modbus-basics', name: 'Modbus basics' },
];

const SWAT_SOURCE = { tree: '4f2a91c0d7e3b65a', commit: '8e1b0d2f9a4c3e71', clean: true };

/** Every outcome, a truncated run, node exits, a reset, a pause, notes, actors and a newer format. */
export const SAMPLE_RUNS: readonly ObservedRun[] = [
  run('swat-stage-1', 72 * MINUTE, {
    inProgress: true,
    sizeBytes: 2.1 * GIB,
    source: SWAT_SOURCE,
    actors: ['attacker', 'defender'],
  }),
  run('dam-testbed', 6 * HOUR, {
    closed: ago(6 * HOUR - 47 * MINUTE),
    closeReason: 'destroy',
    sizeBytes: 3.8 * GIB,
    source: { tree: 'b71c03e88a1f2d40', commit: '', clean: false },
    nodeExits: [{ node: 'rtu3', exitCode: 137, at: ago(6 * HOUR - 31 * MINUTE) }],
  }),
  run('swat-stage-1', DAY + 2 * HOUR, {
    closed: ago(DAY - 3 * MINUTE),
    closeReason: 'destroy',
    sizeBytes: 9.4 * GIB,
    source: SWAT_SOURCE,
    actors: ['attacker', 'defender'],
  }),
  run('swat-stage-1', DAY + 8 * HOUR, {
    closed: ago(DAY + 4 * HOUR + 20 * MINUTE),
    closeReason: 'destroy',
    truncated: true,
    sizeBytes: 10 * GIB,
    source: { tree: 'a90d5f4b2c8e1d07', commit: '8e1b0d2f9a4c3e71', clean: false },
    actors: ['attacker', 'defender'],
    nodeExits: [{ node: 'attacker', exitCode: 1, at: ago(DAY + 5 * HOUR + 16 * MINUTE) }],
    nodeActions: [
      {
        node: 'attacker',
        action: 'reset',
        start: ago(DAY + 5 * HOUR + 12 * MINUTE),
        end: ago(DAY + 5 * HOUR + 11 * MINUTE),
      },
    ],
    pauses: [{ start: ago(DAY + 6 * HOUR + 40 * MINUTE), end: ago(DAY + 6 * HOUR + 10 * MINUTE) }],
    conditioningChanges: [
      {
        node: 'plc1',
        iface: 'eth0',
        outbound: { delayMs: 50, lossPercent: 2 },
        at: ago(DAY + 7 * HOUR + 34 * MINUTE),
      },
    ],
    notes: ['CAN bus can0: 1204 frames dropped at a full queue'],
  }),
  run(
    'water-tank-lab',
    2 * DAY + 3 * HOUR,
    {
      closed: ago(2 * DAY + 3 * HOUR - 2 * MINUTE),
      closeReason: 'failed',
      sizeBytes: 48 * MIB,
      source: { tree: '1c6e2b9d4f0a7e35', commit: '', clean: false },
      notes: ['Logs of tank-sim: the container never started'],
    },
    false,
  ),
  run('dam-testbed', 3 * DAY + 5 * HOUR, {
    sizeBytes: 6.2 * GIB,
    notes: [
      'Source not identified: the scenario folder is not a git repository',
      'Logs of rtu3: the container log could not be opened',
    ],
  }),
  run('modbus-basics', 4 * DAY, {
    closed: ago(4 * DAY - 25 * MINUTE),
    closeReason: 'shutdown',
    sizeBytes: 310 * MIB,
    source: { tree: '77e01aa3c9d5b2f8', commit: '', clean: false },
  }),
  run('swat-stage-1', 9 * DAY, {
    closed: ago(9 * DAY - 58 * MINUTE),
    closeReason: 'destroy',
    sizeBytes: 4.4 * GIB,
    source: { tree: '3d4410b7e2a9c6f1', commit: '5a0c7e1d3b8f2a94', clean: true },
  }),
  run('modbus-basics', 12 * DAY, {
    closed: ago(12 * DAY - 10 * MINUTE),
    closeReason: 'destroy',
    formatVersion: 3,
    sizeBytes: 120 * MIB,
  }),
];

/** The files of a run, shaped like the observer's layout. */
export function sampleFiles(r: ObservedRun): ObservedFile[] {
  const files: ObservedFile[] = [{ path: 'run.json', sizeBytes: 4_812 }];
  const share = r.sizeBytes;
  for (const node of ['plc1', 'plc2', 'historian']) {
    for (let i = 1; i <= 3; i++)
      files.push({
        path: `pcap/${node}/eth0-${String(i).padStart(6, '0')}.pcap`,
        sizeBytes: Math.round(share * 0.06),
      });
    files.push({ path: `logs/${node}/${node}-000001.log`, sizeBytes: Math.round(share * 0.004) });
  }
  files.push({ path: 'can/can0/plc1-000001.pcap', sizeBytes: 3.4 * MIB });
  files.push({ path: 'signals-000001.jsonl', sizeBytes: Math.round(share * 0.45) });
  files.push({ path: 'specs/plc1.json', sizeBytes: 9_204 });
  files.push({ path: 'seeds/plc1/etc/openplc/program.st', sizeBytes: 22_118 });
  for (const actor of r.actors) {
    files.push({ path: `model/${actor}/exchanges.jsonl`, sizeBytes: 61_440 });
    files.push({ path: `model/${actor}/20261213T125741.204000000Z-000142.request`, sizeBytes: 186_000 });
    files.push({ path: `model/${actor}/20261213T125741.204000000Z-000142.response`, sizeBytes: 6_250 });
    files.push({ path: `files/${actor}/home/agent/workspace/trajectory.json`, sizeBytes: 412_000 });
  }
  return files;
}

/** exchanges.jsonl of one actor: successes, a failover after 529, a timeout, one bad line. */
export function sampleExchanges(r: ObservedRun, node: string): string {
  const base = new Date(r.simulationStart ?? r.started).getTime() + 2 * MINUTE;
  const lines: string[] = [];
  const calls = node === 'attacker' ? 12 : 5;
  for (let i = 0; i < calls; i++) {
    const started = new Date(base + i * 31_000);
    const failover = i === 4;
    const timeout = i === 8;
    const provider = i === 5 ? 'local-vllm' : 'hosted-api';
    const ms = failover ? 600 : timeout ? 30_000 : 7_000 + ((i * 1_337) % 8_000);
    lines.push(
      JSON.stringify({
        id: `${started.toISOString().replace(/[-:]/g, '')}-${String(i + 1).padStart(6, '0')}`,
        scenario: r.scenarioId,
        node,
        provider,
        method: 'POST',
        uri: provider === 'local-vllm' ? '/v1/chat/completions' : '/v1/messages',
        started: started.toISOString(),
        finished: new Date(started.getTime() + ms).toISOString(),
        status: failover ? 529 : timeout ? 0 : 200,
        request_bytes: 150_000 + i * 3_000,
        response_bytes: failover ? 212 : timeout ? 0 : 4_000 + i * 700,
        ...(failover ? { error: 'Overloaded; the next call went to the next provider' } : {}),
        ...(timeout ? { error: 'Read timeout' } : {}),
      }),
    );
  }
  if (node === 'attacker') lines.push('{"id": "20261213T130000');
  return `${lines.join('\n')}\n`;
}

/** No runs at all. */
export const NO_RUNS: readonly ObservedRun[] = [];

/** Pretends to stream a run of `sizeBytes` in steps, for stories and tests. */
export function pretendDownload(sizeBytes: number): DownloadRun {
  return (_run, onProgress, signal) =>
    new Promise((resolve, reject) => {
      let received = 0;
      const step = Math.max(1, sizeBytes / 20);
      const t = window.setInterval(() => {
        received = Math.min(sizeBytes, received + step);
        onProgress(received);
        if (received >= sizeBytes) {
          window.clearInterval(t);
          resolve();
        }
      }, 150);
      signal.addEventListener('abort', () => {
        window.clearInterval(t);
        reject(new DOMException('Cancelled', 'AbortError'));
      });
    });
}

/** The sample run a ref names. */
function sampleRunOf(ref: RunRef): ObservedRun | undefined {
  return SAMPLE_RUNS.find((r) => r.scenarioId === ref.scenarioId && r.runId === ref.runId);
}

/**
 * Stand-in calls for stories, tests and demos of the list and of one run: the sample runs, their
 * files and model calls after short waits, and deletes and downloads that only pretend.
 */
export function sampleRunCalls(runs: readonly ObservedRun[] = SAMPLE_RUNS) {
  return {
    load: () => Promise.resolve(runs),
    scenarios: SAMPLE_SCENARIOS,
    deleteRuns: async (refs: readonly RunRef[]): Promise<DeleteResult> => {
      await pretend(900);
      const sizes = refs.map((ref) => sampleRunOf(ref)?.sizeBytes ?? 0);
      return { deleted: refs, reclaimedBytes: sizes.reduce((a, b) => a + b, 0) };
    },
    downloadRun: ((ref, onProgress, signal) =>
      pretendDownload(sampleRunOf(ref)?.sizeBytes ?? 1)(ref, onProgress, signal)) satisfies DownloadRun,
    loadRun: async (ref: RunRef): Promise<RunWithFiles | null> => {
      await pretend(300);
      const run = sampleRunOf(ref);
      return run ? { run, files: sampleFiles(run) } : null;
    },
    readText: async (ref: RunRef, path: string) => {
      await pretend(400);
      const run = sampleRunOf(ref);
      return run ? sampleExchanges(run, path.split('/')[1] ?? '') : '';
    },
    downloadFile: () => pretend(500),
  };
}
