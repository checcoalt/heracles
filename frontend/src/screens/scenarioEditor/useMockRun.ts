import { useEffect, useRef, useState } from 'react';
import { DEPLOYING_TABS, NO_ACTIONS, RUNNING_TABS } from './sampleEditor';
import type { EditorActions, RunPhase, RunState, TerminalTab } from './types';

/** Nodes the simulated deploy starts. */
const NODES = 8;

/**
 * A run simulated in the browser until the editor talks to the backend: Deploy starts the nodes
 * one by one and runs; Pause, Resume, Stop and Cancel follow; the record switch is kept.
 */
export function useMockRun(initialPhase: RunPhase = 'stopped'): {
  run: RunState;
  tabs: readonly TerminalTab[];
  actions: EditorActions;
} {
  const [run, setRun] = useState<RunState>({ phase: initialPhase, record: false });
  const [tabs, setTabs] = useState<readonly TerminalTab[]>(
    initialPhase === 'running' || initialPhase === 'paused' ? RUNNING_TABS : [],
  );
  const timer = useRef<number>(undefined);
  useEffect(
    () => () => {
      window.clearInterval(timer.current);
    },
    [],
  );

  const deploy = () => {
    window.clearInterval(timer.current);
    let done = 0;
    setTabs(DEPLOYING_TABS);
    setRun((r) => ({ phase: 'starting', progress: { done, total: NODES }, record: r.record }));
    timer.current = window.setInterval(() => {
      done += 1;
      if (done >= NODES) {
        window.clearInterval(timer.current);
        setTabs(RUNNING_TABS);
        setRun((r) => ({ phase: 'running', record: r.record }));
      } else setRun((r) => ({ ...r, progress: { done, total: NODES } }));
    }, 500);
  };
  const stop = () => {
    window.clearInterval(timer.current);
    setRun((r) => ({ phase: 'stopping', record: r.record }));
    timer.current = window.setTimeout(() => {
      setRun((r) => ({ phase: 'stopped', record: r.record }));
    }, 1200);
  };

  return {
    run,
    tabs,
    actions: {
      ...NO_ACTIONS,
      onDeploy: deploy,
      onCancelDeploy: stop,
      onStop: stop,
      onPause: () => {
        setRun((r) => ({ phase: 'paused', record: r.record }));
      },
      onResume: () => {
        setRun((r) => ({ phase: 'running', record: r.record }));
      },
      onRecordChange: (record) => {
        setRun((r) => ({ ...r, record }));
      },
    },
  };
}
