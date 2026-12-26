import type { MenuEntry } from '../../../components';
import { DuplicateIcon, FitIcon, LinkIcon, PlusIcon, SettingsIcon, TrashIcon } from '../../../icons';
import { findLink, linkMedium } from './links';
import type { Selection } from './selection';
import type { TopologyCanvasProps } from './canvasProps';
import { runActions } from '../topology/nodeActions';
import { hasClip } from './useCanvas';

/** What the menus read and call: the canvas and the callbacks of the editor around it. */
type Callbacks =
  | 'locked'
  | 'onNotice'
  | 'onOpenNode'
  | 'onOpenLink'
  | 'onSaveToMyNodes'
  | 'foreign'
  | 'onAddNodeAt'
  | 'nodeStates'
  | 'nodeActions';

export type MenuContext = Pick<TopologyCanvasProps, 'canvas'> & {
  // The canvas passes its optional props on as they came, absent ones included.
  [K in Callbacks]?: TopologyCanvasProps[K] | undefined;
} & {
  /** Asks for the node to link this one to. */
  onLink: (name: string) => void;
};

/**
 * The context menus of the canvas: of a node, of a link and of the empty canvas. The keyboard opens
 * them too, so it reaches every action.
 */
export function canvasMenus({
  canvas,
  locked,
  nodeStates,
  nodeActions = {},
  onLink,
  onNotice,
  onOpenNode,
  onOpenLink,
  onSaveToMyNodes,
  foreign,
  onAddNodeAt,
}: MenuContext) {
  const { model } = canvas;

  /** A node's menu: every action of the node, the run actions as `runActions` lists them. */
  const nodeMenu = (name: string, target: Selection): MenuEntry[] => {
    const node = model.nodes.find((n) => n.node.name === name)?.node;
    return [
      {
        kind: 'item',
        label: 'Configure',
        icon: SettingsIcon,
        shortcut: 'Enter',
        onSelect: () => onOpenNode?.(name),
      },
      ...(node ? runActions(node, nodeStates?.[name], nodeActions) : []).map((action) => ({
        kind: 'item' as const,
        ...action,
      })),
      {
        kind: 'item',
        label: 'Link to...',
        icon: LinkIcon,
        shortcut: 'L',
        onSelect: () => {
          onLink(name);
        },
        ...(locked && { disabledReason: locked }),
      },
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
      ...(foreign?.has(name) && onSaveToMyNodes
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
