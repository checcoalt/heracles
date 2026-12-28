import { afterEach, describe, expect, it, vi } from 'vitest';
import { isSaved, readStored, readStoredJson, writeStored } from './local';

const KEY = 'heracles.test';

/** A browser that refuses its storage, as with cookies blocked. */
function blockStorage() {
  vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
    throw new DOMException('denied', 'SecurityError');
  });
}

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe('the choices kept in this browser', () => {
  it('are read back from the storage', () => {
    expect(readStored(KEY)).toBeNull();
    writeStored(KEY, 'dark');
    expect(localStorage.getItem(KEY)).toBe('dark');
    expect(readStored(KEY)).toBe('dark');
  });

  it('hold for the visit when the storage is refused, and are saved once it is not', () => {
    blockStorage();
    expect(readStored('heracles.never')).toBeNull();
    writeStored(KEY, 'light');
    expect(readStored(KEY)).toBe('light');
    expect(isSaved(KEY)).toBe(false);
    vi.restoreAllMocks();
    writeStored(KEY, 'dark');
    expect(isSaved(KEY)).toBe(true);
    localStorage.setItem(KEY, 'system');
    expect(readStored(KEY)).toBe('system');
  });

  it('are nothing when what is stored is not JSON', () => {
    expect(readStoredJson(KEY)).toBeUndefined();
    localStorage.setItem(KEY, '{"a":');
    expect(readStoredJson(KEY)).toBeUndefined();
    localStorage.setItem(KEY, '{"a":1}');
    expect(readStoredJson(KEY)).toEqual({ a: 1 });
  });
});
