import type { MenuEntry } from '../../../components';
import {
  DownloadIcon,
  DuplicateIcon,
  FitIcon,
  LogIcon,
  PlusIcon,
  RestoreIcon,
  SettingsIcon,
  SnapshotIcon,
  TerminalIcon,
  TrashIcon,
} from '../../../icons';
import { findLink, linkMedium } from './links';
import type { Selection } from './selection';
import type { TopologyCanvasProps } from './canvasProps';
import { hasClip } from './useCanvas';

/** What the menus read and call: the canvas and the callbacks of the editor around it. */
type Callbacks =
  | 'readOnly'
  | 'onNotice'
  | 'onOpenNode'
  | 'onOpenLink'
  | 'onLogs'
  | 'onDownloadLogs'
  | 'onSnapshot'
  | 'onRestore'
  | 'onShell'
  | 'onSaveToMyNodes'
  | 'onAddNodeAt';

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
  readOnly = false,
  onNotice,
  onOpenNode,
  onOpenLink,
  onLogs,
  onDownloadLogs,
  onSnapshot,
  onRestore,
  onShell,
  onSaveToMyNodes,
  onAddNodeAt,
}: MenuContext) {
  const { model } = canvas;
  const locked = 'Stop the scenario to change the topology.';

  /** A node's menu: the same actions as its keys and buttons, nothing only here. */
  const nodeMenu = (name: string, target: Selection): MenuEntry[] => {
    const vm = readOnly && model.nodes.find((n) => n.node.name === name)?.node.config.runtime === 'vm';
    return [
      {
        kind: 'item',
        label: 'Configure',
        icon: SettingsIcon,
        shortcut: 'Enter',
        onSelect: () => onOpenNode?.(name),
      },
      ...(readOnly && onLogs
        ? [
            {
              kind: 'item' as const,
              label: 'Logs',
              icon: LogIcon,
              onSelect: () => {
                onLogs(name);
              },
            },
          ]
        : []),
      ...(readOnly && onDownloadLogs
        ? [
            {
              kind: 'item' as const,
              label: 'Download logs',
              icon: DownloadIcon,
              onSelect: () => {
                onDownloadLogs(name);
              },
            },
          ]
        : []),
      ...(vm && onSnapshot
        ? [
            {
              kind: 'item' as const,
              label: 'Snapshot',
              icon: SnapshotIcon,
              onSelect: () => {
                onSnapshot(name);
              },
            },
          ]
        : []),
      ...(vm && onRestore
        ? [
            {
              kind: 'item' as const,
              label: 'Restore snapshot',
              icon: RestoreIcon,
              onSelect: () => {
                onRestore(name);
              },
            },
          ]
        : []),
      ...(readOnly && onShell
        ? [
            {
              kind: 'item' as const,
              label: 'Shell',
              icon: TerminalIcon,
              onSelect: () => {
                onShell(name);
              },
            },
          ]
        : []),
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
        ...(readOnly ? { disabledReason: locked } : {}),
      },
      {
        kind: 'item',
        label: 'Copy',
        shortcut: 'Ctrl+C',
        onSelect: () => {
          canvas.copy(target);
        },
      },
      ...(onSaveToMyNodes
        ? [
            {
              kind: 'item' as const,
              label: 'Save to My nodes',
              onSelect: () => {
                onSaveToMyNodes(name);
              },
            },
          ]
        : []),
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
        ...(readOnly ? { disabledReason: locked } : {}),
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
      ...(readOnly
        ? { disabledReason: locked }
        : hasClip()
          ? {}
          : { disabledReason: 'Copy nodes or drawings first.' }),
    },
    ...(onAddNodeAt && !readOnly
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
        ...(readOnly ? { disabledReason: locked } : {}),
      },
    ];
  };

  return { nodeMenu, canvasMenu, linkMenu };
}
