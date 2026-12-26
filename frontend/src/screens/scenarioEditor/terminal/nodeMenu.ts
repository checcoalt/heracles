import type { MenuEntry } from '../../../components';
import { AssistantIcon, LogIcon, TerminalIcon } from '../../../icons';
import type { NodeTabKind } from '../types';
import type { TerminalNode } from './types';

/** Why nothing can open while no node runs. */
export const NO_NODE_RUNNING = 'Deploy the scenario to open node logs and shells.';

/**
 * The entries of the + menu: each running node's logs and shell, and an actor's conversation, or one unavailable entry when no
 * node runs.
 */
export function nodeMenuEntries(
  nodes: readonly TerminalNode[],
  onOpen: (node: string, kind: NodeTabKind) => void,
): MenuEntry[] {
  const running = nodes.filter((n) => n.running);
  if (running.length === 0) {
    return [{ kind: 'item', label: 'No node is running', disabledReason: NO_NODE_RUNNING }];
  }
  return running.flatMap((n): MenuEntry[] => [
    { kind: 'group', label: n.name },
    {
      kind: 'item',
      label: `${n.name} logs`,
      icon: LogIcon,
      onSelect: () => {
        onOpen(n.name, 'logs');
      },
    },
    {
      kind: 'item',
      label: `${n.name} shell`,
      icon: TerminalIcon,
      onSelect: () => {
        onOpen(n.name, 'shell');
      },
    },
    ...(n.actor
      ? [
          {
            kind: 'item' as const,
            label: `${n.name} conversation`,
            icon: AssistantIcon,
            onSelect: () => {
              onOpen(n.name, 'conversation');
            },
          },
        ]
      : []),
  ]);
}
