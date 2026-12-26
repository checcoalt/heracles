import { count } from '../../../format/plural';
import type { DragEvent, KeyboardEvent, ReactNode } from 'react';
import { Menu, type MenuEntry } from '../../../components';
import {
  ActivityIcon,
  AssistantIcon,
  CloseIcon,
  FailIcon,
  LogIcon,
  PlusIcon,
  SpinnerIcon,
  TerminalIcon,
  type IconComponent,
} from '../../../icons';
import type { TerminalTab } from '../types';
import { isFixed } from './layout';
import { problemCounts } from './logFilter';

/** The icon of each kind of tab. */
const KIND_ICON: Readonly<Record<TerminalTab['kind'], IconComponent>> = {
  build: LogIcon,
  deploy: LogIcon,
  signals: ActivityIcon,
  logs: LogIcon,
  shell: TerminalIcon,
  conversation: AssistantIcon,
};

/** The drag type of a terminal tab. */
export const TAB_DRAG_TYPE = 'application/x-heracles-terminal-tab';

export interface TabRowProps {
  /** Names the tab list. */
  label: string;
  tabs: readonly TerminalTab[];
  shown: string | undefined;
  /** The DOM id of a tab and of its panel. */
  tabId: (id: string) => string;
  panelId: (id: string) => string;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onDragStart: (id: string) => void;
  onDragEnd: () => void;
  /** The + menu's entries. */
  openEntries: readonly MenuEntry[];
  /** The tab menu's entries, for the tab shown. */
  tabEntries: readonly MenuEntry[];
  /** Buttons at the end of the row: the dock's own, on its last group. */
  actions?: ReactNode;
}

/** A tab's accessible name: "Deploy (running)", "Build (failed)", "plc-1 logs". */
function tabName(tab: TerminalTab): string {
  if (tab.busy) return `${tab.label} (running)`;
  if (tab.failed) return `${tab.label} (failed)`;
  return tab.label;
}

/** The words a tab's warning and error badges stand for: "2 warnings, 1 error". */
function problems(tab: TerminalTab): { warnings: number; errors: number; text: string } {
  const c = problemCounts(tab.lines);
  const words = [
    ...(c.warnings > 0 ? [count(c.warnings, 'warning')] : []),
    ...(c.errors > 0 ? [count(c.errors, 'error')] : []),
  ];
  return { ...c, text: words.join(', ') };
}

/**
 * A group's tab row: its tabs (state, label, problem badges, close), the + menu to open a node's
 * logs or shell, the tab menu, and at the end the dock's buttons. The arrows move and select, Home
 * and End jump, Delete closes a node tab; a node tab drags to the other group.
 */
export function TabRow({
  label,
  tabs,
  shown,
  tabId,
  panelId,
  onSelect,
  onClose,
  onDragStart,
  onDragEnd,
  openEntries,
  tabEntries,
  actions,
}: TabRowProps) {
  const go = (id: string | undefined) => {
    if (id === undefined) return;
    onSelect(id);
    document.getElementById(tabId(id))?.focus();
  };
  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const at = tabs.findIndex((t) => t.id === shown);
    const tab = tabs[at];
    if (e.key === 'ArrowRight') go(tabs[(at + 1) % tabs.length]?.id);
    else if (e.key === 'ArrowLeft') go(tabs[(at - 1 + tabs.length) % tabs.length]?.id);
    else if (e.key === 'Home') go(tabs[0]?.id);
    else if (e.key === 'End') go(tabs.at(-1)?.id);
    else if (e.key === 'Delete' && tab && !isFixed(tab)) onClose(tab.id);
    else return;
    e.preventDefault();
  };

  return (
    <div className="sc-term-row">
      <div className="sc-term-row__tabs" role="tablist" aria-label={label} onKeyDown={onKey}>
        {tabs.map((t) => {
          const selected = t.id === shown;
          const p = problems(t);
          const fixed = isFixed(t);
          const KindIcon = KIND_ICON[t.kind];
          return (
            <button
              key={t.id}
              type="button"
              role="tab"
              id={tabId(t.id)}
              className="sc-term-tab"
              aria-selected={selected}
              aria-controls={panelId(t.id)}
              aria-describedby={p.text || !fixed ? `${tabId(t.id)}-desc` : undefined}
              tabIndex={selected ? 0 : -1}
              draggable={!fixed}
              onClick={() => {
                onSelect(t.id);
              }}
              onDragStart={(e: DragEvent) => {
                e.dataTransfer.setData(TAB_DRAG_TYPE, t.id);
                e.dataTransfer.effectAllowed = 'move';
                onDragStart(t.id);
              }}
              onDragEnd={onDragEnd}
            >
              {/* The state: running, failed, or the kind of stream */}
              {t.busy ? (
                <SpinnerIcon className="hs-icon hs-spinner sc-term-tab__busy" aria-hidden />
              ) : t.failed ? (
                <FailIcon className="hs-icon sc-term-tab__failed" aria-hidden />
              ) : (
                <KindIcon className="hs-icon" aria-hidden />
              )}
              {/* The name carries the state the icon shows: "Deploy (failed)" */}
              <span className="sc-term-tab__label" aria-hidden>
                {t.label}
              </span>
              <span className="hs-visually-hidden">{tabName(t)}</span>
              {/* Problem badges: their words are the tab's description */}
              {p.warnings > 0 && (
                <span className="sc-term-tab__badge sc-term-tab__badge--warning" aria-hidden>
                  {count(p.warnings, 'warning')}
                </span>
              )}
              {p.errors > 0 && (
                <span className="sc-term-tab__badge sc-term-tab__badge--danger" aria-hidden>
                  {count(p.errors, 'error')}
                </span>
              )}
              {/* A pointer target only: the keyboard closes with Delete or the tab menu */}
              {!fixed && (
                <span
                  className="sc-term-tab__close"
                  aria-hidden
                  data-tip={`Close ${t.label}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    onClose(t.id);
                  }}
                >
                  <CloseIcon className="hs-icon" />
                </span>
              )}
            </button>
          );
        })}
      </div>
      {/* The descriptions sit outside the tab list, which may only hold tabs */}
      {tabs.map((t) => {
        const text = [problems(t).text, isFixed(t) ? '' : 'Delete closes it'].filter(Boolean).join('. ');
        return text ? (
          <span key={t.id} id={`${tabId(t.id)}-desc`} className="hs-visually-hidden">
            {text}
          </span>
        ) : null;
      })}
      <Menu
        label="Open for a node"
        icon={PlusIcon}
        iconOnly
        variant="ghost"
        size="sm"
        entries={openEntries}
      />
      <Menu label="Tab actions" iconOnly variant="ghost" size="sm" entries={tabEntries} />
      <span className="sc-term-row__spacer" />
      {actions}
    </div>
  );
}
