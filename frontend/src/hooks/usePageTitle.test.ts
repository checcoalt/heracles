import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { pageTitle, usePageTitle } from './usePageTitle';

describe('pageTitle', () => {
  it('ends with the app name and skips empty parts', () => {
    expect(pageTitle('Scenarios')).toBe('Scenarios - Heracles');
    expect(pageTitle('Deploy and watch', 'Docs')).toBe('Deploy and watch - Docs - Heracles');
    expect(pageTitle('', 'Docs')).toBe('Docs - Heracles');
    expect(pageTitle()).toBe('Heracles');
  });
});

describe('usePageTitle', () => {
  it('sets the document title and follows a change', () => {
    const { rerender } = renderHook(
      ({ t }) => {
        usePageTitle(t);
      },
      { initialProps: { t: 'Docker' } },
    );
    expect(document.title).toBe('Docker - Heracles');
    rerender({ t: 'Settings' });
    expect(document.title).toBe('Settings - Heracles');
  });

  it('leaves the title alone without parts', () => {
    document.title = 'Scenarios - Heracles';
    renderHook(() => {
      usePageTitle();
    });
    expect(document.title).toBe('Scenarios - Heracles');
  });
});
