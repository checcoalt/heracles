import { createContext, useContext, useSyncExternalStore } from 'react';
import type { Viewport } from './viewport';

/**
 * The canvas's viewport, held outside React state: a pan or a zoom renders only what follows the
 * view (the world's transform, the zoom label, the minimap), never the editor around it.
 */
export interface ViewportStore {
  get: () => Viewport;
  set: (next: (current: Viewport) => Viewport) => void;
  subscribe: (listener: () => void) => () => void;
}

/** A viewport store starting at `viewport`. */
export function createViewport(viewport: Viewport): ViewportStore {
  const listeners = new Set<() => void>();
  let current = viewport;
  return {
    get: () => current,
    set: (next) => {
      current = next(current);
      for (const listener of listeners) listener();
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** What `select` reads of the viewport: the caller renders again only when that changes. */
export function useViewport<T extends Viewport | string | number>(
  store: ViewportStore,
  select: (viewport: Viewport) => T,
): T {
  return useSyncExternalStore(store.subscribe, () => select(store.get()));
}

/** The viewport of the canvas around a component; at rest for a scene drawn without a canvas. */
export const ViewportContext = createContext(createViewport({ zoom: 1, x: 0, y: 0 }));

const still = () => () => undefined;

/** Renders the caller after each move of the view while `active`, so its layout effects run again. */
export function useViewMoves(active = true): void {
  const store = useContext(ViewportContext);
  useSyncExternalStore(active ? store.subscribe : still, store.get);
}
