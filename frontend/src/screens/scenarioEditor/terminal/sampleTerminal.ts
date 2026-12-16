import { useState } from 'react';
import type { LogLine } from '../../../components';
import type { TerminalTab } from '../types';
import { nodeTabId } from './layout';
import type { ShellConnector, TerminalNode } from './types';

/** A record of the sample logs. */
const L = (
  time: string,
  level: LogLine['level'],
  component: string,
  message: string,
  attrs: Record<string, string> = {},
): LogLine => ({ time, level, component, message, attrs });

/** The nodes the sample deploy starts, in order. */
export const SAMPLE_DEPLOY_NODES: readonly string[] = [
  'lit-101',
  'hmi-1',
  'plc-1',
  'historian',
  'eng-ws',
  'kali-1',
];

/** The sample nodes as the + menu lists them; eng-ws is a VM, so it has no container log or shell. */
export const SAMPLE_NODES: readonly TerminalNode[] = [
  { name: 'lit-101', running: true },
  { name: 'hmi-1', running: true },
  { name: 'plc-1', running: true },
  { name: 'historian', running: true },
  {
    name: 'eng-ws',
    running: true,
    logsUnavailable: 'Its logs are the QEMU console: open it from the node.',
    shellUnavailable: 'A virtual machine has no container shell: open its console from the node.',
  },
  { name: 'kali-1', running: true },
];

const START: readonly LogLine[] = [
  L('14:02:11.204', 'info', 'orchestration', 'deploy started', { scenario_id: 'swat-s1', nodes: '6' }),
  L('14:02:11.230', 'debug', 'deployment', 'plan ready', { networks: '1', nodes: '6' }),
  L('14:02:11.380', 'info', 'ethernet', 'network created', {
    network: 'swat-s1-lan',
    subnet: '10.10.0.0/24',
  }),
  L('14:02:11.402', 'info', 'deployment', 'node starting', { node: 'lit-101', image: 'node-runner:3.14' }),
  L('14:02:12.015', 'info', 'deployment', 'node started', { node: 'lit-101' }),
  L('14:02:12.020', 'info', 'deployment', 'node starting', { node: 'hmi-1', image: 'node-runner:3.14' }),
  L('14:02:12.611', 'info', 'deployment', 'node started', { node: 'hmi-1' }),
  L('14:02:12.630', 'info', 'deployment', 'node starting', { node: 'plc-1', image: 'openplc-runner:3.0' }),
];

const PLC_STALE = L('14:02:13.410', 'warn', 'docker', 'image is older than its build context', {
  node: 'plc-1',
  image: 'openplc-runner:3.0',
  age: '9d',
});

const REST: readonly LogLine[] = [
  L('14:02:14.120', 'info', 'deployment', 'node started', { node: 'plc-1' }),
  L('14:02:14.130', 'info', 'deployment', 'node starting', { node: 'historian', image: 'node-runner:3.14' }),
  L('14:02:14.902', 'info', 'deployment', 'node started', { node: 'historian' }),
  L('14:02:14.910', 'info', 'deployment', 'node starting', {
    node: 'eng-ws',
    image: 'eng-workstation.qcow2',
  }),
  L('14:02:15.300', 'debug', 'qemu', 'console socket ready', {
    node: 'eng-ws',
    path: '/run/heracles/eng-ws.sock',
  }),
  L('14:02:16.640', 'info', 'deployment', 'node started', { node: 'eng-ws' }),
  L('14:02:16.650', 'info', 'deployment', 'node starting', { node: 'kali-1', image: 'kali-rolling:2026.4' }),
  L('14:02:16.861', 'info', 'deployment', 'node started', { node: 'kali-1' }),
  L('14:02:16.874', 'info', 'orchestration', 'scenario deployed', {
    scenario_id: 'swat-s1',
    nodes: '6',
    took: '5.67s',
  }),
];

const FAILURE: readonly LogLine[] = [
  L('14:02:12.702', 'warn', 'docker', 'image missing, cannot pull a local build', {
    node: 'plc-1',
    image: 'openplc-runner:3.0',
  }),
  L('14:02:12.710', 'error', 'deployment', 'node failed to start', { node: 'plc-1', err: 'image not built' }),
  L('14:02:12.716', 'warn', 'orchestration', 'rolling back', { started: '2' }),
  L('14:02:13.450', 'info', 'orchestration', 'rollback done', { stopped: '2', removed_networks: '1' }),
  L('14:02:13.452', 'error', 'orchestration', 'deploy failed', {
    scenario_id: 'swat-s1',
    err: 'node plc-1: image openplc-runner:3.0 not built',
  }),
];

