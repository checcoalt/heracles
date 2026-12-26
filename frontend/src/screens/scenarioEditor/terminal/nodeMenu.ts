import type { MenuEntry } from '../../../components';
import { AssistantIcon, LogIcon, PlusIcon, TerminalIcon, type IconComponent } from '../../../icons';
import type { NodeTabKind, TerminalTab } from '../types';
import { newTab, tabFor } from './layout';
import type { TerminalNode } from './types';

/** Why nothing can open while no node runs. */
export const NO_NODE_RUNNING = 'Deploy the scenario to open node logs and shells.';

/** Why a VM with a shell open has no other. */
export const ONE_CONSOLE = 'A VM has one console: another shell would show the same.';

/**
 * The entries of the + menu: each running node's logs and shell, another shell once it has one, and an
 * actor's conversation, or one unavailable entry when no node runs. `onOpen` gets the tab to show,
 * one of `tabs` or a new one.
 */
export function nodeMenuEntries(
  nodes: readonly TerminalNode[],
  tabs: readonly TerminalTab[],
  onOpen: (tab: TerminalTab) => void,
): MenuEntry[] {
  const running = nodes.filter((n) => n.running);
  if (running.length === 0) {
    return [{ kind: 'item', label: 'No node is running', disabledReason: NO_NODE_RUNNING }];
  }
  /** The entry that shows a node's tab of `kind`, or opens it. */
  const show = (node: string, kind: NodeTabKind, icon: IconComponent): MenuEntry => ({
    kind: 'item',
    label: `${node} ${kind}`,
    icon,
    onSelect: () => {
      onOpen(tabFor(tabs, node, kind));
    },
  });
  return running.flatMap((n): MenuEntry[] => [
    { kind: 'group', label: n.name },
    show(n.name, 'logs', LogIcon),
    show(n.name, 'shell', TerminalIcon),
    ...(tabs.some((t) => t.node === n.name && t.kind === 'shell')
      ? [
          {
            kind: 'item' as const,
            label: `New ${n.name} shell`,
            icon: PlusIcon,
            ...(n.vm && { disabledReason: ONE_CONSOLE }),
            onSelect: () => {
              onOpen(newTab(tabs, n.name, 'shell'));
            },
          },
        ]
      : []),
    ...(n.actor ? [show(n.name, 'conversation', AssistantIcon)] : []),
  ]);
}
