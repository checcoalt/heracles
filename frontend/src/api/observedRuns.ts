import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt';
import { msOf } from './duration';
import type { DownloadRun } from '../screens/observedRuns/downloads';
import type {
  DeleteResult,
  LinkConditioning,
  ObservedFile,
  ObservedRun,
  RunRef,
  RunWithFiles,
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

/** What a link direction did to its frames; a field the wire leaves unset or zero stays absent. */
function conditioningFromWire(c: WireConditioning | undefined): LinkConditioning | undefined {
  if (!c) return undefined;
  return {
    ...(c.delay && msOf(c.delay) > 0 && { delayMs: msOf(c.delay) }),
    ...(c.jitter && msOf(c.jitter) > 0 && { jitterMs: msOf(c.jitter) }),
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
    nodeActions: r.nodeActions.map((a) => ({
      node: a.node,
      action: a.action,
      start: a.start ? iso(a.start) : '',
      ...(a.end && { end: iso(a.end) }),
      ...(a.error && { error: a.error }),
    })),
    pauses: r.pauses.map((p) => ({
      start: p.start ? iso(p.start) : '',
      ...(p.end && { end: iso(p.end) }),
      ...(p.error && { error: p.error }),
    })),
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
  /** One run with its files and the actors they name, or null when its scenario has no such run. */
  loadRun: (ref: RunRef): Promise<RunWithFiles | null> =>
    call(async () => {
      const [wire] = (await controlClient.listObservedRuns(ref)).runs;
      if (!wire) return null;
      const { files: listed } = await controlClient.listObservedFiles(ref);
      const files = listed.map((f) => ({ path: f.path, sizeBytes: Number(f.sizeBytes) }));
      return { run: { ...runFromWire(wire), actors: actorsOf(files) }, files };
    }),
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
