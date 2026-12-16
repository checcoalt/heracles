import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { LeaveDialog } from './LeaveDialog';

describe('LeaveDialog', () => {
  it('says what is not saved and offers to stay or to discard', async () => {
    const onStay = vi.fn();
    const onDiscard = vi.fn();
    render(<LeaveDialog open changes={1} subject="DVWA" onStay={onStay} onDiscard={onDiscard} />);
    const dialog = screen.getByRole('dialog', { name: 'Leave without saving?' });
    expect(dialog.textContent).toContain('1 change to DVWA is not saved.');
    expect(screen.queryByRole('button', { name: 'Save and leave' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Keep editing' }));
    expect(onStay).toHaveBeenCalledOnce();
    await userEvent.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(onDiscard).toHaveBeenCalledOnce();
  });

  it('offers to save when the page can, and counts in the plural', async () => {
    const onSave = vi.fn();
    render(
      <LeaveDialog
        open
        changes={3}
        subject="the settings"
        onStay={vi.fn()}
        onDiscard={vi.fn()}
        onSave={onSave}
      />,
    );
    expect(screen.getByRole('dialog').textContent).toContain('3 changes to the settings are not saved.');
    await userEvent.click(screen.getByRole('button', { name: 'Save and leave' }));
    expect(onSave).toHaveBeenCalledOnce();
  });
});
