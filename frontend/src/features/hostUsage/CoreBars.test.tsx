import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { CoreBars } from './CoreBars';

describe('CoreBars', () => {
  it('draws a bar as high as each share and captions the busiest core by its number', () => {
    // Core 1 is offline, so the second bar is core 2.
    const cores = [
      { index: 0, percent: 10 },
      { index: 2, percent: 64.6 },
      { index: 3, percent: 30 },
    ];
    const { container } = render(<CoreBars cores={cores} />);
    const bars = [...container.querySelectorAll<HTMLElement>('[data-tip]')];
    expect(bars.map((b) => b.dataset.tip)).toEqual(['Core 0: 10%', 'Core 2: 65%', 'Core 3: 30%']);
    expect(bars.map((b) => /height: (\d+%)/.exec(b.innerHTML)?.[1])).toEqual(['10%', '65%', '30%']);
    expect(screen.getByText('Busiest: core 2, 65%')).toBeTruthy();
  });

  it('draws nothing without cores', () => {
    const { container } = render(<CoreBars cores={[]} />);
    expect(container.innerHTML).toBe('');
  });
});
