import type { Sample } from '../../../hooks/useSampled';
import { count } from '../../../format/plural';
import {
  Fragment,
  useEffect,
  useId,
  useRef,
  useState,
  type DragEvent,
  type KeyboardEvent,
  type PointerEvent,
} from 'react';
import { Banner, Button, EmptyState, logText, Tag, type MenuEntry } from '../../../components';
import {
  AssistantIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  CloseIcon,
  DownloadIcon,
  MaximizeIcon,
  MinimizeIcon,
  SplitIcon,
  TerminalIcon,
} from '../../../icons';
import { Conversation } from '../../../features/conversation/Conversation';
import type { NodeTabKind, TerminalTab } from '../types';
import { afterClose, clampSplit, isFixed, nodeTabId, shownIn, splitAfterKey, splitGroups } from './layout';
import { problemCounts } from './logFilter';
import { PlainLogPanel, StructuredLogPanel } from './LogPanels';
import { logFileName, saveText } from './logText';
import { nodeMenuEntries } from './nodeMenu';
import { ShellSessions } from './shellSessions';
import { ShellView } from './ShellView';
import { SignalsPanel } from './SignalsPanel';
import type { LiveSignal } from '../../../api/run';
import { TAB_DRAG_TYPE, TabRow } from './TabRow';
import {
  DEFAULT_VIEW,
  type ConversationSource,
  type LogViewState,
  type ShellConnector,
  type TerminalNode,
} from './types';
import './TerminalDock.css';

/** Which group: the first, or the one beside it. */
type Group = 0 | 1;

export interface TerminalDockProps {
  tabs: readonly TerminalTab[];
  /** The open dock's height in px, set by its resize handle; absent keeps the default. */
  height?: number;
  /** The section's id, which the resize handle controls. */
  id?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  maximized: boolean;
  onMaximizedChange: (maximized: boolean) => void;
  /** The tab to show; changing it shows that tab in its group. */
  selected: string | undefined;
  onSelect: (id: string) => void;
  /** The one line shown while it is closed. */
  summary: string;
  /** The nodes the + menu lists. */
  nodes?: readonly TerminalNode[];
  /** The nodes the deploy will start, so the steps column lists those not reached yet. */
  deployNodes?: readonly string[];
  /** Opens a node's logs or shell: the screen adds a tab with the id `nodeTabId(node, kind)`. */
  onOpenTab?: (node: string, kind: NodeTabKind) => void;
  /** A node tab was closed: the screen removes it. */
  onCloseTab?: (id: string) => void;
  /** The tabs on screen, one per group, none while the dock is closed. */
  onShowTabs?: (ids: readonly string[]) => void;
  /** Opens node shells. */
  connectShell?: ShellConnector;
  /** Reads the signals of the running scenario, for the Signals tab. */
  readSignals?: Sample<readonly LiveSignal[]>;
  /** Where the actors' conversations are read; absent while no run is recorded. */
  conversation?: ConversationSource;
  /** Saves a download; the browser's download by default. */
  onDownload?: (fileName: string, text: string) => void;
  /** How the dock starts, for stories: the tabs of the second group, the split, each tab's view, why shells closed. */
  initial?: {
    second?: readonly string[];
    split?: number;
    views?: Readonly<Record<string, Partial<LogViewState>>>;
    shellClosed?: Readonly<Record<string, string>>;
  };
}

/**
 * The terminal under the canvas: build and deploy logs, the live signals, node logs, shells and the
 * conversations of the actors, one tab each, in one group or two side by side. Closed it is a bar
 * with the state and the problem counts; it opens by
 * itself when a build or deploy starts (the editor decides) and can take the whole editor height.
 */
