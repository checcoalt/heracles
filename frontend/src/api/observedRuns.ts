import { compareNames } from '../format/names';
import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt';
import { conditioningFromWire } from './conditioning';
import type { DownloadRun } from '../screens/observedRuns/downloads';
import type { ObservedFile, ObservedRun, RunRef, RunWithFiles } from '../screens/observedRuns/types';
import { controlClient } from './client';
import { collect, saveBlob } from './download';
import { ApiError, call } from './errors';
import type { ObservedRun as WireRun } from './generated/heracles/v1/control_pb';

const CLOSE_REASONS = ['destroy', 'shutdown', 'failed'] as const;

/** Where an actor's model calls are recorded inside a run. */
const EXCHANGES = /^model\/([^/]+)\/exchanges\.jsonl$/;

/** A wire time as ISO 8601. */
function iso(t: Timestamp): string {
  return timestampDate(t).toISOString();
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
    ...(r.loadError && { loadError: r.loadError }),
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
      ...(p.reason && { reason: p.reason }),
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
  return files.flatMap((f) => EXCHANGES.exec(f.path)?.[1] ?? []).sort(compareNames);
}

/** One file of a run, from its byte `offset` on. */
function fileBlob(ref: RunRef, path: string, offset = 0): Promise<Blob> {
  return call(() => collect(controlClient.downloadObservedFile({ ...ref, path, offset: BigInt(offset) })));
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
  loadRun: async (ref: RunRef): Promise<RunWithFiles | null> => {
    try {
      const r = await call(() => controlClient.getObservedRun(ref));
      const files = r.files.map((f) => ({ path: f.path, sizeBytes: Number(f.sizeBytes) }));
      return r.run ? { run: { ...runFromWire(r.run), actors: actorsOf(files) }, files } : null;
    } catch (e) {
      if (e instanceof ApiError && e.failure === 'not-found') return null;
      throw e;
    }
  },
  /** One file from its byte `offset` on, for a file that grows. */
  readFrom: async (ref: RunRef, path: string, offset: number): Promise<Uint8Array> =>
    new Uint8Array(await (await fileBlob(ref, path, offset)).arrayBuffer()),
  /** Saves one file under its own name. */
  downloadFile: async (ref: RunRef, path: string): Promise<void> => {
    saveBlob(await fileBlob(ref, path), path.split('/').pop() ?? path);
  },
  /** Streams the whole run as a tar.gz and saves it; the signal cancels the stream. */
  downloadRun,
  /** Deletes exactly these runs, one already gone included, and says how many bytes that freed. */
  deleteRuns: (refs: readonly RunRef[]): Promise<number> =>
    call(async () => {
      const r = await controlClient.deleteObservedRuns({ runs: refs.map((ref) => ({ ...ref })) });
      return Number(r.spaceReclaimedBytes);
    }),
};
