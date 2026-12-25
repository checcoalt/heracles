import { count } from '../../format/plural';
/** Pure logic of the Observed Runs page: outcomes, filters, sums, timeline and file groups. */
import { formatFull, type TagTone, type TimelineEvent } from '../../components';
import { formatBytes } from '../../format/bytes';
import {
  CheckIcon,
  CircleIcon,
  CpuIcon,
  FailIcon,
  InfoIcon,
  NetworkIcon,
  PauseIcon,
  PlayIcon,
  WarningIcon,
  type IconComponent,
} from '../../icons';
import type { LinkConditioning, ModelExchange, ObservedFile, ObservedRun, RunRef } from './types';

/** How a run ended, or that it has not. */
export type Outcome = 'recording' | 'ended' | 'shutdown' | 'failed' | 'cut';

/** The word, tone and icon of each outcome; the word always says it, so color is never alone. */
export const OUTCOME: Record<Outcome, { label: string; tone: TagTone; icon: IconComponent }> = {
  recording: {
    label: 'Recording',
    tone: 'success',
    icon: CircleIcon,
  },
  ended: {
    label: 'Ended',
    tone: 'muted',
    icon: CheckIcon,
  },
  shutdown: {
    label: 'Backend stopped',
    tone: 'muted',
    icon: CheckIcon,
  },
  failed: {
    label: 'Failed',
    tone: 'danger',
    icon: FailIcon,
  },
  cut: {
    label: 'Cut short',
    tone: 'warning',
    icon: WarningIcon,
  },
};

/** The run's outcome. A run neither closed nor in progress was cut short by a backend crash. */
export function outcomeOf(run: ObservedRun): Outcome {
  if (run.inProgress) return 'recording';
  switch (run.closeReason) {
    case 'destroy':
      return 'ended';
    case 'shutdown':
      return 'shutdown';
    case 'failed':
      return 'failed';
    default:
      return 'cut';
  }
}

/** The key of a run across scenarios. */
export function runKey(r: RunRef): string {
  return `${r.scenarioId}/${r.runId}`;
}

/** A property worth seeing in the list, beside the outcome. */
export interface RunFlag {
  label: string;
  tone: TagTone;
  icon: IconComponent;
}

/** Truncated, node exits, pauses, notes and actors, in that order. */
export function flagsOf(run: ObservedRun): RunFlag[] {
  const flags: RunFlag[] = [];
  if (run.truncated) flags.push({ label: 'Truncated', tone: 'warning', icon: WarningIcon });
  if (run.nodeExits.length > 0)
    flags.push({ label: count(run.nodeExits.length, 'node exit'), tone: 'warning', icon: WarningIcon });
  const pauses = run.pauses.filter((p) => !p.error).length;
  if (pauses > 0) flags.push({ label: count(pauses, 'pause'), tone: 'muted', icon: PauseIcon });
  if (run.notes.length > 0)
    flags.push({ label: count(run.notes.length, 'note'), tone: 'muted', icon: InfoIcon });
  if (run.actors.length > 0)
    flags.push({ label: count(run.actors.length, 'actor'), tone: 'muted', icon: CpuIcon });
  return flags;
}

/** Something went wrong: a failure, a crash, the budget, a node exit, or something noted. */
export function hasProblems(run: ObservedRun): boolean {
  const o = outcomeOf(run);
  return o === 'failed' || o === 'cut' || run.truncated || run.nodeExits.length > 0 || run.notes.length > 0;
}

const MINUTE_MS = 60_000;
const HOUR_MS = 60 * MINUTE_MS;
const DAY_MS = 24 * HOUR_MS;

/** "3 h 40 min", "47 min", "Under 1 min", "2 d 3 h". */
export function formatDuration(ms: number): string {
  if (ms < MINUTE_MS) return 'Under 1 min';
  const days = Math.floor(ms / DAY_MS);
  const hours = Math.floor((ms % DAY_MS) / HOUR_MS);
  const minutes = Math.floor((ms % HOUR_MS) / MINUTE_MS);
  if (days > 0) return `${String(days)} d ${String(hours)} h`;
  if (hours > 0) return `${String(hours)} h ${String(minutes).padStart(2, '0')} min`;
  return `${String(minutes)} min`;
}

