import { describe, expect, it, vi } from 'vitest';
import { consoleLine, logText, type LogLine } from '../../../components';
import type { TerminalTab } from '../types';
import { deriveSteps } from './deploySteps';
import { afterClose, isFixed, newTab, shownIn, splitGroups, tabFor } from './layout';
import { componentsOf, filterLines, inStep, problemCounts } from './logFilter';
import { findIn, findMatches, matchLabel, searchParts, stepMatch } from './logSearch';
import { logFileName } from './logText';
import { NO_NODE_RUNNING, nodeMenuEntries } from './nodeMenu';
import { FAILED_TABS, RUNNING_TABS, SAMPLE_DEPLOY_NODES } from './sampleTerminal';

const line = (
  level: LogLine['level'],
  component: string,
  message: string,
  attrs: Record<string, string> = {},
): LogLine => ({
  time: '14:00:00.000',
  level,
  component,
  message,
  attrs,
});

const LINES: LogLine[] = [
  line('debug', 'deployment', 'plan ready'),
  line('info', 'ethernet', 'network lan ready (10.0.0.0/24)'),
  line('info', 'deployment', 'node plc-1 started'),
  line('warn', 'docker', 'waiting for guest "plc-1"', { image: 'old' }),
  line('error', 'deployment', 'deploy node "hmi-1": image not built'),
];

describe('filterLines', () => {
  it('keeps a level and those above it, and counts what it hides', () => {
    expect(filterLines(LINES, { level: 'all', component: '', step: '' })).toEqual({
      lines: LINES,
      hidden: 0,
    });
    const warn = filterLines(LINES, { level: 'warn', component: '', step: '' });
    expect(warn.lines.map((l) => l.level)).toEqual(['warn', 'error']);
    expect(warn.hidden).toBe(3);
    expect(filterLines(LINES, { level: 'error', component: '', step: '' }).lines).toHaveLength(1);
  });

  it('filters by component, and by step without counting the step in hidden', () => {
    const comp = filterLines(LINES, { level: 'all', component: 'deployment', step: '' });
    expect(comp.lines).toHaveLength(3);
    expect(comp.hidden).toBe(2);
    const step = filterLines(LINES, { level: 'info', component: '', step: 'plc-1' });
    expect(step.lines.map((l) => l.message)).toEqual(['node plc-1 started', 'waiting for guest "plc-1"']);
    expect(step.hidden).toBe(0);
  });

  it('puts network lines without a node in the networks step', () => {
    expect(LINES.filter((l) => inStep(l, 'networks')).map((l) => l.message)).toEqual([
      'network lan ready (10.0.0.0/24)',
    ]);
  });

  it('lists components sorted and counts problems', () => {
    expect(componentsOf(LINES)).toEqual(['deployment', 'docker', 'ethernet']);
    expect(problemCounts(LINES)).toEqual({ warnings: 1, errors: 1 });
  });
});

describe('search', () => {
  it('finds matches without overlap, with or without case', () => {
    expect(findIn('aaaa', 'aa', false)).toEqual([
      { start: 0, end: 2 },
      { start: 2, end: 4 },
    ]);
    expect(findIn('PLC plc', 'plc', false)).toHaveLength(2);
    expect(findIn('PLC plc', 'plc', true)).toEqual([{ start: 4, end: 7 }]);
    expect(findIn('anything', '', false)).toEqual([]);
  });

  it('searches the component, the message and the attributes as LogView writes them', () => {
    expect(searchParts(LINES[3] ?? line('info', '', ''))).toEqual([
      '[docker]',
      '"waiting for guest \\"plc-1\\""',
      ' image=old',
    ]);
    const matches = findMatches(LINES.map(searchParts), 'plc-1', false);
    expect(matches.map((m) => [m.line, m.part])).toEqual([
      [2, 1],
      [3, 1],
    ]);
  });

  it('steps through matches with wrap-around and labels them', () => {
    expect(stepMatch(3, 4, 1)).toBe(0);
    expect(stepMatch(0, 4, -1)).toBe(3);
    expect(stepMatch(0, 0, 1)).toBe(0);
    expect(matchLabel(2, 4)).toBe('3 of 4');
    expect(matchLabel(9, 4)).toBe('4 of 4');
    expect(matchLabel(0, 0)).toBe('No matches');
  });
});

