import type { LogLine } from '../../components';
import type { ScenarioPhase } from '../../features/scenarios/types';

/** The run phases of a scenario, as the backend reports them. */
export type RunPhase = ScenarioPhase;

/** Whether the scenario's last change reached the backend. */
export type SaveState = 'saved' | 'saving' | 'unsaved';

/** The editor's width class, from its own width: it decides how the side panels share the room. */
export type WidthClass = 'compact' | 'medium' | 'expanded' | 'large';

/** The panels of the right slot; one is open at a time. */
export type SidePanelId = 'files' | 'vcs' | 'problems';

export type { LibraryInterface, LibraryType, NodeRuntime } from './topology/types';

/** What the terminal dock opens for a node; a conversation only for an actor. */
export type NodeTabKind = 'logs' | 'shell' | 'conversation';

/**
 * A tab of the terminal dock: a build or deploy log, the live signals, a node's log, shell or
 * conversation.
 */
export interface TerminalTab {
  id: string;
  label: string;
  kind: 'build' | 'deploy' | 'signals' | NodeTabKind;
  /** The process behind the tab is still running. */
  busy?: boolean;
  /** The process ended with an error. */
  failed?: boolean;
  /** The records of a build or deploy log; empty for the other tabs. */
  lines: readonly LogLine[];
  /** The node of a node's tab. */
  node?: string;
  /** Plain text lines: a container log, or a shell's output before this view opened. */
  text?: readonly string[];
  /** The node stopped: the tab keeps its text and takes no input. */
  stopped?: boolean;
}

/** Why a deploy failed and what to do about it, shown over the canvas. */
export interface DeployFailure {
  title: string;
  detail: string;
}

/** The run of the scenario: its phase and what goes with it. */
export interface RunState {
  phase: RunPhase;
  /** While starting: nodes started so far, of all. */
  progress?: { done: number; total: number };
  failure?: DeployFailure;
  /** Why the observer paused the scenario; absent when the user did. */
  pauseReason?: string;
  /** The next deploy, or the current run, records an observed run. */
  record: boolean;
  /**
   * The name of an actor node, when the scenario has one: its runs are always recorded, so the
   * switch gives way to a fixed mark.
   */
  actorNode?: string;
}

/** The actions the header and the canvas offer; the screen wires them to the backend. */
export interface EditorActions {
  onBuild: () => void;
  onDeploy: () => void;
  onCancelDeploy: () => void;
  onPause: () => void;
  onResume: () => void;
  onStop: () => void;
  onRecordChange: (record: boolean) => void;
  onRetryConnection: () => void;
}

/** A problem of the scenario, as the backend's CheckScenario reports it. */
export interface Problem {
  /** Stable code, such as "secret_unset" or "bus_too_few_members". */
  code: string;
  target: { kind: 'node' | 'bus'; name: string };
  /** The configuration section where it is fixed, such as "Plant" or "Interfaces". */
  section?: string;
  /** The interface whose card holds the field, with section "Interfaces". */
  iface?: string;
  /** What is wrong, in a sentence; the compiler's lines follow for a program that does not compile. */
  problem: string;
  /** What to do about it, in a sentence. */
  remedy: string;
  /** An error blocks the deploy; a warning does not. */
  severity: 'error' | 'warning';
}

/** The last check of the scenario. */
export interface ProblemCheck {
  /** "checking" keeps the last problems while a new check runs; "error" when it could not run. */
  status: 'done' | 'checking' | 'error';
  /** The errors first, then the warnings. */
  problems: readonly Problem[];
  /** When the last check finished. */
  checkedAt?: Date;
}
