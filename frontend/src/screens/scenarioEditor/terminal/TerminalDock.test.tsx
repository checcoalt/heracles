import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { sampleReader } from '../../../features/conversation/sampleConversation';
import type { TerminalTab } from '../types';
import { SAMPLE_SIGNALS } from '../sampleRun';
import {
  BACKEND_RESTARTED,
  FAILED_TABS,
  RUNNING_TABS,
  SAMPLE_DEPLOY_NODES,
  SAMPLE_NODES,
  nodeTab,
  sampleShellHistory,
  useSampleTerminal,
} from './sampleTerminal';
import { TerminalDock, type TerminalDockProps } from './TerminalDock';

/** The dock with its own open, tab and node-tab state, as the editor drives it. */
function Dock({
  base = RUNNING_TABS,
  open: startOpen = true,
  onOpenTab,
  onCloseTab,
  ...rest
}: Partial<TerminalDockProps> & { base?: readonly TerminalTab[] }) {
  const [open, setOpen] = useState(startOpen);
  const [selected, setSelected] = useState<string>();
  const sample = useSampleTerminal(base);
  return (
    <TerminalDock
      tabs={sample.tabs}
      open={open}
      onOpenChange={setOpen}
      maximized={false}
      onMaximizedChange={() => undefined}
      selected={selected}
      onSelect={setSelected}
      summary="Running, 4 tabs"
      nodes={SAMPLE_NODES}
      deployNodes={SAMPLE_DEPLOY_NODES}
      onOpenTab={(tab) => {
        sample.onOpenTab(tab);
        onOpenTab?.(tab);
      }}
      onCloseTab={(id) => {
        sample.onCloseTab(id);
        onCloseTab?.(id);
      }}
      onDownload={() => undefined}
      {...rest}
    />
  );
}

/** Runs the animation frames the dock waits for before it moves focus. */
async function frames() {
  await act(async () => {
    await new Promise((r) => requestAnimationFrame(r));
  });
}

/** The n-th element found, or a failure. */
function nth(found: readonly HTMLElement[], n: number): HTMLElement {
  const el = found[n];
  if (!el) throw new Error(`no element ${String(n)}`);
  return el;
}

const selectedTab = (list: HTMLElement) => within(list).getByRole('tab', { selected: true });

