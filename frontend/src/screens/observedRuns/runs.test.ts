import { describe, expect, it } from 'vitest';
import {
  actorsOf,
  ageCutoff,
  conditioningText,
  durationMs,
  durationText,
  fileGroups,
  flagsOf,
  formatDuration,
  hasProblems,
  matchesOutcome,
  matchesSearch,
  olderThan,
  outcomeOf,
  sdkSnippet,
  scenarioOptions,
  spaceByScenario,
  startedText,
  timelineOf,
} from './runs';
import type { ObservedRun } from './types';

const base: ObservedRun = {
  scenarioId: 'swat',
  runId: '20261213T101455Z',
  started: '2026-12-13T10:14:55Z',
  inProgress: false,
  notes: [],
  sizeBytes: 100,
  formatVersion: 2,
  nodeExits: [],
  nodeActions: [],
  pauses: [],
  conditioningChanges: [],
};
const ended: ObservedRun = { ...base, closed: '2026-12-13T13:54:57Z', closeReason: 'destroy' };
const now = new Date('2026-12-13T12:00:00Z');

describe('outcomeOf', () => {
  it('maps every closing to its outcome, and none to cut short', () => {
    expect(outcomeOf({ ...base, inProgress: true })).toBe('recording');
    expect(outcomeOf(ended)).toBe('ended');
    expect(outcomeOf({ ...ended, closeReason: 'shutdown' })).toBe('shutdown');
    expect(outcomeOf({ ...ended, closeReason: 'failed' })).toBe('failed');
    expect(outcomeOf(base)).toBe('cut');
    expect(outcomeOf({ ...base, loadError: 'not JSON' })).toBe('unreadable');
  });
});

describe('flags and problems', () => {
  it('lists node exits and notes in that order', () => {
    const run = {
      ...ended,
      nodeExits: [{ node: 'a', exitCode: 1, at: ended.started }],
      notes: ['x', 'y'],
    };
    expect(flagsOf(run).map((f) => f.label)).toEqual(['1 node exit', '2 notes']);
    expect(hasProblems(run)).toBe(true);
  });

  it('sees no problem in what the operator did: pauses, node stops, starts and resets', () => {
    const run: ObservedRun = {
      ...ended,
      pauses: [{ start: ended.started, end: ended.started }],
      nodeActions: [{ node: 'a', action: 'reset', start: ended.started, end: ended.started }],
    };
    expect(hasProblems(run)).toBe(false);
    expect(flagsOf(run).map((f) => f.label)).toEqual(['1 pause']);
    const undone = { start: ended.started, end: ended.started, error: 'freezer busy' };
    expect(flagsOf({ ...ended, pauses: [undone] })).toEqual([]);
    expect(hasProblems({ ...ended, pauses: [{ start: ended.started, reason: 'disk full' }] })).toBe(true);
  });

  it('sees no problem in a clean ended run', () => {
    expect(hasProblems(ended)).toBe(false);
    expect(matchesOutcome(ended, 'clean')).toBe(true);
    expect(matchesOutcome({ ...base, inProgress: true }, 'clean')).toBe(false);
    expect(matchesOutcome(base, 'problems')).toBe(true);
    expect(hasProblems({ ...base, inProgress: false, loadError: 'not JSON' })).toBe(true);
  });
});

describe('durations', () => {
  it('formats minutes, hours and days', () => {
    expect(formatDuration(30_000)).toBe('Under 1 min');
    expect(formatDuration(47 * 60_000)).toBe('47 min');
    expect(formatDuration((3 * 60 + 5) * 60_000)).toBe('3 h 05 min');
    expect(formatDuration(51 * 3_600_000)).toBe('2 d 3 h');
  });

  it('says so far while recording and unknown when cut short', () => {
    expect(durationText(ended, now)).toBe('3 h 40 min');
    expect(durationText({ ...base, inProgress: true }, now)).toBe('1 h 45 min so far');
    expect(durationText(base, now)).toBe('Unknown');
  });
});

describe('search', () => {
  it('matches the run id, the scenario name and the commit, case-insensitive', () => {
    const run = { ...ended, source: { tree: 'aaaa', commit: '8E1B0D2', clean: true } };
    expect(matchesSearch(run, 'SWaT Stage 1', 'stage')).toBe(true);
    expect(matchesSearch(run, 'SWaT Stage 1', '8e1b')).toBe(true);
    expect(matchesSearch(run, 'SWaT Stage 1', '1013T')).toBe(false);
    expect(matchesSearch(run, 'SWaT Stage 1', '  ')).toBe(true);
  });
});

describe('space and clean-up', () => {
  const runs = [
    { ...ended, sizeBytes: 10 },
    { ...ended, runId: 'b', scenarioId: 'dam', sizeBytes: 50, started: '2026-12-01T00:00:00Z' },
    { ...ended, runId: 'c', sizeBytes: 5, started: '2026-12-02T00:00:00Z' },
    { ...base, runId: 'd', inProgress: true, sizeBytes: 999, started: '2026-11-01T00:00:00Z' },
  ];

  it('sums the space per scenario, largest first', () => {
    expect(spaceByScenario(runs)).toEqual([
      { scenarioId: 'swat', runs: 3, bytes: 1014 },
      { scenarioId: 'dam', runs: 1, bytes: 50 },
    ]);
  });

  it('offers all the scenarios, then each one with runs, largest first', () => {
    expect(scenarioOptions(runs, (id) => id.toUpperCase())).toEqual([
      { value: '', label: 'All scenarios' },
      { value: 'swat', label: 'SWAT' },
      { value: 'dam', label: 'DAM' },
    ]);
  });

  it('never picks a run whose start is not known', () => {
    const unknown = { ...base, runId: 'e', started: '', loadError: 'not JSON' };
    expect(olderThan([unknown], now, '')).toEqual([]);
    expect(startedText(unknown)).toBe('Unknown start');
  });

  it('never picks a recording run, and keeps to the chosen scenario', () => {
    const cutoff = ageCutoff(7, 'days', now);
    expect(olderThan(runs, cutoff, '').map((r) => r.runId)).toEqual(['b', 'c']);
    expect(olderThan(runs, cutoff, 'dam').map((r) => r.runId)).toEqual(['b']);
    expect(ageCutoff(2, 'weeks', now).toISOString()).toBe('2026-11-29T12:00:00.000Z');
  });
});

