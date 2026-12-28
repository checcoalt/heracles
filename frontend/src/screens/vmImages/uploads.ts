import type { VMImage } from './types';

/** Sends a file's bytes, reporting the share sent (0 to 1), until the signal cancels it. */
export type SendFile = (progress: (share: number) => void, signal: AbortSignal) => Promise<unknown>;

/** A running upload, shown above the list and as a row the listing does not have yet. */
export interface Upload {
  row: VMImage;
  share: number;
}

/** The uploads that run, whatever page is open. */
export interface Uploads {
  /** The running ones; the same array until one starts, moves or ends. */
  list: () => readonly Upload[];
  subscribe: (listener: () => void) => () => void;
  /** Sends a file as `row`; resolves to whether it was sent or cancelled, rejects when it failed. */
  start: (row: VMImage, send: SendFile) => Promise<'sent' | 'cancelled'>;
  cancel: (name: string) => void;
}

/** Asks the browser to confirm closing the tab, which would end the uploads. */
const warn = (e: BeforeUnloadEvent) => {
  e.preventDefault();
};

/** Keeps uploads apart from the page that starts them, so leaving it neither ends nor hides them. */
export function createUploads(): Uploads {
  let running: readonly Upload[] = [];
  const aborts = new Map<string, AbortController>();
  const listeners = new Set<() => void>();
  const set = (next: readonly Upload[]) => {
    running = next;
    if (running.length > 0) window.addEventListener('beforeunload', warn);
    else window.removeEventListener('beforeunload', warn);
    for (const told of listeners) told();
  };
  return {
    list: () => running,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    start: async (row, send) => {
      const { name } = row;
      const abort = new AbortController();
      aborts.set(name, abort);
      set([...running, { row, share: 0 }]);
      try {
        await send((share) => {
          set(running.map((u) => (u.row.name === name ? { ...u, share } : u)));
        }, abort.signal);
        return 'sent';
      } catch (e) {
        if (abort.signal.aborted) return 'cancelled';
        throw e;
      } finally {
        aborts.delete(name);
        set(running.filter((u) => u.row.name !== name));
      }
    },
    cancel: (name) => {
      aborts.get(name)?.abort();
    },
  };
}
