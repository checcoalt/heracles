import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { PlusIcon } from '../../icons';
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

  it('is secondary and of the default size unless told otherwise', () => {
    render(<ButtonLink label="Go to scenarios" to="/scenarios" />, { wrapper: MemoryRouter });
    expect(screen.getByRole('link').className).toBe('hs-btn hs-btn--secondary');
  });

  it('leads with its icon, and keeps its name and tooltip when it collapses to it', () => {
    render(<ButtonLink label="New VM node type" to="/my-nodes/new" icon={PlusIcon} collapsible />, {
      wrapper: MemoryRouter,
    });
    const link = screen.getByRole('link', { name: 'New VM node type' });
    expect(link.className).toBe('hs-btn hs-btn--secondary hs-btn--collapsible');
    expect(link.dataset.tip).toBe('New VM node type');
    expect(link.dataset.tipWhen).toBe('collapsed');
    expect(link.firstElementChild?.tagName).toBe('svg');
  });

  it('has the small size of a button in a row or a banner', () => {
    render(<ButtonLink label="Open Diagnostics" to="/diagnostics" size="sm" />, { wrapper: MemoryRouter });
    expect(screen.getByRole('link').className).toBe('hs-btn hs-btn--secondary hs-btn--sm');
  });
});
