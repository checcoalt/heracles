import type { MenuEntry } from '../../../components';
import {
  AssistantIcon,
  DownloadIcon,
  DuplicateIcon,
  FitIcon,
  LogIcon,
  MonitorIcon,
  PlusIcon,
  RerunIcon,
  RestoreIcon,
  SettingsIcon,
  SnapshotIcon,
  TerminalIcon,
  TrashIcon,
  UndoIcon,
  type IconComponent,
} from '../../../icons';
import { findLink, linkMedium } from './links';
import type { Selection } from './selection';
import type { TopologyCanvasProps } from './canvasProps';
import { displayOpens, isLive } from '../topology/nodeDisplay';
import { hasClip } from './useCanvas';

/** What the menus read and call: the canvas and the callbacks of the editor around it. */
type Callbacks =
  | 'locked'
  | 'onNotice'
  | 'onOpenNode'
  | 'onOpenLink'
  | 'onLogs'
  | 'onDownloadLogs'
  | 'onSnapshot'
  | 'onRestore'
  | 'onShell'
  | 'onConversation'
  | 'onDisplay'
  | 'onRestartNode'
  | 'onResetNode'
  | 'onSaveToMyNodes'
  | 'foreign'
  | 'onAddNodeAt'
  | 'nodeStates';

export type MenuContext = Pick<TopologyCanvasProps, 'canvas'> & {
  // The canvas passes its optional props on as they came, absent ones included.
  [K in Callbacks]?: TopologyCanvasProps[K] | undefined;
};

/**
 * The context menus of the canvas: of a node, of a link and of the empty canvas. Each offers the
 * same actions as the keys and buttons, nothing only here, so the keyboard reaches all of them.
 */
export function canvasMenus({
  canvas,
  locked,
  nodeStates,
  onNotice,
  onOpenNode,
  onOpenLink,
  onLogs,
  onDownloadLogs,
  onSnapshot,
  onRestore,
  onShell,
  onConversation,
  onDisplay,
  onRestartNode,
  onResetNode,
  onSaveToMyNodes,
  foreign,
  onAddNodeAt,
}: MenuContext) {
  const { model } = canvas;

  /** A node's menu: the same actions as its keys and buttons, nothing only here. */
  const nodeMenu = (name: string, target: Selection): MenuEntry[] => {
    /** An entry that calls `run` with the node; none when the action is not offered. */
    const item = (
      run: ((node: string) => void) | false | undefined,
      label: string,
      icon?: IconComponent,
    ): MenuEntry[] =>
      run
        ? [
            {
              kind: 'item',
              label,
              ...(icon && { icon }),
              onSelect: () => {
                run(name);
              },
            },
          ]
        : [];
    const deployed = nodeStates !== undefined;
    const status = nodeStates?.[name];
    const node = model.nodes.find((n) => n.node.name === name)?.node;
    const vm = isLive(status) && node?.wire.runtime === 'vm';
    return [
      {
        kind: 'item',
        label: 'Configure',
        icon: SettingsIcon,
        shortcut: 'Enter',
        onSelect: () => onOpenNode?.(name),
      },
      ...item(deployed && onLogs, 'Logs', LogIcon),
      ...item(deployed && onDownloadLogs, 'Download logs', DownloadIcon),
      ...item(vm && onSnapshot, 'Snapshot', SnapshotIcon),
      ...item(vm && onRestore, 'Restore snapshot', RestoreIcon),
      ...item(deployed && onShell, 'Shell', TerminalIcon),
      ...item(deployed && node?.wire.actor && onConversation, 'Conversation', AssistantIcon),
      ...item(node && displayOpens(node, status) && onDisplay, 'Open display', MonitorIcon),
      ...item(isLive(status) && onRestartNode, 'Restart node', RerunIcon),
      ...item(deployed && onResetNode, 'Reset node', UndoIcon),
      { kind: 'separator' },
      {
        kind: 'item',
        label: 'Duplicate',
        icon: DuplicateIcon,
        shortcut: 'Ctrl+D',
        onSelect: () => {
          const text = canvas.duplicate(target);
          if (text) onNotice?.(text);
        },
        ...(locked && { disabledReason: locked }),
      },
      {
        kind: 'item',
        label: 'Copy',
        shortcut: 'Ctrl+C',
        onSelect: () => {
          canvas.copy(target);
        },
      },
      ...item(foreign?.has(name) && onSaveToMyNodes, 'Save to My nodes'),
      { kind: 'separator' },
      {
        kind: 'item',
        label: 'Delete',
        icon: TrashIcon,
        shortcut: 'Del',
        danger: true,
        onSelect: () => {
          canvas.deleteSelection(target);
        },
        ...(locked && { disabledReason: locked }),
      },
    ];
  };

  /** The empty canvas's menu, at a world point. */
  const canvasMenu = (at: readonly [number, number]): MenuEntry[] => [
    {
      kind: 'item',
      label: 'Paste here',
      shortcut: 'Ctrl+V',
      onSelect: () => {
        const text = canvas.paste(at);
        if (text) onNotice?.(text);
      },
      ...(locked
        ? { disabledReason: locked }
        : hasClip()
          ? {}
          : { disabledReason: 'Copy nodes or drawings first.' }),
    },
    ...(onAddNodeAt && !locked
      ? [
          {
            kind: 'item' as const,
            label: 'Add node here',
            icon: PlusIcon,
            shortcut: 'N',
            onSelect: () => {
              onAddNodeAt(at);
            },
          },
        ]
      : []),
    { kind: 'separator' },
    { kind: 'item', label: 'Select all', shortcut: 'Ctrl+A', onSelect: canvas.selectAll },
    { kind: 'item', label: 'Fit', icon: FitIcon, shortcut: '1', onSelect: canvas.fit },
  ];

  /** A link's menu: Configure (wired links only) and Delete. */
  const linkMenu = (key: string): MenuEntry[] => {
    const link = findLink(model, key);
    const wired = link !== undefined && linkMedium(model, link) === 'ethernet';
    return [
      ...(wired && onOpenLink
        ? [
            {
              kind: 'item' as const,
              label: 'Configure link',
              icon: SettingsIcon,
              shortcut: 'Enter',
              onSelect: () => {
                onOpenLink(key);
              },
            },
          ]
        : []),
      {
        kind: 'item',
        label: 'Delete link',
        icon: TrashIcon,
        shortcut: 'Del',
        danger: true,
        onSelect: () => {
          canvas.deleteLink(key);
        },
        ...(locked && { disabledReason: locked }),
      },
    ];
  };

  return { nodeMenu, canvasMenu, linkMenu };
}