describe('TerminalDock tabs', () => {
  it('keeps Deploy and Build first; the arrows, Home and End move and select', async () => {
    render(<Dock />);
    const list = screen.getByRole('tablist', { name: 'Terminal tabs' });
    const names = within(list)
      .getAllByRole('tab')
      .map((t) => t.textContent);
    expect(names[0]).toMatch(/^Deploy/);
    expect(names[1]).toMatch(/^Build/);
    selectedTab(list).focus();
    await userEvent.keyboard('{ArrowRight}');
    expect(selectedTab(list).textContent).toMatch(/^Build/);
    expect(document.activeElement).toBe(selectedTab(list));
    await userEvent.keyboard('{End}');
    expect(selectedTab(list).textContent).toMatch(/^plc-1 shell/);
    await userEvent.keyboard('{ArrowRight}');
    expect(selectedTab(list).textContent).toMatch(/^Deploy/);
    await userEvent.keyboard('{ArrowLeft}{Home}');
    expect(selectedTab(list).textContent).toMatch(/^Deploy/);
  });

  it('counts warnings and errors on a tab without changing its name', () => {
    render(<Dock base={FAILED_TABS} />);
    const tab = screen.getByRole('tab', { name: 'Deploy (failed)' });
    expect(tab.textContent).toContain('2 warnings');
    expect(tab.textContent).toContain('1 error');
    expect(screen.getByText('2 warnings, 1 error').id).toBe(tab.getAttribute('aria-describedby'));
  });

  it('closes a node tab with Delete or its x, never Deploy, and moves focus to the next tab', async () => {
    const onCloseTab = vi.fn();
    render(<Dock onCloseTab={onCloseTab} />);
    const list = screen.getByRole('tablist');
    selectedTab(list).focus();
    await userEvent.keyboard('{Delete}');
    expect(onCloseTab).not.toHaveBeenCalled();
    await userEvent.keyboard('{End}{ArrowLeft}{Delete}');
    expect(onCloseTab).toHaveBeenCalledWith('plc-1-logs');
    await frames();
    expect(document.activeElement?.textContent).toMatch(/^plc-1 shell/);
    const close = screen.getByRole('tab', { name: 'plc-1 shell' }).querySelector('.sc-term-tab__close');
    if (!close) throw new Error('no close');
    await userEvent.click(close);
    expect(onCloseTab).toHaveBeenLastCalledWith('plc-1-shell');
    expect(screen.queryByRole('tab', { name: 'plc-1 shell' })).toBeNull();
  });

  it('moves a tab to the other group from the tab menu, and back', async () => {
    render(<Dock />);
    await userEvent.click(screen.getByRole('tab', { name: 'plc-1 shell' }));
    await userEvent.click(screen.getByRole('button', { name: 'Tab actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Move to the other group', hidden: true }));
    const right = screen.getByRole('tablist', { name: 'Terminal tabs, right group' });
    expect(
      within(right)
        .getAllByRole('tab')
        .map((t) => t.textContent),
    ).toEqual([expect.stringMatching(/^plc-1 shell/)]);
    await frames();
    expect(document.activeElement).toBe(within(right).getByRole('tab'));
    const [, rightMenu] = screen.getAllByRole('button', { name: 'Tab actions' });
    if (!rightMenu) throw new Error('no right menu');
    await userEvent.click(rightMenu);
    await userEvent.click(
      nth(screen.getAllByRole('menuitem', { name: 'Move to the other group', hidden: true }), 1),
    );
    expect(screen.queryByRole('tablist', { name: 'Terminal tabs, right group' })).toBeNull();
  }, 15_000);

  it('says why Deploy cannot move or close', async () => {
    render(<Dock />);
    await userEvent.click(screen.getByRole('button', { name: 'Tab actions' }));
    const move = screen.getByRole('menuitem', { name: /Move to the other group/, hidden: true });
    expect(move.getAttribute('aria-disabled')).toBe('true');
    expect(move.textContent).toContain('Deploy stays in the first group.');
    expect(screen.getByRole('menuitem', { name: /Close tab/, hidden: true }).textContent).toContain(
      'Deploy stays open.',
    );
  });

  it('shares the width between the groups from the line between them, and halves it on a double click', async () => {
    render(<Dock initial={{ second: ['plc-1-shell'], split: 40 }} />);
    const handle = screen.getByRole('separator', { name: 'Resize the groups' });
    expect(handle.getAttribute('aria-valuenow')).toBe('40');
    handle.focus();
    // In percent of the dock, not in pixels.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
    await userEvent.keyboard('{ArrowRight}');
    expect(handle.getAttribute('aria-valuenow')).toBe('42');
    vi.restoreAllMocks();
    await userEvent.keyboard('{End}');
    expect(handle.getAttribute('aria-valuenow')).toBe('80');
    fireEvent.doubleClick(handle);
    expect(handle.getAttribute('aria-valuenow')).toBe('50');
  });

  it('drops a dragged node tab beside the only group', () => {
    vi.useFakeTimers();
    try {
      render(<Dock />);
      const tab = screen.getByRole('tab', { name: 'plc-1 logs' });
      const data = new Map<string, string>();
      const dataTransfer = {
        setData: (k: string, v: string) => data.set(k, v),
        getData: (k: string) => data.get(k) ?? '',
        get types() {
          return [...data.keys()];
        },
        effectAllowed: 'none',
        dropEffect: 'none',
      };
      fireEvent.dragStart(tab, { dataTransfer });
      act(() => {
        vi.runAllTimers();
      });
      const zone = screen.getByText('Open beside').parentElement;
      if (!zone) throw new Error('no drop zone');
      fireEvent.dragOver(zone, { dataTransfer });
      fireEvent.drop(zone, { dataTransfer });
      const right = screen.getByRole('tablist', { name: 'Terminal tabs, right group' });
      expect(within(right).getByRole('tab').textContent).toMatch(/^plc-1 logs/);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('TerminalDock open for a node', () => {
  it('lists the running nodes and opens a tab in the group', async () => {
    const onOpenTab = vi.fn();
    render(<Dock onOpenTab={onOpenTab} />);
    await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'hmi-1 logs', hidden: true }));
    expect(onOpenTab).toHaveBeenCalledWith(expect.objectContaining({ node: 'hmi-1', kind: 'logs' }));
    expect(screen.getByRole('tab', { name: 'hmi-1 logs', selected: true })).toBeTruthy();
  });

  it('opens another shell on a node that has one, and closes each on its own', async () => {
    render(<Dock />);
    const choose = async (name: string) => {
      await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
      await userEvent.click(screen.getByRole('menuitem', { name, hidden: true }));
    };
    await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
    expect(screen.queryByRole('menuitem', { name: 'New hmi-1 shell', hidden: true })).toBeNull();
    await userEvent.keyboard('{Escape}');
    await choose('New plc-1 shell');
    expect(screen.getByRole('tab', { name: 'plc-1 shell 2', selected: true })).toBeTruthy();
    // The plain entry shows the shell that is open
    await choose('plc-1 shell');
    expect(screen.getByRole('tab', { name: 'plc-1 shell', selected: true })).toBeTruthy();
    await userEvent.keyboard('{Delete}');
    expect(screen.queryByRole('tab', { name: 'plc-1 shell' })).toBeNull();
    await choose('plc-1 shell');
    expect(screen.getByRole('tab', { name: 'plc-1 shell 2', selected: true })).toBeTruthy();
  });

  it('says why a vm has no second shell', async () => {
    const onOpenTab = vi.fn();
    render(<Dock onOpenTab={onOpenTab} nodes={[{ name: 'plc-1', running: true, vm: true }]} />);
    await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
    const entry = screen.getByRole('menuitem', { name: /^New plc-1 shell/, hidden: true });
    expect(entry.getAttribute('aria-disabled')).toBe('true');
    expect(entry.textContent).toContain('A VM has one console');
    await userEvent.click(entry);
    expect(onOpenTab).not.toHaveBeenCalled();
  });

  it('offers the conversation of an actor, and shows it in its tab', async () => {
    const read = sampleReader('defender', undefined);
    render(
      <Dock
        base={RUNNING_TABS.slice(0, 1)}
        nodes={[
          { name: 'defender', running: true, actor: true },
          { name: 'plc-1', running: true },
        ]}
        conversation={{ run: 'r1', read, live: false, action: <a href="/run">Open the run</a> }}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: /Open for a node/ }));
    expect(screen.queryByRole('menuitem', { name: 'plc-1 conversation', hidden: true })).toBeNull();
    await userEvent.click(screen.getByRole('menuitem', { name: 'defender conversation', hidden: true }));
    expect(screen.getByRole('tab', { name: 'defender conversation', selected: true })).toBeTruthy();
    expect(await screen.findByRole('log', { name: 'Model calls of defender' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open the run' })).toBeTruthy();
    // It is no log to download
    expect(screen.queryByRole('button', { name: 'Download the full log' })).toBeNull();
  });

  it('reads a conversation only while its tab is the one shown', async () => {
    const read = vi.fn(sampleReader('defender', []));
    const base = [...RUNNING_TABS.slice(0, 1), nodeTab('defender', 'conversation')];
    render(<Dock base={base} conversation={{ run: 'r1', read, live: true }} />);
    expect(screen.getByRole('tab', { name: 'Deploy', selected: true })).toBeTruthy();
    expect(read).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('tab', { name: 'defender conversation' }));
    expect(await screen.findByText('defender has made no model call yet')).toBeTruthy();
    expect(read).toHaveBeenCalled();
  });

  it('selects a tab already open instead of opening it again', async () => {
    const onOpenTab = vi.fn();
    render(<Dock onOpenTab={onOpenTab} />);
    await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'plc-1 logs', hidden: true }));
    expect(onOpenTab).not.toHaveBeenCalled();
    expect(screen.getByRole('tab', { name: 'plc-1 logs', selected: true })).toBeTruthy();
  });
});