const BUILD: readonly LogLine[] = [
  L('13:58:40.016', 'info', 'build', 'build started', { images: '3' }),
  L('13:58:40.120', 'info', 'docker', 'image up to date', { image: 'node-runner:3.14' }),
  L('13:58:40.410', 'info', 'docker', 'building', {
    image: 'openplc-runner:3.0',
    context: 'runners/openplc-runner',
  }),
  L('13:59:52.884', 'warn', 'docker', 'build used a cached base older than 30 days', {
    image: 'openplc-runner:3.0',
  }),
  L('14:00:03.207', 'info', 'docker', 'image built', { image: 'openplc-runner:3.0', took: '1m 22s' }),
  L('14:00:03.300', 'info', 'build', 'build done', { built: '1', up_to_date: '2' }),
];

/** The deploy tab while plc-1 starts. */
const DEPLOYING: TerminalTab = {
  id: 'deploy',
  label: 'Deploy',
  kind: 'deploy',
  busy: true,
  lines: [...START, PLC_STALE],
};

/** The deploy tab of a finished deploy. */
const DEPLOYED: TerminalTab = {
  id: 'deploy',
  label: 'Deploy',
  kind: 'deploy',
  lines: [...START, PLC_STALE, ...REST],
};

/** The build tab of the build before. */
export const BUILD_TAB: TerminalTab = { id: 'build', label: 'Build', kind: 'build', lines: BUILD };

/** Container log lines of a sample node, as `docker logs` prints them. */
export function sampleLogs(node: string): string[] {
  if (node === 'plc-1')
    return [
      '2026-12-14 14:02:14 OpenPLC runtime 3.0 starting',
      '2026-12-14 14:02:14 Loading program swat_p1.st (compiled 2026-12-10)',
      '2026-12-14 14:02:14 Cycle time set to 100 ms',
      '2026-12-14 14:02:15 Modbus TCP server listening on 0.0.0.0:502',
      '2026-12-14 14:02:15 ENIP server listening on 0.0.0.0:44818',
      '2026-12-14 14:02:15 Signal loop connected to lit-101 (LIT101)',
      '2026-12-14 14:02:15 Signal loop connected to mv-101 (MV101)',
      '2026-12-14 14:02:16 PLC state: RUNNING',
      '2026-12-14 14:02:21 Modbus client 10.10.0.12 connected',
      '2026-12-14 14:02:31 Scan overrun: 104 ms (limit 100 ms)',
      '2026-12-14 14:02:41 LIT101 = 812.4 mm, MV101 = OPEN, P101 = ON',
      '2026-12-14 14:02:51 LIT101 = 815.0 mm, MV101 = OPEN, P101 = ON',
      '2026-12-14 14:03:01 LIT101 = 818.1 mm, MV101 = OPEN, P101 = ON',
      '2026-12-14 14:03:11 Modbus client 10.10.0.31 connected',
      '2026-12-14 14:03:11 LIT101 = 820.7 mm, MV101 = CLOSED, P101 = ON',
    ];
  return [
    `2026-12-14 14:02:12 ${node}: node-runner 3.14 starting`,
    `2026-12-14 14:02:12 ${node}: interface eth0 up, 10.10.0.21/24`,
    `2026-12-14 14:02:13 ${node}: model loaded, step 100 ms`,
    `2026-12-14 14:02:13 ${node}: serving Modbus TCP on 502`,
  ];
}

/** A shell's output before the view opened. */
export function sampleShellHistory(node: string): string[] {
  return [
    `root@${node}:/# ip -br addr`,
    'lo               UNKNOWN        127.0.0.1/8',
    'eth0@if23        UP             10.10.0.20/24',
    `root@${node}:/# ps -o pid,comm`,
    'PID   COMMAND',
    '    1 supervisord',
    '   14 openplc',
    '   15 signal-loop',
  ];
}

