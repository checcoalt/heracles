import { useEffect, useRef, useState } from 'react';
import type { ToastInput } from '../../components';
import { runtimeInfo, type NodeState, type RunCalls } from '../../api/run';
import type { NodeMetrics } from '../../api/generated/heracles/v1/control_pb';
import { errorMessage } from '../../format/errorMessage';
import type { NodeRuntimeInfo } from './config/MoreTabs';
import type { Snapshot } from './dialogs/snapshots';
import { isDeployed } from './editorRun';
import type { RunPhase } from './types';

/** How often the usage of a node whose configuration is open is sampled again. */
export const METRICS_POLL_MS = 5000;

/** The container states of a node that is not running while its scenario is deployed. */
const DOWN: ReadonlySet<string> = new Set(['exited', 'dead', 'gone']);

/** The calls of the node operations; the backend's are runApi, stories and tests pass stand-ins. */
export type NodeOpsCalls = Pick<
  RunCalls,
  'stopNode' | 'startNode' | 'listSnapshots' | 'takeSnapshot' | 'restoreSnapshot' | 'metrics' | 'downloadLogs'
>;

export interface NodeOpsOptions {
  scenario: string;
  calls: NodeOpsCalls;
  phase: RunPhase;
  /** The nodes as the backend last reported them (useEditorRun's `nodes`). */
  nodes: readonly NodeState[];
  /** Reads the run again, after a node was stopped or started. */
  refresh: () => Promise<void>;
  notify: (toast: ToastInput) => void;
  metricsPollMs?: number;
}

export interface NodeOps {
  /** Whether a node runs: the scenario is deployed and its container is not down. */
  running: (node: string) => boolean;
  onStopNode: (node: string) => void;
  onStartNode: (node: string) => void;
  snapshots: {
    list: (node: string) => Promise<Snapshot[]>;
    take: (node: string, name: string) => Promise<void>;
    restore: (node: string, name: string) => Promise<void>;
  };
  onDownloadLogs: (node: string, tail: number | undefined) => void;
  /** What a deployed node reports; asking for a node samples its usage while it is asked for. */
  runtimeOf: (node: string) => NodeRuntimeInfo | undefined;
}

/**
 * The operations on one node of the deployed scenario, through the backend: stop and start, VM
 * snapshots, log downloads, and the runtime facts of a node's configuration. Usage is sampled only
 * for the nodes the editor asked about since the last sample, so a closed dialog stops the polling.
 */
export function useNodeOps({
  scenario,
  calls,
  phase,
  nodes,
  refresh,
  notify,
  metricsPollMs = METRICS_POLL_MS,
}: NodeOpsOptions): NodeOps {
  const [metrics, setMetrics] = useState<Readonly<Record<string, NodeMetrics>>>({});
  // The nodes asked about since the last sample, and those being sampled now.
  const wanted = useRef(new Set<string>());
  const pending = useRef(new Set<string>());
  const live = useRef(true);
  const latest = useRef({ calls, notify });
  useEffect(() => {
    latest.current = { calls, notify };
  });
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const deployed = isDeployed(phase);

  /** Samples one node's usage; a failed sample keeps the last one. */
  const sample = (node: string) => {
    if (pending.current.has(node)) return;
    pending.current.add(node);
    latest.current.calls.metrics(scenario, node).then(
      (m) => {
        pending.current.delete(node);
        if (live.current) setMetrics((all) => ({ ...all, [node]: m }));
      },
      () => {
        pending.current.delete(node);
      },
    );
  };

  useEffect(() => {
    if (!deployed) return;
    const t = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      const asked = [...wanted.current];
      wanted.current.clear();
      for (const n of asked) sample(n);
    }, metricsPollMs);
    return () => {
      window.clearInterval(t);
    };
    // sample reads only refs and the scenario.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deployed, metricsPollMs, scenario]);

  /** Runs a node operation, then reads the run again; a failure is told, with the backend's reason. */
  const nodeOp = (node: string, verb: 'stop' | 'start') => {
    const c = latest.current.calls;
    void (verb === 'stop' ? c.stopNode(scenario, node) : c.startNode(scenario, node)).then(
      async () => {
        await refresh();
        if (!live.current) return;
        latest.current.notify(
          verb === 'stop'
            ? { tone: 'success', text: `Stopped ${node}.`, detail: 'The rest of the scenario keeps running.' }
            : { tone: 'success', text: `Started ${node}.` },
        );
      },
      (e: unknown) => {
        if (live.current)
          latest.current.notify({
            tone: 'danger',
            text: `Could not ${verb} ${node}.`,
            detail: errorMessage(e),
          });
      },
    );
  };

  return {
    running: (node) => deployed && !DOWN.has(nodes.find((n) => n.name === node)?.state ?? ''),
    onStopNode: (node) => {
      nodeOp(node, 'stop');
    },
    onStartNode: (node) => {
      nodeOp(node, 'start');
    },
    snapshots: {
      list: (node) => calls.listSnapshots(scenario, node),
      take: (node, name) => calls.takeSnapshot(scenario, node, name),
      restore: (node, name) => calls.restoreSnapshot(scenario, node, name),
    },
    onDownloadLogs: (node, tail) => {
      calls.downloadLogs(scenario, node, tail).catch((e: unknown) => {
        if (live.current)
          latest.current.notify({
            tone: 'danger',
            text: `Could not download the log of ${node}.`,
            detail: errorMessage(e),
          });
      });
    },
    runtimeOf: (node) => {
      if (!deployed) return undefined;
      const state = nodes.find((n) => n.name === node);
      if (!state) return undefined;
      wanted.current.add(node);
      const m = metrics[node];
      // The first ask samples at once rather than a poll later; the answer arrives after this render.
      if (!m)
        queueMicrotask(() => {
          sample(node);
        });
      return runtimeInfo(state, phase === 'paused' || phase === 'pausing', m);
    },
  };
}
