import { useEffect } from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider, useToast, type ToastInput } from './ToastProvider';

const handle: { show: (t: ToastInput) => void } = { show: () => undefined };
/** Hands the hook's function to the tests. */
function Grab() {
  const show = useToast();
  useEffect(() => {
    handle.show = show;
  }, [show]);
  return null;
}
const show = (t: ToastInput) => {
  handle.show(t);
};

describe('Toast', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    render(
      <ToastProvider>
        <Grab />
      </ToastProvider>,
    );
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('removes a confirmation after 6 seconds', () => {
    act(() => {
      show({ tone: 'success', text: 'Saved plc-1.' });
    });
    expect(screen.getByText('Saved plc-1.', { selector: 'p' })).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(6100);
    });
    // It fades out first, then leaves the list.
    expect(screen.getByText('Saved plc-1.', { selector: 'p' }).closest('li')?.className).toContain(
      'is-leaving',
    );
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByText('Saved plc-1.', { selector: 'p' })).toBeNull();
  });

  it('keeps errors until they are closed, and announces them as alerts', () => {
    act(() => {
      show({ tone: 'danger', text: 'Deploy failed.' });
      vi.advanceTimersByTime(10000);
    });
    expect(screen.getByText('Deploy failed.', { selector: 'p' })).toBeTruthy();
    expect(screen.getByRole('alert').textContent).toBe('Deploy failed.');
  });

  it('stays while the pointer is on it, whatever arrives meanwhile', () => {
    act(() => {
      show({ tone: 'success', text: 'Saved plc-1.' });
    });
    const toast = screen.getByText('Saved plc-1.', { selector: 'p' }).closest('li');
    if (!toast) throw new Error('no toast');
    fireEvent.pointerEnter(toast);
    act(() => {
      show({ tone: 'danger', text: 'Deploy failed.' });
    });
    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(toast.className).not.toContain('is-leaving');
    fireEvent.pointerLeave(toast);
    act(() => {
      vi.advanceTimersByTime(6100);
    });
    expect(toast.className).toContain('is-leaving');
  });

  it('folds all but the newest three', () => {
    act(() => {
      for (const n of [1, 2, 3, 4, 5])
        show({ text: `Toast ${String(n)}`, action: { label: 'Undo', onClick: () => undefined } });
    });
    expect(screen.getByRole('button', { name: 'Show 2 more' })).toBeTruthy();
    expect(screen.queryByText('Toast 1', { selector: 'p' })).toBeNull();
    expect(screen.getByText('Toast 5', { selector: 'p' })).toBeTruthy();
  });
});
