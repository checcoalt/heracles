import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Pager } from './Pager';

describe('Pager', () => {
  it('links the previous and next pages', () => {
    render(<Pager previous={{ href: '/a', label: 'Alpha' }} next={{ href: '/b', label: 'Beta' }} />);
    expect(screen.getByRole('navigation', { name: 'Previous and next page' })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Previous Alpha/ }).getAttribute('href')).toBe('/a');
    expect(screen.getByRole('link', { name: /Next Beta/ }).getAttribute('href')).toBe('/b');
  });

  it('uses renderLink for app links', () => {
    render(
      <Pager
        next={{ href: '/b', label: 'Beta' }}
        renderLink={({ href, className, children }) => (
          <a href={`#app${href}`} className={className}>
            {children}
          </a>
        )}
      />,
    );
    expect(screen.getByRole('link', { name: /Beta/ }).getAttribute('href')).toBe('#app/b');
  });

  it('renders nothing with neither page', () => {
    const { container } = render(<Pager />);
    expect(container.innerHTML).toBe('');
  });
});