/** How long the run lasted, "so far" while recording; unknown for a run cut short. */
export function durationText(run: ObservedRun, now: Date): string {
  const start = new Date(run.started).getTime();
  if (run.closed) return formatDuration(new Date(run.closed).getTime() - start);
  if (run.inProgress) return `${formatDuration(now.getTime() - start)} so far`;
  return 'Unknown';
}

/** The duration as a number, for sorting; a run cut short sorts last. */
export function durationMs(run: ObservedRun, now: Date): number {
  const start = new Date(run.started).getTime();
  if (run.closed) return new Date(run.closed).getTime() - start;
  if (run.inProgress) return now.getTime() - start;
  return -1;
}

/** The short form of a git id. */
export function shortId(id: string): string {
  return id.slice(0, 7);
}

/** A case-insensitive search over the run id, the scenario, the commit and the tree. */
export function matchesSearch(run: ObservedRun, scenarioName: string, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [run.runId, run.scenarioId, scenarioName, run.source?.commit, run.source?.tree].some((v) =>
    v?.toLowerCase().includes(q),
  );
}

/** The Outcome filter: any, recording, ended with nothing to look at, or with problems. */
export type OutcomeFilter = '' | 'recording' | 'clean' | 'problems';

export function matchesOutcome(run: ObservedRun, f: OutcomeFilter): boolean {
  switch (f) {
    case '':
      return true;
    case 'recording':
      return run.inProgress;
    case 'clean':
      return !run.inProgress && !hasProblems(run);
    case 'problems':
      return hasProblems(run);
  }
}

/** The Started filter, in days; empty for any time. */
export function matchesStarted(run: ObservedRun, days: string, now: Date): boolean {
  if (!days) return true;
  return now.getTime() - new Date(run.started).getTime() <= Number(days) * DAY_MS;
}

/** The space each scenario's runs take, largest first. */
export function spaceByScenario(
  runs: readonly ObservedRun[],
): { scenarioId: string; runs: number; bytes: number }[] {
  const by = new Map<string, { scenarioId: string; runs: number; bytes: number }>();
  for (const r of runs) {
    const cur = by.get(r.scenarioId) ?? { scenarioId: r.scenarioId, runs: 0, bytes: 0 };
    cur.runs += 1;
    cur.bytes += r.sizeBytes;
    by.set(r.scenarioId, cur);
  }
  return [...by.values()].sort((a, b) => b.bytes - a.bytes);
}

/** The total size of some runs. */
export function totalBytes(runs: readonly ObservedRun[]): number {
  return runs.reduce((s, r) => s + Math.max(0, r.sizeBytes), 0);
}

/** One direction of a link's conditioning in words: "delay 50 ms, loss 2 percent", or "clean". */
export function conditioningText(c: LinkConditioning | undefined): string {
  if (!c) return 'clean';
  const parts = [
    c.delayMs !== undefined && `delay ${String(c.delayMs)} ms`,
    c.jitterMs !== undefined && `jitter ${String(c.jitterMs)} ms`,
    c.lossPercent !== undefined && `loss ${String(c.lossPercent)} percent`,
    c.rateKbit !== undefined && `rate ${String(c.rateKbit)} kbit/s`,
  ].filter((p): p is string => typeof p === 'string');
  return parts.length > 0 ? parts.join(', ') : 'clean';
}

/** The local clock time "10:14:55", with the date in front when it is not the run's first day. */
export function eventTime(at: string, startedAt: string): string {
  const d = new Date(at);
  const clock = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  if (d.toDateString() === new Date(startedAt).toDateString()) return clock;
  return `${d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, ${clock}`;
}

const CLOSE_TEXT: Record<NonNullable<ObservedRun['closeReason']>, string> = {
  destroy: 'Scenario destroyed',
  shutdown: 'The backend stopped',
  failed: 'The deploy failed, or a fatal error stopped the scenario',
};

/** What the timeline calls each operation on a node; one it does not know keeps its own word. */
const ACTION_TITLE: Partial<Record<string, string>> = {
  stop: 'Node stopped',
  start: 'Node started again',
  reset: 'Node reset',
};

