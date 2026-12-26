import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { ButtonLink } from './ButtonLink';

describe('ButtonLink', () => {
  it('is a link to its page, with the look of the button variant', () => {
    render(<ButtonLink label="Open scenarios" to="/scenarios" variant="primary" />, {
      wrapper: MemoryRouter,
    });
    const link = screen.getByRole('link', { name: 'Open scenarios' });
    expect(link.getAttribute('href')).toBe('/scenarios');
    expect(link.className).toBe('hs-btn hs-btn--primary');
  });

  it('is secondary unless told otherwise', () => {
    render(<ButtonLink label="Go to scenarios" to="/scenarios" />, { wrapper: MemoryRouter });
    expect(screen.getByRole('link').className).toBe('hs-btn hs-btn--secondary');
  });
});
