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
