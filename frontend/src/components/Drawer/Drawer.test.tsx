import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { Pane } from './Drawer';

describe('Pane', () => {
  it('is a complementary region named by its title, against the end edge by default', () => {
    render(<Pane title="plc-1">details</Pane>);
    const pane = screen.getByRole('complementary', { name: 'plc-1' });
    expect(pane.className).toBe('hs-pane');
  });

  it('stands against the start edge and takes the narrow width when asked', () => {
    render(
      <Pane title="Node library" side="start" size="narrow">
        types
      </Pane>,
    );
    const pane = screen.getByRole('complementary', { name: 'Node library' });
    expect(pane.classList.contains('hs-pane--start')).toBe(true);
    expect(pane.classList.contains('hs-pane--narrow')).toBe(true);
  });

  it('closes from its close button', async () => {
    const onClose = vi.fn();
    render(
      <Pane title="plc-1" onClose={onClose}>
        details
      </Pane>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledOnce();
  });
});
