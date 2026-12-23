import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { Menu, type MenuEntry } from './Menu';

function setup(onDeploy = vi.fn()) {
  const entries: MenuEntry[] = [
    { kind: 'item', label: 'Deploy', onSelect: onDeploy },
    { kind: 'item', label: 'Export', onSelect: () => undefined },
    { kind: 'item', label: 'Import nodes', disabledReason: 'Stop the scenario first.', onSelect: onDeploy },
  ];
  render(<Menu label="Scenario" entries={entries} />);
  return screen.getByRole('button', { name: 'Scenario' });
}

// jsdom hides a closed popover with its own stylesheet, and never shows it: query hidden elements.
describe('Menu', () => {
  it('opens on the first item and moves with the arrows', async () => {
    const trigger = setup();
    await userEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    await waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Deploy', hidden: true }));
    });
    await userEvent.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Export', hidden: true }));
    await userEvent.keyboard('{End}');
    expect(document.activeElement?.textContent).toContain('Import nodes');
  });

  it('closes on Esc and returns focus to the trigger', async () => {
    const trigger = setup();
    await userEvent.click(trigger);
    await userEvent.keyboard('{Escape}');
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(trigger);
  });

  it('closes when what holds its trigger scrolls, not when a log elsewhere does', async () => {
    const trigger = setup();
    const log = document.body.appendChild(document.createElement('div'));
    await userEvent.click(trigger);
    fireEvent.scroll(log);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    fireEvent.scroll(document);
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    log.remove();
  });

  it('runs an item and closes; an unavailable item does nothing', async () => {
    const onDeploy = vi.fn();
    const trigger = setup(onDeploy);
    await userEvent.click(trigger);
    await userEvent.click(screen.getByRole('menuitem', { name: /Import nodes/, hidden: true }));
    expect(onDeploy).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Deploy', hidden: true }));
    expect(onDeploy).toHaveBeenCalledOnce();
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
  });
});
