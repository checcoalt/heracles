import { useCallback, useEffect, useRef, useState } from 'react';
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

/** How long after a log ended it is read again, while its node runs. */
const RESUME_MS = 2000;

export interface NodeTerminal {
  tabs: readonly TerminalTab[];
  onOpenTab: (node: string, kind: 'logs' | 'shell') => void;
  onCloseTab: (id: string) => void;
  /** The tabs on screen now: only their logs are followed. */
  onShowTabs: (ids: readonly string[]) => void;
}

/**
 * The node tabs of the terminal dock beside `base` (the Deploy and Build tabs). A logs tab follows
 * the node's container log while it is on screen, since each followed log holds one of the few
 * connections a browser opens; shown again, or after the node restarted, it reads the log's last
 * lines anew. A shell tab is connected by the dock itself, through the `connectShell` it is given.
 * A node that is not running marks its tabs stopped: they keep their text and take no input.
 */
export function useNodeTerminal(
  scenario: string,
  base: readonly TerminalTab[],
  logs: RunCalls['logs'],
  running: (node: string) => boolean,
): NodeTerminal {
  const [opened, setOpened] = useState<readonly TerminalTab[]>([]);
  const [shown, setShown] = useState<readonly string[]>([]);
  const follows = useRef(new Map<string, AbortController>());
  const latest = useRef({ logs, running });
  useEffect(() => {
    latest.current = { logs, running };
  });

  useEffect(() => {
    /** Reads a node's log into its tab, a burst of lines at a time, again and again while it is shown. */
    const follow = async (node: string, id: string, signal: AbortSignal) => {
      const update = (change: (t: TerminalTab) => Partial<TerminalTab>) => {
        setOpened((all) => all.map((t) => (t.id === id ? { ...t, ...change(t) } : t)));
      };
      // Read through a function: the signal changes between two awaits, which narrowing cannot see.
      const left = () => signal.aborted;
      const pause = () => new Promise((r) => window.setTimeout(r, RESUME_MS));
      while (!left()) {
        // The first lines of a reading replace those of the one before, which they repeat.
        let first = true;
        let buffer: string[] = [];
        let timer: number | undefined;
        const flush = () => {
          window.clearTimeout(timer);
          timer = undefined;
          if (buffer.length === 0 || left()) return;
          const more = buffer;
          const kept = first;
          buffer = [];
          first = false;
          update((t) => ({ text: appendCapped(kept ? [] : (t.text ?? []), more, MAX_LOG_LINES) }));
        };
        update(() => ({ busy: true }));
        let ended: string | undefined;
        try {
          for await (const line of latest.current.logs(scenario, node, MAX_LOG_LINES, signal)) {
            buffer.push(line);
            // One render per burst: the lines of one chunk arrive in the same turn.
            timer ??= window.setTimeout(flush, 0);
          }
        } catch (e) {
          ended = `[The log stream ended: ${errorMessage(e)}]`;
        }
        flush();
        if (left()) return;
        update((t) => ({
          busy: false,
          ...(ended !== undefined && t.text?.at(-1) !== ended && { text: [...(t.text ?? []), ended] }),
        }));
        do await pause();
        while (!left() && !latest.current.running(node));
      }
    };

    const wanted = opened.filter((t) => t.kind === 'logs' && shown.includes(t.id));
    for (const [id, c] of follows.current)
      if (!wanted.some((t) => t.id === id)) {
        c.abort();
        follows.current.delete(id);
      }
    for (const t of wanted)
      if (t.node !== undefined && !follows.current.has(t.id)) {
        const c = new AbortController();
        follows.current.set(t.id, c);
        void follow(t.node, t.id, c.signal);
      }
  }, [scenario, opened, shown]);

  useEffect(() => {
    const open = follows.current;
    return () => {
      for (const c of open.values()) c.abort();
      open.clear();
    };
  }, []);

  const onShowTabs = useCallback((ids: readonly string[]) => {
    setShown(ids);
  }, []);

  return {
    tabs: [...base, ...opened].map((t) => (t.node && !running(t.node) ? { ...t, stopped: true } : t)),
    onOpenTab: (node, kind) => {
      const tab = emptyTab(node, kind);
      setOpened((all) => (all.some((t) => t.id === tab.id) ? all : [...all, tab]));
    },
    onCloseTab: (id) => {
      setOpened((all) => all.filter((t) => t.id !== id));
    },
    onShowTabs,
  };
}
