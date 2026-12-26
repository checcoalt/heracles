import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  GetObservedRunResponseSchema,
  Phase,
  ReadSignalsResponseSchema,
  StatusResponseSchema,
} from './generated/heracles/v1/control_pb';

const control = vi.hoisted(() => ({
  status: vi.fn(),
  list: vi.fn(),
  conditionLink: vi.fn(),
  readSignals: vi.fn(),
  downloadObservedFile: vi.fn(),
  getObservedRun: vi.fn(),
}));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  controlClient: control,
}));

const { runApi } = await import('./run');
const { observedRunsApi } = await import('./observedRuns');

describe('the state of a scenario', () => {
  it.each([
    [{ phase: Phase.STOPPED }, { phase: 'stopped', nodes: [], links: [] }],
    [
      { phase: Phase.FAILED, failure: 'image not found' },
      { phase: 'failed', failure: 'image not found', nodes: [], links: [] },
    ],
    [{ phase: Phase.PAUSED }, { phase: 'paused', nodes: [], links: [] }],
    [
      { phase: Phase.PAUSED, pauseReason: 'disk full', runId: 'r1' },
      { phase: 'paused', pauseReason: 'disk full', runId: 'r1', nodes: [], links: [] },
    ],
  ])('reads %o without listing the library', async (status, want) => {
    control.status.mockResolvedValue(create(StatusResponseSchema, status));
    expect(await runApi.state('lab')).toEqual(want);
    expect(control.list).not.toHaveBeenCalled();
  });

  it('gives the links as they were deployed and as they are now', async () => {
    const [a, b] = [
      { node: 'rtu', iface: 'eth1' },
      { node: 'scada', iface: 'eth1' },
    ];
    control.status.mockResolvedValue(
      create(StatusResponseSchema, {
        phase: Phase.RUNNING,
        links: [{ deployed: { a, b, aToB: { lossPercent: 5 } }, current: { a, b } }],
      }),
    );
    expect((await runApi.state('lab')).links).toEqual([
      { deployed: { a, b, aToB: { lossPercent: 5 } }, current: { a, b } },
    ]);
  });
});

describe('a running link', () => {
  it('is conditioned from its first end: a direction left out stays unset, an empty one is sent', async () => {
    control.conditionLink.mockResolvedValue({});
    const a = { node: 'rtu', iface: 'eth1' };
    await runApi.conditionLink('lab', a, { bToA: { lossPercent: 5 } });
    expect(control.conditionLink).toHaveBeenLastCalledWith({
      scenarioId: 'lab',
      ...a,
      inbound: expect.objectContaining({ lossPercent: 5 }) as unknown,
    });
    await runApi.conditionLink('lab', a, { aToB: {} });
    expect(control.conditionLink).toHaveBeenLastCalledWith({
      scenarioId: 'lab',
      ...a,
      outbound: expect.objectContaining({ lossPercent: 0, rateBitsPerSec: 0n }) as unknown,
    });
  });
});

describe('the live signals', () => {
  it('are read in one call and sorted by id', async () => {
    control.readSignals.mockResolvedValue(
      create(ReadSignalsResponseSchema, {
        signals: { valve: {}, level: { value: 0.5, seq: 7n, writer: 'tank' } },
      }),
    );
    expect(await runApi.readSignals('lab')).toEqual([
      { id: 'level', value: 0.5, writes: 7, writer: 'tank' },
      { id: 'valve', value: 0, writes: 0, writer: '' },
    ]);
    expect(control.readSignals).toHaveBeenCalledTimes(1);
  });
});

describe('a file of a run', () => {
  it('is read from the byte asked for, whole however it is cut', async () => {
    async function* chunks() {
      await Promise.resolve();
      yield { chunk: new Uint8Array([1, 2]) };
      yield { chunk: new Uint8Array([3]) };
    }
    control.downloadObservedFile.mockReturnValue(chunks());
    expect([...(await runApi.readRunFile('lab', 'r1', 'model/a/exchanges.jsonl', 7))]).toEqual([1, 2, 3]);
    expect(control.downloadObservedFile).toHaveBeenCalledWith({
      scenarioId: 'lab',
      runId: 'r1',
      path: 'model/a/exchanges.jsonl',
      offset: 7n,
    });
  });
});

describe('one run', () => {
  it('is read with its files and the actors they name, and is null when it is not there', async () => {
    const ref = { scenarioId: 'lab', runId: 'r1' };
    const files = [{ path: 'model/red/exchanges.jsonl', sizeBytes: 9n }];
    control.getObservedRun.mockResolvedValueOnce(create(GetObservedRunResponseSchema, { run: ref, files }));
    expect(await observedRunsApi.loadRun(ref)).toMatchObject({
      run: { runId: 'r1', actors: ['red'] },
      files: [{ path: 'model/red/exchanges.jsonl', sizeBytes: 9 }],
    });
    control.getObservedRun.mockRejectedValueOnce(new ConnectError('no run', Code.NotFound));
    expect(await observedRunsApi.loadRun(ref)).toBeNull();
    control.getObservedRun.mockRejectedValueOnce(new ConnectError('disk gone', Code.Internal));
    await expect(observedRunsApi.loadRun(ref)).rejects.toThrow('disk gone');
  });
});
