import type { ReactNode } from 'react';
import type { ReadRunFile } from '../../../features/conversation/reader';

/** The level filter of a structured log: everything, or a level and those above it. */
export type LevelFilter = 'all' | 'info' | 'warn' | 'error';

/** Where a deploy step stands. */
export type StepState = 'done' | 'running' | 'waiting' | 'failed' | 'stopped';

/** A row of the Deploy tab's steps column: the networks, then one per node. */
export interface DeployStep {
  /** "networks", or the node name. */
  id: string;
  state: StepState;
  /** Why it failed, in the backend's words. */
  cause?: string;
  /** The deploy failed before this node started. */
  notStarted?: boolean;
}

/** A node the + menu lists. */
export interface TerminalNode {
  name: string;
  running: boolean;
  /** An AI actor, whose conversation with its models is recorded. */
  actor?: boolean;
  /** A virtual machine: its shell is the console of the guest, which has only one. */
  vm?: boolean;
}

/** How the dock reads the conversations of the scenario's actors. */
export interface ConversationSource {
  /** What names the run among all of them. */
  run: string;
  /** Reads a file of the run that is recorded, or was last. */
  read: ReadRunFile;
  /** The run is still written. */
  live: boolean;
  /** What a conversation offers beside its count, such as the link to the run. */
  action?: ReactNode;
}

/** What a shell connection calls back with. */
export interface ShellHandlers {
  /** Terminal output from the node. */
  onOutput: (data: string) => void;
  /** The connection ended; the reason is shown over the kept output. */
  onClose: (reason: string) => void;
}

/** An open shell on a node: the terminal's input and size go to it. */
export interface ShellConnection {
  send: (data: string) => void;
  resize: (rows: number, cols: number) => void;
  /** Ends the connection from this side; it does not call `onClose`. */
  close: () => void;
}

/** Opens a shell on a node: the backend's WebSocket, or a fake one in Storybook. */
export type ShellConnector = (node: string, handlers: ShellHandlers) => ShellConnection;

/** How one tab's log is shown: kept per tab, so it survives switching and moving tabs. */
export interface LogViewState {
  query: string;
  matchCase: boolean;
  /** The index of the current match. */
  current: number;
  level: LevelFilter;
  /** A component name, or "" for all. */
  component: string;
  /** The chosen deploy step: its id, or "" for none. */
  step: string;
  follow: boolean;
  wrap: boolean;
}

/** A tab's view before the user changes anything. */
export const DEFAULT_VIEW: LogViewState = {
  query: '',
  matchCase: false,
  current: 0,
  level: 'all',
  component: '',
  step: '',
  follow: true,
  wrap: true,
};
