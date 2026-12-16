import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Figure } from './Figure';

describe('Figure', () => {
  it('opens the drawing in a full dialog named by the label', async () => {
    const user = userEvent.setup();
    render(
      <Figure label="Diagram of tank, plc">
        <span>drawing</span>
      </Figure>,
    );
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Expand: Diagram of tank, plc' }));
    const dialog = document.querySelector('dialog.hs-dialog--full');
    expect(dialog?.textContent).toContain('Diagram of tank, plc');
    expect(dialog?.querySelector('.hs-figure__zoom')?.textContent).toBe('drawing');
    expect(dialog?.querySelector('.hs-dialog__footer')).toBeNull();
  });

  it('shows a caption and offers no expand when not expandable', () => {
    render(
      <Figure label="Logo" caption="The project logo" expandable={false}>
        <span>drawing</span>
      </Figure>,
    );
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByText('The project logo').tagName).toBe('FIGCAPTION');
  });
});