describe('TerminalDock log tools', () => {
  it('focuses the search with Ctrl+F, counts matches, steps with Enter and Shift+Enter, Esc clears', async () => {
    render(<Dock />);
    screen.getByRole('tab', { name: 'Deploy' }).focus();
    await userEvent.keyboard('{Control>}f{/Control}');
    const search = screen.getAllByRole('searchbox', { name: 'Search the log' })[0] as HTMLInputElement;
    expect(document.activeElement).toBe(search);
    await userEvent.keyboard('plc-1');
    expect(screen.getByText('1 of 3')).toBeTruthy();
    await userEvent.keyboard('{Enter}{Enter}');
    expect(screen.getByText('3 of 3')).toBeTruthy();
    await userEvent.keyboard('{Shift>}{Enter}{/Shift}');
    expect(screen.getByText('2 of 3')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Match case' }));
    await userEvent.clear(search);
    await userEvent.type(search, 'PLC-1');
    expect(screen.getByText('No matches')).toBeTruthy();
    await userEvent.keyboard('{Escape}');
    expect(search.value).toBe('');
  });

  it('filters by level and component and says how many lines it hides', async () => {
    render(<Dock />);
    const log = screen.getByRole('log', { name: /Deploy log/ });
    const before = log.querySelectorAll('.hs-log__line').length;
    await userEvent.selectOptions(nth(screen.getAllByRole('combobox', { name: 'Level' }), 0), 'warn');
    expect(log.querySelectorAll('.hs-log__line')).toHaveLength(1);
    expect(screen.getByText(`${String(before - 1)} lines hidden`)).toBeTruthy();
    await userEvent.selectOptions(nth(screen.getAllByRole('combobox', { name: 'Level' }), 0), 'all');
    await userEvent.selectOptions(
      nth(screen.getAllByRole('combobox', { name: 'Component' }), 0),
      'deployment',
    );
    expect(log.querySelectorAll('.hs-log__line')).toHaveLength(1);
  });

  it('filters the deploy log to a step, shown as a chip that clears it', async () => {
    render(<Dock base={FAILED_TABS} />);
    const steps = screen.getByRole('navigation', { name: 'Deploy steps' });
    const plc = within(steps).getByRole('button', { name: /plc-1.*Failed: .*No such image/ });
    expect(within(steps).getByRole('button', { name: /lit-101.*Stopped/ })).toBeTruthy();
    expect(within(steps).getByRole('button', { name: /historian.*Not started/ })).toBeTruthy();
    await userEvent.click(plc);
    expect(plc.getAttribute('aria-pressed')).toBe('true');
    const log = screen.getByRole('log', { name: /Deploy log/ });
    expect(log.querySelectorAll('.hs-log__line')).toHaveLength(1);
    await userEvent.click(screen.getByRole('button', { name: 'Remove Node: plc-1' }));
    expect(plc.getAttribute('aria-pressed')).toBe('false');
    expect(log.querySelectorAll('.hs-log__line').length).toBeGreaterThan(1);
  });

  it('turns Follow off when the log scrolls up and back on when pressed', async () => {
    render(<Dock />);
    const follow = nth(screen.getAllByRole('button', { name: 'Follow' }), 0);
    expect(follow.getAttribute('aria-pressed')).toBe('true');
    const log = screen.getByRole('log', { name: /Deploy log/ });
    Object.defineProperty(log, 'scrollHeight', { value: 1000, configurable: true });
    Object.defineProperty(log, 'clientHeight', { value: 200, configurable: true });
    log.scrollTop = 100;
    fireEvent.scroll(log);
    expect(follow.getAttribute('aria-pressed')).toBe('false');
    await userEvent.click(follow);
    expect(follow.getAttribute('aria-pressed')).toBe('true');
    expect(log.scrollTop).toBe(1000);
  });

  it('marks matches in a container log and has no level or component filter there', async () => {
    render(<Dock />);
    await userEvent.click(screen.getByRole('tab', { name: 'plc-1 logs' }));
    const panel = screen.getByRole('tabpanel', { name: 'plc-1 logs' });
    expect(within(panel).queryByRole('combobox')).toBeNull();
    await userEvent.type(within(panel).getByRole('searchbox'), 'modbus');
    expect(within(panel).getByText('1 of 3')).toBeTruthy();
    expect(panel.querySelectorAll('mark')).toHaveLength(3);
    expect(panel.querySelector('.sc-term-mark--current')?.textContent).toBe('Modbus');
  });

  it('makes the text of every log larger, a structured and a plain one', async () => {
    render(<Dock />);
    const larger = () =>
      within(screen.getByRole('group', { name: 'Log tools' })).getByRole('button', { name: 'Larger text' });
    await userEvent.click(larger());
    await userEvent.click(larger());
    expect(screen.getByRole('log').style.fontSize).toBe('1.125rem');
    await userEvent.click(screen.getByRole('tab', { name: 'plc-1 logs' }));
    expect(screen.getByRole('log').style.fontSize).toBe('1.125rem');
    localStorage.clear();
  });

  it('downloads a log as the backend console writes it', async () => {
    const onDownload = vi.fn();
    render(<Dock onDownload={onDownload} />);
    await userEvent.click(screen.getByRole('button', { name: 'Download the full log' }));
    const [name, text] = onDownload.mock.calls[0] as [string, string];
    expect(name).toBe('deploy.log');
    expect(text.split('\n')[0]).toBe('14:02:11.204 INFO  [orchestration] "starting signal bus"');
  });

  it('downloads the log of each group from its own row', async () => {
    const onDownload = vi.fn();
    render(<Dock onDownload={onDownload} initial={{ second: ['plc-1-logs'] }} />);
    // The left group shows the deploy, the right one a node
    await userEvent.click(screen.getByRole('button', { name: 'Download the full log' }));
    await userEvent.click(screen.getByRole('button', { name: 'Download the lines kept' }));
    expect(onDownload.mock.calls.map(([name]) => name as string)).toEqual(['deploy.log', 'plc-1-logs.log']);
  });

  it('downloads the whole log of a node from the backend, or the lines kept once it is gone', async () => {
    const onDownload = vi.fn();
    const onDownloadNodeLog = vi.fn();
    const { rerender } = render(<Dock onDownload={onDownload} onDownloadNodeLog={onDownloadNodeLog} />);
    await userEvent.click(screen.getByRole('tab', { name: 'plc-1 logs' }));
    await userEvent.click(screen.getByRole('button', { name: 'Download the full log' }));
    expect(onDownloadNodeLog).toHaveBeenCalledExactlyOnceWith('plc-1');
    expect(onDownload).not.toHaveBeenCalled();
    rerender(<Dock onDownload={onDownload} />);
    expect(screen.queryByRole('button', { name: 'Download the full log' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Download the lines kept' }));
    expect(onDownload).toHaveBeenCalledExactlyOnceWith('plc-1-logs.log', expect.stringContaining('Modbus'));
  });
});

describe('TerminalDock signals', () => {
  const SIGNALS: TerminalTab = { id: 'signals', label: 'Signals', kind: 'signals', lines: [] };

  it('keeps Signals before the node tabs, fixed, and reads them only while the tab is shown', async () => {
    const read = vi.fn(() => Promise.resolve(SAMPLE_SIGNALS));
    render(<Dock base={[...RUNNING_TABS, SIGNALS]} readSignals={read} />);
    const list = screen.getByRole('tablist', { name: 'Terminal tabs' });
    const names = within(list)
      .getAllByRole('tab')
      .map((t) => t.textContent);
    expect(names.findIndex((n) => n.startsWith('Signals'))).toBeLessThan(
      names.findIndex((n) => n.includes('logs')),
    );
    expect(read).not.toHaveBeenCalled();
    const tab = within(list).getByRole('tab', { name: /Signals/ });
    await userEvent.click(tab);
    expect(await screen.findByText('level')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Download the full log' })).toBeNull();
    await userEvent.keyboard('{Delete}');
    expect(tab.isConnected).toBe(true);
  });
});

describe('TerminalDock states', () => {
  it('shows the state and the problem counts when closed', async () => {
    render(<Dock base={FAILED_TABS} open={false} />);
    const dock = screen.getByRole('region', { name: 'Terminal' });
    expect(dock.textContent).toContain('Running, 4 tabs');
    expect(dock.textContent).toContain('2 warnings');
    expect(dock.textContent).toContain('1 error');
    await userEvent.click(screen.getByRole('button', { name: 'Show the terminal' }));
    expect(screen.getByRole('tab', { name: 'Deploy (failed)' })).toBeTruthy();
  });

  it('says there is no deployment yet when there are no tabs', () => {
    render(<Dock base={[]} />);
    expect(screen.getByText('No deployment yet')).toBeTruthy();
  });

  it('keeps a disconnected shell readable with the reason and Reconnect', async () => {
    render(
      <Dock
        base={[nodeTab('plc-1', 'shell', { text: sampleShellHistory('plc-1') })]}
        initial={{ shellClosed: { 'plc-1-shell': BACKEND_RESTARTED } }}
      />,
    );
    expect(screen.getByText(BACKEND_RESTARTED)).toBeTruthy();
    expect(document.querySelector('.sc-term-shell--closed')?.textContent).toContain('ps -o pid,comm');
    await userEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
    expect(screen.queryByText(BACKEND_RESTARTED)).toBeNull();
    expect(screen.getByText('leaves the terminal')).toBeTruthy();
  });

  it('starts afresh a shell reopened after its connection closed', async () => {
    render(
      <Dock
        base={[nodeTab('plc-1', 'shell'), nodeTab('hmi-1', 'logs')]}
        initial={{ shellClosed: { 'plc-1-shell': BACKEND_RESTARTED } }}
      />,
    );
    expect(screen.getByText(BACKEND_RESTARTED)).toBeTruthy();
    screen.getByRole('tab', { name: 'plc-1 shell' }).focus();
    await userEvent.keyboard('{Delete}');
    expect(screen.queryByRole('tab', { name: 'plc-1 shell' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'plc-1 shell', hidden: true }));
    expect(screen.getByRole('tab', { name: 'plc-1 shell', selected: true })).toBeTruthy();
    expect(screen.queryByText(BACKEND_RESTARTED)).toBeNull();
  });

  it('tells which tabs are on screen, and none once closed', async () => {
    const onShowTabs = vi.fn();
    render(<Dock onShowTabs={onShowTabs} />);
    expect(onShowTabs).toHaveBeenLastCalledWith(['deploy']);
    await userEvent.click(screen.getByRole('tab', { name: 'plc-1 logs' }));
    expect(onShowTabs).toHaveBeenLastCalledWith(['plc-1-logs']);
    await userEvent.click(screen.getByRole('button', { name: 'Hide the terminal' }));
    expect(onShowTabs).toHaveBeenLastCalledWith([]);
  });

  it('says a stopped node keeps its text and takes no input', () => {
    render(
      <Dock
        base={[nodeTab('plc-1', 'logs', { stopped: true }), nodeTab('plc-1', 'shell', { stopped: true })]}
        initial={{ second: ['plc-1-shell'] }}
      />,
    );
    expect(screen.getAllByText('plc-1 stopped.')).toHaveLength(2);
    expect(screen.queryByRole('button', { name: 'Reconnect' })).toBeNull();
    expect(screen.queryByText('leaves the terminal')).toBeNull();
  });
});
