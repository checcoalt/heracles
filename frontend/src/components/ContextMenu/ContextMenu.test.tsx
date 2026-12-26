import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { MenuEntry } from '../Menu';
import { isContextMenuKey, placeAtPoint, useContextMenu } from './ContextMenu';

function Target({ onDelete, title }: { onDelete: () => void; title?: string }) {
  const ctx = useContextMenu();
  const entries: MenuEntry[] = [
    { kind: 'item', label: 'Configure', onSelect: () => undefined },
    { kind: 'item', label: 'Delete', danger: true, onSelect: onDelete },
  ];
  return (
    <>
      <button
        type="button"
        onContextMenu={(e) => {
          ctx.openAt(
            { label: 'Actions for plc-1', entries, ...(title ? { title } : {}) },
            { x: e.clientX, y: e.clientY },
            e.currentTarget,
          );
        }}
      >
        plc-1
      </button>
      {ctx.menu}
    </>
  );
}

// jsdom never shows a popover: query hidden elements.
describe('ContextMenu', () => {
  it('opens on right click with focus on the first item, and runs a choice', async () => {
    const onDelete = vi.fn();
    render(<Target onDelete={onDelete} />);
    const target = screen.getByRole('button', { name: 'plc-1' });
    fireEvent.contextMenu(target, { clientX: 40, clientY: 30 });
    expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Configure', hidden: true }));
    await userEvent.keyboard('{ArrowDown}{Enter}');
    expect(onDelete).toHaveBeenCalledOnce();
    expect(document.activeElement).toBe(target);
  });

  it('shows its title, and Esc returns focus to the target', async () => {
    render(<Target onDelete={() => undefined} title="Ethernet, plc-1 eth1 to sw-1 eth2" />);
    const target = screen.getByRole('button', { name: 'plc-1' });
    fireEvent.contextMenu(target);
    const menu = document.querySelector('[role="menu"]');
    expect(menu?.getAttribute('aria-label')).toBe('Actions for plc-1');
    expect(menu?.textContent).toContain('Ethernet, plc-1 eth1 to sw-1 eth2');
    await userEvent.keyboard('{Escape}');
    expect(document.activeElement).toBe(target);
  });

  it('closes on a press outside it, on its target too, and stays on one inside', () => {
    render(<Target onDelete={() => undefined} />);
    const target = screen.getByRole('button', { name: 'plc-1' });
    fireEvent.contextMenu(target);
    fireEvent.pointerDown(screen.getByRole('menuitem', { name: 'Delete', hidden: true }));
    expect(document.querySelector('[role="menu"]')?.matches(':popover-open')).toBe(true);
    fireEvent.pointerDown(target);
    expect(document.querySelector('[role="menu"]')?.matches(':popover-open') ?? false).toBe(false);
  });

  it('closes when the window or what holds its target moves, not when its own list scrolls', () => {
    render(<Target onDelete={() => undefined} />);
    const target = screen.getByRole('button', { name: 'plc-1' });
    const menu = () => document.querySelector('[role="menu"]');
    const isOpen = () => menu()?.matches(':popover-open') ?? false;
    fireEvent.contextMenu(target);
    fireEvent.scroll(menu() ?? document);
    expect(isOpen()).toBe(true);
    fireEvent.scroll(document);
    expect(isOpen()).toBe(false);
    fireEvent.contextMenu(target);
    fireEvent(window, new Event('resize'));
    expect(isOpen()).toBe(false);
  });

  it('knows the keys that open it', () => {
    expect(isContextMenuKey({ key: 'ContextMenu', shiftKey: false })).toBe(true);
    expect(isContextMenuKey({ key: 'F10', shiftKey: true })).toBe(true);
    expect(isContextMenuKey({ key: 'F10', shiftKey: false })).toBe(false);
  });

  it('flips left and up to stay in the window', () => {
    const el = document.createElement('div');
    el.getBoundingClientRect = () => ({ width: 200, height: 100 }) as DOMRect;
    Object.defineProperty(window, 'innerWidth', { value: 1000, configurable: true });
    Object.defineProperty(window, 'innerHeight', { value: 600, configurable: true });
    placeAtPoint(el, { x: 950, y: 560 });
    expect(el.style.left).toBe('750px');
    expect(el.style.top).toBe('460px');
  });
});
