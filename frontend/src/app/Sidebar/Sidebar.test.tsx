import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it } from 'vitest';
import { ScenariosIcon } from '../../icons';
import { Sidebar } from './Sidebar';

const ITEMS = [{ to: '/scenarios', label: 'Scenarios', icon: ScenariosIcon }];

function renderSidebar() {
  return render(
    <MemoryRouter>
      <Sidebar groups={[ITEMS]} />
    </MemoryRouter>,
  );
}

describe('Sidebar', () => {
  afterEach(() => {
    localStorage.clear();
  });

  it('collapses and remembers the choice', () => {
    const { unmount } = renderSidebar();
    const toggle = screen.getByRole('button', { name: 'Collapse navigation' });
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(toggle);
    expect(screen.getByRole('navigation', { name: 'Main' }).classList).toContain('hs-sidebar--collapsed');
    unmount();
    renderSidebar();
    const expand = screen.getByRole('button', { name: 'Expand navigation' });
    expect(expand.getAttribute('aria-expanded')).toBe('false');
  });

  it('shows the rail when forced, without saving it or offering the toggle', () => {
    render(
      <MemoryRouter>
        <Sidebar groups={[ITEMS]} forceCollapsed />
      </MemoryRouter>,
    );
    expect(screen.getByRole('navigation', { name: 'Main' }).classList).toContain('hs-sidebar--collapsed');
    expect(screen.queryByRole('button', { name: /navigation/ })).toBeNull();
    expect(localStorage.getItem('heracles.sidebar.collapsed')).toBeNull();
  });

  it('opens the compact menu from a labelled button and closes it when a link is followed', () => {
    renderSidebar();
    const menu = screen.getByRole('button', { name: 'Menu' });
    const nav = screen.getByRole('navigation', { name: 'Main' });
    expect(menu.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(menu);
    expect(menu.getAttribute('aria-expanded')).toBe('true');
    expect(nav.classList).toContain('is-menu-open');
    fireEvent.click(screen.getByRole('link', { name: 'Scenarios' }));
    expect(menu.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(menu);
    fireEvent.keyDown(nav, { key: 'Escape' });
    expect(nav.classList).not.toContain('is-menu-open');
  });
});