describe('timelineOf', () => {
  it('puts the events in time order between the opening and the end', () => {
    const run: ObservedRun = {
      ...ended,
      simulationStart: '2026-12-13T10:15:31Z',
      nodeExits: [{ node: 'attacker', exitCode: 1, at: '2026-12-13T12:58:03Z' }],
      conditioningChanges: [
        {
          node: 'plc1',
          iface: 'eth0',
          outbound: { delayMs: 50, lossPercent: 2 },
          at: '2026-12-13T10:40:12Z',
        },
      ],
    };
    const events = timelineOf(run);
    expect(events.map((e) => e.title)).toEqual([
      'Run opened',
      'Simulation start',
      'Link conditioning changed',
      'Node exit',
      'Run closed',
    ]);
    expect(events[2]?.detail).toBe('plc1:eth0 outbound delay 50 ms, loss 2 percent; inbound clean');
  });

  it('tells the pauses and what was done to single nodes, a failure with its reason', () => {
    const events = timelineOf({
      ...ended,
      pauses: [
        { start: '2026-12-13T11:00:00Z', end: '2026-12-13T11:02:00Z' },
        { start: '2026-12-13T11:30:00Z', end: '2026-12-13T11:30:01Z', error: 'node "hmi": freezer busy' },
        { start: '2026-12-13T13:00:00Z', reason: 'the disk has less than 2.0 GiB free' },
      ],
      nodeActions: [
        { node: 'plc1', action: 'stop', start: '2026-12-13T10:30:00Z', end: '2026-12-13T10:30:02Z' },
        { node: 'plc1', action: 'start', start: '2026-12-13T10:31:00Z', end: '2026-12-13T10:31:02Z' },
        { node: 'hmi', action: 'reset', start: '2026-12-13T12:00:00Z', end: '2026-12-13T12:00:09Z' },
        {
          node: 'hmi',
          action: 'stop',
          start: '2026-12-13T12:30:00Z',
          end: '2026-12-13T12:30:15Z',
          error: 'the docker daemon cannot be reached',
        },
        { node: 'hmi', action: 'start', start: '2026-12-13T13:30:00Z' },
      ],
    });
    expect(events.slice(1, -1).map((e) => [e.title, e.detail])).toEqual([
      ['Node stopped', 'plc1'],
      ['Node started again', 'plc1'],
      ['Paused', 'Every node was frozen from here on'],
      ['Resumed', 'Every node runs again'],
      ['Pause failed', 'Some nodes were frozen until it was undone: node "hmi": freezer busy'],
      ['Node reset', 'hmi, from its image'],
      ['Node stop failed', 'hmi: the docker daemon cannot be reached'],
      ['Paused by the observer', 'Every node was frozen from here on: the disk has less than 2.0 GiB free'],
      ['Node started again', 'hmi, with no end recorded'],
    ]);
  });

  it('ends a recording run with now and a cut-short one with unknown', () => {
    expect(timelineOf({ ...base, inProgress: true }).at(-1)?.time).toBe('now');
    expect(timelineOf(base).at(-1)?.title).toBe('Cut short');
    expect(timelineOf({ ...ended, closeReason: 'failed' }).at(-1)?.tone).toBe('danger');
  });

  it('writes a link with nothing set as clean', () => {
    expect(conditioningText({})).toBe('clean');
    expect(conditioningText({ rateBitsPerSec: 512_000, jitterMs: 3 })).toBe('jitter 3 ms, rate 512 kbit/s');
    expect(conditioningText({ corruptPercent: 1.5 })).toBe('corruption 1.5 percent');
  });
});

describe('fileGroups', () => {
  it('groups by kind in a fixed order, unknown paths last', () => {
    const groups = fileGroups([
      { path: 'zz/what', sizeBytes: 1 },
      { path: 'logs/a/a.log', sizeBytes: 2 },
      { path: 'run.json', sizeBytes: 3 },
      { path: 'pcap/a/eth0-000001.pcap', sizeBytes: 4 },
      { path: 'pcap/a/eth0-000002.pcap', sizeBytes: 5 },
      { path: 'signals-000001.jsonl', sizeBytes: 6 },
      { path: 'resets/hmi/1/etc/hosts', sizeBytes: 7 },
    ]);
    expect(groups.map((g) => [g.title, g.files.length, g.bytes])).toEqual([
      ['Run record', 1, 3],
      ['Packet captures', 2, 9],
      ['Container logs', 1, 2],
      ['Signals', 1, 6],
      ['Files copied out before a reset', 1, 7],
      ['Other files', 1, 1],
    ]);
  });
});

it('writes an SDK snippet naming the run', () => {
  expect(sdkSnippet(ended)).toContain('client.scenario("swat").run("20261213T101455Z")');
});

describe('durationMs', () => {
  it('measures a run to its close, or to now, and knows none for one cut short', () => {
    const now = new Date('2026-12-13T10:16:55Z');
    expect(durationMs({ ...base, closed: '2026-12-13T10:15:55Z' }, now)).toBe(60_000);
    expect(durationMs({ ...base, inProgress: true }, now)).toBe(120_000);
    expect(durationMs(base, now)).toBeUndefined();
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
