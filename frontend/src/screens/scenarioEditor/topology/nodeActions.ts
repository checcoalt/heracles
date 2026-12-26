import type { Status } from '../../../components';
import {
  AssistantIcon,
  DownloadIcon,
  ExternalIcon,
  LogIcon,
  MonitorIcon,
  PlayIcon,
  RerunIcon,
  RestoreIcon,
  SnapshotIcon,
  StopIcon,
  TerminalIcon,
  UndoIcon,
  type IconComponent,
} from '../../../icons';
import type { TopologyNodeData } from './types';
import { webAddress } from './webAddress';

/** What a deployed node can be asked to do, each called with the node's name; an absent one is not offered. */
export interface NodeActions {
  onShell?: (node: string) => void;
  onLogs?: (node: string) => void;
  onDownloadLogs?: (node: string) => void;
  /** An AI actor: open its conversation with its models. */
  onConversation?: (node: string) => void;
  /** A running VM with a graphical display: open its screen. */
  onDisplay?: (node: string) => void;
  /** A running VM: take or restore a snapshot. */
  onSnapshot?: (node: string) => void;
  onRestore?: (node: string) => void;
  /** Stop or restart a running node, or start a stopped one, while the scenario keeps running. */
  onStop?: (node: string) => void;
  onStart?: (node: string) => void;
  onRestart?: (node: string) => void;
  /** Ask to start the node again from its image. */
  onReset?: (node: string) => void;
}

/** One run action, as a menu item shows it and, when it is on the card, a button of its bar. */
export interface RunAction {
  onCard: boolean;
  label: string;
  icon: IconComponent;
  onSelect: () => void;
  /** Why it cannot run now. */
  disabledReason?: string;
}

/**
 * The run actions of a node in `status`, in the order its menu lists them, and the bar on its
 * card those used most; none while it is not deployed.
 */
export function runActions(node: TopologyNodeData, status: Status | undefined, on: NodeActions): RunAction[] {
  if (status === undefined) return [];
  // The container runs, neither stopped nor frozen, so that what is in it answers.
  const live = status === 'running' || status === 'degraded';
  const vm = live && node.wire.runtime === 'vm';
  const address = webAddress(node.wire.publishedPorts);
  /** The action that calls `run` with the node; none when it is not offered. */
  const action = (
    where: 'card' | 'menu',
    run: ((node: string) => void) | false | undefined,
    label: string,
    icon: IconComponent,
    disabledReason?: string,
  ): RunAction[] =>
    run
      ? [
          {
            onCard: where === 'card',
            label,
            icon,
            onSelect: () => {
              run(node.name);
            },
            ...(disabledReason && { disabledReason }),
          },
        ]
      : [];
  // Its container cannot give a port or a radio of the host back and take it again.
  const held =
    node.wire.runtime === 'hardware' || node.interfaces.some((i) => i.hostRadio)
      ? 'It holds hardware of the host: it stops and starts with the scenario.'
      : undefined;
  const op = held ? 'menu' : 'card';
  const noShell =
    status === 'paused' ? 'Resume the scenario to open a shell.' : 'Start the node to open a shell.';
  const openGui = () => {
    window.open(address, '_blank', 'noopener');
  };
  return [
    ...action('card', on.onShell, 'Shell', TerminalIcon, live ? undefined : noShell),
    ...action('card', on.onLogs, 'Logs', LogIcon),
    ...action('menu', on.onDownloadLogs, 'Download logs', DownloadIcon),
    ...action('card', node.wire.actor && on.onConversation, 'Conversation', AssistantIcon),
    ...action(
      'card',
      vm && node.wire.vm?.display === 'graphical' && on.onDisplay,
      'Open display',
      MonitorIcon,
    ),
    ...action('menu', live && address !== undefined && openGui, 'Open web GUI', ExternalIcon),
    ...action('menu', vm && on.onSnapshot, 'Snapshot', SnapshotIcon),
    ...action('menu', vm && on.onRestore, 'Restore snapshot', RestoreIcon),
    ...action(op, live && on.onStop, 'Stop node', StopIcon, held),
    ...action(op, (status === 'stopped' || status === 'failed') && on.onStart, 'Start node', PlayIcon, held),
    ...action(op, live && on.onRestart, 'Restart node', RerunIcon, held),
    ...action('menu', on.onReset, 'Reset node', UndoIcon, held),
  ];
}
