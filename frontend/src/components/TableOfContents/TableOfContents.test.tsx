import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { TableOfContents } from './TableOfContents';

const ITEMS = [
  { id: 'one', text: 'One', depth: 2 as const },
  { id: 'two', text: 'Two', depth: 3 as const },
  { id: 'deep', text: 'Deep', depth: 4 as const },
];

describe('TableOfContents', () => {
  it('links each section and marks the current one', () => {
    render(<TableOfContents items={ITEMS} current="two" />);
    expect(screen.getByRole('navigation', { name: 'On this page' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'One' }).getAttribute('href')).toBe('#one');
    expect(screen.getByRole('link', { name: 'Two' }).getAttribute('aria-current')).toBe('location');
    expect(screen.queryByRole('link', { name: 'Deep' })).toBeNull();
  });

  it('folds into a closed disclosure', () => {
    const { container } = render(<TableOfContents items={ITEMS} collapsible label="Sections" />);
    const details = container.querySelector('details');
    expect(details?.open).toBe(false);
    expect(screen.getByText('Sections')).toBeTruthy();
  });

  it('renders nothing without sections', () => {
    const { container } = render(<TableOfContents items={[]} />);
    expect(container.innerHTML).toBe('');
  });
});