describe('deriveSteps', () => {
  const states = (steps: ReturnType<typeof deriveSteps>) => steps.map((s) => [s.id, s.state]);

  it('has a node waiting until the backend says it started', () => {
    const steps = deriveSteps(RUNNING_TABS[0]?.lines.slice(0, 5) ?? [], {
      nodes: SAMPLE_DEPLOY_NODES,
      busy: true,
      failed: false,
    });
    expect(states(steps)).toEqual([
      ['networks', 'done'],
      ['lit-101', 'done'],
      ['hmi-1', 'done'],
      ['plc-1', 'waiting'],
      ['historian', 'waiting'],
      ['eng-ws', 'waiting'],
      ['kali-1', 'waiting'],
    ]);
  });

  it('ends a deploy that worked with every step done, a node nobody planned included', () => {
    const steps = deriveSteps(RUNNING_TABS[0]?.lines ?? [], {
      nodes: ['kali-1'],
      busy: false,
      failed: false,
    });
    expect(steps).toHaveLength(7);
    expect(steps.every((s) => s.state === 'done')).toBe(true);
  });

  it('gives a failed node its cause, and has the started ones stopped', () => {
    const steps = deriveSteps(FAILED_TABS[0]?.lines ?? [], {
      nodes: SAMPLE_DEPLOY_NODES,
      busy: false,
      failed: true,
    });
    expect(steps.find((s) => s.id === 'plc-1')?.state).toBe('failed');
    expect(steps.find((s) => s.id === 'plc-1')?.cause).toContain('No such image');
    expect(steps.find((s) => s.id === 'lit-101')?.state).toBe('stopped');
    expect(steps.find((s) => s.id === 'historian')).toMatchObject({ state: 'waiting', notStarted: true });
  });

  it('leaves the other nodes done when an action on one fails while the scenario runs', () => {
    const lines = [
      ...['plc-1', 'hmi-1'].map((n) => line('info', 'deployment', `node ${n} started`)),
      line('error', 'orchestration', 'stop node "plc-1": the daemon did not answer'),
    ];
    const at = (busy: boolean, failed: boolean) => states(deriveSteps(lines, { busy, failed })).slice(1);
    expect(at(false, false)).toEqual([
      ['plc-1', 'failed'],
      ['hmi-1', 'done'],
    ]);
    // Nor while the scenario is then stopped
    expect(at(true, false)[1]).toEqual(['hmi-1', 'done']);
    // A run that failed stops them
    expect(at(false, true)[1]).toEqual(['hmi-1', 'stopped']);
  });

  it('leaves the started nodes done when only the log of the deploy was cut', () => {
    const lines = [line('info', 'deployment', 'node plc-1 started')];
    expect(states(deriveSteps(lines, { busy: false, failed: true }))[1]).toEqual(['plc-1', 'done']);
  });

  it('fails the networks on their own error, and creates them while the deploy runs', () => {
    const failed = [line('error', 'orchestration', 'deploy nodes: ensure network: address in use')];
    expect(deriveSteps(failed, { busy: false, failed: true })[0]?.state).toBe('failed');
    const begun = [line('info', 'orchestration', 'deploying nodes')];
    expect(deriveSteps(begun, { busy: true, failed: false })[0]?.state).toBe('running');
    expect(deriveSteps([], { busy: false, failed: false })).toEqual([{ id: 'networks', state: 'waiting' }]);
  });
});

describe('logText', () => {
  it('writes lines like the backend console, ASCII only', () => {
    expect(
      consoleLine(line('info', 'orchestration', 'scenario deployed', { scenario_id: 'demo', nodes: '3' })),
    ).toBe('14:00:00.000 INFO  [orchestration] "scenario deployed" scenario_id=demo nodes=3');
    expect(consoleLine(line('error', 'x', 'failed', { err: 'image not built', empty: '' }))).toBe(
      '14:00:00.000 ERROR [x] failed err="image not built" empty=',
    );
    expect(consoleLine({ time: 't', level: 'warn', message: 'm' })).toBe('t WARN  m');
    expect(logText([])).toBe('');
    expect(logText([line('debug', 'c', 'm')])).toBe('14:00:00.000 DEBUG [c] m\n');
  });

  it('names a download after its tab', () => {
    expect(logFileName('Deploy')).toBe('deploy.log');
    expect(logFileName('plc-1 shell')).toBe('plc-1-shell.log');
    expect(logFileName('***')).toBe('terminal.log');
  });
});

