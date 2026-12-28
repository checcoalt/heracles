import { describe, expect, it, vi } from 'vitest';
import type { Status } from '../../../components';
import { HMI, PLC } from '../topology/sampleTopology';
import type { TopologyNodeData } from '../topology/types';
import { runActions, type NodeActions } from '../topology/nodeActions';
import { canvasMenus } from './menus';
import type { CanvasApi } from './useCanvas';

/** `node` as a vm with the given display. */
const vm = (display: string): TopologyNodeData => ({
  ...HMI,
  wire: { ...HMI.wire, vm: { ...HMI.wire.vm, display } as NonNullable<TopologyNodeData['wire']['vm']> },
});

/** The labels of a node's menu while it is in `status`; deployed when there is one. */
function labels(node: TopologyNodeData, status: Status | undefined) {
  const run = vi.fn();
  const nodeActions: Required<NodeActions> = {
    onLogs: run,
    onDownloadLogs: run,
    onShell: run,
    onConversation: run,
    onDisplay: run,
    onSnapshot: run,
    onRestore: run,
    onStop: run,
    onStart: run,
    onRestart: run,
    onReset: run,
  };
  const { nodeMenu } = canvasMenus({
    canvas: {
      model: { nodes: [{ node, x: 0, y: 0 }], links: [], buses: [], drawings: [] },
    } as unknown as CanvasApi,
    nodeStates: status && { [node.name]: status },
    nodeActions,
    onLink: run,
  });
  const menu = nodeMenu(node.name, { nodes: [node.name], buses: [], drawings: [] }).flatMap((e) =>
    e.kind === 'item' ? [e.label] : [],
  );
  const listed = runActions(node, status, nodeActions).map((a) => a.label);
  expect(menu.slice(1, 1 + listed.length)).toEqual(listed);
  expect(menu[1 + listed.length]).toBe('Link to...');
  return menu;
}

describe('the run actions of a node menu', () => {
  it('offers the display of a running vm that has a graphical one', () => {
    expect(labels(vm('graphical'), 'running')).toContain('Open display');
    expect(labels(vm('serial'), 'running')).not.toContain('Open display');
    expect(labels(PLC, 'running')).not.toContain('Open display');
  });

  it('offers the conversation of an actor while it is deployed', () => {
    const actor = { ...PLC, wire: { ...PLC.wire, actor: {} } } as unknown as TopologyNodeData;
    expect(labels(actor, 'paused')).toContain('Conversation');
    expect(labels(actor, undefined)).not.toContain('Conversation');
    expect(labels(PLC, 'running')).not.toContain('Conversation');
  });

  it('offers Restart only on a node that runs', () => {
    expect(labels(PLC, 'running')).toContain('Restart node');
    for (const status of ['starting', 'paused', 'stopped', undefined] as const)
      expect(labels(PLC, status), String(status)).not.toContain('Restart node');
  });

  it('offers Stop on a node that runs and Start on one that does not', () => {
    expect(labels(PLC, 'running')).toContain('Stop node');
    expect(labels(PLC, 'running')).not.toContain('Start node');
    for (const status of ['stopped', 'failed'] as const) {
      expect(labels(PLC, status)).toContain('Start node');
      expect(labels(PLC, status)).not.toContain('Stop node');
    }
    expect(labels(PLC, undefined)).not.toContain('Start node');
  });

  it('offers display and snapshots only while the vm runs', () => {
    for (const status of ['paused', 'stopped', undefined] as const)
      for (const label of ['Open display', 'Snapshot', 'Restore snapshot'])
        expect(labels(vm('graphical'), status), String(status)).not.toContain(label);
    expect(labels(vm('serial'), 'running')).toEqual(expect.arrayContaining(['Snapshot', 'Restore snapshot']));
    expect(labels(PLC, 'stopped')).toContain('Logs');
    expect(labels(PLC, undefined)).not.toContain('Logs');
  });
});
