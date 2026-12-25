import type { LogLine, Status } from '../../components';

/** The lifecycle phase of a scenario: the backend's session phases, by the same names. */
export type ScenarioPhase = Extract<
  Status,
  'starting' | 'running' | 'pausing' | 'paused' | 'stopping' | 'stopped' | 'failed'
>;

/** How many nodes of one library type a scenario holds. */
export interface NodeTypeCount {
  /** The library type id: "openplc". */
  type: string;
  /** Its display name: "OpenPLC". */
  label: string;
  category: string;
  count: number;
}

/** One entry of the scenario list, as the Scenarios page renders it. */
export interface ScenarioSummary {
  id: string;
  name: string;
  description?: string;
  /** The Lucide icon name the API stores: "GlassWater". */
  icon?: string;
  nodeTypes: readonly NodeTypeCount[];
  links: number;
  phase: ScenarioPhase;
  /** The source revision the list last saw; a write carries it, and an older one is refused. */
  revision: string;
  /** ISO 8601 time of the last change to the scenario's source. */
  updatedAt: string;
  /** The linked GitHub repository, "owner/name". */
  github?: string;
  /** While starting: the current step and how far it is. */
  deploy?: { step: string; done: number; total: number };
  /** When failed: why, in one sentence. */
  failure?: string;
  /** Why its sources cannot be read, in one sentence: it can only be deleted. */
  loadError?: string;
}

/** What a scenario is called and how it is shown. */
export type ScenarioDetails = Pick<ScenarioSummary, 'id' | 'name' | 'description' | 'icon'>;

/** A scenario as a write names it: its id and the revision last seen. */
export type ScenarioRef = Pick<ScenarioSummary, 'id' | 'revision'>;

/** What the user can do on one row. */
export interface ScenarioActions {
  /** Opens the scenario's editor inside the app. */
  onOpen: (id: string) => void;
  onDeploy: (id: string) => void;
  onStop: (id: string) => void;
  onResume: (id: string) => void;
  onCancel: (id: string) => void;
  onShowLog: (id: string) => void;
  onEdit: (id: string) => void;
  onDuplicate: (id: string) => void;
  onExport: (id: string) => void;
  onDelete: (id: string) => void;
}

/** A scenario's deploy log: the file as the backend wrote it, and its records. */
export interface DeployLog {
  text: string;
  lines: readonly LogLine[];
}
