import type { Node } from '../../api/generated/heracles/v1/topology_pb';
import type { IconComponent } from '../../icons';
import type { LogLine } from '../../components';
import type { NodeConfig } from './config/configTypes';
import type { Medium, NodeInterface, WifiRole } from './topology/types';

/** The run phases of a scenario, as the backend reports them. */
export type RunPhase = 'starting' | 'running' | 'pausing' | 'paused' | 'stopping' | 'stopped' | 'failed';

/** Whether the scenario's last change reached the backend. */
export type SaveState = 'saved' | 'saving' | 'unsaved';

/** The editor's width class, from its own width: it decides how the side panels share the room. */
export type WidthClass = 'compact' | 'medium' | 'expanded' | 'large';

/** The panels of the right slot; one is open at a time. */
export type SidePanelId = 'files' | 'vcs' | 'problems';

/** Where a node of a type runs; a bus type places a shared medium (a CAN bus), not a node. */
export type NodeRuntime = 'container' | 'vm' | 'hardware' | 'bus';

/** An interface a new node of a type starts with. */
export interface LibraryInterface {
  name: string;
  medium: Medium;
  /** The radio's role, for Wi-Fi. */
  role?: WifiRole;
  /** The type's radio settings (SSID, channel, security), which a new node starts with. */
  radio?: Partial<NodeInterface>;
}

/** A signal group a new node of a type starts with. */
export interface LibrarySignalGroup {
  /** "Inputs", "Outputs". */
  name: string;
  /** How many signals; absent when the node takes any number. */
  count?: number;
}

/** A node type the library offers, built in or from My nodes. */
export interface LibraryType {
  id: string;
  name: string;
  /** The library category; "custom" for My nodes. */
  category: string;
  icon: IconComponent;
  /** What the type is for, in a sentence or two. */
  description?: string;
  /** Shipped with Heracles or made in My nodes; absent reads from the category. */
  origin?: 'builtin' | 'custom';
  runtime?: NodeRuntime;
  /** What the node is made from: its image, its build, or its disk image. */
  source?: { label: 'Image' | 'Build' | 'Disk image'; value: string };
  /** What the host must offer: "KVM on an x86 host". */
  needs?: readonly string[];
  interfaces?: readonly LibraryInterface[];
  /** The settings a node added from the type starts with. */
  config: NodeConfig;
  /** The backend's node of the type, which `config` is read from. */
  wire: Node;
  signals?: readonly LibrarySignalGroup[];
}

/** A tab of the terminal dock: a build or deploy log, a node's log or shell. */
export interface TerminalTab {
  id: string;
  label: string;
  kind: 'build' | 'deploy' | 'logs' | 'shell';
  /** The process behind the tab is still running. */
  busy?: boolean;
  /** The process ended with an error. */
  failed?: boolean;
  /** The records of a build or deploy log; empty for node tabs. */
  lines: readonly LogLine[];
  /** The node of a logs or shell tab. */
  node?: string;
  /** Plain text lines: a container log, or a shell's output before this view opened. */
  text?: readonly string[];
  /** A shell whose connection closed: why, shown over the kept output with Reconnect. */
  closed?: string;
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

/** A problem that blocks the deploy, as the backend's CheckScenario reports it. */
export interface Problem {
  /** Stable code, such as "image_missing" or "bus_too_few_members". */
  code: string;
  target: { kind: 'node' | 'bus' | 'image' | 'scenario'; name: string };
  /** The configuration section where it is fixed, such as "Plant" or "Interfaces". */
  section?: string;
  /** The interface whose card holds the field, with section "Interfaces". */
  iface?: string;
  /** What is wrong, in a sentence. */
  problem: string;
  /** What to do about it, in a sentence. */
  remedy: string;
}

/** The last check of the scenario. */
export interface ProblemCheck {
  /** "checking" keeps the last problems while a new check runs; "error" when it could not run. */
  status: 'done' | 'checking' | 'error';
  problems: readonly Problem[];
  /** When the last check finished. */
  checkedAt?: Date;
}
