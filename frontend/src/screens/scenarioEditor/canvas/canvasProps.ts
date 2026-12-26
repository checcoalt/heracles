import { type Status } from '../../../components';
import { type CanvasApi } from './useCanvas';
import type { LinkMark } from '../topology/TopologyScene';

export interface TopologyCanvasProps {
  canvas: CanvasApi;
  /** Names the canvas region: "Topology of swat-s1". */
  label: string;
  /** The images of src/files, by path, and what those the drawings use show. */
  images?: readonly string[];
  pictures?: Readonly<Record<string, string>>;
  /** The marks of the links, by `linkKey`. */
  linkMarks?: ReadonlyMap<string, LinkMark>;
  /** Why nothing can change now: selection and navigation only. Absent while it can be edited. */
  locked?: string | undefined;
  /** Double click, Enter or Configure on a node. */
  onOpenNode?: (name: string) => void;
  /** Says what a paste or a refused action did. */
  onNotice?: (text: string) => void;
  /** While deployed: open the node's log or shell tab. */
  onLogs?: (name: string) => void;
  onShell?: (name: string) => void;
  /** Opens the conversation of an AI actor with its models. */
  onConversation?: (name: string) => void;
  /** On a running VM with a graphical display: open its screen. */
  onDisplay?: (name: string) => void;
  /** Saves the node's type to My nodes, offered on the `foreign` nodes: those whose type the library lacks. */
  onSaveToMyNodes?: (name: string) => void;
  foreign?: ReadonlySet<string>;
  /** "Add node here": open the library to place a node at this world point. */
  onAddNodeAt?: (at: readonly [number, number]) => void;
  /** While deployed, on a VM node: take or restore a snapshot. */
  onSnapshot?: (name: string) => void;
  onRestore?: (name: string) => void;
  /** While deployed: download the node's log. */
  onDownloadLogs?: (name: string) => void;
  /** Configure on a wired link (by `linkKey`): open its dialog. */
  onOpenLink?: (key: string) => void;
  /** Configure on a CAN bus: open its dialog. */
  onOpenBus?: (name: string) => void;
  /** Delete on a CAN bus. */
  onDeleteBus?: (name: string) => void;
  /** While deployed: each node's run state. */
  nodeStates?: Readonly<Record<string, Status>>;
  /** While deployed: stop a running node, or start a stopped one. */
  onStopNode?: (name: string) => void;
  onStartNode?: (name: string) => void;
  /** While the scenario runs: stop a running node and start it again, a VM once confirmed. */
  onRestartNode?: (name: string) => void;
  /** While the scenario runs: ask to start a node again from its image. */
  onResetNode?: (name: string) => void;
  /** Double click or Enter on a pin: open the node's configuration at that interface. */
  onOpenInterface?: (node: string, iface: string) => void;
}
