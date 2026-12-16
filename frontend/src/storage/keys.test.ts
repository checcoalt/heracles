import { describe, expect, it } from 'vitest';
import { STORAGE_KEYS } from './keys';

describe('STORAGE_KEYS', () => {
  it('gives every entry its own key under the app prefix', () => {
    const keys = Object.values(STORAGE_KEYS);
    expect(new Set(keys).size).toBe(keys.length);
    for (const key of keys) expect(key.startsWith('heracles.')).toBe(true);
  });

  it('has no key that another one starts with, except the panel prefix', () => {
    const keys = Object.values(STORAGE_KEYS).filter((k) => k !== STORAGE_KEYS.panelSize);
    for (const a of keys) for (const b of keys) if (a !== b) expect(b.startsWith(a)).toBe(false);
    for (const k of keys) expect(k.startsWith(STORAGE_KEYS.panelSize)).toBe(false);
  });
});