/** The run's events in order: opened, what happened while it went on, then its end. */
export function timelineOf(run: ObservedRun): TimelineEvent[] {
  const at = (iso: string) => ({ time: eventTime(iso, run.started), dateTime: iso });
  const middle = [
    ...(run.simulationStart
      ? [
          {
            id: 'start',
            ...at(run.simulationStart),
            title: 'Simulation start',
            detail: 'Every plant, controller and openplc node took its first step',
            icon: PlayIcon,
            tone: 'accent' as const,
          },
        ]
      : []),
    ...run.conditioningChanges.map((c, i) => ({
      id: `cond-${String(i)}`,
      ...at(c.at),
      title: 'Link conditioning changed',
      detail: `${c.node}:${c.iface} outbound ${conditioningText(c.outbound)}; inbound ${conditioningText(c.inbound)}`,
      icon: NetworkIcon,
    })),
    ...run.nodeExits.map((e, i) => ({
      id: `exit-${String(i)}`,
      ...at(e.at),
      title: 'Node exit',
      detail: `${e.node} stopped on its own, exit code ${String(e.exitCode)}`,
      icon: WarningIcon,
      tone: 'warning' as const,
    })),
    ...run.nodeActions.map((a, i) => ({
      id: `action-${String(i)}`,
      ...at(a.start),
      ...(a.error
        ? { title: `Node ${a.action} failed`, detail: `${a.node}: ${a.error}`, tone: 'warning' as const }
        : {
            title: ACTION_TITLE[a.action] ?? `Node ${a.action}`,
            detail: `${a.node}${a.action === 'reset' ? ', from its image' : ''}${a.end ? '' : ', with no end recorded'}`,
          }),
      icon: CpuIcon,
    })),
    ...run.pauses.flatMap((p, i) => {
      const id = `pause-${String(i)}`;
      if (p.error)
        return [
          {
            id,
            ...at(p.start),
            title: 'Pause failed',
            detail: `Some nodes were frozen until it was undone: ${p.error}`,
            icon: PauseIcon,
            tone: 'warning' as const,
          },
        ];
      const paused = { id, ...at(p.start), title: 'Paused', detail: 'Every node was frozen from here on' };
      const resumed = p.end && {
        id: `${id}-end`,
        ...at(p.end),
        title: 'Resumed',
        detail: 'Every node runs again',
        icon: PlayIcon,
      };
      return [{ ...paused, icon: PauseIcon }, ...(resumed ? [resumed] : [])];
    }),
  ];
  middle.sort((a, b) => Date.parse(a.dateTime) - Date.parse(b.dateTime));
  const end: TimelineEvent = run.inProgress
    ? {
        id: 'end',
        time: 'now',
        title: 'Recording',
        detail: `${formatBytes(run.sizeBytes)} so far`,
        icon: CircleIcon,
        tone: 'success',
      }
    : run.closed && run.closeReason
      ? {
          id: 'end',
          ...at(run.closed),
          title: run.closeReason === 'failed' ? 'Run failed' : 'Run closed',
          detail: CLOSE_TEXT[run.closeReason],
          icon: run.closeReason === 'failed' ? FailIcon : CheckIcon,
          ...(run.closeReason === 'failed' ? { tone: 'danger' as const } : {}),
        }
      : {
          id: 'end',
          time: 'Unknown',
          title: 'Cut short',
          detail: 'The backend stopped without closing the run; its files end where writing stopped',
          icon: WarningIcon,
          tone: 'warning',
        };
  return [
    {
      id: 'open',
      ...at(run.started),
      title: 'Run opened',
      detail: run.source ? `Deploy of tree ${shortId(run.source.tree)}` : 'Deploy',
      icon: CircleIcon,
    },
    ...middle,
    end,
  ];
}

/** The runs a clean-up by age would delete: started before the cutoff, not recording, in scope. */
export function olderThan(runs: readonly ObservedRun[], cutoff: Date, scenarioId: string): ObservedRun[] {
  return runs.filter(
    (r) =>
      !r.inProgress &&
      new Date(r.started).getTime() < cutoff.getTime() &&
      (scenarioId === '' || r.scenarioId === scenarioId),
  );
}

/** A unit a clean-up age is typed in. */
export type AgeUnit = 'hours' | 'days' | 'weeks';

const UNIT_MS: Record<AgeUnit, number> = { hours: HOUR_MS, days: DAY_MS, weeks: 7 * DAY_MS };

/** The instant runs must have started before to be older than `amount` units, seen from `now`. */
export function ageCutoff(amount: number, unit: AgeUnit, now: Date): Date {
  return new Date(now.getTime() - amount * UNIT_MS[unit]);
}

/** A file group of the Files tab: one kind of data, its files and their size. */
export interface FileGroup {
  id: string;
  title: string;
  files: ObservedFile[];
  bytes: number;
}

