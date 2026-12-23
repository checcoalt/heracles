import { useEffect, useRef, useState } from 'react';
import type { RunCalls } from '../../../api/run';
import { errorMessage } from '../../../format/errorMessage';
import type { TerminalTab } from '../types';
import { nodeTabId } from './layout';

/** The most lines a node's log tab keeps; older ones go, as in a terminal's scrollback. */
export const MAX_LOG_LINES = 10_000;

/** A node's logs or shell tab, empty until its stream or its shell writes to it. */
function emptyTab(node: string, kind: 'logs' | 'shell'): TerminalTab {
  return { id: nodeTabId(node, kind), label: `${node} ${kind}`, kind, node, lines: [], text: [] };
}

/** `text` with `more` after it, keeping the last `max` lines. */
export function appendCapped(text: readonly string[], more: readonly string[], max: number): string[] {
  const all = [...text, ...more];
  return all.length > max ? all.slice(all.length - max) : all;
}

export interface NodeTerminal {
  tabs: readonly TerminalTab[];
  onOpenTab: (node: string, kind: 'logs' | 'shell') => void;
  onCloseTab: (id: string) => void;
}

/**
 * The node tabs of the terminal dock beside `base` (the Deploy and Build tabs): a logs tab follows
 * the node's container log through the backend until it closes; a shell tab is connected by the
 * dock itself, through the `connectShell` it is given. A node that is not running marks its tabs
 * stopped: they keep their text and take no input.
 */
export function useNodeTerminal(
  scenario: string,
  base: readonly TerminalTab[],
  logs: RunCalls['logs'],
  running: (node: string) => boolean,
): NodeTerminal {
  const [opened, setOpened] = useState<readonly TerminalTab[]>([]);
  const follows = useRef(new Map<string, AbortController>());
  useEffect(() => {
    const open = follows.current;
    return () => {
      for (const c of open.values()) c.abort();
    };
  }, []);

  /** Updates one opened tab. */
  const update = (id: string, f: (t: TerminalTab) => TerminalTab) => {
    setOpened((all) => all.map((t) => (t.id === id ? f(t) : t)));
  };

  /** Follows a node's log into its tab, a burst of lines at a time, until the stream ends or the tab closes. */
  const follow = (node: string, id: string) => {
    const ctl = new AbortController();
    follows.current.set(id, ctl);
    let buffer: string[] = [];
    let timer: number | undefined;
    const flush = () => {
      timer = undefined;
      const more = buffer;
      buffer = [];
      update(id, (t) => ({ ...t, text: appendCapped(t.text ?? [], more, MAX_LOG_LINES) }));
    };
    void (async () => {
      try {
        for await (const line of logs(scenario, node, MAX_LOG_LINES, ctl.signal)) {
          buffer.push(line);
          // One render per burst: the lines of one chunk arrive in the same turn.
          timer ??= window.setTimeout(flush, 0);
        }
      } catch (e) {
        if (!ctl.signal.aborted) buffer.push(`[The log stream ended: ${errorMessage(e)}]`);
      }
      if (ctl.signal.aborted) return;
      window.clearTimeout(timer);
      flush();
      follows.current.delete(id);
      update(id, (t) => ({ ...t, busy: false }));
    })();
  };

  return {
    tabs: [...base, ...opened].map((t) => (t.node && !running(t.node) ? { ...t, stopped: true } : t)),
    onOpenTab: (node, kind) => {
      const id = nodeTabId(node, kind);
      // The ref also holds a tab opened twice before the next render.
      if (opened.some((t) => t.id === id) || follows.current.has(id)) return;
      setOpened((all) => [...all, { ...emptyTab(node, kind), ...(kind === 'logs' && { busy: true }) }]);
      if (kind === 'logs') follow(node, id);
    },
    onCloseTab: (id) => {
      follows.current.get(id)?.abort();
      follows.current.delete(id);
      setOpened((all) => all.filter((t) => t.id !== id));
    },
  };
}
