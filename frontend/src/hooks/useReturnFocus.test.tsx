import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useReturnFocus } from './useReturnFocus';

/** A page with an opener that may leave, a menu with its trigger, and a list as fallback. */
function Page({ keep }: { keep: boolean }) {
  const list = useRef<HTMLUListElement>(null);
  const { remember, restore } = useReturnFocus(() => list.current);
  return (
    <>
      {keep && <button onFocus={remember}>Open</button>}
      <button aria-controls="m1">Actions</button>
      <div role="menu" id="m1">
        <button role="menuitem" onFocus={remember}>
          Delete
        </button>
      </div>
      <ul ref={list} aria-label="Rows" tabIndex={-1} />
      <button onClick={restore}>Close</button>
    </>
  );
}

/** Closes, then runs the animation frame the restore waits for. */
async function close(): Promise<void> {
  await userEvent.click(screen.getByText('Close'));
  await act(
    () =>
      new Promise<void>((done) => {
        window.requestAnimationFrame(() => {
          done();
        });
      }),
  );
}

describe('useReturnFocus', () => {
  // jsdom has no CSS.escape; the ids here need no escaping.
  beforeEach(() => {
    vi.stubGlobal('CSS', { escape: (s: string) => s });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('returns focus to what opened the dialog', async () => {
    render(<Page keep />);
    act(() => {
      screen.getByText('Open').focus();
    });
    await close();
    expect(screen.getByText('Open').matches(':focus')).toBe(true);
  });

  it('returns to the trigger of the menu a menu item sat in', async () => {
    render(<Page keep />);
    act(() => {
      screen.getByText('Delete').focus();
    });
    await close();
    expect(screen.getByText('Actions').matches(':focus')).toBe(true);
  });

  it('falls back to the list when the opener is gone', async () => {
    const { rerender } = render(<Page keep />);
    act(() => {
      screen.getByText('Open').focus();
    });
    rerender(<Page keep={false} />);
    await close();
    expect(screen.getByRole('list', { name: 'Rows' }).matches(':focus')).toBe(true);
  });
});
