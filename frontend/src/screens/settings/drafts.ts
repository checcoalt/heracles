import type { ConfigUpdate, ConfigValue } from './types';

/**
 * Unsaved edits by dotted key. null removes a map entry (hardware.ports.uplink-a,
 * deployment.images.network.build_args.FRR_VERSION).
 */
export type Drafts = ReadonlyMap<string, ConfigValue | null>;

/** Whether two values are the same text or the same entries in the same order. */
export function sameValue(a: ConfigValue | null | undefined, b: ConfigValue | null | undefined): boolean {
  if (Array.isArray(a) && Array.isArray(b)) return a.length === b.length && a.every((v, i) => v === b[i]);
  return a === b;
}

/** The value the page shows: the draft when there is one, else the saved value. */
export function effective(
  saved: Readonly<Record<string, ConfigValue>>,
  drafts: Drafts,
  key: string,
): ConfigValue | undefined {
  if (!drafts.has(key)) return saved[key];
  return drafts.get(key) ?? undefined;
}

/** Sets one key's draft; a value equal to the saved one drops the draft instead. */
export function withDraft(
  saved: Readonly<Record<string, ConfigValue>>,
  drafts: Drafts,
  key: string,
  value: ConfigValue | null,
): Drafts {
  const next = new Map(drafts);
  if (sameValue(value, saved[key] ?? null)) next.delete(key);
  else next.set(key, value);
  return next;
}

/** Drops the drafts of the given keys, or of every key under a prefix ending in a dot. */
export function withoutDrafts(drafts: Drafts, keys: readonly string[]): Drafts {
  const next = new Map(drafts);
  for (const k of [...next.keys()]) {
    if (keys.some((p) => (p.endsWith('.') ? k.startsWith(p) : k === p))) next.delete(k);
  }
  return next;
}

/** The saved or drafted keys under a prefix such as deployment.images.network.build_args. */
function keysUnder(saved: Readonly<Record<string, ConfigValue>>, drafts: Drafts, prefix: string): string[] {
  return [...new Set([...Object.keys(saved), ...drafts.keys()])].filter((k) => k.startsWith(prefix));
}

/** The ids of a table's entries in order, saved ones first: ARG names, port names. */
export function entryIds(
  saved: Readonly<Record<string, ConfigValue>>,
  drafts: Drafts,
  prefix: string,
): string[] {
  const ids = keysUnder(saved, drafts, prefix).map((k) => k.slice(prefix.length).split('.')[0] ?? '');
  return [...new Set(ids)].filter(Boolean);
}

/** Hardware maps the page edits as one list of name=value entries, expanded at save. */
export const MAP_KEYS = ['hardware.ports', 'hardware.devices'] as const;

/** A map's entries as name=value, sorted by name. */
export function mapEntries(rec: Readonly<Record<string, ConfigValue>>, map: string): string[] {
  const prefix = `${map}.`;
  return Object.keys(rec)
    .filter((k) => k.startsWith(prefix))
    .sort()
    .map((k) => `${k.slice(prefix.length)}=${String(rec[k])}`);
}

/** Adds each map's list form (hardware.ports as name=value entries) beside its entry keys. */
export function withMapLists(rec: Readonly<Record<string, ConfigValue>>): Record<string, ConfigValue> {
  const out: Record<string, ConfigValue> = { ...rec };
  for (const m of MAP_KEYS) out[m] = mapEntries(rec, m);
  return out;
}

/** Splits name=value; both parts trimmed. */
function splitEntry(entry: string): [string, string] {
  const at = entry.indexOf('=');
  return [entry.slice(0, at).trim(), entry.slice(at + 1).trim()];
}

/** The PutConfig body of the drafts: removals, list updates and scalar updates. */
export function toUpdate(drafts: Drafts, saved: Readonly<Record<string, ConfigValue>>): ConfigUpdate {
  const update: ConfigUpdate = { updates: {}, listUpdates: {}, removals: [] };
  for (const [key, value] of drafts) {
    if (value === null) update.removals.push(key);
    else if ((MAP_KEYS as readonly string[]).includes(key)) {
      const want = new Map((value as readonly string[]).map(splitEntry));
      for (const [name, v] of want) if (saved[`${key}.${name}`] !== v) update.updates[`${key}.${name}`] = v;
      for (const e of mapEntries(saved, key)) {
        const [name] = splitEntry(e);
        if (!want.has(name)) update.removals.push(`${key}.${name}`);
      }
    } else if (typeof value === 'string') update.updates[key] = value;
    else update.listUpdates[key] = [...value];
  }
  update.removals.sort();
  return update;
}

/** Whether the saved and running copies of a key differ, so it applies at the next restart. */
export function waitsForRestart(
  saved: Readonly<Record<string, ConfigValue>>,
  running: Readonly<Record<string, ConfigValue>>,
  key: string,
): boolean {
  return !sameValue(saved[key] ?? null, running[key] ?? null);
}

/** Every key whose saved and running copies differ, sorted. */
export function pendingRestart(
  saved: Readonly<Record<string, ConfigValue>>,
  running: Readonly<Record<string, ConfigValue>>,
): string[] {
  const keys = new Set([...Object.keys(saved), ...Object.keys(running)]);
  // A map counts once, by its list form, not once per entry.
  const entry = (k: string) => MAP_KEYS.some((m) => k.startsWith(`${m}.`));
  return [...keys].filter((k) => !entry(k) && waitsForRestart(saved, running, k)).sort();
}

/** A value as one line for the review list and the footnotes: lists joined by commas. */
export function showValue(value: ConfigValue | null | undefined): string {
  if (value === null || value === undefined) return 'not set';
  if (Array.isArray(value)) return value.length === 0 ? 'empty list' : value.join(', ');
  return value === '' ? 'empty' : (value as string);
}
