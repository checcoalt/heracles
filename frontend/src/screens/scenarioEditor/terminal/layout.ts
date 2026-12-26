import type { NodeTabKind, TerminalTab } from '../types';

/**
 * A new tab of `kind` for a node, empty until its stream or its shell writes to it: "plc-1 shell", or
 * "plc-1 shell 2" beside one that is open, the first number that is free.
 */
export function newTab(tabs: readonly TerminalTab[], node: string, kind: NodeTabKind): TerminalTab {
  const first: TerminalTab = {
    id: `${node}-${kind}`,
    label: `${node} ${kind}`,
    kind,
    node,
    lines: [],
    text: [],
  };
  let tab = first;
  for (let n = 2; tabs.some((t) => t.id === tab.id); n += 1)
    tab = { ...first, id: `${first.id}-${String(n)}`, label: `${first.label} ${String(n)}` };
  return tab;
}

/** The tab of `kind` a node has open, the first of several shells, or a new one. */
export function tabFor(tabs: readonly TerminalTab[], node: string, kind: NodeTabKind): TerminalTab {
  return tabs.find((t) => t.node === node && t.kind === kind) ?? newTab(tabs, node, kind);
}

/** Deploy, Build and Signals: they stay first, in the first group, and cannot be closed. */
export function isFixed(tab: TerminalTab): boolean {
  return tab.kind === 'deploy' || tab.kind === 'build' || tab.kind === 'signals';
}

const FIXED_ORDER: Record<TerminalTab['kind'], number> = {
  deploy: 0,
  build: 1,
  signals: 2,
  logs: 3,
  shell: 3,
  conversation: 3,
};

/**
 * The two groups: the tabs moved to the second group, in the order they were moved, and the
 * others in the first, Deploy, Build and Signals leading. An empty second group means a single group.
 */
export function splitGroups(
  tabs: readonly TerminalTab[],
  second: readonly string[],
): [TerminalTab[], TerminalTab[]] {
  const byId = new Map(tabs.map((t) => [t.id, t]));
  const right = second.flatMap((id) => {
    const t = byId.get(id);
    return t && !isFixed(t) ? [t] : [];
  });
  const moved = new Set(right.map((t) => t.id));
  const left = tabs
    .map((t, i) => ({ t, i }))
    .filter(({ t }) => !moved.has(t.id))
    .sort((a, b) => FIXED_ORDER[a.t.kind] - FIXED_ORDER[b.t.kind] || a.i - b.i)
    .map(({ t }) => t);
  // A second group only exists beside a first one.
  return left.length === 0 ? [right, []] : [left, right];
}

/** The tab a group shows: the wanted one when it is there, else its first. */
export function shownIn(group: readonly TerminalTab[], wanted: string | undefined): TerminalTab | undefined {
  return group.find((t) => t.id === wanted) ?? group[0];
}

/** The tab to show after `id` closes: the next one, or the one before when it was last. */
export function afterClose(group: readonly TerminalTab[], id: string): string | undefined {
  const at = group.findIndex((t) => t.id === id);
  if (at === -1) return undefined;
  return (group[at + 1] ?? group[at - 1])?.id;
}

/** The narrowest a group gets, in percent of the dock. */
export const SPLIT_MIN = 20;
export const SPLIT_MAX = 80;

/** A split kept within its bounds. */
export function clampSplit(percent: number): number {
  return Math.min(SPLIT_MAX, Math.max(SPLIT_MIN, Math.round(percent)));
}

/**
 * The split after a key on the splitter: the arrows move 2 percent, 10 with Shift; Home and End go
 * to the bounds. Undefined for any other key.
 */
export function splitAfterKey(split: number, key: string, shift: boolean): number | undefined {
  const step = shift ? 10 : 2;
  if (key === 'ArrowLeft' || key === 'ArrowDown') return clampSplit(split - step);
  if (key === 'ArrowRight' || key === 'ArrowUp') return clampSplit(split + step);
  if (key === 'Home') return SPLIT_MIN;
  if (key === 'End') return SPLIT_MAX;
  return undefined;
}
