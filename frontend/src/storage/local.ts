/** What the browser refused to save: it holds for this visit only. */
const visit = new Map<string, string>();

/** The text kept under `key` in this browser, or null; a browser that refuses its storage keeps none. */
export function readStored(key: string): string | null {
  const unsaved = visit.get(key);
  if (unsaved !== undefined) return unsaved;
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

/** Keeps `value` under `key` in this browser, or for this visit when the browser refuses. */
export function writeStored(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
    visit.delete(key);
  } catch {
    visit.set(key, value);
  }
}

/** The JSON value kept under `key`; undefined when there is none, or it cannot be read. */
export function readStoredJson(key: string): unknown {
  try {
    return JSON.parse(readStored(key) ?? '') as unknown;
  } catch {
    return undefined;
  }
}