describe('layout', () => {
  const tab = (id: string, kind: TerminalTab['kind']): TerminalTab => ({ id, label: id, kind, lines: [] });
  const TABS = [
    tab('a-logs', 'logs'),
    tab('build', 'build'),
    tab('deploy', 'deploy'),
    tab('a-shell', 'shell'),
  ];

  it('keeps Deploy and Build first in the first group, and moves node tabs to the second', () => {
    expect(isFixed(tab('deploy', 'deploy'))).toBe(true);
    const [left, right] = splitGroups(TABS, ['a-shell', 'deploy', 'gone']);
    expect(left.map((t) => t.id)).toEqual(['deploy', 'build', 'a-logs']);
    expect(right.map((t) => t.id)).toEqual(['a-shell']);
  });

  it('gives the shells of one node the first number that is free', () => {
    const one = newTab([], 'plc-1', 'shell');
    expect(one).toMatchObject({ id: 'plc-1-shell', label: 'plc-1 shell', kind: 'shell', node: 'plc-1' });
    const two = newTab([one], 'plc-1', 'shell');
    expect(two).toMatchObject({ id: 'plc-1-shell-2', label: 'plc-1 shell 2', kind: 'shell', node: 'plc-1' });
    expect(newTab([one, two], 'plc-1', 'shell').label).toBe('plc-1 shell 3');
    expect(newTab([two], 'plc-1', 'shell').label).toBe('plc-1 shell');
    expect(newTab([one, two], 'hmi-1', 'shell').label).toBe('hmi-1 shell');
  });

  it('gives the tab a node has open, whatever its number, and a new one when there is none', () => {
    const one = newTab([], 'plc-1', 'shell');
    const two = newTab([one], 'plc-1', 'shell');
    expect(tabFor([one, two], 'plc-1', 'shell')).toBe(one);
    expect(tabFor([two], 'plc-1', 'shell')).toBe(two);
    expect(tabFor([one, two], 'plc-1', 'logs').id).toBe('plc-1-logs');
  });

  it('makes a lone second group the only one', () => {
    const [left, right] = splitGroups([tab('a-logs', 'logs')], ['a-logs']);
    expect(left.map((t) => t.id)).toEqual(['a-logs']);
    expect(right).toEqual([]);
  });

  it('shows the wanted tab or the first, and picks a neighbour after a close', () => {
    expect(shownIn(TABS, 'build')?.id).toBe('build');
    expect(shownIn(TABS, 'nope')?.id).toBe('a-logs');
    expect(afterClose(TABS, 'build')).toBe('deploy');
    expect(afterClose(TABS, 'a-shell')).toBe('deploy');
    expect(afterClose(TABS, 'nope')).toBeUndefined();
  });
});

describe('nodeMenuEntries', () => {
  it('offers logs and shell per running node, and another shell once it has one', () => {
    const onOpen = vi.fn();
    const shell = newTab([], 'plc-1', 'shell');
    const entries = nodeMenuEntries(
      [
        { name: 'plc-1', running: true },
        { name: 'vm', running: true, vm: true },
        { name: 'off', running: false },
      ],
      [shell],
      onOpen,
    );
    const items = entries.filter((e) => e.kind === 'item');
    expect(items.map((e) => e.label)).toEqual([
      'plc-1 logs',
      'plc-1 shell',
      'New plc-1 shell',
      'vm logs',
      'vm shell',
    ]);
    items[1]?.onSelect?.();
    expect(onOpen).toHaveBeenLastCalledWith(shell);
    items[2]?.onSelect?.();
    expect(onOpen).toHaveBeenLastCalledWith(newTab([shell], 'plc-1', 'shell'));
  });

  it('says why nothing opens while no node runs', () => {
    const [only] = nodeMenuEntries([{ name: 'a', running: false }], [], () => undefined);
    expect(only).toMatchObject({ kind: 'item', disabledReason: NO_NODE_RUNNING });
  });
});