const GROUPS: readonly { id: string; title: string; test: (path: string) => boolean }[] = [
  { id: 'run', title: 'Run record', test: (p) => p === 'run.json' },
  { id: 'pcap', title: 'Packet captures', test: (p) => p.startsWith('pcap/') },
  { id: 'can', title: 'CAN frames', test: (p) => p.startsWith('can/') },
  { id: 'logs', title: 'Container logs', test: (p) => p.startsWith('logs/') },
  { id: 'signals', title: 'Signals', test: (p) => /^signals-\d+\.jsonl$/.test(p) },
  { id: 'model', title: 'Model calls', test: (p) => p.startsWith('model/') },
  { id: 'seeds', title: 'Files copied in', test: (p) => p.startsWith('seeds/') },
  { id: 'specs', title: 'Compiled specs', test: (p) => p.startsWith('specs/') },
  { id: 'resets', title: 'Files copied out before a reset', test: (p) => p.startsWith('resets/') },
  { id: 'files', title: 'Files copied out', test: (p) => p.startsWith('files/') },
];

/** The files by kind of data, in a fixed order; anything unknown goes last under Other files. */
export function fileGroups(files: readonly ObservedFile[]): FileGroup[] {
  const groups = new Map<string, FileGroup>();
  for (const f of files) {
    const g = GROUPS.find((x) => x.test(f.path)) ?? { id: 'other', title: 'Other files' };
    const cur = groups.get(g.id) ?? { id: g.id, title: g.title, files: [], bytes: 0 };
    cur.files.push(f);
    cur.bytes += f.sizeBytes;
    groups.set(g.id, cur);
  }
  const order = [...GROUPS.map((g) => g.id), 'other'];
  return [...groups.values()].sort((a, b) => order.indexOf(a.id) - order.indexOf(b.id));
}

/** The model calls of one actor, read from its exchanges.jsonl; lines that do not parse are counted. */
export function parseExchanges(text: string): { calls: ModelExchange[]; unreadable: number } {
  const calls: ModelExchange[] = [];
  let unreadable = 0;
  for (const line of text.split('\n')) {
    if (!line.trim()) continue;
    try {
      const r = JSON.parse(line) as Record<string, unknown>;
      if (typeof r.id !== 'string' || typeof r.started !== 'string') throw new Error('no id');
      const str = (k: string) => (typeof r[k] === 'string' ? r[k] : '');
      const num = (k: string) => (typeof r[k] === 'number' ? r[k] : 0);
      calls.push({
        id: r.id,
        node: str('node'),
        provider: str('provider'),
        method: str('method'),
        uri: str('uri'),
        started: r.started,
        finished: str('finished'),
        status: num('status'),
        requestBytes: num('request_bytes'),
        responseBytes: num('response_bytes'),
        ...(str('error') ? { error: str('error') } : {}),
      });
    } catch {
      unreadable += 1;
    }
  }
  return { calls, unreadable };
}

/** A call's outcome as a Tag: the HTTP status, or "No response". */
export function callStatus(c: ModelExchange): { label: string; tone: TagTone } {
  if (c.status === 0) return { label: 'No response', tone: 'danger' };
  if (c.status >= 200 && c.status < 300) return { label: String(c.status), tone: 'success' };
  return { label: String(c.status), tone: c.status >= 500 || c.status === 429 ? 'danger' : 'warning' };
}

/** How long a call took, "8.4 s"; unknown while it has no end. */
export function callDuration(c: ModelExchange): string {
  if (!c.finished) return 'Unknown';
  const ms = new Date(c.finished).getTime() - new Date(c.started).getTime();
  return ms < 1000 ? `${String(Math.max(0, ms))} ms` : `${(ms / 1000).toFixed(1)} s`;
}

/** The Python that opens the run with the SDK. */
export function sdkSnippet(run: RunRef): string {
  return [
    'from heracles import Heracles',
    '',
    'with Heracles() as client:',
    `    run = client.scenario("${run.scenarioId}").run("${run.runId}")`,
    '    print(run.info)',
    '    signals = run.signals()',
  ].join('\n');
}

/** The full date and time of a run's start: "13 Dec 2026, 10:14". */
export function startedText(run: ObservedRun): string {
  return formatFull(new Date(run.started));
}

/** The archive name a whole-run download saves as. */
export function archiveName(run: RunRef): string {
  return `${run.scenarioId}-${run.runId}.tar.gz`;
}
