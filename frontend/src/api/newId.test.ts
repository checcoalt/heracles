import { afterEach, expect, it, vi } from 'vitest';
import { newId } from './newId';

afterEach(() => {
  vi.unstubAllGlobals();
});

it('makes a new id each time, also where the browser has no randomUUID, as over plain http', () => {
  vi.stubGlobal('crypto', { getRandomValues: crypto.getRandomValues.bind(crypto) });
  const ids = [newId(), newId()];
  expect(new Set(ids).size).toBe(2);
  for (const id of ids) expect(id).toMatch(/^[0-9a-f]{32}$/);
});
