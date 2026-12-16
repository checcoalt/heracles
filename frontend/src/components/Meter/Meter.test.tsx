import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Meter } from './Meter';

const base = { label: 'Memory', max: 100, valueText: '40 GiB', detail: 'used of 100 GiB' };

describe('Meter', () => {
  it('exposes the value as a meter with its text', () => {
    render(<Meter {...base} value={40} />);
    const meter = screen.getByRole('meter', { name: 'Memory' });
    expect(meter.getAttribute('aria-valuenow')).toBe('40');
    expect(meter.getAttribute('aria-valuetext')).toBe('40 GiB, used of 100 GiB');
  });

  it('draws the bar as a share of the capacity, clamped to the track', () => {
    const { container, rerender } = render(<Meter {...base} value={40} />);
    const fill = () => container.querySelector<HTMLElement>('.hs-meter__fill');
    expect(fill()?.style.width).toBe('40%');
    rerender(<Meter {...base} value={140} />);
    expect(fill()?.style.width).toBe('100%');
  });

  it('warns in words from the threshold on, and not below it', () => {
    const { rerender } = render(<Meter {...base} value={89} warnAt={90} warningLabel="Low space" />);
    expect(screen.queryByText('Low space')).toBeNull();
    rerender(<Meter {...base} value={90} warnAt={90} warningLabel="Low space" />);
    expect(screen.getByText('Low space')).toBeTruthy();
  });

  it('lets the consumer decide the warning, keeping the marker', () => {
    const { container } = render(<Meter {...base} value={95} warnAt={90} warning={false} />);
    expect(screen.queryByText('High')).toBeNull();
    expect(container.querySelector<HTMLElement>('.hs-meter__marker')?.style.left).toBe('90%');
  });

  it('draws no bar and exposes no meter when the value is not known', () => {
    const { container } = render(<Meter {...base} value={null} />);
    expect(container.querySelector('.hs-meter__fill')).toBeNull();
    expect(screen.queryByRole('meter')).toBeNull();
  });

  it('shows no figure while loading', () => {
    render(<Meter {...base} value={40} loading />);
    expect(screen.queryByText('40 GiB')).toBeNull();
    expect(screen.getByRole('region', { name: 'Memory' }).getAttribute('aria-busy')).toBe('true');
  });

  it('puts the figure on the label line in the compact variant, keeping the meter', () => {
    const { container } = render(<Meter {...base} value={40} variant="compact" />);
    const head = container.querySelector('.hs-meter__head');
    expect(head?.textContent).toContain('40 GiB');
    expect(container.querySelector('.hs-meter')?.classList).toContain('hs-meter--compact');
    expect(screen.getByRole('meter', { name: 'Memory' })).toBeTruthy();
  });
});
