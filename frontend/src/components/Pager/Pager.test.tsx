import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { Pager } from './Pager';

describe('Pager', () => {
  it('links the previous and next pages', () => {
    render(<Pager previous={{ href: '/a', label: 'Alpha' }} next={{ href: '/b', label: 'Beta' }} />, {
      wrapper: MemoryRouter,
    });
    expect(screen.getByRole('navigation', { name: 'Previous and next page' })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Previous Alpha/ }).getAttribute('href')).toBe('/a');
    expect(screen.getByRole('link', { name: /Next Beta/ }).getAttribute('href')).toBe('/b');
  });

  it('renders nothing with neither page', () => {
    const { container } = render(<Pager />, { wrapper: MemoryRouter });
    expect(container.innerHTML).toBe('');
  });
});
