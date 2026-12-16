import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { WarningIcon } from '../../icons';
import { Tag } from './Tag';

describe('Tag', () => {
  it('reads as its word alone, with the icon hidden', () => {
    const { container } = render(<Tag label="Dangling" tone="warning" icon={WarningIcon} />);
    expect(screen.getByText('Dangling').textContent).toBe('Dangling');
    expect(container.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
  });

  it('carries its tone as a class', () => {
    const { container } = render(<Tag label="Unused" tone="muted" />);
    expect(container.firstElementChild?.className).toBe('hs-tag hs-tag--muted');
  });
});
