import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { describe, expect, it } from 'vitest';
import { collect } from './download';
import { ObservedRunSchema } from './generated/heracles/v1/control_pb';
import { actorsOf, runFromWire } from './observedRuns';

const at = (iso: string) => timestampFromDate(new Date(iso));

describe('runFromWire', () => {
  it('maps a closed run with its exits, conditioning, source and simulation start', () => {
    const run = runFromWire(
      create(ObservedRunSchema, {
        scenarioId: 'swat',
        runId: '20261215T101500Z',
        started: at('2026-12-15T10:15:00Z'),
        closed: at('2026-12-15T11:00:00Z'),
        closeReason: 'destroy',
        notes: ['manual stop'],
        sizeBytes: 2048n,
        formatVersion: 2,
        nodeExits: [{ node: 'plc-1', exitCode: 137, at: at('2026-12-15T10:40:00Z') }],
        nodeActions: [
          {
            node: 'plc-1',
            action: 'stop',
            start: at('2026-12-15T10:20:00Z'),
            end: at('2026-12-15T10:20:05Z'),
          },
          {
            node: 'plc-1',
            action: 'reset',
            start: at('2026-12-15T10:21:00Z'),
            end: at('2026-12-15T10:21:09Z'),
            error: 'no space left',
          },
          { node: 'plc-1', action: 'start', start: at('2026-12-15T10:22:00Z') },
        ],
        pauses: [
          { start: at('2026-12-15T10:35:00Z'), end: at('2026-12-15T10:36:00Z'), error: 'freezer busy' },
          { start: at('2026-12-15T10:55:00Z'), reason: 'disk full' },
        ],
        conditioningChanges: [
          {
            node: 'sw-1',
            iface: 'eth1',
            outbound: {
              delay: { seconds: 0n, nanos: 20_000_000 },
              lossPercent: 1.5,
              corruptPercent: 0.5,
              rateBitsPerSec: 1_000_000n,
            },
            at: at('2026-12-15T10:30:00Z'),
          },
        ],
        source: { tree: 'abc', commit: 'def', clean: true },
        start: { at: at('2026-12-15T10:15:02Z') },
      }),
    );
    expect(run).toMatchObject({
      scenarioId: 'swat',
      started: '2026-12-15T10:15:00.000Z',
      closed: '2026-12-15T11:00:00.000Z',
      closeReason: 'destroy',
      inProgress: false,
      sizeBytes: 2048,
      simulationStart: '2026-12-15T10:15:02.000Z',
      actors: [],
    });
    expect(run.nodeExits).toEqual([{ node: 'plc-1', exitCode: 137, at: '2026-12-15T10:40:00.000Z' }]);
    expect(run.nodeActions).toEqual([
      {
        node: 'plc-1',
        action: 'stop',
        start: '2026-12-15T10:20:00.000Z',
        end: '2026-12-15T10:20:05.000Z',
      },
      {
        node: 'plc-1',
        action: 'reset',
        start: '2026-12-15T10:21:00.000Z',
        end: '2026-12-15T10:21:09.000Z',
        error: 'no space left',
      },
      { node: 'plc-1', action: 'start', start: '2026-12-15T10:22:00.000Z' },
    ]);
    expect(run.pauses).toEqual([
      { start: '2026-12-15T10:35:00.000Z', end: '2026-12-15T10:36:00.000Z', error: 'freezer busy' },
      { start: '2026-12-15T10:55:00.000Z', reason: 'disk full' },
    ]);
    expect(run.conditioningChanges[0]?.outbound).toEqual({
      delayMs: 20,
      lossPercent: 1.5,
      corruptPercent: 0.5,
      rateBitsPerSec: 1_000_000,
    });
    expect(run.conditioningChanges[0]).not.toHaveProperty('inbound');
  });

  it('keeps why a run cannot be read, and its unknown start empty', () => {
    const run = runFromWire(
      create(ObservedRunSchema, { scenarioId: 's', runId: 'r', loadError: 'not JSON' }),
    );
    expect(run.loadError).toBe('not JSON');
    expect(run.started).toBe('');
  });

  it('leaves out what a recording run does not have, and a close reason it does not know', () => {
    const run = runFromWire(
      create(ObservedRunSchema, { scenarioId: 's', runId: 'r', inProgress: true, closeReason: 'vanished' }),
    );
    expect(run.inProgress).toBe(true);
    expect(run).not.toHaveProperty('closed');
    expect(run).not.toHaveProperty('closeReason');
    expect(run).not.toHaveProperty('source');
  });
});

describe('actorsOf', () => {
  it('names the nodes that have recorded model calls, in order', () => {
    expect(
      actorsOf([
        { path: 'run.json', sizeBytes: 1 },
        { path: 'model/red-team/exchanges.jsonl', sizeBytes: 9 },
        { path: 'model/blue-team/exchanges.jsonl', sizeBytes: 9 },
        { path: 'model/red-10/exchanges.jsonl', sizeBytes: 9 },
        { path: 'model/red-2/exchanges.jsonl', sizeBytes: 9 },
        { path: 'model/blue-team/bodies/1.json', sizeBytes: 9 },
        { path: 'nodes/plc-1/exchanges.jsonl', sizeBytes: 9 },
      ]),
    ).toEqual(['blue-team', 'red-2', 'red-10', 'red-team']);
  });
});

describe('collect', () => {
  it('joins the chunks of a stream and reports the bytes as they arrive', async () => {
    async function* stream() {
      await Promise.resolve();
      yield { chunk: new Uint8Array([104, 105]) };
      yield { chunk: new Uint8Array([33]) };
    }
    const seen: number[] = [];
    const blob = await collect(stream(), (n) => seen.push(n));
    expect(await blob.text()).toBe('hi!');
    expect(seen).toEqual([2, 3]);
  });
});