export function TerminalDock({
  tabs,
  open,
  height,
  id,
  onOpenChange,
  maximized,
  onMaximizedChange,
  selected,
  onSelect,
  summary,
  nodes = [],
  deployNodes,
  onOpenTab,
  onCloseTab,
  onShowTabs,
  connectShell,
  readSignals,
  conversation,
  onDownload = saveText,
  initial = {},
}: TerminalDockProps) {
  const base = useId();
  const groupsBox = useRef<HTMLDivElement>(null);
  const [second, setSecond] = useState<readonly string[]>(initial.second ?? []);
  const [wanted, setWanted] = useState<readonly [string | undefined, string | undefined]>([
    selected,
    initial.second?.[0],
  ]);
  const [focusGroup, setFocusGroup] = useState<Group>(0);
  const [split, setSplit] = useState(clampSplit(initial.split ?? 50));
  const [views, setViews] = useState<Readonly<Record<string, Partial<LogViewState>>>>(initial.views ?? {});
  // Why each shell's connection closed, until it is reconnected or its tab closes.
  const [shellClosed, setShellClosed] = useState<Readonly<Record<string, string>>>(initial.shellClosed ?? {});
  const forgetClosed = (id: string) => {
    setShellClosed((s) => Object.fromEntries(Object.entries(s).filter(([k]) => k !== id)));
  };
  const [dragging, setDragging] = useState<string>();
  const [sessions] = useState(() => new ShellSessions());

  const groups = splitGroups(tabs, second);
  const groupOf = (id: string): Group | undefined =>
    groups[0].some((t) => t.id === id) ? 0 : groups[1].some((t) => t.id === id) ? 1 : undefined;
  const shown = [shownIn(groups[0], wanted[0]), shownIn(groups[1], wanted[1])] as const;

  // The editor asks for a tab (a deploy started): show it in its group.
  const [seenSelected, setSeenSelected] = useState(selected);
  if (seenSelected !== selected) {
    setSeenSelected(selected);
    const g = selected === undefined ? undefined : groupOf(selected);
    if (g !== undefined) {
      setWanted((w) => (g === 0 ? [selected, w[1]] : [w[0], selected]));
      setFocusGroup(g);
    }
  }

  const [left, right] = open ? [shown[0]?.id, shown[1]?.id] : [];
  useEffect(() => {
    onShowTabs?.([left, right].filter((id) => id !== undefined));
  }, [onShowTabs, left, right]);

  // A shell ends with its tab, and every shell with the dock.
  useEffect(() => {
    sessions.prune(new Set(tabs.filter((t) => t.kind === 'shell').map((t) => t.id)));
  }, [sessions, tabs]);
  useEffect(
    () => () => {
      sessions.dispose();
    },
    [sessions],
  );

  const tabDomId = (id: string) => `${base}-tab-${id}`;
  const panelDomId = (id: string) => `${base}-panel-${id}`;
  const searchDomId = (id: string) => `${base}-search-${id}`;
  const focusTab = (id: string | undefined) => {
    // After the menu or the row has re-rendered.
    requestAnimationFrame(() => {
      if (id !== undefined) document.getElementById(tabDomId(id))?.focus();
    });
  };

  const want = (g: Group, id: string | undefined) => {
    setWanted((w) => (g === 0 ? [id, w[1]] : [w[0], id]));
  };
  const select = (g: Group, id: string) => {
    want(g, id);
    setFocusGroup(g);
    onSelect(id);
  };
  const close = (id: string) => {
    const g = groupOf(id);
    if (g === undefined) return;
    const next = afterClose(groups[g], id);
    const fromKeyboard = document.activeElement?.getAttribute('role') === 'tab';
    if (shown[g]?.id === id) want(g, next);
    setSecond((s) => s.filter((x) => x !== id));
    forgetClosed(id);
    onCloseTab?.(id);
    if (fromKeyboard) focusTab(next ?? groups[g === 0 ? 1 : 0][0]?.id);
  };
  const moveTo = (id: string, to: Group) => {
    const from = groupOf(id);
    const tab = tabs.find((t) => t.id === id);
    if (from === undefined || from === to || !tab || isFixed(tab)) return;
    if (shown[from]?.id === id) want(from, afterClose(groups[from], id));
    setSecond((s) => (to === 1 ? [...s.filter((x) => x !== id), id] : s.filter((x) => x !== id)));
    want(to, id);
    setFocusGroup(to);
    focusTab(id);
  };
  const openFor = (g: Group, node: string, kind: NodeTabKind) => {
    const id = nodeTabId(node, kind);
    const at = groupOf(id);
    if (at !== undefined) {
      select(at, id);
      focusTab(id);
      return;
    }
    onOpenTab?.(node, kind);
    if (g === 1) setSecond((s) => [...s, id]);
    select(g, id);
    focusTab(id);
  };
  const viewOf = (id: string): LogViewState => ({ ...DEFAULT_VIEW, ...views[id] });
  const setView = (id: string, patch: Partial<LogViewState>) => {
    setViews((v) => ({ ...v, [id]: { ...v[id], ...patch } }));
  };
  const fullText = (tab: TerminalTab): string => {
    if (tab.kind === 'build' || tab.kind === 'deploy') return logText(tab.lines);
    const kept = tab.kind === 'shell' ? sessions.text(tab.id) : undefined;
    return kept ?? (tab.text ?? []).join('\n') + '\n';
  };

  const toggle = (
    <Button
      label={open ? 'Hide the terminal' : 'Show the terminal'}
      icon={open ? ChevronDownIcon : ChevronUpIcon}
      iconOnly
      variant="ghost"
      size="sm"
      aria-expanded={open}
      aria-keyshortcuts="Control+J"
      onClick={() => {
        onOpenChange(!open);
      }}
    />
  );

  if (!open) {
    const totals = tabs.reduce(
      (a, t) => {
        const c = problemCounts(t.lines);
        return { warnings: a.warnings + c.warnings, errors: a.errors + c.errors };
      },
      { warnings: 0, errors: 0 },
    );
    return (
      <section className="sc-term" aria-label="Terminal">
        <div className="sc-term__bar">
          <Button
            label="Terminal"
            icon={TerminalIcon}
            variant="ghost"
            size="sm"
            aria-expanded={false}
            onClick={() => {
              onOpenChange(true);
            }}
          />
          <span className="sc-term__summary">{summary}</span>
          {totals.warnings > 0 && <Tag tone="warning" label={count(totals.warnings, 'warning')} />}
          {totals.errors > 0 && <Tag tone="danger" label={count(totals.errors, 'error')} />}
          {toggle}
        </div>
      </section>
    );
  }

  const sizeButtons = (
    <Button
      label={maximized ? 'Restore the terminal size' : 'Maximize the terminal'}
      icon={maximized ? MinimizeIcon : MaximizeIcon}
      iconOnly
      variant="ghost"
      size="sm"
      aria-pressed={maximized}
      onClick={() => {
        onMaximizedChange(!maximized);
      }}
    />
  );
  const sectionClass = maximized ? 'sc-term sc-term--open sc-term--max' : 'sc-term sc-term--open';
  // The open dock takes the height its handle set, unless maximized.
  const sized = {
    ...(id && { id }),
    ...(height !== undefined && !maximized && { style: { height: `${String(height)}px` } }),
  };

  if (tabs.length === 0) {
    return (
      <section className={sectionClass} aria-label="Terminal" {...sized}>
        <div className="sc-term-row">
          <span className="sc-term__name">
            <TerminalIcon className="hs-icon" aria-hidden />
            Terminal
          </span>
          <span className="sc-term-row__spacer" />
          {sizeButtons}
          {toggle}
        </div>
        <div className="sc-term__empty">
          <EmptyState compact icon={TerminalIcon} title="No deployment yet">
            Deploy the scenario to follow its log here. While it runs, node logs and shells open from the Open
            for a node button.
          </EmptyState>
        </div>
      </section>
    );
  }

  const two = groups[1].length > 0;
  const focused = shown[focusGroup] ?? shown[0];

  /** The tab menu of a group: move or close the tab it shows. */
  const tabEntries = (g: Group): MenuEntry[] => {
    const t = shown[g];
    if (!t) return [];
    const fixed = isFixed(t);
    return [
      { kind: 'group', label: t.label },
      {
        kind: 'item',
        label: 'Move to the other group',
        icon: SplitIcon,
        ...(fixed && { disabledReason: `${t.label} stays in the first group.` }),
        onSelect: () => {
          moveTo(t.id, g === 0 ? 1 : 0);
        },
      },
      {
        kind: 'item',
        label: 'Close tab',
        icon: CloseIcon,
        shortcut: 'Delete',
        ...(fixed && { disabledReason: `${t.label} stays open.` }),
        onSelect: () => {
          close(t.id);
        },
      },
    ];
  };

  const onGroupKey = (g: Group) => (e: KeyboardEvent<HTMLDivElement>) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.key.toLowerCase() !== 'f') return;
    const t = shown[g];
    const field = t ? document.getElementById(searchDomId(t.id)) : null;
    if (field instanceof HTMLInputElement) {
      e.preventDefault();
      field.focus();
      field.select();
    }
  };

  const onSplitKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const next = splitAfterKey(split, e.key, e.shiftKey);
    if (next === undefined) return;
    e.preventDefault();
    setSplit(next);
  };
  const onSplitPointer = (e: PointerEvent<HTMLDivElement>) => {
    const box = groupsBox.current;
    if (!box || !e.currentTarget.hasPointerCapture(e.pointerId)) return;
    const r = box.getBoundingClientRect();
    if (r.width > 0) setSplit(clampSplit(((e.clientX - r.left) / r.width) * 100));
  };

  // Where a dragged tab can go: beside the only group, or into the other one.
  const dragTab = tabs.find((t) => t.id === dragging);
  const dropTo: Group | undefined =
    dragTab && !isFixed(dragTab) ? (groupOf(dragTab.id) === 0 ? 1 : 0) : undefined;
  const dropStyle =
    dropTo === 1
      ? { left: two ? `${String(split)}%` : '50%', right: 0 }
      : { left: 0, right: `${String(100 - split)}%` };
  const onDragOver = (e: DragEvent) => {
    if (!e.dataTransfer.types.includes(TAB_DRAG_TYPE)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
  };
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    const id = e.dataTransfer.getData(TAB_DRAG_TYPE) || dragging;
    if (id && dropTo !== undefined) moveTo(id, dropTo);
    setDragging(undefined);
  };

  /** A tab's panel: its log, the signals, its container log, its shell or its conversation. */
  const panel = (t: TerminalTab, visible: boolean) => {
    const note =
      t.stopped && t.kind === 'logs' ? (
        <Banner title={`${t.node ?? t.label} stopped.`}>
          This tab keeps its lines; new ones come when the node runs again.
        </Banner>
      ) : undefined;
    if (t.kind === 'conversation')
      return (
        <div className="sc-term-panel sc-term-panel--conversation">
          {conversation ? (
            <Conversation {...conversation} actor={t.node ?? ''} visible={visible} />
          ) : (
            <EmptyState compact icon={AssistantIcon} title="No run is recorded yet">
              The conversation shows here once the deploy records its run.
            </EmptyState>
          )}
        </div>
      );
    const common = {
      tab: t,
      view: viewOf(t.id),
      onView: (patch: Partial<LogViewState>) => {
        setView(t.id, patch);
      },
      searchId: searchDomId(t.id),
      visible,
      onSave: (text: string) => {
        onDownload(logFileName(t.label), text);
      },
      ...(note && { note }),
    };
    if (t.kind === 'shell')
      return (
        <ShellView
          tab={t}
          sessions={sessions}
          connect={connectShell}
          closed={shellClosed[t.id]}
          onClosed={(reason) => {
            setShellClosed((s) => ({ ...s, [t.id]: reason }));
          }}
          onReconnect={() => {
            forgetClosed(t.id);
          }}
        />
      );
    if (t.kind === 'signals') return readSignals && <SignalsPanel read={readSignals} active={visible} />;
    if (t.kind === 'logs') return <PlainLogPanel {...common} />;
    return <StructuredLogPanel {...common} {...(deployNodes && { deployNodes })} />;
  };

  return (
    <section className={sectionClass} aria-label="Terminal" {...sized}>
      <div className="sc-term__groups" ref={groupsBox}>
        {([0, 1] as const)
          .filter((g) => g === 0 || two)
          .map((g) => (
            <Fragment key={g}>
              {/* Between the groups: drag or arrow keys to share the width */}
              {g === 1 && (
                <div
                  className="sc-term__splitter"
                  role="separator"
                  aria-orientation="vertical"
                  aria-label="Resize the groups"
                  aria-valuenow={split}
                  aria-valuemin={20}
                  aria-valuemax={80}
                  aria-controls={`${base}-group-0`}
                  tabIndex={0}
                  onKeyDown={onSplitKey}
                  onPointerDown={(e) => {
                    e.currentTarget.setPointerCapture(e.pointerId);
                  }}
                  onPointerMove={onSplitPointer}
                />
              )}
              <div
                id={`${base}-group-${String(g)}`}
                className="sc-term-group"
                style={two ? { flexBasis: `${String(g === 0 ? split : 100 - split)}%` } : undefined}
                onKeyDown={onGroupKey(g)}
                onFocus={() => {
                  if (focusGroup !== g) setFocusGroup(g);
                }}
              >
                <TabRow
                  label={two ? `Terminal tabs, ${g === 0 ? 'left' : 'right'} group` : 'Terminal tabs'}
                  tabs={groups[g]}
                  shown={shown[g]?.id}
                  tabId={tabDomId}
                  panelId={panelDomId}
                  onSelect={(id) => {
                    select(g, id);
                  }}
                  onClose={close}
                  onDragStart={(id) => {
                    // After the drag has begun: changing the DOM under the pointer at once cancels it.
                    window.setTimeout(() => {
                      setDragging(id);
                    }, 0);
                  }}
                  onDragEnd={() => {
                    setDragging(undefined);
                  }}
                  openEntries={nodeMenuEntries(nodes, (node, kind) => {
                    openFor(g, node, kind);
                  })}
                  tabEntries={tabEntries(g)}
                  actions={
                    (g === 1 || !two) && (
                      <>
                        {focused && focused.kind !== 'signals' && focused.kind !== 'conversation' && (
                          <Button
                            label="Download the full log"
                            icon={DownloadIcon}
                            iconOnly
                            variant="ghost"
                            size="sm"
                            onClick={() => {
                              onDownload(logFileName(focused.label), fullText(focused));
                            }}
                          />
                        )}
                        {sizeButtons}
                        {toggle}
                      </>
                    )
                  }
                />
                {groups[g].map((t) => {
                  const visible = t.id === shown[g]?.id;
                  return (
                    <div
                      key={t.id}
                      className="sc-term-group__panel"
                      role="tabpanel"
                      id={panelDomId(t.id)}
                      aria-labelledby={tabDomId(t.id)}
                      hidden={!visible}
                    >
                      {panel(t, visible)}
                    </div>
                  );
                })}
              </div>
            </Fragment>
          ))}

        {/* While a node tab is dragged: where it can be dropped */}
        {dropTo !== undefined && (
          <div
            className="sc-term__drop"
            style={dropStyle}
            onDragOver={onDragOver}
            onDrop={onDrop}
            aria-hidden
          >
            <span className="sc-term__drop-label">{two ? 'Move here' : 'Open beside'}</span>
          </div>
        )}
      </div>
    </section>
  );
}
