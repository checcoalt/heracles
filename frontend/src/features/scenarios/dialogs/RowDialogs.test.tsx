import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../../components';
import type { ScenarioSummary } from '../types';
import { DeleteDialog } from './RowDialogs';

const scenario: ScenarioSummary = {
  id: 'plant',
  name: 'Plant',
  nodeTypes: [],
  links: 0,
  phase: 'stopped',
  revision: 'r3',
  updatedAt: '2026-12-25T10:00:00Z',
};

describe('DeleteDialog', () => {
  it('deletes a scenario whose work cannot be read, at the revision of the list, and says so', async () => {
    const onDeleted = vi.fn(() => Promise.resolve());
    render(
      <ToastProvider>
        <DeleteDialog
          open
          onClose={vi.fn()}
          scenario={scenario}
          inspect={() => Promise.reject(new Error('malformed binding'))}
          onDeleted={onDeleted}
        />
      </ToastProvider>,
    );
    const dialog = within(screen.getByRole('dialog'));
    expect(await dialog.findByText('Heracles could not read what this scenario holds')).toBeTruthy();
    expect(dialog.getByText(/malformed binding/)).toBeTruthy();
    await userEvent.type(dialog.getByRole('textbox'), 'plant');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete scenario' }));
    expect(onDeleted).toHaveBeenCalledWith('r3');
  });

  it('checks again after a refusal, so the next try deletes at the revision of now', async () => {
    const inspect = vi
      .fn()
      .mockResolvedValueOnce({ risks: [], revision: 'r3' })
      .mockResolvedValue({ risks: [], revision: 'r4' });
    const onDeleted = vi.fn((revision: string) =>
      revision === 'r4' ? Promise.resolve() : Promise.reject(new Error('The sources changed.')),
    );
    render(
      <DeleteDialog open onClose={vi.fn()} scenario={scenario} inspect={inspect} onDeleted={onDeleted} />,
    );
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByText(/Nothing beyond the scenario itself/);
    await userEvent.type(dialog.getByRole('textbox'), 'plant');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete scenario' }));
    expect(await dialog.findByText('The sources changed.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete scenario' }));
    expect(onDeleted.mock.calls).toEqual([['r3'], ['r4']]);
  });

  it('says that what would be lost is old when it could not be read again', async () => {
    const inspect = vi
      .fn()
      .mockResolvedValueOnce({ risks: [], revision: 'r3' })
      .mockRejectedValue(new Error('The disk is gone.'));
    const onDeleted = () => Promise.reject(new Error('Refused.'));
    render(
      <DeleteDialog open onClose={vi.fn()} scenario={scenario} inspect={inspect} onDeleted={onDeleted} />,
    );
    const dialog = within(screen.getByRole('dialog'));
    await dialog.findByText(/Nothing beyond the scenario itself/);
    await userEvent.type(dialog.getByRole('textbox'), 'plant');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete scenario' }));
    expect(await dialog.findByText(/Showing what would be lost as of .* The disk is gone\./)).toBeTruthy();
  });

  it('asks for no confirmation of a delete the backend would refuse', async () => {
    render(
      <DeleteDialog
        open
        onClose={vi.fn()}
        scenario={scenario}
        inspect={() => Promise.resolve({ risks: [], refusal: 'A push is being sent.', revision: 'r3' })}
        onDeleted={vi.fn()}
      />,
    );
    const dialog = within(screen.getByRole('dialog'));
    expect(await dialog.findByText('A push is being sent.')).toBeTruthy();
    expect(dialog.queryByRole('textbox')).toBeNull();
    expect(dialog.queryByRole('button', { name: 'Delete scenario' })).toBeNull();
  });

  it('says that a scenario that still holds containers is stopped first, while it stops too', () => {
    render(
      <ToastProvider>
        <DeleteDialog
          open
          onClose={vi.fn()}
          scenario={{ ...scenario, phase: 'stopping' }}
          inspect={() => new Promise(() => undefined)}
          onDeleted={() => Promise.resolve()}
        />
      </ToastProvider>,
    );
    expect(screen.getByText('Plant is stopping')).toBeTruthy();
  });
});
