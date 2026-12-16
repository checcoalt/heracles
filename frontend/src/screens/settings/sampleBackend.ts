import { SAMPLE_CONFIG } from './sampleConfig';
import type { ConfigSnapshot, ConfigUpdate, ConfigValue } from './types';

/** What PutConfig would save: the update applied to the saved copy, removals last. */
export function applyUpdate(snapshot: ConfigSnapshot, update: ConfigUpdate): ConfigSnapshot {
  const merged: Record<string, ConfigValue> = { ...snapshot.saved, ...update.updates, ...update.listUpdates };
  const gone = (k: string) => update.removals.some((r) => k === r || k.startsWith(`${r}.`));
  const saved = Object.fromEntries(Object.entries(merged).filter(([k]) => !gone(k)));
  return { ...snapshot, saved };
}

/** An in-memory backend for the page's defaults and stories; it keeps what is saved. */
export function sampleBackend(initial: ConfigSnapshot = SAMPLE_CONFIG) {
  let current = initial;
  return {
    load: () => Promise.resolve(current),
    save: (update: ConfigUpdate) => {
      current = applyUpdate(current, update);
      return Promise.resolve(current);
    },
  };
}
