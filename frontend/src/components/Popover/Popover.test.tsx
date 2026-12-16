import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Popover } from './Popover';

describe('Popover', () => {
  it('opens on the title and closes on Esc back to the trigger', async () => {
    render(
      <Popover label="eth0" title="eth0 on plc-1">
        details
      </Popover>,
    );
    const trigger = screen.getByRole('button', { name: 'eth0' });
    await userEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'eth0 on plc-1', hidden: true }));
    await userEvent.keyboard('{Escape}');
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(trigger);
  });
});
