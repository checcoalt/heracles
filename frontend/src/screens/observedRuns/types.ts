/** The observed runs as the page reads them, mirroring ListObservedRuns and ListObservedFiles. */

/** What a link endpoint's frames were subjected to in one direction; absent fields are clean. */
export interface LinkConditioning {
  delayMs?: number;
  jitterMs?: number;
  lossPercent?: number;
  rateKbit?: number;
}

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
  outbound?: LinkConditioning;
  inbound?: LinkConditioning;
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
  /** The run hit the observer's byte budget. */
  truncated: boolean;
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

/** One recorded model call, a line of model/<node>/exchanges.jsonl. */
export interface ModelExchange {
  id: string;
  node: string;
  provider: string;
  method: string;
  uri: string;
  started: string;
  finished: string;
  /** Upstream HTTP status; 0 when no response arrived. */
  status: number;
  requestBytes: number;
  responseBytes: number;
  error?: string;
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

/** What a delete reports. */
export interface DeleteResult {
  deleted: readonly RunRef[];
  reclaimedBytes: number;
}

/** The newest format this page reads; a newer run shows its files only. */
export const KNOWN_FORMAT = 2;
