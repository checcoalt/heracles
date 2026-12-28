import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { joinList, readFilters, splitList, useQueryFilters, writeFilters } from './useQueryFilters';

const DEFAULTS = { q: '', state: '', sort: 'updated' };

describe('readFilters', () => {
  it('reads the keys it knows and keeps the defaults for the rest', () => {
    const params = new URLSearchParams('q=lab&other=1');
    expect(readFilters(params, DEFAULTS)).toEqual({ q: 'lab', state: '', sort: 'updated' });
  });

  it('falls back when a value is not allowed', () => {
    const params = new URLSearchParams('sort=sideways&state=running');
    const allowed = { sort: ['updated', 'name'], state: ['running', 'stopped'] };
    expect(readFilters(params, DEFAULTS, allowed)).toEqual({ q: '', state: 'running', sort: 'updated' });
  });
});

describe('writeFilters', () => {
  it('sets what changed, drops what is back to its default, and keeps foreign keys', () => {
    const params = new URLSearchParams('q=lab&sort=name&tab=2');
    const next = writeFilters(params, DEFAULTS, { q: '', state: 'running', sort: 'updated' });
    expect(next.toString()).toBe('tab=2&state=running');
  });

  it('does not touch the query it was given', () => {
    const params = new URLSearchParams('q=lab');
    writeFilters(params, DEFAULTS, { q: 'dam' });
    expect(params.toString()).toBe('q=lab');
  });
});

describe('lists', () => {
  it('round-trips a list and reads an empty value as no entries', () => {
    expect(splitList(joinList(['plc', 'hmi']))).toEqual(['plc', 'hmi']);
    expect(splitList('')).toEqual([]);
  });
});

const TABS = { tab: 'first', q: '' };

it('keeps every change of the address made before the page is drawn again', async () => {
  let inside: ReactNode;
  const router = createMemoryRouter([{ path: '*', Component: () => inside }], { initialEntries: ['/list'] });
  const { result } = renderHook(() => useQueryFilters(TABS), {
    wrapper: ({ children }) => {
      inside = children;
      return <RouterProvider router={router} />;
    },
  });
  await act(async () => {
    result.current[1]({ tab: 'images' });
    result.current[1]({ q: 'a' });
    await Promise.resolve();
  });
  expect(router.state.location.search).toBe('?tab=images&q=a');
  expect(result.current[0]).toEqual({ tab: 'images', q: 'a' });
  // A move the filters did not make is what they start from.
  await act(() => router.navigate('/list?q=b'));
  await act(async () => {
    result.current[1]({ tab: 'last' });
    await Promise.resolve();
  });
  expect(router.state.location.search).toBe('?q=b&tab=last');
});
