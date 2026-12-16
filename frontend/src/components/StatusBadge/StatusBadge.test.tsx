import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { StatusBadge, type Status } from './StatusBadge';

const ALL: Status[] = [
  'starting',
  'running',
  'degraded',
  'pausing',
  'paused',
  'stopping',
  'stopped',
  'failed',
  'unknown',
];

describe('StatusBadge', () => {
  it.each(ALL)('writes the word for %s, so color is never the only cue', (status) => {
    const { container } = render(<StatusBadge status={status} />);
    expect(container.querySelector('.hs-status__label')?.textContent).toMatch(/^[A-Z][a-z]+$/);
    expect(container.querySelector('svg')).not.toBeNull();
  });

  it('puts the word in the tooltip when collapsible', () => {
    render(<StatusBadge status="failed" collapsible />);
    expect(screen.getByText('Failed').closest('[data-tip]')?.getAttribute('data-tip')).toBe('Failed');
  });
});
