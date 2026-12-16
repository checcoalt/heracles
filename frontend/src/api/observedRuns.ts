import { timestampDate, type Duration, type Timestamp } from '@bufbuild/protobuf/wkt';
import type { DownloadRun } from '../screens/observedRuns/downloads';
import type {
  DeleteResult,
  LinkConditioning,
  ObservedFile,
  ObservedRun,
  RunRef,
} from '../screens/observedRuns/types';
import { controlClient } from './client';
import { collect, saveBlob } from './download';
import { call } from './errors';
import type { ObservedRun as WireRun } from './generated/heracles/v1/control_pb';
import type { LinkConditioning as WireConditioning } from './generated/heracles/v1/topology_pb';

const CLOSE_REASONS = ['destroy', 'shutdown', 'failed'] as const;

/** Where an actor's model calls are recorded inside a run. */
const EXCHANGES = /^model\/([^/]+)\/exchanges\.jsonl$/;

/** A wire time as ISO 8601. */
function iso(t: Timestamp): string {
  return timestampDate(t).toISOString();
}

/** A wire duration in milliseconds. */
function millis(d: Duration): number {
  return Number(d.seconds) * 1000 + d.nanos / 1e6;
}

/** What a link direction did to its frames; a field the wire leaves unset or zero stays absent. */
function conditioningFromWire(c: WireConditioning | undefined): LinkConditioning | undefined {
  if (!c) return undefined;
  return {
    ...(c.delay && millis(c.delay) > 0 && { delayMs: millis(c.delay) }),
    ...(c.jitter && millis(c.jitter) > 0 && { jitterMs: millis(c.jitter) }),
    ...(c.lossPercent > 0 && { lossPercent: c.lossPercent }),
    ...(c.rateBitsPerSec > 0n && { rateKbit: Number(c.rateBitsPerSec) / 1000 }),
  };
}

/**
 * One wire run as the pages read it. The wire does not name a run's actors: `actors` is empty
 * here, and the run page fills it from the run's files.
 */
export function runFromWire(r: WireRun): ObservedRun {
  const closeReason = CLOSE_REASONS.find((c) => c === r.closeReason);
  return {
    scenarioId: r.scenarioId,
    runId: r.runId,
    started: r.started ? iso(r.started) : '',
    ...(r.closed && { closed: iso(r.closed) }),
    ...(closeReason && { closeReason }),
    inProgress: r.inProgress,
    truncated: r.truncated,
    notes: r.notes,
    sizeBytes: Number(r.sizeBytes),
    formatVersion: r.formatVersion,
    nodeExits: r.nodeExits.map((e) => ({ node: e.node, exitCode: e.exitCode, at: e.at ? iso(e.at) : '' })),
    conditioningChanges: r.conditioningChanges.map((c) => {
      const outbound = conditioningFromWire(c.outbound);
      const inbound = conditioningFromWire(c.inbound);
      return {
        node: c.node,
        iface: c.iface,
        ...(outbound && { outbound }),
        ...(inbound && { inbound }),
        at: c.at ? iso(c.at) : '',
      };
    }),
    ...(r.source && { source: { tree: r.source.tree, commit: r.source.commit, clean: r.source.clean } }),
    ...(r.start?.at && { simulationStart: iso(r.start.at) }),
    actors: [],
  };
}

/** The actors of a run: the nodes whose model calls its files record, by name. */
export function actorsOf(files: readonly ObservedFile[]): string[] {
  return files.flatMap((f) => EXCHANGES.exec(f.path)?.[1] ?? []).sort();
}

/** Lists a run's files. */
function listFiles(ref: RunRef): Promise<ObservedFile[]> {
  return call(async () => {
    const { files } = await controlClient.listObservedFiles(ref);
    return files.map((f) => ({ path: f.path, sizeBytes: Number(f.sizeBytes) }));
  });
}

/** One file of a run, whole. */
function fileBlob(ref: RunRef, path: string): Promise<Blob> {
  return call(() => collect(controlClient.downloadObservedFile({ ...ref, path })));
}

const downloadRun: DownloadRun = (ref, onProgress, signal) =>
  call(async () => {
    const blob = await collect(controlClient.downloadObservedRun(ref, { signal }), onProgress);
    saveBlob(blob, `${ref.scenarioId}-${ref.runId}.tar.gz`);
  });

/** The calls of the Observed runs list and of the page of one run, as their props name them. */
export const observedRunsApi = {
  /** Lists every scenario's runs. */
  load: (): Promise<ObservedRun[]> =>
    call(async () => (await controlClient.listObservedRuns({})).runs.map(runFromWire)),
  /** One run with its actors, or undefined when its scenario has no such run. */
  loadRun: (ref: RunRef): Promise<ObservedRun | undefined> =>
    call(async () => {
      const { runs } = await controlClient.listObservedRuns({ scenarioId: ref.scenarioId });
      const wire = runs.find((r) => r.runId === ref.runId);
      if (!wire) return undefined;
      return { ...runFromWire(wire), actors: actorsOf(await listFiles(ref)) };
    }),
  listFiles,
  /** One file as text, such as an actor's exchanges.jsonl. */
  readText: async (ref: RunRef, path: string): Promise<string> => (await fileBlob(ref, path)).text(),
  /** Saves one file under its own name. */
  downloadFile: async (ref: RunRef, path: string): Promise<void> => {
    saveBlob(await fileBlob(ref, path), path.split('/').pop() ?? path);
  },
  /** Streams the whole run as a tar.gz and saves it; the signal cancels the stream. */
  downloadRun,
  /** Deletes exactly these runs and says which went and how much they freed. */
  deleteRuns: (refs: readonly RunRef[]): Promise<DeleteResult> =>
    call(async () => {
      const r = await controlClient.deleteObservedRuns({ runs: refs.map((ref) => ({ ...ref })) });
      return {
        deleted: r.deleted.map((d) => ({ scenarioId: d.scenarioId, runId: d.runId })),
        reclaimedBytes: Number(r.spaceReclaimedBytes),
      };
    }),
};