/** A node's logs or shell tab, with sample content. */
export function nodeTab(node: string, kind: 'logs' | 'shell', extra: Partial<TerminalTab> = {}): TerminalTab {
  return {
    id: nodeTabId(node, kind),
    label: `${node} ${kind}`,
    kind,
    node,
    lines: [],
    text: kind === 'logs' ? sampleLogs(node) : [],
    ...extra,
  };
}

/** The deploy log while starting. */
export const DEPLOYING_TABS: readonly TerminalTab[] = [DEPLOYING];

/** The tabs of a running scenario: the finished deploy, the build before it, a node's log and its shell. */
export const RUNNING_TABS: readonly TerminalTab[] = [
  DEPLOYED,
  BUILD_TAB,
  nodeTab('plc-1', 'logs'),
  nodeTab('plc-1', 'shell'),
];

/** The deploy log of a deploy that failed at plc-1. */
export const FAILED_TABS: readonly TerminalTab[] = [
  { id: 'deploy', label: 'Deploy', kind: 'deploy', failed: true, lines: [...START, ...FAILURE] },
];

/** Why the sample shell closes when the user types `disconnect`. */
export const BACKEND_RESTARTED =
  'The shell connection closed after the backend restarted. The node is still running.';

/**
 * A pretend shell for Storybook: a prompt, echo, line editing with Backspace, and a few commands
 * (help, hostname, ip addr, ps, uptime, clear); `exit` and `disconnect` close it.
 */
export const fakeShell: ShellConnector = (node, { onOutput, onClose }) => {
  const prompt = `\x1b[32mroot@${node}\x1b[0m:/# `;
  let line = '';
  let open = true;
  const answers: Record<string, string> = {
    help: 'Commands: hostname, ip addr, ps, uptime, clear, exit, disconnect',
    hostname: node,
    'ip addr': 'eth0@if23  UP  10.10.0.20/24',
    ps: 'PID COMMAND\r\n  1 supervisord\r\n 14 openplc\r\n 15 signal-loop',
    uptime: ' 14:05:12 up 3 min,  load average: 0.21, 0.12, 0.04',
  };
  const timer = window.setTimeout(() => {
    if (open) onOutput(`Connected to ${node}. Type help.\r\n${prompt}`);
  }, 60);
  const run = (cmd: string) => {
    if (cmd === 'exit' || cmd === 'disconnect') {
      open = false;
      onClose(cmd === 'exit' ? 'The shell exited. The node is still running.' : BACKEND_RESTARTED);
      return;
    }
    if (cmd === 'clear') onOutput('\x1b[2J\x1b[H');
    else if (cmd !== '') onOutput(`${answers[cmd] ?? `${cmd}: command not found`}\r\n`);
    onOutput(prompt);
  };
  return {
    send: (data) => {
      if (!open) return;
      for (const ch of data) {
        if (ch === '\r') {
          onOutput('\r\n');
          run(line.trim());
          line = '';
        } else if (ch === '\x7f') {
          if (line !== '') {
            line = line.slice(0, -1);
            onOutput('\b \b');
          }
        } else if (ch >= ' ') {
          line += ch;
          onOutput(ch);
        }
      }
    },
    resize: () => undefined,
    close: () => {
      open = false;
      window.clearTimeout(timer);
    },
  };
};

/**
 * Node tabs opened and closed in the browser, for stories: + adds a node's logs (sample lines) or
 * shell; closing removes the tab.
 */
export function useSampleTerminal(base: readonly TerminalTab[]): {
  tabs: readonly TerminalTab[];
  onOpenTab: (node: string, kind: 'logs' | 'shell') => void;
  onCloseTab: (id: string) => void;
} {
  const [opened, setOpened] = useState<readonly TerminalTab[]>([]);
  const [closed, setClosed] = useState<ReadonlySet<string>>(new Set());
  return {
    tabs: [...base.filter((t) => !closed.has(t.id)), ...opened],
    onOpenTab: (node, kind) => {
      const id = nodeTabId(node, kind);
      setClosed((c) => new Set([...c].filter((x) => x !== id)));
      if (!base.some((t) => t.id === id)) setOpened((o) => [...o, nodeTab(node, kind)]);
    },
    onCloseTab: (id) => {
      setOpened((o) => o.filter((t) => t.id !== id));
      setClosed((c) => new Set(c).add(id));
    },
  };
}
