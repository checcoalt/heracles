import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import { ToastProvider } from '../components';
import { useCopy } from './useCopy';

function Copier() {
  const copy = useCopy();
  return (
    <button
      type="button"
      onClick={() => {
        copy('the log', 'Copied the log.', 'Select it and press Ctrl+C.');
      }}
    >
      Copy
    </button>
  );
}

it('says the text was copied only when the browser took it', async () => {
  const user = userEvent.setup();
  render(
    <ToastProvider>
      <Copier />
    </ToastProvider>,
  );
  vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(new Error('denied'));
  await user.click(screen.getByRole('button', { name: 'Copy' }));
  expect((await screen.findAllByText('Copying is blocked.')).length).toBeGreaterThan(0);
  expect(screen.queryAllByText('Copied the log.')).toHaveLength(0);
  await user.click(screen.getByRole('button', { name: 'Copy' }));
  expect((await screen.findAllByText('Copied the log.')).length).toBeGreaterThan(0);
  expect(await navigator.clipboard.readText()).toBe('the log');
});
