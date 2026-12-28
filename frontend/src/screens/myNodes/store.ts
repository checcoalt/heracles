import { createContext, useContext, useEffect, useSyncExternalStore } from 'react';
import type { NodeType } from '../../api/generated/heracles/v1/topology_pb';
import type { CustomNodeType, NodeTypeFile, NodeTypeLibrary } from '../../features/nodeTypes/types';
import { errorMessage } from '../../format/errorMessage';

/** The calls the library needs: the real ones, or an in-memory stand-in. */
export interface NodeTypeBackend {
  load: () => Promise<NodeTypeLibrary>;
  /** `from` names the type a copy starts from, for what the page does not edit. */
  create: (t: CustomNodeType, from?: string) => Promise<CustomNodeType>;
  /** Creates a type a scenario carries, as it is. */
  adopt: (type: Pick<NodeType, 'id' | 'node'>) => Promise<CustomNodeType>;
  /** Rejects when the type changed on disk since `t.revision`. */
  update: (t: CustomNodeType) => Promise<CustomNodeType>;
  /** Rejects as `update` does. */
  remove: (t: Pick<CustomNodeType, 'id' | 'revision'>) => Promise<void>;
  /** The type's file as it is on disk. */
  file: (id: string) => Promise<NodeTypeFile>;
}

/** The library as the pages see it at one moment. */
export interface Library extends NodeTypeLibrary {
  status: 'loading' | 'ready' | 'failed';
  /** Why the first read failed. */
  failure: string;
}

/** How a type is written: a new one, a copy of another, or over a newer copy on disk. */
export interface PutOptions {
  create?: boolean;
  from?: string;
  /** Save over what changed on disk since the type was read. */
  force?: boolean;
}

/** The library the list, the type editor and the scenario editor share, so a save in one shows in the others. */
export interface NodeTypeStore {
  snapshot: () => Library;
  subscribe: (listener: () => void) => () => void;
  /** Reads the library again. */
  refresh: () => Promise<void>;
  /** Reads the library once, the first time a page needs it. */
  start: () => void;
  put: (t: CustomNodeType, how?: PutOptions) => Promise<CustomNodeType>;
  /** Adds a type a scenario carries, as it is. */
  adopt: (type: Pick<NodeType, 'id' | 'node'>) => Promise<CustomNodeType>;
  /** Deletes a type; a refusal reads the library again, so the next one is of the type as it is. */
  remove: (t: Pick<CustomNodeType, 'id' | 'revision'>) => Promise<void>;
  file: (id: string) => Promise<NodeTypeFile>;
}

/** A store over `backend`; `initial` makes it ready at once, for tests and stories. */
export function createNodeTypeStore(backend: NodeTypeBackend, initial?: NodeTypeLibrary): NodeTypeStore {
  let now: Library = {
    ...(initial ?? { types: [], builtIn: new Set() }),
    status: initial ? 'ready' : 'loading',
    failure: '',
  };
  let started = initial !== undefined;
  const listeners = new Set<() => void>();
  const set = (next: Partial<Library>) => {
    now = { ...now, ...next };
    for (const l of listeners) l();
  };
  const keep = (t: CustomNodeType) => {
    set({ types: [...now.types.filter((x) => x.id !== t.id), t] });
    return t;
  };
  const refresh = async () => {
    try {
      set({ ...(await backend.load()), status: 'ready', failure: '' });
    } catch (e) {
      // A list already on screen stays; only a first read has nothing to show.
      if (now.status !== 'ready') set({ status: 'failed', failure: errorMessage(e) });
      else throw e;
    }
  };
  return {
    snapshot: () => now,
    subscribe: (l) => {
      listeners.add(l);
      return () => {
        listeners.delete(l);
      };
    },
    refresh,
    start: () => {
      if (started) return;
      started = true;
      void refresh();
    },
    put: async (t, how = {}) => {
      if (how.create) return keep(await backend.create(t, how.from));
      if (!how.force) return keep(await backend.update(t));
      // Over a newer copy: the save carries the revision that copy has now.
      const current = (await backend.load()).types.find((x) => x.id === t.id);
      return keep(await backend.update({ ...t, revision: current?.revision ?? t.revision }));
    },
    adopt: async (type) => keep(await backend.adopt(type)),
    remove: async (t) => {
      try {
        await backend.remove(t);
      } catch (e) {
        await refresh().catch(() => undefined);
        throw e;
      }
      set({ types: now.types.filter((x) => x.id !== t.id) });
    },
    file: backend.file,
  };
}

/** The ids a new type cannot take: those of the custom types and of the built-in ones. */
export function takenIds({ types, builtIn }: NodeTypeLibrary): ReadonlySet<string> {
  return new Set([...types.map((t) => t.id), ...builtIn]);
}

/** The store pages read; the route, tests and stories each give one. */
export const NodeTypeStoreContext = createContext<NodeTypeStore | null>(null);

/** The library's current types, the store, and how its first read went. */
export function useNodeTypes(): [readonly CustomNodeType[], NodeTypeStore, Library] {
  const store = useContext(NodeTypeStoreContext);
  if (!store) throw new Error('useNodeTypes needs a NodeTypeStoreContext.');
  const library = useSyncExternalStore(store.subscribe, store.snapshot);
  useEffect(() => {
    store.start();
  }, [store]);
  return [library.types, store, library];
}
