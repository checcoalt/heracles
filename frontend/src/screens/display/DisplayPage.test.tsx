import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DisplayPage } from './DisplayPage';
import { DISPLAY_ROUTE, displayPath } from '../../features/display/displayPath';
import type { DisplayHandlers } from './types';

/** The page of hmi-1 on displays the test plays. */
function open() {
  const opened: (DisplayHandlers & {
    canvas: HTMLCanvasElement;
    close: ReturnType<typeof vi.fn>;
    calls: string[];
  })[] = [];
  const connect = vi.fn((_scenario: string, _node: string, host: HTMLElement, handlers: DisplayHandlers) => {
    const canvas = document.createElement('canvas');
    canvas.tabIndex = 0;
    canvas.setAttribute('role', 'application');
    canvas.setAttribute('aria-describedby', handlers.hintId);
    host.append(canvas);
    const calls: string[] = [];
    const close = vi.fn(() => {
      canvas.remove();
    });
    opened.push({ ...handlers, canvas, close, calls });
    return {
      focus: () => {
        calls.push('focus');
        canvas.focus();
      },
      releaseKeys: () => calls.push('release'),
      sendCtrlAltDel: () => calls.push('ctrl-alt-del'),
      close,
    };
  });
  const view = render(
    <MemoryRouter initialEntries={[displayPath('swat s1', 'hmi-1')]}>
      <Routes>
        <Route path={DISPLAY_ROUTE} element={<DisplayPage connect={connect} />} />
      </Routes>
    </MemoryRouter>,
  );
  /** The last display the page opened. */
  const last = () => {
    const d = opened.at(-1);
    if (!d) throw new Error('no display opened');
    return d;
  };
  return { ...view, connect, last };
}

describe('DisplayPage', () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('opens the vm the address names, in the title too, and gives it the keyboard once connected', () => {
    const { connect, last } = open();
    expect(connect).toHaveBeenCalledWith('swat s1', 'hmi-1', expect.any(HTMLElement), expect.anything());
    expect(screen.getByRole('heading', { level: 1, name: 'hmi-1' })).toBeTruthy();
    expect(document.title).toBe('hmi-1 - swat s1 - Heracles');
    expect(screen.getByRole('status').textContent).toBe('Connecting');
    expect(screen.queryByRole('button', { name: 'Ctrl+Alt+Del' })).toBeNull();
    act(() => {
      last().onConnect();
    });
    expect(screen.getByRole('status').textContent).toBe('Connected');
    expect(last().canvas.matches(':focus')).toBe(true);
  });

  it('waits for a vm that is still starting, opening it again by itself', () => {
    const { connect, last } = open();
    const first = last();
    act(() => {
      first.onEnd({ reason: 'the vm is not ready yet', retry: true });
    });
    expect(screen.getByRole('status').textContent).toBe('Starting');
    expect(screen.getByText('the vm is not ready yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Connect again' })).toBeNull();
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(connect).toHaveBeenCalledTimes(2);
    expect(first.close).toHaveBeenCalledOnce();
    // The wait goes on as one: no flicker to Connecting between two attempts.
    expect(screen.getByRole('status').textContent).toBe('Starting');
    act(() => {
      last().onConnect();
    });
    expect(screen.getByRole('status').textContent).toBe('Connected');
    expect(screen.queryByText('the vm is not ready yet')).toBeNull();
  });

  it('says why the display was lost and connects again on request only', async () => {
    const { connect, last } = open();
    act(() => {
      last().onConnect();
      last().onEnd({ reason: 'Connection reset by peer', retry: false });
    });
    expect(screen.getByRole('alert').textContent).toContain('Connection reset by peer');
    expect(screen.getByRole('status').textContent).toBe('Not connected');
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(connect).toHaveBeenCalledTimes(1);
    await userEvent.click(screen.getByRole('button', { name: 'Connect again' }));
    expect(connect).toHaveBeenCalledTimes(2);
    expect(screen.getByRole('status').textContent).toBe('Connecting');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('sends Ctrl+Alt+Del and gives the keyboard back to the vm', async () => {
    const { last } = open();
    act(() => {
      last().onConnect();
    });
    await userEvent.click(screen.getByRole('button', { name: 'Ctrl+Alt+Del' }));
    expect(last().calls).toEqual(['focus', 'ctrl-alt-del', 'focus']);
  });

  it("leaves the vm on Ctrl+Alt+Shift+G alone, releasing its keys; every other key is the vm's", () => {
    const { last } = open();
    act(() => {
      last().onConnect();
    });
    const { canvas, calls } = last();
    const got = vi.fn((e: KeyboardEvent) => e.code);
    canvas.addEventListener('keydown', got);
    for (const key of [
      { key: 'Tab', code: 'Tab' },
      { key: 'Escape', code: 'Escape' },
      { key: 'g', code: 'KeyG', ctrlKey: true, altKey: true },
      { key: 'Delete', code: 'Delete', ctrlKey: true, altKey: true, shiftKey: true },
    ])
      fireEvent.keyDown(canvas, key);
    expect(got).toHaveBeenCalledTimes(4);
    expect(canvas.matches(':focus')).toBe(true);

    fireEvent.keyDown(canvas, { key: 'G', code: 'KeyG', ctrlKey: true, altKey: true, shiftKey: true });
    expect(got).toHaveBeenCalledTimes(4);
    expect(calls).toContain('release');
    expect(screen.getByRole('banner').matches(':focus')).toBe(true);
  });

  it('leaves the vm by the character too, on a layout that has it on another key, and says so', () => {
    const { last } = open();
    act(() => {
      last().onConnect();
    });
    expect(screen.getByRole('application', { description: /leaves the screen$/ })).toBe(last().canvas);
    const { canvas } = last();
    fireEvent.keyDown(canvas, { key: 'G', code: 'KeyI', ctrlKey: true, altKey: true, shiftKey: true });
    expect(screen.getByRole('banner').matches(':focus')).toBe(true);
  });

  it('closes the display when the page goes', () => {
    const { last, unmount } = open();
    const { close } = last();
    unmount();
    expect(close).toHaveBeenCalledOnce();
  });
});
