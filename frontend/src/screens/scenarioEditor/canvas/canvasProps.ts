import { type Status } from '../../../components';
import type { ImageFile } from '../drawings/types';
import { type CanvasApi } from './useCanvas';

export interface TopologyCanvasProps {
  canvas: CanvasApi;
  /** Names the canvas region: "Topology of swat-s1". */
  label: string;
  images?: readonly ImageFile[];
  /** Deployed: selection and navigation only, no edits. */
  readOnly?: boolean;
  /** Double click, Enter or Configure on a node. */
  onOpenNode?: (name: string) => void;
  /** Says what a paste or a refused action did. */
  onNotice?: (text: string) => void;
  /** While deployed: open the node's log or shell tab. */
  onLogs?: (name: string) => void;
  onShell?: (name: string) => void;
  /** Save the node's configuration as a type of My nodes. */
  onSaveToMyNodes?: (name: string) => void;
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
  /** While deployed: each node's run state, and why its logs or shell cannot open. */
  nodeStates?: Readonly<Record<string, { status: Status; logs?: string; shell?: string }>>;
  /** While deployed: stop a running node, or start a stopped one. */
  onStopNode?: (name: string) => void;
  onStartNode?: (name: string) => void;
  /** Double click or Enter on a pin: open the node's configuration at that interface. */
  onOpenInterface?: (node: string, iface: string) => void;
}
