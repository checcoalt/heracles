import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { UsageBar, type UsageSegment } from './UsageBar';

const fmt = (n: number) => `${String(n)} u`;
const SEGMENTS: readonly UsageSegment[] = [
  { id: 'a', label: 'Alpha', value: 30, reclaimable: 10 },
  { id: 'b', label: 'Beta', value: 10 },
  { id: 'c', label: 'Gamma', value: null, detail: '4, no size' },
];

describe('UsageBar', () => {
  it('sums the total and the reclaimable share in its headline', () => {
    render(<UsageBar label="Space" segments={SEGMENTS} format={fmt} />);
    expect(screen.getByText(/used, of which 10 u reclaimable/).textContent).toBe(
      '40 u used, of which 10 u reclaimable',
    );
  });

  it('scales every bar to the largest part, drawing none for the unsized one', () => {
    const { container } = render(<UsageBar label="Space" segments={SEGMENTS} format={fmt} />);
    const widths = [...container.querySelectorAll<HTMLElement>('.hs-usage__track')].map((t) =>
      [...t.children].map((c) => (c as HTMLElement).style.width),
    );
    expect(widths).toEqual([['66.66666666666666%', '33.33333333333333%'], ['33.33333333333333%'], []]);
  });

  it('names every part in the legend with its detail', () => {
    render(<UsageBar label="Space" segments={SEGMENTS} format={fmt} />);
    expect(screen.getByText('30 u, 10 u reclaimable')).toBeTruthy();
    expect(screen.getByText('10 u')).toBeTruthy();
    expect(screen.getByText('4, no size')).toBeTruthy();
  });

  it('makes legend entries buttons that report their part', async () => {
    const onSelect = vi.fn();
    render(<UsageBar label="Space" segments={SEGMENTS} format={fmt} onSelect={onSelect} />);
    await userEvent.click(screen.getByRole('button', { name: /Gamma/ }));
    expect(onSelect).toHaveBeenCalledWith('c');
  });

  it('caps a reclaimable share at its part, so the headline never exceeds the total', () => {
    render(
      <UsageBar
        label="Space"
        segments={[{ id: 'a', label: 'Alpha', value: 5, reclaimable: 9 }]}
        format={fmt}
      />,
    );
    expect(screen.getByText(/of which 5 u reclaimable/)).toBeTruthy();
  });

  it('shows no amounts while loading', () => {
    render(<UsageBar label="Space" segments={SEGMENTS} format={fmt} loading />);
    expect(screen.queryByRole('img')).toBeNull();
    expect(screen.queryByText(/used/)).toBeNull();
    expect(screen.getByRole('region', { name: 'Space' }).getAttribute('aria-busy')).toBe('true');
  });

  it('draws a sliver of a part as part of its sibling, keeping its amount in the legend', () => {
    const { container } = render(
      <UsageBar
        label="Space"
        format={(n) => `${String(n)} u`}
        segments={[
          { id: 'a', label: 'A', value: 1000, reclaimable: 5 },
          { id: 'b', label: 'B', value: 100, reclaimable: 95 },
        ]}
      />,
    );
    const [a, b] = [...container.querySelectorAll('.hs-usage__track')];
    expect(a?.querySelector('.hs-usage__free')).toBeNull();
    expect(b?.querySelector('.hs-usage__used')).toBeNull();
    expect(screen.getByText('1000 u, 5 u reclaimable')).toBeTruthy();
  });
});
