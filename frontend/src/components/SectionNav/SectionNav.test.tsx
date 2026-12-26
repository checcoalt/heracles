import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { SectionNav } from './SectionNav';

/** The address the page is at. */
function Address() {
  return <p data-testid="address">{useLocation().pathname}</p>;
}

const ITEMS = [
  { id: 'a', label: 'Interface' },
  { id: 'b', label: 'Deployment', count: 2 },
  { id: 'c', label: 'Server', count: 0 },
];

describe('SectionNav', () => {
  it('marks the current section and calls onSelect with the picked one', async () => {
    const onSelect = vi.fn();
    render(<SectionNav label="Settings sections" items={ITEMS} current="a" onSelect={onSelect} />);
    expect(screen.getByRole('navigation', { name: 'Settings sections' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Interface' }).getAttribute('aria-current')).toBe('page');
    await userEvent.click(screen.getByRole('button', { name: /Deployment/ }));
    expect(onSelect).toHaveBeenCalledWith('b');
  });

  it('shows a count only when it is above zero, in the words given', () => {
    render(<SectionNav label="Nav" items={ITEMS} countLabel={(n) => `${String(n)} unsaved`} />);
    expect(screen.getByRole('button', { name: 'Deployment 2 unsaved' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Server' })).toBeTruthy();
  });

  it('renders links with headings, the current one marked', async () => {
    const onSelect = vi.fn();
    render(
      <MemoryRouter>
        <SectionNav
          label="Contents"
          onSelect={onSelect}
          current="y"
          items={[
            { id: 'x', label: 'Intro', href: '/docs/x', group: 'Start' },
            { id: 'y', label: 'Install', href: '/docs/y', group: 'Start' },
            { id: 'z', label: 'Canvas', href: '/docs/z', group: 'Build' },
          ]}
        />
        <Address />
      </MemoryRouter>,
    );
    expect(screen.getByRole('link', { name: 'Install' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByText('Start')).toBeTruthy();
    expect(screen.getByText('Build')).toBeTruthy();
    await userEvent.click(screen.getByRole('link', { name: 'Canvas' }));
    expect(screen.getByTestId('address').textContent).toBe('/docs/z');
    expect(onSelect).toHaveBeenCalledWith('z');
    // A click that opens a new tab leaves this one as it is.
    fireEvent.click(screen.getByRole('link', { name: 'Intro' }), { ctrlKey: true });
    expect(onSelect).toHaveBeenCalledOnce();
  });
});
