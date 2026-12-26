import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ArrowUpIcon } from '../../icons';
import { SegmentedControl } from '../SegmentedControl';
import { TooltipLayer } from './TooltipLayer';

/** A trigger with a tooltip and an icon inside, as an icon-only button has. */
function setup() {
  const view = render(
    <>
      <TooltipLayer />
      <button type="button" data-tip="Open the shell">
        <svg data-testid="icon" />
      </button>
    </>,
  );
  const button = screen.getByRole('button');
  const icon = screen.getByTestId('icon');
  const tip = view.container.querySelector('.hs-tooltip');
  if (!(tip instanceof HTMLElement)) throw new Error('no tooltip layer');
  return { button, icon, tip };
}

describe('TooltipLayer', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows after the delay when the pointer moves from the padding onto the icon', () => {
    const { button, icon, tip } = setup();
    fireEvent.pointerOver(button);
    fireEvent.pointerOut(button, { relatedTarget: icon });
    fireEvent.pointerOver(icon, { relatedTarget: button });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(tip.classList.contains('is-open')).toBe(true);
    expect(tip.getAttribute('popover')).toBe('manual');
    expect(tip.matches(':popover-open')).toBe(true);
    expect(tip.textContent).toBe('Open the shell');
  });

  it('hides once the pointer leaves the trigger', () => {
    const { button, tip } = setup();
    fireEvent.pointerOver(button);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    fireEvent.pointerOut(button, { relatedTarget: document.body });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(tip.classList.contains('is-open')).toBe(false);
    expect(tip.matches(':popover-open')).toBe(false);
  });

  it('names a segment that shows only its icon when the keyboard reaches its radio', () => {
    const { container } = render(
      <>
        <TooltipLayer />
        <SegmentedControl
          label="Side"
          segments={[{ value: 'top', label: 'Top', icon: ArrowUpIcon }]}
          value="top"
          onChange={() => undefined}
        />
      </>,
    );
    act(() => {
      screen.getByRole('radio', { name: 'Top' }).focus();
    });
    expect(container.querySelector('.hs-tooltip.is-open')?.textContent).toBe('Top');
  });
});
