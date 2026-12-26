/** The observed runs as the page reads them, mirroring ListObservedRuns and GetObservedRun. */
import type { Conditioning } from '../../api/conditioning';

/** One node's container stopping on its own during a run. */
export interface NodeExit {
  node: string;
  exitCode: number;
  at: string;
}

/** One change of a wired link's conditioning, seen from one endpoint. */
export interface ConditioningChange {
  node: string;
  iface: string;
  outbound?: Conditioning;
  inbound?: Conditioning;
  at: string;
}

/** The sources a run deployed, by content and commit. */
export interface ObservedSource {
  /** Git tree id of the deployed src/. */
  tree: string;
  /** Head of the selected branch; empty for a scenario not linked to a repository. */
  commit: string;
  /** The versioned sources equalled the commit's. */
  clean: boolean;
}

/** One execution of a scenario as the observer recorded it. */
export interface ObservedRun {
  scenarioId: string;
  /** UTC timestamp id, such as 20261213T101455Z. */
  runId: string;
  started: string;
  /** Set by an orderly teardown only. */
  closed?: string;
  closeReason?: 'destroy' | 'shutdown' | 'failed';
  inProgress: boolean;
  /** Why the run's record could not be read: what it tells is then empty. */
  loadError?: string;
  /** What the observer could not collect, one line each. */
  notes: readonly string[];
  sizeBytes: number;
  formatVersion: number;
  nodeExits: readonly NodeExit[];
  conditioningChanges: readonly ConditioningChange[];
  source?: ObservedSource;
  /** When every simulated node took its first step; unset if the run ended before. */
  simulationStart?: string;
  /** Actor nodes with recorded model calls (the model/ folders). */
  actors: readonly string[];
}

/** One file of a run, its path relative to the run directory. */
export interface ObservedFile {
  path: string;
  sizeBytes: number;
}

/** A scenario, for the name shown next to its runs. */
export interface ScenarioRef {
  id: string;
  name: string;
}

/** A run read with its files, at one moment. */
export interface RunWithFiles {
  run: ObservedRun;
  files: readonly ObservedFile[];
}

/** The refs of a delete request. */
export interface RunRef {
  scenarioId: string;
  runId: string;
}

/** The format this page reads; a run of any other shows its files only. */
export const KNOWN_FORMAT = 2;
