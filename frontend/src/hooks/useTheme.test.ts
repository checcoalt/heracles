import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { STORAGE_KEYS } from '../storage/keys';
import { savedTheme, useTheme } from './useTheme';

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  delete document.documentElement.dataset.theme;
});

describe('useTheme', () => {
  it('applies the choice to the document and saves it; system leaves it to the browser', () => {
    const { result } = renderHook(() => useTheme());
    expect(result.current[0]).toBe('system');
    act(() => {
      result.current[1]('light');
    });
    expect(document.documentElement.dataset.theme).toBe('light');
    expect(savedTheme()).toBe('light');
    act(() => {
      result.current[1]('system');
    });
    expect(document.documentElement.dataset.theme).toBeUndefined();
  });

  it('follows the system when nothing valid is saved, or the browser refuses its storage', () => {
    localStorage.setItem(STORAGE_KEYS.theme, 'sepia');
    expect(savedTheme()).toBe('system');
    vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    expect(savedTheme()).toBe('system');
  });
});
