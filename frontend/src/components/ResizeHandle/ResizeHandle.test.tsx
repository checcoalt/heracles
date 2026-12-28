import { fireEvent, render, renderHook, act, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { clampSize, sizeAfterKey } from './resize';
import { ResizeHandle } from './ResizeHandle';
import { usePanelSize } from './usePanelSize';

const BOUNDS = { min: 200, max: 480, initial: 256 };

describe('sizeAfterKey', () => {
  it('moves by a step along its axis, four with Shift, and grows the right way', () => {
    expect(sizeAfterKey('ArrowRight', false, 'x', 1, 256, BOUNDS)).toBe(272);
    expect(sizeAfterKey('ArrowRight', true, 'x', 1, 256, BOUNDS)).toBe(320);
    expect(sizeAfterKey('ArrowRight', false, 'x', -1, 256, BOUNDS)).toBe(240);
    expect(sizeAfterKey('ArrowUp', false, 'y', -1, 256, BOUNDS)).toBe(272);
    expect(sizeAfterKey('ArrowUp', false, 'x', 1, 256, BOUNDS)).toBeUndefined();
  });

  it('goes to the bounds with Home and End, to the default with Enter, and never past a bound', () => {
    expect(sizeAfterKey('Home', false, 'x', 1, 300, BOUNDS)).toBe(200);
    expect(sizeAfterKey('End', false, 'x', 1, 300, BOUNDS)).toBe(480);
    expect(sizeAfterKey('Enter', false, 'x', 1, 300, BOUNDS)).toBe(256);
    expect(sizeAfterKey('ArrowLeft', true, 'x', 1, 210, BOUNDS)).toBe(200);
    expect(clampSize(999.6, 0, 1000)).toBe(1000);
  });
});

describe('ResizeHandle', () => {
  it('is a focusable separator that reports its size and changes it from the keyboard', () => {
    let size = 256;
    render(
      <ResizeHandle
        label="Resize the node library"
        controls="lib"
        axis="x"
        grow={1}
        size={size}
        {...BOUNDS}
        onChange={(v) => {
          size = v;
        }}
      />,
    );
    const handle = screen.getByRole('separator', { name: 'Resize the node library' });
    expect(handle.getAttribute('aria-orientation')).toBe('vertical');
    expect(handle.getAttribute('aria-valuenow')).toBe('256');
    expect(handle.tabIndex).toBe(0);
    fireEvent.keyDown(handle, { key: 'ArrowRight' });
    expect(size).toBe(272);
    fireEvent.doubleClick(handle);
    expect(size).toBe(256);
  });
});

describe('ResizeHandle between two parts', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('counts in percent of what the parts share, by key and by drag', () => {
    // 1000 px wide: 16 px are 1.6 percent.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
    HTMLElement.prototype.setPointerCapture = vi.fn();
    HTMLElement.prototype.hasPointerCapture = () => true;
    const onChange = vi.fn();
    render(
      <ResizeHandle
        label="Resize the groups"
        controls="first"
        axis="x"
        grow={1}
        percent
        size={50}
        min={20}
        max={80}
        initial={50}
        onChange={onChange}
      />,
    );
    const handle = screen.getByRole('separator', { name: 'Resize the groups' });
    fireEvent.keyDown(handle, { key: 'ArrowRight' });
    expect(onChange).toHaveBeenLastCalledWith(52);
    fireEvent.keyDown(handle, { key: 'ArrowLeft', shiftKey: true });
    expect(onChange).toHaveBeenLastCalledWith(44);
    fireEvent.pointerDown(handle, { button: 0, clientX: 500 });
    fireEvent.pointerMove(handle, { clientX: 620 });
    expect(onChange).toHaveBeenLastCalledWith(62);
    fireEvent.pointerMove(handle, { clientX: 990 });
    expect(onChange).toHaveBeenLastCalledWith(80);
  });

  it('moves by at least one percent, however wide the parent', () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(4000);
    const onChange = vi.fn();
    render(
      <ResizeHandle
        label="Resize the groups"
        controls="first"
        axis="x"
        grow={1}
        percent
        size={50}
        min={20}
        max={80}
        initial={50}
        onChange={onChange}
      />,
    );
    fireEvent.keyDown(screen.getByRole('separator'), { key: 'ArrowRight' });
    expect(onChange).toHaveBeenLastCalledWith(51);
  });
});

describe('usePanelSize', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('remembers the size within its bounds', () => {
    const { result } = renderHook(() => usePanelSize('library', 256, 200, 480));
    expect(result.current[0]).toBe(256);
    act(() => {
      result.current[1](900);
    });
    expect(result.current[0]).toBe(480);
    expect(localStorage.getItem('heracles.panel.library')).toBe('480');
    const { result: again } = renderHook(() => usePanelSize('library', 256, 200, 400));
    expect(again.current[0]).toBe(400);
  });
});
